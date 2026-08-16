package models

// Verdict codes. These are the canonical status strings used across the raw-run
// and judge paths. Using constants avoids magic strings and typos.
const (
	StatusAccepted     = "AC"          // Output matched on every test case
	StatusWrongAnswer  = "WA"          // Output mismatched on some test case
	StatusTimeLimit    = "TLE"         // Exceeded the time limit
	StatusMemoryLimit  = "MLE"         // Exceeded the memory limit (OOM killed)
	StatusOutputLimit  = "OLE"         // Printed more than the output limit
	StatusRuntimeError = "RE"          // Non-zero exit / killed by signal
	StatusCompileError = "CE"          // Compiler rejected the source
	StatusSystemError  = "SystemError" // Judge-side failure (not the user's fault)
)
