// Command worker is a judge worker. It pulls submission tasks from Redis
// (asynq), judges them in gVisor sandboxes, and writes verdicts to PostgreSQL.
// Run as many workers as you have sandbox capacity; they need no coordination.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/moby/moby/client"

	"rce/internal/config"
	"rce/internal/db"
	"rce/internal/judge"
	"rce/internal/queue"
	"rce/internal/sandbox"
	"rce/internal/storage"
	"rce/internal/testcases"
	"rce/internal/worker"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("worker exited", "error", err)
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

	blobs, err := openBlobStore(ctx, persistence)
	if err != nil {
		return err
	}
	cache, err := storage.NewLocalCache(persistence.TestCaseCacheDir, persistence.TestCaseCacheMaxBytes, blobs)
	if err != nil {
		return err
	}
	tests, err := testcases.NewService(repo, blobs, cache, persistence.TestCaseMaxBlobBytes)
	if err != nil {
		return err
	}

	cli, err := client.New(client.FromEnv)
	if err != nil {
		return fmt.Errorf("docker client: %w", err)
	}
	executor := sandbox.NewExecutor(cli)
	if err := sandbox.Prepare(ctx, executor, config.SandboxCacheDir, log); err != nil {
		return err
	}
	engine := judge.New(executor)
	go reapOrphans(ctx, executor, queueCfg.StaleAfter, log)
	processor := worker.NewProcessor(repo, tests, engine, queueCfg.StaleAfter, log)

	redis, err := asynq.ParseRedisURI(queueCfg.RedisURL)
	if err != nil {
		return err
	}
	enqueuer := queue.NewClient(redis, queue.TaskOptions{Timeout: queueCfg.TaskTimeout, MaxRetry: queueCfg.MaxRetry})
	defer enqueuer.Close()
	sweeper := worker.NewSweeper(repo, enqueuer, queueCfg.QueuedStaleAfter, queueCfg.StaleAfter, queueCfg.SweepInterval, log)
	go sweeper.Run(ctx)

	server := asynq.NewServer(redis, asynq.Config{
		Concurrency: queueCfg.WorkerConcurrency,
		Queues:      map[string]int{queue.QueueJudge: 1},
		// In-flight judging is cancelled on shutdown; the processor releases
		// the submission and asynq requeues the task.
		ShutdownTimeout: 30 * time.Second,
	})
	mux := asynq.NewServeMux()
	mux.Handle(queue.TypeJudgeSubmission, processor)

	log.Info("worker starting", "concurrency", queueCfg.WorkerConcurrency)
	if err := server.Start(mux); err != nil {
		return fmt.Errorf("start asynq server: %w", err)
	}
	<-ctx.Done()
	log.Info("shutting down")
	server.Shutdown()
	return nil
}

// reapOrphans removes sandbox containers and workspaces left behind by crashed
// workers, once at startup and then every minute.
func reapOrphans(ctx context.Context, executor *sandbox.Executor, workspaceAge time.Duration, log *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if n, err := executor.ReapContainers(ctx, sandbox.MaxContainerLifetime); err != nil {
			log.Error("reap sandbox containers", "error", err)
		} else if n > 0 {
			log.Warn("removed orphaned sandbox containers", "count", n)
		}
		if n, err := sandbox.ReapWorkspaces(workspaceAge); err != nil {
			log.Error("reap workspaces", "error", err)
		} else if n > 0 {
			log.Warn("removed orphaned workspaces", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func openBlobStore(ctx context.Context, cfg config.Persistence) (storage.BlobStore, error) {
	switch cfg.TestCaseStore {
	case "r2":
		return storage.NewR2Store(ctx, storage.R2Config{
			Endpoint:        cfg.R2Endpoint,
			Region:          cfg.R2Region,
			AccessKeyID:     cfg.R2AccessKeyID,
			SecretAccessKey: cfg.R2SecretAccessKey,
			Bucket:          cfg.R2Bucket,
		})
	case "fs":
		return storage.NewFSStore(cfg.TestCaseFSRoot)
	default:
		return nil, fmt.Errorf("unknown TESTCASE_STORE %q (want r2 or fs)", cfg.TestCaseStore)
	}
}
