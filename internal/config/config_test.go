package config

import (
	"testing"
	"time"
)

func TestEnvPositiveInt(t *testing.T) {
	t.Setenv("TEST_POSITIVE_INT", "7")
	if got := envPositiveInt("TEST_POSITIVE_INT", 4); got != 7 {
		t.Fatalf("envPositiveInt = %d, want 7", got)
	}

	for _, value := range []string{"", "0", "-1", "not-a-number"} {
		t.Setenv("TEST_POSITIVE_INT", value)
		if got := envPositiveInt("TEST_POSITIVE_INT", 4); got != 4 {
			t.Fatalf("envPositiveInt(%q) = %d, want default 4", value, got)
		}
	}
}

func TestLoadQueue(t *testing.T) {
	t.Setenv("RCE_JUDGE_TASK_TIMEOUT", "4m")
	t.Setenv("RCE_SWEEP_INTERVAL", "garbage")
	q := LoadQueue()
	if q.TaskTimeout != 4*time.Minute {
		t.Fatalf("TaskTimeout = %v", q.TaskTimeout)
	}
	if q.StaleAfter <= q.TaskTimeout {
		t.Fatalf("StaleAfter %v must exceed TaskTimeout %v so live attempts are never reclaimed", q.StaleAfter, q.TaskTimeout)
	}
	if q.SweepInterval != 30*time.Second {
		t.Fatalf("invalid duration should fall back to default, got %v", q.SweepInterval)
	}
}
