package validate

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

func TestSetsThatDifferFromLastWeeksAreWarnedOncePerDay(t *testing.T) {
	f := gym()
	f.LastSets = map[int]map[string]int{1: {"lat_pulldown": 3, "leg_press": 3}, 2: {"lat_pulldown": 3}}
	day := func(n int, sets ...int) workout.PlanDay {
		d := workout.PlanDay{DayNumber: n}
		for i, id := range []string{"lat_pulldown", "leg_press"}[:len(sets)] {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id, TargetSets: sets[i], TargetReps: "8-10"})
		}
		return d
	}
	sets := func(f Facts, ds ...workout.PlanDay) []Finding {
		var out []Finding
		for _, fd := range Days(ds, 7, f) {
			if fd.Check == "sets" {
				out = append(out, fd)
			}
		}
		return out
	}

	if got := sets(f, day(1, 3, 3), day(2, 3)); len(got) != 0 {
		t.Errorf("sets kept: %v, want none", got)
	}
	// Both movements of day 1 changed: one finding that names both, now and then.
	got := sets(f, day(1, 2, 4))
	if len(got) != 1 || got[0].Severity != Warn || got[0].Where != "day 1" ||
		!strings.Contains(got[0].Message, "lat_pulldown 2 (last week 3)") || !strings.Contains(got[0].Message, "leg_press 4 (last week 3)") {
		t.Errorf("two changed on one day: %v, want one warning for day 1 naming both with last week's sets", got)
	}
	// Each day is told on its own.
	if got := sets(f, day(1, 2), day(2, 5)); len(got) != 2 {
		t.Errorf("two days changed: %v, want one warning each", got)
	}
	// A movement last week's day did not hold is new to the day: nothing to carry.
	if got := sets(f, day(2, 3, 5)); len(got) != 0 {
		t.Errorf("a movement not on last week's day: %v, want none", got)
	}
	// No last week, no comparison; a lighter week sets its own.
	if got := sets(gym(), day(1, 2, 4)); len(got) != 0 {
		t.Errorf("no last week: %v, want none", got)
	}
	f.Lighter = true
	if got := sets(f, day(1, 2, 4)); len(got) != 0 {
		t.Errorf("a lighter week: %v, want none", got)
	}
}
