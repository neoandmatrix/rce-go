package sandbox

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"rce/internal/judge/languages"
)

// Prepare readies an executor for judging: it installs the in-sandbox
// supervisor (required: without it memory and CPU time are mis-reported) and
// warms every language's build cache (optional: without one, compiles are
// correct but slow). Both are built inside the sandbox on first start and
// reused from cacheDir afterwards.
func Prepare(ctx context.Context, e *Executor, cacheDir string, log *slog.Logger) error {
	if err := e.InstallSupervisor(ctx, languages.Cpp.Image, filepath.Join(cacheDir, "supervisor")); err != nil {
		return fmt.Errorf("install sandbox supervisor (is %s pulled?): %w", languages.Cpp.Image, err)
	}
	for _, name := range languages.Supported() {
		lang, _ := languages.Lookup(name)
		if len(lang.WarmCacheCmd) == 0 {
			continue
		}
		start := time.Now()
		log.Info("preparing build cache (slow only on first start)", "language", name)
		if err := e.InstallBuildCache(ctx, lang, cacheDir); err != nil {
			log.Warn("build cache unavailable; compiles will be slow", "language", name, "error", err)
			continue
		}
		log.Info("build cache ready", "language", name, "took", time.Since(start).Round(time.Millisecond))
	}
	return nil
}
