package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

func TestEarnedIsTheTriggerOnTheLatestRow(t *testing.T) {
	row := func(target string, reps ...int) store.Digest {
		d := store.Digest{Reps: reps}
		if target != "?" {
			d.PrescribedReps = &target
		}
		return d
	}
	at := func(kg float64, impl string, d store.Digest) store.Digest {
		d.CarriedLoadKg, d.Implement = &kg, &impl
		return d
	}
	for _, c := range []struct {
		name string
		rows []store.Digest
		want bool
	}{
		{"every set at the top", []store.Digest{row("8-12", 12, 12, 13)}, true},
		{"some at the top, the row before all at the top", []store.Digest{row("8-12", 12, 12, 12), row("8-12", 12, 11, 10)}, true},
		{"some at the top, the row before all at the top at a lighter load", []store.Digest{at(3, "dumbbell", row("8-12", 12, 12, 12)), at(5, "dumbbell", row("8-12", 12, 11, 10))}, false},
		{"some at the top, the row before all at the top at the same load, different implement", []store.Digest{at(5, "dumbbell", row("8-12", 12, 12, 12)), at(5, "ez_bar", row("8-12", 12, 11, 10))}, false},
		{"some at the top, the row before all at the top, load named on one row only", []store.Digest{row("8-12", 12, 12, 12), at(5, "dumbbell", row("8-12", 12, 11, 10))}, false},
		{"some at the top, the row before all at the top at the same load", []store.Digest{at(5, "dumbbell", row("8-12", 12, 12, 12)), at(5, "dumbbell", row("8-12", 12, 11, 10))}, true},
		{"some at the top, the row before all at the top at a load equal to within rounding", []store.Digest{at(7.5, "dumbbell", row("8-12", 12, 12, 12)), at(7.5+1e-12, "dumbbell", row("8-12", 12, 11, 10))}, true},
		{"some at the top, the row before all at the top, no load named on either", []store.Digest{row("8-12", 12, 12, 12), row("8-12", 12, 11, 10)}, true},
		{"some at the top, the row before only some", []store.Digest{row("8-12", 12, 11, 10), row("8-12", 12, 11, 10)}, false},
		{"some at the top, no row before", []store.Digest{row("8-12", 12, 11, 10)}, false},
		{"none at the top", []store.Digest{row("8-12", 12, 12, 12), row("8-12", 11, 10, 9)}, false},
		{"all at the top before, none now", []store.Digest{row("8-12", 12, 12, 12), row("8-12", 8, 8, 8)}, false},
		{"unknown target on the latest row", []store.Digest{row("?", 15, 15, 15)}, false},
		{"unknown target on the row before", []store.Digest{row("?", 15, 15, 15), row("8-12", 12, 11, 10)}, false},
		{"a single number is its own top", []store.Digest{row("15", 15, 15, 16)}, true},
		{"a single number not reached", []store.Digest{row("15", 15, 14, 15)}, false},
		{"no reps", []store.Digest{row("8-12")}, false},
		{"no rows", nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := earned(c.rows); got != c.want {
				t.Errorf("earned = %v, want %v", got, c.want)
			}
		})
	}
}

// The allowed load marks a step the reps earned, and only where a step is on
// offer.
func TestAllowedLoadMarksTheStepsTheRepsEarned(t *testing.T) {
	c := agentFixture()
	kg := func(x float64) *float64 { return &x }
	target := func(s string) *string { return &s }
	day := 1
	row := func(load float64, tgt *string, reps ...int) []store.Digest {
		return []store.Digest{{Week: 4, Day: &day, CarriedLoadKg: kg(load), Reps: reps, PrescribedReps: tgt, Exposures: 1}}
	}
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "pec_deck_fly", Muscle: "chest"})
	c.gym.Movements["pec_deck_fly"] = []string{"pin_stack"}
	c.gym.Movements["dumbbell_fly"] = []string{"pin_stack"}
	// A dumbbell ladder with nothing above 2.5kg offers no step.
	c.gym.Implements["dumbbell"] = workout.Implement{Rungs: []float64{2.5}}
	c.hist = map[string][]store.Digest{
		"seated_chest_press": row(20, target("8-10"), 10, 10, 10), // at the top: earned
		"dumbbell_fly":       row(30, target("8-10"), 10, 8, 8),   // short of the top
		"pec_deck_fly":       row(25, nil, 10, 10, 10),            // no target
		"lateral_raise":      row(5, target("8-10"), 10, 10, 10),  // at the top, but no step to take
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"seated_chest_press": "20; 25 earned: step up",
		"dumbbell_fly":       "30; 35 not earned",
		"pec_deck_fly":       "25; 30 not earned",
		"lateral_raise":      "5",
	} {
		if col := lineOf(t, got, id); col != want && !strings.HasPrefix(col, want+" ") && !strings.HasPrefix(col, want+",") {
			t.Errorf("%s's allowed load %q, want %q", id, col, want)
		}
	}
}
