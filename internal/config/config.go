package config

import "os"

// Configuration values. Each has a safe default and can be overridden with an
// environment variable, so the same binary works in dev, CI, and production
// without a rebuild. Kept as package-level vars (not consts) so they can be
// sourced from the environment at process start.
var (
	// SandboxImage is the container image used to compile/run submissions.
	// Pinned to a Go 1.25 image to match the module's Go version (go.mod).
	SandboxImage = env("RCE_SANDBOX_IMAGE", "golang:1.25-alpine")

	// WorkingDir is the directory inside the sandbox where source is mounted.
	WorkingDir = env("RCE_WORKING_DIR", "/app")

	// ServerPort is the address the HTTP server listens on.
	ServerPort = env("RCE_SERVER_PORT", ":8080")
)

// env returns the value of the environment variable key, or def if it is unset
// or empty.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
