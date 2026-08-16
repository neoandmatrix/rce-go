package judge

import "testing"

func TestTokenChecker(t *testing.T) {
	cases := []struct {
		name             string
		expected, actual string
		want             bool
	}{
		{"identical", "1 2 3", "1 2 3", true},
		{"trailing newline ignored", "42\n", "42", true},
		{"trailing spaces ignored", "hello   ", "hello", true},
		{"crlf vs lf", "a\r\nb", "a\nb", true},
		{"extra internal spaces collapsed", "1   2\t3", "1 2 3", true},
		{"different tokens", "1 2 3", "1 2 4", false},
		{"missing token", "1 2 3", "1 2", false},
		{"extra token", "1 2", "1 2 3", false},
		{"both empty", "", "", true},
		{"empty vs value", "", "0", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tokenChecker.Match([]byte(tc.expected), []byte(tc.actual)); got != tc.want {
				t.Fatalf("tokenChecker(%q,%q) = %v, want %v", tc.expected, tc.actual, got, tc.want)
			}
		})
	}
}

func TestExactChecker(t *testing.T) {
	cases := []struct {
		name             string
		expected, actual string
		want             bool
	}{
		{"identical", "1 2 3", "1 2 3", true},
		{"trailing newline tolerated", "42\n", "42", true},
		{"crlf normalised", "a\r\nb\r\n", "a\nb", true},
		{"internal spacing significant", "1  2", "1 2", false},
		{"blank lines significant", "a\n\nb", "a\nb", false},
		{"leading space significant", " x", "x", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := exactChecker.Match([]byte(tc.expected), []byte(tc.actual)); got != tc.want {
				t.Fatalf("exactChecker(%q,%q) = %v, want %v", tc.expected, tc.actual, got, tc.want)
			}
		})
	}
}

func TestCheckerFor(t *testing.T) {
	if !CheckerFor("token").Match([]byte("a b"), []byte("a   b")) {
		t.Fatal("token checker should collapse whitespace")
	}
	if CheckerFor("exact").Match([]byte("a b"), []byte("a   b")) {
		t.Fatal("exact checker should not collapse whitespace")
	}
	// Unknown/empty default to token.
	if !CheckerFor("").Match([]byte("a b"), []byte("a   b")) {
		t.Fatal("empty checker type should default to token")
	}
	if !CheckerFor("bogus").Match([]byte("a b"), []byte("a   b")) {
		t.Fatal("unknown checker type should default to token")
	}
}
