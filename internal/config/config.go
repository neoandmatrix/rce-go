package config

import (
	"os"
	"strconv"
)

// Configuration values. Each has a safe default and can be overridden with an
// environment variable, so the same binary works in dev, CI, and production
// without a rebuild. Kept as package-level vars (not consts) so they can be
// sourced from the environment at process start.
var (
	// Language images are pinned to toolchain lines while allowing patch-level
	// security updates. Deployment can override these with immutable digests.
	// RCE_SANDBOX_IMAGE remains a supported fallback for Go because Phase 0
	// exposed and documented that configuration key.
	GoSandboxImage     = env("RCE_GO_IMAGE", env("RCE_SANDBOX_IMAGE", "golang:1.25-alpine"))
	CppSandboxImage    = env("RCE_CPP_IMAGE", "gcc:15-bookworm")
	PythonSandboxImage = env("RCE_PYTHON_IMAGE", "python:3.13-alpine")

	// ServerPort is the address the HTTP server listens on.
	ServerPort = env("RCE_SERVER_PORT", ":8080")

	// MaxConcurrentExecutions protects the local Docker daemon while judging is
	// still synchronous. Phase 4 replaces this with asynq worker concurrency.
	MaxConcurrentExecutions = envPositiveInt("RCE_MAX_CONCURRENT_EXECUTIONS", 4)
)

// env returns the value of the environment variable key, or def if it is unset
// or empty.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envPositiveInt(key string, def int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v < 1 {
		return def
	}
	return v
}
