package models

import (
	"encoding/json"
	"testing"
)

func TestSubmissionRequest_JSONTags(t *testing.T) {
	req := SubmissionRequest{
		Language:    "go",
		SourceCode:  "Zg==",
		Stdin:       "",
		MemoryLimit: 512,
		TimeLimit:   2,
	}

	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for _, k := range []string{"language", "source_code", "stdin", "memory_limit", "time_limit"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("expected key %q in json: %s", k, string(b))
		}
	}
}

func TestSubmissionResponse_JSONRoundTrip(t *testing.T) {
	in := SubmissionResponse{
		Status:        "Accepted",
		Stdout:        "hello",
		Stderr:        "",
		ExecutionTime: 0.5,
	}

	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var out SubmissionResponse
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if out.Status != in.Status || out.Stdout != in.Stdout || out.ExecutionTime != in.ExecutionTime {
		t.Fatalf("roundtrip mismatch: in=%+v out=%+v", in, out)
	}
}
