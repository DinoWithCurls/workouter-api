package dayctx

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
			t.Errorf("history line: want %q in:\n%s", want, line)
		}
	}
	if strings.Contains(line, "@dumbbell") {
		t.Errorf("the default implement was spelled out: want no %q in:\n%s", "@dumbbell", line)
	}
}

// A session done later than the one before it is marked, and the legend says
// what both flags mean.
func TestHistoryMarksALaterSessionAndExplainsIt(t *testing.T) {
	kg := func(x float64) *float64 { return &x }
	day := 2
	rows := map[string][]store.Digest{
		"leg_press": {
			{Week: 6, Day: &day, CarriedLoadKg: kg(100), Reps: []int{10}},
			{Week: 7, Day: &day, CarriedLoadKg: kg(100), Reps: []int{6}, Dropped: true, Later: true},
		},
	}
	got := History(rows, nil, nil)
	line := got[strings.Index(got, "leg_press:"):]
	if !strings.Contains(line, "w7d2 100kg 6 dropped later") || strings.Count(line, "later") != 1 {
		t.Errorf("a later session is marked once: want %q and one \"later\" (got %d) in:\n%s", "w7d2 100kg 6 dropped later", strings.Count(line, "later"), line)
	}
	for _, want := range []string{"dropped = lighter than the exposure before it", "later = done later in the session than the exposure before it"} {
		if !strings.Contains(got, want) {
			t.Errorf("legend: want %q in:\n%s", want, got)
		}
	}
}

// Off-plan work is marked where it is the exposure a line carries, and only
// there.
func TestHistoryMarksOffPlanWork(t *testing.T) {
	kg := func(x float64) *float64 { return &x }
	day := 7
	rows := map[string][]store.Digest{
		"cable_crunch": {
			{Week: 6, Day: &day, CarriedLoadKg: kg(20), Reps: []int{15}},
			{Week: 7, Day: &day, CarriedLoadKg: kg(25), Reps: []int{12}, OffPlan: true},
		},
	}
	got := History(rows, nil, nil)
	line := got[strings.Index(got, "cable_crunch:"):]
	if !strings.Contains(line, "w7d7 25kg 12 off-plan") || strings.Count(line, "off-plan") != 1 {
		t.Errorf("off-plan work is marked once: want %q and one \"off-plan\" (got %d) in:\n%s", "w7d7 25kg 12 off-plan", strings.Count(line, "off-plan"), line)
	}
}

func TestNoHistoryRendersNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		rows map[string][]store.Digest
	}{
		{"a nil map", nil},
		{"an empty map", map[string][]store.Digest{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := History(c.rows, nil, nil); got != "" {
				t.Errorf("History of %v is %q, want nothing", c.rows, got)
			}
		})
	}
}
