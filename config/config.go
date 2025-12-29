package config

const (
	SandboxImage = "rce-sandbox:latest" // Changed from golang:1.24-alpine
	WorkingDir   = "/app"
	ServerPort   = ":8080"
)
