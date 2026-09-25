package config

import (
	"fmt"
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

type Persistence struct {
	DatabaseURL            string
	DatabaseMaxConnections int32
	R2Endpoint             string
	R2Region               string
	R2AccessKeyID          string
	R2SecretAccessKey      string
	R2Bucket               string
	TestCaseCacheDir       string
	TestCaseCacheMaxBytes  int64
	TestCaseMaxBlobBytes   int64
}

func LoadPersistence() Persistence {
	accountID := env("R2_ACCOUNT_ID", "")
	endpoint := env("R2_ENDPOINT", "")
	if endpoint == "" && accountID != "" {
		endpoint = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID)
	}
	return Persistence{
		DatabaseURL:            env("DATABASE_URL", "postgres://gojudge:gojudge@localhost:5432/gojudge?sslmode=disable"),
		DatabaseMaxConnections: int32(envPositiveInt("DATABASE_MAX_CONNECTIONS", 10)),
		R2Endpoint:             endpoint,
		R2Region:               env("R2_REGION", "auto"),
		R2AccessKeyID:          env("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey:      env("R2_SECRET_ACCESS_KEY", ""),
		R2Bucket:               env("R2_BUCKET", "gojudge-testcases"),
		TestCaseCacheDir:       env("TESTCASE_CACHE_DIR", "./var/testcase-cache"),
		TestCaseCacheMaxBytes:  int64(envPositiveInt("TESTCASE_CACHE_MAX_MB", 1024)) * 1024 * 1024,
		TestCaseMaxBlobBytes:   int64(envPositiveInt("TESTCASE_MAX_BLOB_MB", 64)) * 1024 * 1024,
	}
}

func envPositiveInt(key string, def int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v < 1 {
		return def
	}
	return v
}
