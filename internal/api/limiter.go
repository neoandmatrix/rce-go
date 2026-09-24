package api

// ExecutionLimiter bounds the number of synchronous compile/judge requests
// admitted to Docker at once. Phase 4 moves this responsibility to worker
// concurrency in asynq; until then this protects the host from request bursts.
type ExecutionLimiter struct {
	tokens chan struct{}
}

func NewExecutionLimiter(maxConcurrent int) *ExecutionLimiter {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	return &ExecutionLimiter{tokens: make(chan struct{}, maxConcurrent)}
}

func (l *ExecutionLimiter) Acquire() bool {
	select {
	case l.tokens <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *ExecutionLimiter) Release() {
	<-l.tokens
}
