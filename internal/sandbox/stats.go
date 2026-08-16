package sandbox

import (
	"encoding/json"
	"io"
	"time"
)

// statsSample is a minimal projection of the Docker container stats JSON stream.
// We only care about memory usage, so we decode just those fields and ignore the
// rest of the (large) payload.
type statsSample struct {
	MemoryStats struct {
		Usage    uint64 `json:"usage"`
		MaxUsage uint64 `json:"max_usage"`
	} `json:"memory_stats"`
}

// peakMemoryFromStats consumes a Docker stats JSON stream (as produced by
// ContainerStats with Stream=true) and returns the peak memory usage in bytes
// observed until the stream ends. The stream ends when the container stops, so
// this is meant to be run in a goroutine for the container's lifetime.
//
// It is deliberately pure (reads from an io.Reader) so it can be unit-tested
// without a running Docker daemon.
func peakMemoryFromStats(r io.Reader) uint64 {
	dec := json.NewDecoder(r)
	var peak uint64
	for {
		var s statsSample
		if err := dec.Decode(&s); err != nil {
			// EOF or malformed trailing data: stop and report what we have.
			break
		}
		if s.MemoryStats.MaxUsage > peak {
			peak = s.MemoryStats.MaxUsage
		}
		if s.MemoryStats.Usage > peak {
			peak = s.MemoryStats.Usage
		}
	}
	return peak
}

// bytesToKB converts a byte count to kilobytes (rounding down), for reporting
// memory usage in the submission response.
func bytesToKB(b uint64) int64 {
	return int64(b / 1024)
}

// readPeak returns the peak memory (bytes) reported by the sampler goroutine,
// waiting briefly for the stats stream to drain. It never blocks indefinitely,
// so a container whose stats stream fails to close cannot hang a request.
func readPeak(ch <-chan uint64) uint64 {
	select {
	case v := <-ch:
		return v
	case <-time.After(statsDrainWait):
		return 0
	}
}
