package sandbox

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"rce/internal/judge/languages"
)

// Prepare readies an executor for judging by installing the in-sandbox
// supervisor. It is required: without it, memory and CPU time are
// mis-reported. It is built inside the sandbox on first start and reused from
// cacheDir afterwards.
func Prepare(ctx context.Context, e *Executor, cacheDir string, log *slog.Logger) error {
	if err := e.InstallSupervisor(ctx, languages.Cpp.Image, filepath.Join(cacheDir, "supervisor")); err != nil {
		return fmt.Errorf("install sandbox supervisor (is %s pulled?): %w", languages.Cpp.Image, err)
	}
	return nil
}
