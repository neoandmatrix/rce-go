package main

import (
	"log"
	"net/http"
	"time"

	"github.com/moby/moby/client"

	"rce/internal/api"
	"rce/internal/config"
	"rce/internal/judge"
	"rce/internal/sandbox"
)

func main() {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		log.Fatalf("Failed to initialize Docker client: %v", err)
	}

	executor := sandbox.NewExecutor(cli)
	executionLimiter := api.NewExecutionLimiter(config.MaxConcurrentExecutions)
	submissionHandler := api.NewSubmissionHandler(executor, executionLimiter)
	judgeHandler := api.NewJudgeHandler(judge.New(executor), executionLimiter)

	mux := http.NewServeMux()
	mux.HandleFunc("/submit", submissionHandler.HandleSubmit)
	mux.HandleFunc("/judge", judgeHandler.HandleJudge)
	mux.HandleFunc("/health", api.HealthHandler)

	log.Printf("RCE Engine running on %s", config.ServerPort)
	server := &http.Server{
		Addr:              config.ServerPort,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      3 * time.Minute, // temporary while judging is synchronous
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
