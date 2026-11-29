package daycontext

import (
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// P4 needs to know what is out for pain: an exercise no longer
// prescribed after a pain note never gets the clean exposure that would end its
// override.
func TestOutForPainListsWhatPainTookOutAndNothingElse(t *testing.T) {
	note := "Wrists started hurting"
	row := func(week int, pain bool) store.Digest { return store.Digest{Week: week, PainFlag: pain, Note: &note} }
	loaded := func(week int, pain bool, kg float64) store.Digest {
		r := row(week, pain)
		r.CarriedLoadKg = &kg
		return r
	}
	plan := func(ids ...string) workout.Plan {
		var ex []workout.PlanExercise
		for _, id := range ids {
			ex = append(ex, workout.PlanExercise{PatternID: id})
		}
		return workout.Plan{Days: []workout.PlanDay{{DayNumber: 1, Exercises: ex}}}
	}

	hist := map[string][]store.Digest{
		"lying_triceps_extension":    {loaded(3, false, 5), loaded(4, true, 7.5)}, // out since week 4; fine at 5
		"overhead_triceps_extension": {row(1, false), row(3, true)},               // brought back in week 6
		"incline_chest_press":        {row(4, true), row(5, false)},               // the pain was earlier; the last week was clean
		"lat_pulldown":               {row(5, false)},
		"leg_press":                  {row(5, true)},                              // only the week being decided prescribes it
		"hammer_curl":                {loaded(5, false, 5), loaded(6, true, 7.5)}, // hurt last week: holds, no return load
	}
	plans := map[int]workout.Plan{
		5: plan("lat_pulldown"),
		6: plan("overhead_triceps_extension"),
		7: plan("leg_press"),
	}

	got := OutForPain(hist, plans, 7)
	want := []Parked{
		{MovementID: "hammer_curl", WeeksAway: 0, PainFreeKg: 5},
		{MovementID: "leg_press", WeeksAway: 1},
		{MovementID: "lying_triceps_extension", WeeksAway: 2, PainFreeKg: 5},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %+v, want %+v", got[i], want[i])
		}
	}

}
