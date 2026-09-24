package api

import (
	"testing"
)

func TestExecutionLimiterRejectsWhenCapacityIsExhausted(t *testing.T) {
	limiter := NewExecutionLimiter(1)
	if !limiter.Acquire() {
		t.Fatal("first acquire unexpectedly rejected")
	}
	if limiter.Acquire() {
		t.Fatal("second acquire unexpectedly succeeded")
	}
	limiter.Release()
	if !limiter.Acquire() {
		t.Fatal("acquire after release unexpectedly rejected")
	}
	limiter.Release()
}
