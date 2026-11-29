package digest

import (
	"testing"

	"workouter-api/internal/workout"
)

func kg(v float64) *float64 { return &v }

func sets(load float64, reps ...int) []workout.LoggedSet {
	out := make([]workout.LoggedSet, len(reps))
	for i, r := range reps {
		out[i] = workout.LoggedSet{WeightKg: kg(load), Reps: r}
	}
	return out
}

func byID(ms []Movement) map[string][]Exposure {
	out := map[string][]Exposure{}
	for _, m := range ms {
		out[m.PatternID] = m.Exposures
	}
	return out
}

func TestSlotsJoinTheLogToThePlan(t *testing.T) {
	// The same movement twice in a day: each slot gets its own entry, whatever
	// order they were logged in.
	plans := map[int]workout.Plan{7: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "leg_press", TargetWeightKg: kg(100)},
		{SlotID: "b", PatternID: "leg_press", TargetWeightKg: kg(80)},
	}}}}}
	logs := map[int]workout.Log{7: {Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "b", PatternID: "leg_press", SetsLogged: sets(80, 12, 12)},
		{SlotID: "a", PatternID: "leg_press", SetsLogged: sets(90, 8, 8)},
	}}}}}
	got := byID(Build(plans, logs, 0))["leg_press"]
	if len(got) != 2 {
		t.Fatalf("%d exposures, want 2", len(got))
	}
	if *got[0].WeightKg != 90 || *got[0].Prescribed != 100 {
		t.Errorf("slot a: carried %v prescribed %v, want 90 and 100", *got[0].WeightKg, got[0].Prescribed)
	}
	if *got[1].WeightKg != 80 || got[1].Prescribed != nil {
		t.Errorf("slot b: carried %v prescribed %v, want 80 and none", *got[1].WeightKg, got[1].Prescribed)
	}
}

func TestOffPlanWorkIsHistory(t *testing.T) {
	plans := map[int]workout.Plan{7: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "seated_chest_press"},
	}}}}}
	logs := map[int]workout.Log{7: {Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "a", PatternID: "seated_chest_press", SetsLogged: sets(25, 10)},
			{PatternID: "cable_crunch", Unplanned: true, SetsLogged: sets(20, 15)},
		}},
		// A rest day with no plan at all.
		{DayNumber: 7, Exercises: []workout.LogExercise{
			{PatternID: "elliptical", Unplanned: true, SetsLogged: []workout.LoggedSet{{Reps: 20}}},
		}},
	}}}
	// A week with a log and no plan.
	logs[8] = workout.Log{Days: []workout.LogDay{{DayNumber: 2, Exercises: []workout.LogExercise{
		{PatternID: "cable_crunch", Unplanned: true, SetsLogged: sets(25, 12)},
	}}}}
	got := byID(Build(plans, logs, 0))
	if n := len(got["cable_crunch"]); n != 2 {
		t.Errorf("cable_crunch: %d exposures, want 2", n)
	}
	for _, e := range got["cable_crunch"] {
		if !e.OffPlan {
			t.Errorf("cable_crunch w%dd%d: got OffPlan=false, want true", e.Week, e.Day)
		}
	}
	if e := got["seated_chest_press"]; len(e) != 1 || e[0].OffPlan {
		t.Errorf("seated_chest_press: got %+v, want one exposure, not off-plan", e)
	}
	if e := got["elliptical"]; len(e) != 1 || e[0].Day != 7 {
		t.Errorf("elliptical on the rest day: got %+v, want one exposure on day 7", e)
	}
	if n := len(byID(Build(plans, logs, 7))["cable_crunch"]); n != 1 {
		t.Errorf("up to week 7: %d cable_crunch exposures, want 1", n)
	}
}

func TestTheOrderPerformedRidesOnTheExposure(t *testing.T) {
	plans := map[int]workout.Plan{7: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "leg_press"},
	}}}}}
	logs := map[int]workout.Log{7: {Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "a", PatternID: "leg_press", SetsLogged: sets(100, 10), PerformedOrder: 3},
		{PatternID: "cable_crunch", SetsLogged: sets(20, 15), PerformedOrder: 4},
	}}}}}
	got := byID(Build(plans, logs, 0))
	if e := got["leg_press"]; len(e) != 1 || e[0].Order != 3 {
		t.Errorf("leg_press: %+v, want order 3", e)
	}
	if e := got["cable_crunch"]; len(e) != 1 || e[0].Order != 4 {
		t.Errorf("cable_crunch (off-plan): %+v, want order 4", e)
	}
}

func TestOutcomes(t *testing.T) {
	plans := map[int]workout.Plan{7: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "leg_press"},
		{SlotID: "b", PatternID: "hip_abduction"},
		{SlotID: "c", PatternID: "leg_extension"},
	}}}}}
	logs := map[int]workout.Log{7: {Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "a", PatternID: "leg_press", SetsLogged: sets(100, 10, 6), Outcome: "incomplete"},
		{SlotID: "b", PatternID: "hip_abduction", Outcome: "skipped"},
	}}}}}
	got := byID(Build(plans, logs, 0))
	if e := got["leg_press"]; len(e) != 1 || !e[0].Incomplete || e[0].Skipped {
		t.Errorf("leg_press: got %+v, want one incomplete exposure, not skipped", e)
	}
	for _, id := range []string{"hip_abduction", "leg_extension"} {
		t.Run(id, func(t *testing.T) {
			if e := got[id]; len(e) != 1 || !e[0].Skipped {
				t.Errorf("got %+v, want one skipped exposure", e)
			}
		})
	}
}

func TestLogsFromBeforeSlotsMatchByMovement(t *testing.T) {
	plans := map[int]workout.Plan{5: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "leg_press", TargetWeightKg: kg(100)},
	}}}}}
	logs := map[int]workout.Log{5: {Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{PatternID: "leg_press", SetsLogged: sets(100, 10, 10)},
	}}}}}
	got := byID(Build(plans, logs, 0))["leg_press"]
	if len(got) != 1 || got[0].Skipped || got[0].Prescribed != nil {
		t.Errorf("got %+v, want one exposure, not skipped, with no prescribed load", got)
	}
}

func TestASwappedSlotIsNotSkipped(t *testing.T) {
	plans := map[int]workout.Plan{7: {Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "a", PatternID: "face_pull", TargetWeightKg: kg(15)},
		{SlotID: "b", PatternID: "seated_cable_row", TargetWeightKg: kg(40)},
	}}}}}
	logs := map[int]workout.Log{7: {Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{PatternID: "rear_delt_fly", Unplanned: true, InsteadOf: "a", SetsLogged: sets(25, 15)},
	}}}}}
	got := byID(Build(plans, logs, 0))
	if e := got["face_pull"]; len(e) != 1 || !e[0].Swapped || e[0].Skipped {
		t.Errorf("face_pull: %+v, want one swapped exposure", e)
	}
	if e := got["seated_cable_row"]; len(e) != 1 || !e[0].Skipped || e[0].Swapped {
		t.Errorf("seated_cable_row: %+v, want one skipped exposure", e)
	}
	if e := got["rear_delt_fly"]; len(e) != 1 || !e[0].OffPlan || *e[0].WeightKg != 25 {
		t.Errorf("rear_delt_fly: %+v, want the off-plan work", e)
	}
}
