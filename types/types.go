package types

type SubmissionRequest struct {
	Language    string `json:"language"`     // "go" supported in this iteration
	SourceCode  string `json:"source_code"`  // Base64 encoded
	Stdin       string `json:"stdin"`        // Base64 encoded
	MemoryLimit int64  `json:"memory_limit"` // In Megabytes (e.g., 512)
	TimeLimit   int    `json:"time_limit"`   // In Seconds (e.g., 2)
}

type SubmissionResponse struct {
	Status        string  `json:"status"` // Accepted, TLE, MLE, RE, CE, SystemError
	Stdout        string  `json:"stdout"`
	Stderr        string  `json:"stderr"`
	ExecutionTime float64 `json:"execution_time"` // Wall-clock seconds
	MemoryUsed    int64   `json:"memory_used"`    // Peak memory in kilobytes
}
