package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"rce/internal/judge/languages"
	"rce/internal/models"
)

func TestCompile_InterpretedLanguageSkipsContainer(t *testing.T) {
	// A nil Docker client is deliberate: Python's compile path must return before
	// touching Docker. If it tries to create a container, this test panics.
	job := &dockerJob{lang: languages.Python}
	result := job.Compile(context.Background())
	if !result.OK || result.SysErr != nil {
		t.Fatalf("interpreted compile result = %+v, want immediate success", result)
	}
}

func TestPrepare_CreatesPrivateWorkspaceForSandboxIdentity(t *testing.T) {
	executor := &Executor{}
	jobInterface, err := executor.Prepare(context.Background(), languages.Go, []byte("package main"))
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	job := jobInterface.(*dockerJob)
	defer job.Close()

	uid, gid := sandboxIdentity()
	if job.user != strconv.Itoa(uid)+":"+strconv.Itoa(gid) {
		t.Fatalf("job user = %q, want %d:%d", job.user, uid, gid)
	}
	assertMode(t, job.root, 0o700)
	assertMode(t, job.srcDir, 0o750)
	assertMode(t, job.buildDir, 0o750)
	sourcePath := filepath.Join(job.srcDir, languages.Go.SourceFile)
	assertMode(t, sourcePath, 0o640)
	assertOwnership(t, job.srcDir, uid, gid)
	assertOwnership(t, job.buildDir, uid, gid)
	assertOwnership(t, sourcePath, uid, gid)
}

func assertOwnership(t *testing.T, path string, wantUID, wantGID int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat %s has unexpected platform metadata", path)
	}
	if int(stat.Uid) != wantUID || int(stat.Gid) != wantGID {
		t.Fatalf("ownership %s = %d:%d, want %d:%d", path, stat.Uid, stat.Gid, wantUID, wantGID)
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode %s = %o, want %o", path, got, want)
	}
}

func TestResourceVerdict_Precedence(t *testing.T) {
	cases := []struct {
		name string
		r    RunResult
		want string
	}{
		{"clean exit -> compare needed", RunResult{ExitCode: 0}, ""},
		{"timeout wins", RunResult{TimedOut: true, OOMKilled: true, ExitCode: 1}, models.StatusTimeLimit},
		{"oom over output/exit", RunResult{OOMKilled: true, OutputExceeded: true, ExitCode: 1}, models.StatusMemoryLimit},
		{"output over exit", RunResult{OutputExceeded: true, ExitCode: 1}, models.StatusOutputLimit},
		{"nonzero exit -> RE", RunResult{ExitCode: 2}, models.StatusRuntimeError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResourceVerdict(tc.r); got != tc.want {
				t.Fatalf("ResourceVerdict = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCappedWriter_UnlimitedWhenZero(t *testing.T) {
	w := &cappedWriter{limit: 0}
	data := bytes.Repeat([]byte("x"), 10_000)
	n, err := w.Write(data)
	if err != nil || n != len(data) {
		t.Fatalf("Write = (%d,%v), want (%d,nil)", n, err, len(data))
	}
	if w.exceeded {
		t.Fatalf("unlimited writer should never be exceeded")
	}
	if w.buf.Len() != len(data) {
		t.Fatalf("buffered %d bytes, want %d", w.buf.Len(), len(data))
	}
}

func TestCappedWriter_CapsAndFlags(t *testing.T) {
	exceeded := make(chan struct{}, 1)
	w := &cappedWriter{limit: 100, notify: exceeded}
	// Write 60 then 60 -> total 120, cap 100.
	w.Write(bytes.Repeat([]byte("a"), 60))
	if w.exceeded {
		t.Fatalf("should not be exceeded yet at 60/100")
	}
	n, err := w.Write(bytes.Repeat([]byte("b"), 60))
	if err != nil || n != 60 {
		t.Fatalf("second Write = (%d,%v), want (60,nil) — must report full length so copy continues", n, err)
	}
	if !w.exceeded {
		t.Fatalf("expected exceeded flag after crossing the cap")
	}
	if w.buf.Len() != 100 {
		t.Fatalf("buffered %d bytes, want exactly the cap 100", w.buf.Len())
	}
	select {
	case <-exceeded:
	default:
		t.Fatal("expected limit-exceeded notification")
	}
	// Further writes must not block or emit repeated notifications.
	w.Write([]byte("more"))
	select {
	case <-exceeded:
		t.Fatal("expected exactly one limit-exceeded notification")
	default:
	}
}

func TestOutputBudget_IsSharedAcrossStdoutAndStderr(t *testing.T) {
	exceeded := make(chan struct{}, 1)
	budget := &outputBudget{remaining: 100, notify: exceeded}
	stdout := &cappedWriter{budget: budget}
	stderr := &cappedWriter{budget: budget}

	stdout.Write(bytes.Repeat([]byte("o"), 60))
	stderr.Write(bytes.Repeat([]byte("e"), 60))

	if got := stdout.buf.Len() + stderr.buf.Len(); got != 100 {
		t.Fatalf("combined output = %d, want exactly 100", got)
	}
	if !budget.exceeded {
		t.Fatal("expected shared budget to be exceeded")
	}
	select {
	case <-exceeded:
	default:
		t.Fatal("expected shared limit notification")
	}
}

func TestMergeErrorsPreservesPrimaryAndCleanup(t *testing.T) {
	got := mergeErrors(errors.New("primary"), errors.New("cleanup"))
	if got == nil || !strings.Contains(got.Error(), "primary") || !strings.Contains(got.Error(), "cleanup") {
		t.Fatalf("mergeErrors = %v, want both errors", got)
	}
}

func TestCompileFailureNote(t *testing.T) {
	cases := map[string]struct {
		code int64
		oom  bool
		want string
	}{
		"oom":    {137, true, "memory limit"},
		"signal": {137, false, "signal 9"},
		"exit":   {1, false, "status 1"},
	}
	for name, tc := range cases {
		if got := compileFailureNote(tc.code, tc.oom, 512); !strings.Contains(got, tc.want) {
			t.Fatalf("%s: note %q lacks %q", name, got, tc.want)
		}
	}
}
