package config

import "testing"

func TestAppKeyIsEmptyWhenUnsetAndTrimmedWhenSet(t *testing.T) {
	t.Setenv(AppKeyName, "")
	if got := AppKey(); got != "" {
		t.Errorf("unset: %q, want empty", got)
	}
	t.Setenv(AppKeyName, "  abc_-123\n")
	if got := AppKey(); got != "abc_-123" {
		t.Errorf("set: %q, want abc_-123", got)
	}
}
