package main

import (
	"log"
	"net/http"

	"github.com/moby/moby/client"

	"rce/config"
	"rce/docker"
	"rce/handlers"
)

func main() {
	// Initialize Docker Client
	cli, err := client.New(client.FromEnv)
	if err != nil {
		log.Fatalf("Failed to initialize Docker client: %v", err)
	}

	// Setup executor and handlers
	executor := docker.NewExecutor(cli)
	submissionHandler := handlers.NewSubmissionHandler(executor)

	// Setup routes
	mux := http.NewServeMux()
	mux.HandleFunc("/submit", submissionHandler.HandleSubmit)

	// Start server
	log.Printf("RCE Engine running on %s", config.ServerPort)
	if err := http.ListenAndServe(config.ServerPort, mux); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
