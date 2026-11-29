package eval

import (
	"testing"

	"workouter-api/internal/workout"
)

func TestRulesBaselineTakesTheLoadsLineToTheLetterAndTouchesNothingElse(t *testing.T) {
	bodyweight := workout.PlanExercise{PatternID: "c", TargetSets: 3, TargetReps: "10"}
	prev := []workout.PlanDay{
		day(1, ex("a", 10, "pin_stack"), ex("b", 20, ""), ex("unlisted", 5, "")),
		day(2, ex("a", 10, "pin_stack"), bodyweight),
	}
	take := func(id string) (LiteralLoad, bool) {
		switch id {
		case "a":
			return LiteralLoad{Kg: 12.5, Implement: "dumbbell"}, true
		case "b":
			return LiteralLoad{Kg: 20, Implement: "pin_stack"}, true
		case "c":
			return LiteralLoad{Kg: 5, Implement: "pin_stack"}, true
		}
		return LiteralLoad{}, false
	}
	got := RulesBaseline(prev, take)

	for _, c := range []struct {
		name   string
		day    int
		id     string
		kg     float64
		impl   string
		loaded bool
	}{
		{"moved on the first day", 1, "a", 12.5, "dumbbell", true},
		{"moved on every day it is on", 2, "a", 12.5, "dumbbell", true},
		{"the line's implement is the implement", 1, "b", 20, "pin_stack", true},
		{"not on the line: last week's", 1, "unlisted", 5, "", true},
		{"no load stays no load", 2, "c", 0, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, _ := findDay(got, c.day)
			e, _ := findExercise(d, c.id)
			if (e.TargetWeightKg != nil) != c.loaded || (c.loaded && *e.TargetWeightKg != c.kg) || e.Implement != c.impl {
				t.Errorf("day %d %s = %v on %q, want %v (loaded %v) on %q", c.day, c.id, e.TargetWeightKg, e.Implement, c.kg, c.loaded, c.impl)
			}
		})
	}
	if e := prev[0].Exercises[0]; *e.TargetWeightKg != 10 || e.Implement != "pin_stack" {
		t.Errorf("the plan it was made from was changed: %+v", e)
	}
}

// The departures are the slots where the sample's load is not the line's, and
// who matched the real plan there.
func TestDepartCountsWhereTheSampleLeftTheLinesLoad(t *testing.T) {
	yard := []workout.PlanDay{day(2,
		ex("lat_pulldown", 35, ""),
		ex("assisted_pullup", 50, ""),
		ex("incline_press", 10, "dumbbell"),
		ex("face_pull", 10, ""),
	)}
	gen := []workout.PlanDay{day(2,
		ex("lat_pulldown", 35, ""),            // the rules baseline's load
		ex("assisted_pullup", 45, ""),         // departs, and the real plan has it
		ex("incline_press", 12.5, "dumbbell"), // departs, and the rules baseline was the real plan's
		ex("face_pull", 15, ""),               // departs, neither
		ex("new_one", 5, ""),                  // not in the rules baseline: not shared
	), day(3, ex("lat_pulldown", 40, ""))} // a day the rules baseline has no day for
	real := []workout.PlanDay{day(2,
		ex("lat_pulldown", 35, ""),
		ex("assisted_pullup", 45, ""),
		ex("incline_press", 10, "dumbbell"),
		ex("face_pull", 20, ""),
	)}
	lifted := map[string]LoggedLoad{"assisted_pullup": {Kg: 45, Clean: true}, "face_pull": {Kg: 15}}
	d := Depart(gen, yard, real, facts(), lifted)
	if d.Shared != 4 || d.SameAsHint != 1 || d.Departed != 3 || d.DepartureMatched != 1 || d.HintMatched != 1 {
		t.Errorf("shared %d same %d departed %d departure matched %d rules matched %d, want 4 1 3 1 1",
			d.Shared, d.SameAsHint, d.Departed, d.DepartureMatched, d.HintMatched)
	}
	if len(d.Rows) != 3 {
		t.Fatalf("%d rows, want the 3 departures", len(d.Rows))
	}
	if r := d.Rows[0]; r.Day != 2 || r.Movement != "assisted_pullup" || *r.Last != 50 || *r.Hint != 50 || *r.Real != 45 || *r.Gen != 45 || r.Lifted != "45 clean" {
		t.Errorf("first departure = %+v, want day 2 assisted_pullup, last 50, rules 50, real 45, generated 45, lifted 45 clean", r)
	}
	if got := d.Rows[2].Lifted; got != "15 missed" {
		t.Errorf("face_pull lifted = %q, want %q", got, "15 missed")
	}
}

func TestDepartWithNoRealPlanMatchesNobody(t *testing.T) {
	yard := []workout.PlanDay{day(1, ex("a", 10, ""))}
	gen := []workout.PlanDay{day(1, ex("a", 12, ""))}
	d := Depart(gen, yard, nil, facts(), nil)
	if d.Departed != 1 || d.DepartureMatched != 0 || d.HintMatched != 0 {
		t.Errorf("departed %d, departure matched %d, rules matched %d, want 1, 0, 0", d.Departed, d.DepartureMatched, d.HintMatched)
	}
}
