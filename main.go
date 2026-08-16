package main

import (
	"log"
	"net/http"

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
	submissionHandler := api.NewSubmissionHandler(executor)
	judgeHandler := api.NewJudgeHandler(judge.New(executor))

	mux := http.NewServeMux()
	mux.HandleFunc("/submit", submissionHandler.HandleSubmit)
	mux.HandleFunc("/judge", judgeHandler.HandleJudge)
	mux.HandleFunc("/health", api.HealthHandler)

	log.Printf("RCE Engine running on %s", config.ServerPort)
	if err := http.ListenAndServe(config.ServerPort, mux); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
