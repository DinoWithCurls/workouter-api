package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileFlagReadsTheFileOrLeavesTheStoredOne(t *testing.T) {
	if got, err := readProfile(""); got != nil || err != nil {
		t.Errorf("no -profile: got %q, %v; want nil, nil", got, err)
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte(`{"goals":["x"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readProfile(path); string(got) != `{"goals":["x"]}` || err != nil {
		t.Errorf("a file: got %q, %v", got, err)
	}
	if _, err := readProfile(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Error("a missing file: want an error, got none")
	}
}

func TestGateTakesOneDayAndNoDry(t *testing.T) {
	for _, tc := range []struct {
		name string
		gate string
		days string
		dry  bool
		want string // "" is allowed
	}{
		{"no gate, many days", "", "1,4", false, ""},
		{"one day", "day.json", "4", false, ""},
		{"two days", "day.json", "1,4", false, "exactly one day"},
		{"with dry", "day.json", "1", true, "-dry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days, err := parseDays(tc.days)
			if err != nil {
				t.Fatal(err)
			}
			err = checkGate(tc.gate, days, tc.dry)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
