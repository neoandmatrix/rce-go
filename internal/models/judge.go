package models

// TestCase is a single hidden test: an input fed to the program on stdin and the
// output it is expected to produce. Both are base64-encoded on the wire so binary
// data and exact whitespace survive JSON transport.
type TestCase struct {
	Input          string `json:"input"`           // Base64 encoded
	ExpectedOutput string `json:"expected_output"` // Base64 encoded
}

// JudgeRequest asks the engine to compile a program and evaluate it against a set
// of test cases, returning a single aggregated verdict.
type JudgeRequest struct {
	Language    string     `json:"language"`     // e.g. "go", "cpp", "python"
	SourceCode  string     `json:"source_code"`  // Base64 encoded
	TimeLimit   int        `json:"time_limit"`   // Per test case, in seconds
	MemoryLimit int64      `json:"memory_limit"` // Per test case, in Megabytes
	OutputLimit int64      `json:"output_limit"` // Per test case, in Kilobytes (0 => default)
	CheckerType string     `json:"checker_type"` // "token" (default) or "exact"
	TestCases   []TestCase `json:"test_cases"`
}

// JudgeResult is the aggregated outcome across all test cases.
type JudgeResult struct {
	Status        string  `json:"status"`         // A Status* verdict constant
	FailedTest    int     `json:"failed_test"`    // 1-based index of the failing test; 0 if none
	Stdout        string  `json:"stdout"`         // Output of the failing/last test (truncated)
	Stderr        string  `json:"stderr"`         // Stderr of the failing test / compiler diagnostics
	ExecutionTime float64 `json:"execution_time"` // Max wall-clock over tests, seconds
	MemoryUsed    int64   `json:"memory_used"`    // Max peak memory over tests, kilobytes
	Message       string  `json:"message"`        // Human-readable detail (optional)
}
