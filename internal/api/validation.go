package api

import (
	"encoding/base64"
	"fmt"
	"time"

	"rce/internal/judge/languages"
	"rce/internal/models"
)

const (
	submissionRequestTimeout = 60 * time.Second
	judgeRequestTimeout      = 170 * time.Second
)

const (
	maxSubmissionBodyBytes = 5 << 20
	maxJudgeBodyBytes      = 20 << 20
	maxSourceBytes         = 1 << 20
	maxStdinBytes          = 2 << 20
	maxTestCaseBytes       = 2 << 20
	maxTotalTestDataBytes  = 12 << 20
	maxTestCases           = 50
	maxJudgeExecutionSec   = 120
	minMemoryMB            = 16
	maxMemoryMB            = 1024
	maxTimeLimitSec        = 10
	maxOutputKB            = 1024
)

func validateSubmission(req models.SubmissionRequest) (string, bool) {
	if _, ok := languages.Lookup(req.Language); !ok {
		return "unsupported language: " + req.Language, false
	}
	if err := validateEncoded("source_code", req.SourceCode, maxSourceBytes, false); err != nil {
		return err.Error(), false
	}
	if err := validateEncoded("stdin", req.Stdin, maxStdinBytes, true); err != nil {
		return err.Error(), false
	}
	if msg := validateLimits(req.TimeLimit, req.MemoryLimit, 0); msg != "" {
		return msg, false
	}
	return "", true
}

func validateJudge(req models.JudgeRequest) (string, bool) {
	if _, ok := languages.Lookup(req.Language); !ok {
		return "unsupported language: " + req.Language, false
	}
	if err := validateEncoded("source_code", req.SourceCode, maxSourceBytes, false); err != nil {
		return err.Error(), false
	}
	if len(req.TestCases) == 0 || len(req.TestCases) > maxTestCases {
		return fmt.Sprintf("test_cases must contain between 1 and %d cases", maxTestCases), false
	}
	if msg := validateLimits(req.TimeLimit, req.MemoryLimit, req.OutputLimit); msg != "" {
		return msg, false
	}
	if len(req.TestCases)*req.TimeLimit > maxJudgeExecutionSec {
		return fmt.Sprintf("test count multiplied by time_limit must not exceed %d seconds", maxJudgeExecutionSec), false
	}
	if req.CheckerType != "" && req.CheckerType != "token" && req.CheckerType != "exact" {
		return "checker_type must be token or exact", false
	}

	total := 0
	for i, tc := range req.TestCases {
		fields := []struct {
			name    string
			encoded string
		}{
			{"input", tc.Input},
			{"expected_output", tc.ExpectedOutput},
		}
		for _, field := range fields {
			decoded, err := decodeBounded(field.encoded, maxTestCaseBytes)
			if err != nil {
				return fmt.Sprintf("test case %d %s: %v", i+1, field.name, err), false
			}
			total += len(decoded)
			if total > maxTotalTestDataBytes {
				return fmt.Sprintf("decoded test data exceeds %d bytes", maxTotalTestDataBytes), false
			}
		}
	}
	return "", true
}

func validateLimits(timeLimit int, memoryMB, outputKB int64) string {
	if timeLimit < 1 || timeLimit > maxTimeLimitSec {
		return fmt.Sprintf("time_limit must be between 1 and %d seconds", maxTimeLimitSec)
	}
	if memoryMB < minMemoryMB || memoryMB > maxMemoryMB {
		return fmt.Sprintf("memory_limit must be between %d and %d MB", minMemoryMB, maxMemoryMB)
	}
	if outputKB < 0 || outputKB > maxOutputKB {
		return fmt.Sprintf("output_limit must be between 0 and %d KB", maxOutputKB)
	}
	return ""
}

func validateEncoded(field, encoded string, max int, allowEmpty bool) error {
	if encoded == "" && !allowEmpty {
		return fmt.Errorf("%s is required", field)
	}
	_, err := decodeBounded(encoded, max)
	if err != nil {
		return fmt.Errorf("%s: %w", field, err)
	}
	return nil
}

func decodeBounded(encoded string, max int) ([]byte, error) {
	// Reject by encoded length before allocating the decoded buffer.
	if len(encoded) > base64.StdEncoding.EncodedLen(max) {
		return nil, fmt.Errorf("exceeds %d decoded bytes", max)
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("invalid base64")
	}
	if len(decoded) > max {
		return nil, fmt.Errorf("exceeds %d decoded bytes", max)
	}
	return decoded, nil
}
