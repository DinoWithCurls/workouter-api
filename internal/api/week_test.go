package api

import (
	"testing"
	"time"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

const sixDays = `{"schedule":{"daysPerWeek":6,"split":["push","pull","legs","push","pull","legs","rest"]}}`

func TestTheWeekComesFromTheSplitNotThePlan(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.profile = sixDays
	m.phase = "deload"
	// Only day 2 is planned: the week still has seven days.
	m.docs[key(8, "plan")] = doc{`{"week":8,"days":[{"dayNumber":2,"exercises":[{"slotId":"a","patternId":"lat_pulldown"}]}]}`, "generated"}
	c, out, _ := call(t, srv, "GET", "/v1/weeks/8", "", "")
	if c != 200 {
		t.Fatalf("status %d, body %v, want 200", c, out)
	}
	days := out["days"].([]any)
	if len(days) != 7 || out["phase"] != "deload" {
		t.Fatalf("got %d days, phase %v; want 7 and deload", len(days), out["phase"])
	}
	want := []string{"none", "ready", "none", "none", "none", "none", "none"}
	for i, d := range days {
		d := d.(map[string]any)
		if d["plan"] != want[i] || d["offPlanAllowed"] != true || int(d["day"].(float64)) != i+1 {
			t.Errorf("day %d: got %v, want plan %s, offPlanAllowed true and day %d", i+1, d, want[i], i+1)
		}
	}
	last := days[6].(map[string]any)
	if last["type"] != "rest" || last["label"] != "Rest" {
		t.Errorf("day 7: got %v, want type rest and label Rest", last)
	}
}

func TestWeekStates(t *testing.T) {
	sch, _ := readSchedule([]byte(sixDays))
	plan := &workout.Plan{Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: "a"}, {PatternID: "b"}}},
		{DayNumber: 2, Exercises: []workout.PlanExercise{{PatternID: "c"}}},
		{DayNumber: 3, Exercises: []workout.PlanExercise{{PatternID: "d"}}},
	}}
	kg := 20.0
	set := []workout.LoggedSet{{WeightKg: &kg, Reps: 10}}
	log := &workout.Log{Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{{PatternID: "a", SetsLogged: set}}},
		{DayNumber: 2, Exercises: []workout.LogExercise{{PatternID: "c", SetsLogged: set}, {PatternID: "x", SetsLogged: set, Unplanned: true}}},
		{DayNumber: 3, Exercises: []workout.LogExercise{{PatternID: "d"}}},
	}}
	// A job for every unplanned day has finished day 4 (failed, so it is not
	// in the plan); day 5 failed yesterday too, but the job is on it now.
	job := &planning{finished: map[int]bool{4: true}}
	attempts := map[int]bool{4: false, 5: false, 1: true}
	got := weekView(8, "build", sch, plan, log, job, attempts)
	want := []struct{ plan, log string }{
		{"ready", "partial"}, {"ready", "done"}, {"ready", "none"},
		{"failed", "none"}, {"planning", "none"}, {"planning", "none"}, {"none", "none"},
	}
	for i, w := range want {
		d := got.Days[i]
		if d.Plan != w.plan || d.Log != w.log {
			t.Errorf("day %d: plan %s log %s, want %s %s", d.Day, d.Plan, d.Log, w.plan, w.log)
		}
	}
	// A job that names its days plans only those.
	got = weekView(8, "build", sch, nil, nil, &planning{days: []int{6}, finished: map[int]bool{}}, nil)
	if got.Days[3].Plan != "none" || got.Days[5].Plan != "planning" {
		t.Errorf("named days: day 4 plan %s, day 6 plan %s, want none and planning", got.Days[3].Plan, got.Days[5].Plan)
	}
}

func TestAWeekBeingPlannedSaysSo(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.profile = sixDays
	m.jobs["j"] = store.Job{ID: "j", Week: 8, Days: []int{1, 2}, Status: "running", CreatedAt: time.Now()}
	m.days["j"] = []store.JobDay{{Day: 1, Accepted: false}}
	m.last = map[int]bool{1: false}
	_, out, _ := call(t, srv, "GET", "/v1/weeks/8", "", "")
	days := out["days"].([]any)
	if p := days[0].(map[string]any)["plan"]; p != "failed" {
		t.Errorf("day 1: %v, want failed", p)
	}
	if p := days[1].(map[string]any)["plan"]; p != "planning" {
		t.Errorf("day 2: %v, want planning", p)
	}
	// Another week is not being planned.
	_, out, _ = call(t, srv, "GET", "/v1/weeks/9", "", "")
	if p := out["days"].([]any)[1].(map[string]any)["plan"]; p != "none" {
		t.Errorf("week 9 day 2: %v, want none", p)
	}
}

func TestADayPlanCarriesItsSlots(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.docs[key(8, "plan")] = doc{`{"week":8,"generatedAt":"2026-10-05T00:00:00Z","days":[{"dayNumber":1,"label":"Push","exercises":[{"slotId":"019a","patternId":"seated_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":25}]}]}`, "generated"}
	c, out, _ := call(t, srv, "GET", "/v1/weeks/8/days/1/plan", "", "")
	if c != 200 || out["source"] != "generated" || out["label"] != "Push" {
		t.Fatalf("status %d, body %v, want 200, source generated and label Push", c, out)
	}
	if ex := out["exercises"].([]any)[0].(map[string]any); ex["slotId"] != "019a" {
		t.Errorf("slot: got %v, want slotId 019a", ex)
	}
	if c, _, _ := call(t, srv, "GET", "/v1/weeks/8/days/2/plan", "", ""); c != 404 {
		t.Errorf("unplanned day: %d, want 404", c)
	}
	if c, _, _ := call(t, srv, "GET", "/v1/weeks/8/days/9/plan", "", ""); c != 400 {
		t.Errorf("day 9: %d, want 400", c)
	}
}

func TestLogStateGoesBySlot(t *testing.T) {
	pd := workout.PlanDay{Exercises: []workout.PlanExercise{{SlotID: "s1", PatternID: "leg_press"}, {SlotID: "s2", PatternID: "leg_press"}}}
	kg := 100.0
	one := workout.LogExercise{SlotID: "s1", PatternID: "leg_press", SetsLogged: []workout.LoggedSet{{WeightKg: &kg, Reps: 10}}}
	skipped := workout.LogExercise{SlotID: "s2", PatternID: "leg_press", Outcome: "skipped", SetsLogged: []workout.LoggedSet{}}
	empty := workout.LogExercise{SlotID: "s1", PatternID: "leg_press", SetsLogged: []workout.LoggedSet{}}
	for _, c := range []struct {
		name   string
		logged []workout.LogExercise
		want   string
	}{
		{"one of two slots", []workout.LogExercise{one}, "partial"},
		{"one done, one skipped", []workout.LogExercise{one, skipped}, "done"},
		{"an entry with nothing in it", []workout.LogExercise{empty}, "none"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := logState(pd, workout.LogDay{Exercises: c.logged}); got != c.want {
				t.Errorf("logState = %q, want %q", got, c.want)
			}
		})
	}
}
