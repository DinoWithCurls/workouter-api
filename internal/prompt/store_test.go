package prompt

import (
	"strings"
	"testing"

	"workouter-api/internal/store"
)

// A line says what its load was lifted on wherever that is not the movement's
// first listed implement, and says nothing where it is.
func TestHistoryShowsTheImplementOnlyWhereItIsNotTheDefault(t *testing.T) {
	str := func(s string) *string { return &s }
	kg := func(x float64) *float64 { return &x }
	day := 1
	rows := map[string][]store.Digest{
		"incline_chest_press": {
			{Week: 4, Day: &day, CarriedLoadKg: kg(7.5), Implement: str("dumbbell"), Reps: []int{10}, PrescribedReps: str("10-12")},
			{Week: 5, Day: &day, CarriedLoadKg: kg(10), Implement: str("pin_stack"), Reps: []int{10}},
			{Week: 6, Day: &day, CarriedLoadKg: kg(7.5), Reps: []int{10}, PrescribedReps: str("8-10")},
		},
	}
	implementsOf := map[string][]string{"incline_chest_press": {"dumbbell", "barbell", "pin_stack"}}

	got := History(rows, nil, implementsOf)
	line := got[strings.Index(got, "incline_chest_press:"):]
	// The rep target rides on the latest exposure only.
	for _, want := range []string{"w4d1 7.5kg 10 |", "w5d1 10kg@pin_stack 10", "w6d1 7.5kg 10 of 8-10"} {
		if !strings.Contains(line, want) {
			t.Errorf("history line missing %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "@dumbbell") {
		t.Errorf("the default implement was spelled out:\n%s", line)
	}
}
