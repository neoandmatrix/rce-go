package models

// SubmissionRequest is the payload for the raw "run" endpoint (/submit): compile
// and run a single program against one stdin, with no expected-output comparison.
type SubmissionRequest struct {
	Language    string `json:"language"`     // e.g. "go"
	SourceCode  string `json:"source_code"`  // Base64 encoded
	Stdin       string `json:"stdin"`        // Base64 encoded
	MemoryLimit int64  `json:"memory_limit"` // In Megabytes (e.g., 512)
	TimeLimit   int    `json:"time_limit"`   // In Seconds (e.g., 2)
}

// SubmissionResponse is the result of a raw run. Status is one of the Status*
// verdict constants (see verdict.go).
type SubmissionResponse struct {
	Status        string  `json:"status"`
	Stdout        string  `json:"stdout"`
	Stderr        string  `json:"stderr"`
	ExecutionTime float64 `json:"execution_time"` // Wall-clock seconds
	MemoryUsed    int64   `json:"memory_used"`    // Peak memory in kilobytes
}
