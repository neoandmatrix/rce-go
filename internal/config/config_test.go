package config

import "testing"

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
