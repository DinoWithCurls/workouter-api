package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

// lightWeek is the full week with a second-day list: pec_deck_fly (a plain
// movement on a pin stack, five kilos a rung), hammer_curl (pain noted last
// session), triceps_pushdown (a hold the person asked for on adding weight), bicep_curl (three
// implements), and two that cannot go lighter: push_up (bodyweight) and
// assisted_dip (an assist stack).
func lightWeek(t *testing.T) *Week {
	t.Helper()
	c := profiled(t, fullWeek())
	c.secondDayLight = map[string]bool{
		"pec_deck_fly": true, "hammer_curl": true, "triceps_pushdown": true,
		"bicep_curl": true, "push_up": true, "assisted_dip": true,
	}
	return c
}

// The second day of a type offers the rung below the load the first day fixed,
// at 12-15, on the listed movements only, and the message and the checks agree.
func TestSecondDayOffersTheRungBelowOnTheListedMovements(t *testing.T) {
	c := lightWeek(t)
	decided := []workout.PlanDay{decidedDay(1,
		slot("pec_deck_fly", 3, "12-15", 25, "pin_stack"),
		slot("face_pull", 3, "12-15", 20, "pin_stack"),
		slot("hammer_curl", 3, "10-12", 7.5, "dumbbell"),
		slot("triceps_pushdown", 3, "10-12", 30, "pin_stack"),
		slot("push_up", 3, "12-15", 0, "bodyweight"),
		slot("assisted_dip", 3, "8-10", 37.5, "assist_stack"),
		slot("bicep_curl", 3, "10-12", 10, "dumbbell"))}
	text, err := c.DayContext(4, decided)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"pec_deck_fly":     "at most 25 (set by day 1); light: 20 x 12-15",
		"bicep_curl":       "at most 10 (set by day 1); light: 7.5 x 12-15", // the rung below on the dumbbell it was planned on
		"face_pull":        "at most 20 (set by day 1)",                     // not listed
		"hammer_curl":      "at most 7.5 (set by day 1; pain last session: hold, or swap it, not counted)",
		"triceps_pushdown": "at most 30 (ASKED; set by day 1); light: 25 x 12-15", // a hold on adding weight does not bar a lighter day
		"assisted_dip":     "assist at least 37.5 (set by day 1)",
	} {
		if got := lineOf(t, text, id); got != want {
			t.Errorf("%s: allowed load %q, want %q", id, got, want)
		}
	}
	if got := lineOf(t, text, "push_up"); strings.Contains(got, "light:") {
		t.Errorf("push_up offers a light load: %q", got)
	}
	for _, m := range c.Check(4, decided) {
		t.Error(m)
	}
}

// A slot that names no implement, on a movement with several, takes the one the
// allowed load names.
func TestSecondDayLightOfASlotThatNamesNoImplement(t *testing.T) {
	c := lightWeek(t)
	decided := []workout.PlanDay{decidedDay(1, workout.PlanExercise{PatternID: "bicep_curl", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: flt(10)})}
	text, err := c.DayContext(4, decided)
	if err != nil {
		t.Fatal(err)
	}
	// The history shows the barbell, whose ladder is 0, 5, then steps of 5.
	if got, want := lineOf(t, text, "bicep_curl"), "at most 10 (set by day 1); light: 5 x 12-15"; got != want {
		t.Errorf("allowed load %q, want %q", got, want)
	}
	for _, m := range c.Check(4, decided) {
		t.Error(m)
	}
}

// A light load needs the first day of the type to have planned the movement at
// a load, and the bottom rung has nothing under it.
func TestSecondDayOffersNothingWithoutAFirstDayLoadOrARungBelow(t *testing.T) {
	push := func(ex ...workout.PlanExercise) workout.PlanDay { return decidedDay(1, ex...) }
	for _, c := range []struct {
		name    string
		decided []workout.PlanDay
		day     int
	}{
		{"day 1 did not plan it", []workout.PlanDay{push(slot("face_pull", 3, "12-15", 20, "pin_stack"))}, 4},
		{"day 1 planned it with no load", []workout.PlanDay{push(workout.PlanExercise{PatternID: "pec_deck_fly", TargetSets: 3, TargetReps: "12-15"})}, 4},
		{"at the bottom rung", []workout.PlanDay{push(slot("pec_deck_fly", 3, "12-15", 5, "pin_stack"))}, 4},
		{"the first day of the type", []workout.PlanDay{decidedDay(4, slot("pec_deck_fly", 3, "12-15", 25, "pin_stack"))}, 1},
		{"fixed by a day of another type", []workout.PlanDay{{DayNumber: 2, Label: "Pull", Exercises: []workout.PlanExercise{slot("pec_deck_fly", 3, "12-15", 25, "pin_stack")}}}, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			cx := lightWeek(t)
			text, err := cx.DayContext(c.day, c.decided)
			if err != nil {
				t.Fatal(err)
			}
			if got := lineOf(t, text, "pec_deck_fly"); strings.Contains(got, "light:") {
				t.Errorf("allowed load %q, want no light option", got)
			}
			for _, m := range cx.Check(c.day, c.decided) {
				t.Error(m)
			}
		})
	}
}

// The checks flag a light option that is missing, wrong, or offered on a
// movement that is not listed.
func TestSecondDayLightIsChecked(t *testing.T) {
	decided := []workout.PlanDay{decidedDay(1, slot("pec_deck_fly", 3, "12-15", 25, "pin_stack"))}
	for _, c := range []struct {
		name   string
		listed bool
		edit   func(string) string
		want   string
	}{
		{"as it should be", true, func(s string) string { return s }, ""},
		{"missing", true, func(s string) string { return strings.Replace(s, "; light: 20 x 12-15", "", 1) }, "light option"},
		{"the wrong load", true, func(s string) string { return strings.Replace(s, "light: 20 x", "light: 15 x", 1) }, "light option"},
		{"not listed, offered", false, func(s string) string {
			return strings.Replace(s, "(set by day 1)", "(set by day 1); light: 20 x 12-15", 1)
		}, "offers a light load"},
		{"not listed, offered at a decimal", false, func(s string) string {
			return strings.Replace(s, "(set by day 1)", "(set by day 1); light: 7.5 x 12-15", 1)
		}, "offers a light load"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cx := lightWeek(t)
			cx.secondDayLight = map[string]bool{}
			if c.listed {
				cx.secondDayLight["pec_deck_fly"] = true
			}
			f, err := cx.dayFacts(4, decided)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(cx.checkFacts(4, decided, f, c.edit(f.render())), "\n")
			if c.want == "" && got != "" || !strings.Contains(got, c.want) {
				t.Errorf("findings %q, want %q", got, c.want)
			}
		})
	}
}
