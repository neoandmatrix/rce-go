package sandbox

import (
	"strings"
	"testing"
)

const testNonce = "0123456789abcdef0123456789abcdef"

func TestExtractReport_StripsReportAndParsesPeak(t *testing.T) {
	stderr := []byte("warning: x\n\n" + testNonce + " maxrss_kb=6276 cpu_us=40123\n")
	clean, r, ok := extractReport(stderr, testNonce)
	if !ok || r.MaxRSSKB != 6276 || r.CPUMicros != 40123 {
		t.Fatalf("report=%+v ok=%v", r, ok)
	}
	if string(clean) != "warning: x\n" {
		t.Fatalf("clean = %q; user stderr must be returned unchanged", clean)
	}
}

func TestExtractReport_IgnoresForgedReports(t *testing.T) {
	forged := "\n" + strings.Repeat("f", 32) + " maxrss_kb=1 cpu_us=1\n"
	clean, _, ok := extractReport([]byte(forged), testNonce)
	if ok || string(clean) != forged {
		t.Fatal("a report without this run's nonce must be ignored and left in stderr")
	}
}

func TestExtractReport_UsesLastReport(t *testing.T) {
	// A submission that somehow learned the nonce still cannot override the
	// supervisor's line, which is written after the child exits.
	stderr := "\n" + testNonce + " maxrss_kb=1 cpu_us=1\n" + "\n" + testNonce + " maxrss_kb=900 cpu_us=5\n"
	_, r, ok := extractReport([]byte(stderr), testNonce)
	if !ok || r.MaxRSSKB != 900 {
		t.Fatalf("report=%+v ok=%v; want the final report", r, ok)
	}
}

func TestExtractReport_RejectsMalformed(t *testing.T) {
	for _, s := range []string{
		"",
		"\n" + testNonce + " maxrss_kb=\n",
		"\n" + testNonce + " maxrss_kb=12",    // truncated by the output cap
		"\n" + testNonce + " maxrss_kb=12x\n", // trailing garbage
	} {
		if _, _, ok := extractReport([]byte(s), testNonce); ok {
			t.Fatalf("accepted malformed report %q", s)
		}
	}
}

func TestSupervisorSourceIsEmbedded(t *testing.T) {
	if !strings.Contains(string(supervisorSource), "wait4") {
		t.Fatal("supervisor source not embedded")
	}
}
