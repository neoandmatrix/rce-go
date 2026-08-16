package judge

import (
	"strings"
)

// Checker decides whether a program's actual output matches the expected output
// for a test case. It is an interface so problems can later plug in custom
// (special-judge) checkers without changing the engine.
type Checker interface {
	Match(expected, actual []byte) bool
}

// CheckerFunc adapts a function to the Checker interface.
type CheckerFunc func(expected, actual []byte) bool

func (f CheckerFunc) Match(expected, actual []byte) bool { return f(expected, actual) }

// tokenChecker compares the whitespace-separated token sequences of the two
// outputs. It ignores all leading/trailing/inter-token whitespace and newline
// differences (including CRLF vs LF). This is the default and matches what most
// online judges do, avoiding spurious WAs from trailing spaces/newlines.
var tokenChecker = CheckerFunc(func(expected, actual []byte) bool {
	e := strings.Fields(string(expected))
	a := strings.Fields(string(actual))
	if len(e) != len(a) {
		return false
	}
	for i := range e {
		if e[i] != a[i] {
			return false
		}
	}
	return true
})

// exactChecker compares the outputs byte-for-byte after normalising line endings
// (CRLF -> LF) and trimming trailing newlines from the very end. Internal
// whitespace and blank lines are significant.
var exactChecker = CheckerFunc(func(expected, actual []byte) bool {
	return normalizeExact(string(expected)) == normalizeExact(string(actual))
})

func normalizeExact(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimRight(s, "\n")
}

// CheckerFor returns the checker for a checker-type string. Unknown or empty
// values default to the token checker (see ADR-0005).
func CheckerFor(kind string) Checker {
	switch kind {
	case "exact":
		return exactChecker
	case "token", "":
		return tokenChecker
	default:
		return tokenChecker
	}
}
