package sandbox

import (
	"bytes"
	"testing"

	"rce/internal/models"
)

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
	w := &cappedWriter{limit: 100}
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
}
