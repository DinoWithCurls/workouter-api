package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
)

func wt(v float64) *float64 { return &v }

func sets(reps int, weights ...*float64) []model.LoggedSet {
	var out []model.LoggedSet
	for _, w := range weights {
		out = append(out, model.LoggedSet{WeightKg: w, Reps: reps})
	}
	return out
}

func logDay(n int, es ...model.LogExercise) model.LogDay {
	return model.LogDay{DayNumber: n, Exercises: es}
}

func planDay(n int, es ...model.PlanExercise) model.PlanDay {
	return model.PlanDay{DayNumber: n, Exercises: es}
}

// doneFixture is agentFixture with an assist machine, whose number runs backwards.
func doneFixture() *Context {
	c := agentFixture()
	c.gym.Implements["assist_stack"] = model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_pullup"] = []string{"assist_stack"}
	return c
}

func ids(d model.PlanDay) string {
	var out []string
	for _, e := range d.Exercises {
		out = append(out, e.PatternID)
	}
	return strings.Join(out, ",")
}

func TestWeekSoFarMergesLogOverPlan(t *testing.T) {
	c := doneFixture()
	plan := []model.PlanDay{
		planDay(2, model.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10"}),
		planDay(1, model.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10"}),
	}
	log := &model.Log{Days: []model.LogDay{
		// Trained: replaces the plan day.
		logDay(1, model.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(40))}),
		// Not trained (everything skipped): the plan day stays.
		logDay(2, model.LogExercise{PatternID: "lat_pulldown", Outcome: "skipped"}),
		// Trained with no plan day: included.
		logDay(3, model.LogExercise{PatternID: "leg_press", SetsLogged: sets(10, wt(80))}),
		// Not trained and no plan day: absent.
		logDay(4, model.LogExercise{PatternID: "lateral_raise", Outcome: "skipped"}),
	}}
	got := c.WeekSoFar(plan, log)
	var days []string
	for _, d := range got {
		days = append(days, string(rune('0'+d.DayNumber))+":"+ids(d))
	}
	if want := "1:seated_chest_press 2:lat_pulldown 3:leg_press"; strings.Join(days, " ") != want {
		t.Errorf("days %v, want %s", days, want)
	}
	for n, want := range map[int]bool{1: true, 2: false, 3: true, 4: false} {
		if c.Trained(n) != want {
			t.Errorf("Trained(%d) = %v", n, !want)
		}
	}
	if got[2].Label != "Legs" {
		t.Errorf("label %q", got[2].Label)
	}
	// Each call starts over: a second read without the log forgets the first.
	c.WeekSoFar(plan, nil)
	if c.Trained(1) {
		t.Error("Trained survives a read without the log")
	}
}

func TestWeekSoFarReadsEntriesAsDone(t *testing.T) {
	c := doneFixture()
	log := &model.Log{Days: []model.LogDay{logDay(1,
		model.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(40)), Implement: "pin_stack"},
		model.LogExercise{PatternID: "dumbbell_fly", Outcome: "skipped"},
		model.LogExercise{PatternID: "lateral_raise", Unplanned: true, SetsLogged: sets(12, wt(7.5))},
		model.LogExercise{PatternID: "treadmill", CompletedWithoutSets: true},
	)}}
	got := c.WeekSoFar(nil, log)
	if len(got) != 1 {
		t.Fatalf("%d days", len(got))
	}
	es := got[0].Exercises
	if g := ids(got[0]); g != "seated_chest_press,lateral_raise,treadmill" {
		t.Fatalf("exercises %s: skipped dropped, off-plan and cardio kept, log order", g)
	}
	if es[0].TargetSets != 1 || es[0].Implement != "pin_stack" {
		t.Errorf("%+v", es[0])
	}
	if es[2].TargetSets != 0 || es[2].TargetReps != "" || es[2].TargetWeightKg != nil {
		t.Errorf("cardio %+v", es[2])
	}
}

func TestWeekSoFarHeaviestLoadAndReps(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		sets   []model.LoggedSet
		weight *float64
		reps   string
	}{
		{"normal takes the largest", "seated_chest_press", []model.LoggedSet{{WeightKg: wt(40), Reps: 10}, {WeightKg: wt(50), Reps: 10}, {WeightKg: wt(45), Reps: 10}}, wt(50), "10"},
		{"inverted takes the smallest assist", "assisted_pullup", []model.LoggedSet{{WeightKg: wt(30), Reps: 8}, {WeightKg: wt(20), Reps: 9}, {WeightKg: wt(25), Reps: 10}}, wt(20), "8-10"},
		{"no weights gives none", "seated_chest_press", sets(12, nil, nil), nil, "12"},
		{"a nil among weights is passed over", "seated_chest_press", []model.LoggedSet{{Reps: 10}, {WeightKg: wt(35), Reps: 10}}, wt(35), "10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := doneFixture()
			got := c.WeekSoFar(nil, &model.Log{Days: []model.LogDay{logDay(1, model.LogExercise{PatternID: tc.id, SetsLogged: tc.sets})}})
			e := got[0].Exercises[0]
			if e.TargetSets != len(tc.sets) || e.TargetReps != tc.reps {
				t.Errorf("sets %d reps %q", e.TargetSets, e.TargetReps)
			}
			switch {
			case tc.weight == nil && e.TargetWeightKg != nil:
				t.Errorf("weight %v, want none", *e.TargetWeightKg)
			case tc.weight != nil && (e.TargetWeightKg == nil || *e.TargetWeightKg != *tc.weight):
				t.Errorf("weight %v, want %v", e.TargetWeightKg, *tc.weight)
			}
		})
	}
}

func TestWeekStateReadsTrainedDaysFromTheLog(t *testing.T) {
	c := doneFixture()
	plan := []model.PlanDay{
		planDay(1, model.PlanExercise{PatternID: "seated_chest_press", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(60), Implement: "pin_stack"},
			model.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(10), Implement: "dumbbell"}),
		planDay(2, model.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(50), Implement: "pin_stack"}),
	}
	log := &model.Log{Days: []model.LogDay{
		logDay(1,
			model.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(55)), Implement: "pin_stack"},
			model.LogExercise{PatternID: "dumbbell_fly", Outcome: "skipped"}),
		logDay(2, model.LogExercise{PatternID: "lat_pulldown", Outcome: "skipped"}),
	}}
	s := c.weekState(4, nil, c.WeekSoFar(plan, log))
	for _, want := range []string{
		"Trained, same day type, day 1: seated_chest_press 1x10 55@pin_stack\n",
		"Loads fixed by earlier days (a load does not rise inside a week): seated_chest_press at most 55, lat_pulldown at most 50\n",
		"Other days this week use: lat_pulldown\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	// The skipped fly was planned at 10 and is not a limit; nor is the planned 60. Day 2 was not trained, so its plan day stands.
	for _, bad := range []string{"dumbbell_fly", "at most 60", "at most 10", "Already decided"} {
		if strings.Contains(s, bad) {
			t.Errorf("%q in:\n%s", bad, s)
		}
	}
}

func TestWeekStateWordsPlannedAndCardioDays(t *testing.T) {
	c := doneFixture()
	plan := []model.PlanDay{planDay(1, model.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10"})}
	s := c.weekState(4, nil, c.WeekSoFar(plan, nil))
	if !strings.Contains(s, "Already decided, same day type, day 1: dumbbell_fly 3x10\n") {
		t.Errorf("planned day:\n%s", s)
	}
	log := &model.Log{Days: []model.LogDay{logDay(1, model.LogExercise{PatternID: "treadmill", CompletedWithoutSets: true})}}
	s = c.weekState(4, nil, c.WeekSoFar(nil, log))
	if !strings.Contains(s, "Trained, same day type, day 1: treadmill\n") {
		t.Errorf("cardio day:\n%s", s)
	}
}
