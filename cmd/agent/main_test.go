package main

import (
	"strings"
	"testing"
)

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
