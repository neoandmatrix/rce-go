package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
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

	// SandboxCacheDir holds artifacts built once per host inside the sandbox:
	// the rce-init supervisor and warm, read-only language build caches. It
	// must be readable by the sandbox identity (nobody when the worker runs
	// as root), so the default lives under the system temp directory.
	SandboxCacheDir = env("RCE_SANDBOX_CACHE_DIR", filepath.Join(os.TempDir(), "rce-sandbox-cache"))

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
	// TestCaseStore selects the BlobStore: "r2" (default when R2 is
	// configured) or "fs" for local development without object storage.
	TestCaseStore  string
	TestCaseFSRoot string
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
		TestCaseStore:          env("TESTCASE_STORE", defaultStore(endpoint)),
		TestCaseFSRoot:         env("TESTCASE_FS_ROOT", "./var/testcase-store"),
	}
}

func defaultStore(r2Endpoint string) string {
	if r2Endpoint != "" {
		return "r2"
	}
	return "fs"
}

// Queue configures the Redis-backed asynq pipeline shared by API and workers.
type Queue struct {
	RedisURL string
	// WorkerConcurrency is the number of submissions one worker judges at
	// once. Each one runs a sandbox container at a time.
	WorkerConcurrency int
	// TaskTimeout bounds one judging attempt (compile + every test case).
	TaskTimeout time.Duration
	MaxRetry    int
	// StaleAfter is how long a submission may sit queued or processing before
	// the sweeper re-enqueues it. It exceeds TaskTimeout so a live attempt is
	// never treated as abandoned.
	StaleAfter time.Duration
	// QueuedStaleAfter is how long a submission may wait in queued before the
	// sweeper re-enqueues it. Short, because it repairs a failed enqueue right
	// after the insert; re-enqueueing a task that still exists is a no-op.
	QueuedStaleAfter time.Duration
	SweepInterval    time.Duration
}

func LoadQueue() Queue {
	timeout := envDuration("RCE_JUDGE_TASK_TIMEOUT", 10*time.Minute)
	return Queue{
		RedisURL:          env("REDIS_URL", "redis://localhost:6379/0"),
		WorkerConcurrency: envPositiveInt("RCE_WORKER_CONCURRENCY", MaxConcurrentExecutions),
		TaskTimeout:       timeout,
		MaxRetry:          envPositiveInt("RCE_JUDGE_MAX_RETRY", 3),
		StaleAfter:        timeout + time.Minute,
		QueuedStaleAfter:  envDuration("RCE_QUEUED_STALE_AFTER", 2*time.Minute),
		SweepInterval:     envDuration("RCE_SWEEP_INTERVAL", 30*time.Second),
	}
}

func envDuration(key string, def time.Duration) time.Duration {
	d, err := time.ParseDuration(os.Getenv(key))
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func envPositiveInt(key string, def int) int {
	v, err := strconv.Atoi(os.Getenv(key))
	if err != nil || v < 1 {
		return def
	}
	return v
}
