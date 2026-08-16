package sandbox

import (
	"strings"
	"testing"
)

func TestPeakMemoryFromStats_TracksMaximum(t *testing.T) {
	// A Docker stats stream is a sequence of JSON objects. Peak should be the
	// maximum usage/max_usage seen across all samples, even if later samples
	// report a smaller current usage.
	stream := strings.Join([]string{
		`{"memory_stats":{"usage":1048576,"max_usage":1048576}}`,
		`{"memory_stats":{"usage":5242880,"max_usage":6291456}}`,
		`{"memory_stats":{"usage":2097152,"max_usage":6291456}}`,
	}, "\n")

	got := peakMemoryFromStats(strings.NewReader(stream))
	const want = 6291456 // 6 MiB, the highest max_usage
	if got != want {
		t.Fatalf("peakMemoryFromStats = %d, want %d", got, want)
	}
}

func TestPeakMemoryFromStats_UsesUsageWhenMaxAbsent(t *testing.T) {
	// Some runtimes (e.g. gVisor / cgroup v2) may not populate max_usage.
	// In that case the peak should fall back to the largest usage value.
	stream := strings.Join([]string{
		`{"memory_stats":{"usage":1000000}}`,
		`{"memory_stats":{"usage":3000000}}`,
		`{"memory_stats":{"usage":2000000}}`,
	}, "\n")

	got := peakMemoryFromStats(strings.NewReader(stream))
	const want = 3000000
	if got != want {
		t.Fatalf("peakMemoryFromStats = %d, want %d", got, want)
	}
}

func TestPeakMemoryFromStats_EmptyStream(t *testing.T) {
	if got := peakMemoryFromStats(strings.NewReader("")); got != 0 {
		t.Fatalf("peakMemoryFromStats(empty) = %d, want 0", got)
	}
}

func TestBytesToKB(t *testing.T) {
	cases := map[uint64]int64{
		0:       0,
		1023:    0,
		1024:    1,
		1048576: 1024,
	}
	for in, want := range cases {
		if got := bytesToKB(in); got != want {
			t.Errorf("bytesToKB(%d) = %d, want %d", in, got, want)
		}
	}
}
