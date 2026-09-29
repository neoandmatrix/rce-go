package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"rce/internal/models"
)

// The supervisor (supervisor/rce-init.c) runs inside each run container and
// reports the submission's exact peak memory. See that file for the protocol.

//go:embed supervisor/rce-init.c
var supervisorSource []byte

const (
	supervisorGuest = "/rce/init"
	reportMarker    = " maxrss_kb="
	// reportAllowance is extra output budget for the supervisor's report line
	// ("\n" + 32-char nonce + two fields + "\n"), so the report never
	// pushes a submission over its output limit. The cost is that a submission
	// may print up to this many bytes beyond the limit without an OLE.
	reportAllowance = 128
)

// InstallSupervisor compiles the supervisor once, inside a sandbox using image
// (a gcc image), and makes every later run container use it. The binary is
// cached under cacheDir by source hash, so restarts and concurrent workers reuse
// one build. Without a supervisor, peak memory falls back to Docker stats.
func (e *Executor) InstallSupervisor(ctx context.Context, image, cacheDir string) error {
	sum := sha256.Sum256(supervisorSource)
	dir := filepath.Join(cacheDir, hex.EncodeToString(sum[:])[:16])
	target := filepath.Join(dir, "rce-init")
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
		e.supervisor = target
		return nil
	}

	lang := models.Language{
		Name:            "rce-init",
		Image:           image,
		SourceFile:      "rce-init.c",
		CompileCmd:      []string{"gcc", "-O2", "-static", "-o", "/build/solution", "/app/rce-init.c"},
		CompileMemoryMB: 512,
	}
	job, err := e.Prepare(ctx, lang, supervisorSource)
	if err != nil {
		return fmt.Errorf("prepare supervisor build: %w", err)
	}
	defer job.Close()
	if c := job.Compile(ctx); c.SysErr != nil {
		return fmt.Errorf("compile supervisor: %w", c.SysErr)
	} else if !c.OK {
		return fmt.Errorf("compile supervisor: %s", c.Stderr)
	}

	// World-readable/executable: run containers execute it as the sandbox
	// identity, which may differ from the worker's.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create supervisor cache: %w", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return fmt.Errorf("secure supervisor cache: %w", err)
	}
	built := filepath.Join(job.(*dockerJob).buildDir, "solution")
	if err := publishExecutable(built, dir, target); err != nil {
		return err
	}
	e.supervisor = target
	return nil
}

// publishExecutable copies src to target via a temp file and rename, so a
// concurrently starting worker never executes a partial binary.
func publishExecutable(src, dir, target string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open built supervisor: %w", err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, ".rce-init-*")
	if err != nil {
		return fmt.Errorf("stage supervisor: %w", err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := io.Copy(tmp, in); err != nil {
		return fmt.Errorf("copy supervisor: %w", err)
	}
	if err := tmp.Chmod(0o555); err != nil {
		return fmt.Errorf("chmod supervisor: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close supervisor: %w", err)
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return fmt.Errorf("publish supervisor: %w", err)
	}
	return nil
}

func newNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// report is what the supervisor measured for one run.
type report struct {
	MaxRSSKB  int64
	CPUMicros int64
}

// extractReport removes the supervisor's report line from stderr and returns
// it. Only a line carrying this run's nonce counts; the last one is used
// because the supervisor writes after the child exits.
func extractReport(stderr []byte, nonce string) (clean []byte, r report, ok bool) {
	prefix := []byte("\n" + nonce + reportMarker)
	start := bytes.LastIndex(stderr, prefix)
	if start < 0 {
		return stderr, report{}, false
	}
	end := bytes.IndexByte(stderr[start+1:], '\n')
	if end < 0 {
		return stderr, report{}, false // truncated by the output cap
	}
	end += start + 1
	// "<kb> cpu_us=<us>"
	fields := strings.Split(string(stderr[start+len(prefix):end]), " cpu_us=")
	if len(fields) != 2 {
		return stderr, report{}, false
	}
	kb, err1 := parseCount(fields[0])
	us, err2 := parseCount(fields[1])
	if err1 != nil || err2 != nil {
		return stderr, report{}, false
	}
	clean = append(append([]byte{}, stderr[:start]...), stderr[end+1:]...)
	return clean, report{MaxRSSKB: kb, CPUMicros: us}, true
}

// parseCount accepts only plain non-negative decimal integers.
func parseCount(s string) (int64, error) {
	if s == "" || strings.TrimLeft(s, "0123456789") != "" {
		return 0, fmt.Errorf("invalid count %q", s)
	}
	return strconv.ParseInt(s, 10, 64)
}
