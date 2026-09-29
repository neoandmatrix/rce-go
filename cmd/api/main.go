// Command api is the HTTP API server. It stores submissions in PostgreSQL and
// enqueues them for the judge workers (cmd/worker).
//
// The synchronous /submit and /judge endpoints still execute code in-process
// (they need Docker on this host); the asynchronous /submissions API does not.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/moby/moby/client"

	"rce/internal/api"
	"rce/internal/config"
	"rce/internal/db"
	"rce/internal/judge"
	"rce/internal/queue"
	"rce/internal/sandbox"
)

const shutdownTimeout = 30 * time.Second

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("api exited", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	persistence := config.LoadPersistence()
	queueCfg := config.LoadQueue()

	pool, err := db.Open(ctx, persistence.DatabaseURL, persistence.DatabaseMaxConnections)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		return err
	}
	repo := db.NewRepository(pool)

	redis, err := asynq.ParseRedisURI(queueCfg.RedisURL)
	if err != nil {
		return err
	}
	enqueuer := queue.NewClient(redis, queue.TaskOptions{Timeout: queueCfg.TaskTimeout, MaxRetry: queueCfg.MaxRetry})
	defer enqueuer.Close()

	cli, err := client.New(client.FromEnv)
	if err != nil {
		return err
	}
	executor := sandbox.NewExecutor(cli)
	if err := sandbox.Prepare(ctx, executor, config.SandboxCacheDir, log); err != nil {
		return err
	}
	executionLimiter := api.NewExecutionLimiter(config.MaxConcurrentExecutions)
	submissionHandler := api.NewSubmissionHandler(executor, executionLimiter)
	judgeHandler := api.NewJudgeHandler(judge.New(executor), executionLimiter)
	queued := api.NewQueuedSubmissionHandler(repo, enqueuer, log)

	mux := http.NewServeMux()
	mux.HandleFunc("/submit", submissionHandler.HandleSubmit)
	mux.HandleFunc("/judge", judgeHandler.HandleJudge)
	mux.HandleFunc("POST /submissions", queued.HandleCreate)
	mux.HandleFunc("GET /submissions/{id}", queued.HandleGet)
	mux.HandleFunc("/health", api.HealthHandler)

	server := &http.Server{
		Addr:              config.ServerPort,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      3 * time.Minute, // the synchronous /judge path still blocks
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", config.ServerPort)
		errCh <- server.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}
