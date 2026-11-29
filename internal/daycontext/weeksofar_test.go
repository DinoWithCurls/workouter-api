package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

func wt(v float64) *float64 { return &v }

func sets(reps int, weights ...*float64) []workout.LoggedSet {
	var out []workout.LoggedSet
	for _, w := range weights {
		out = append(out, workout.LoggedSet{WeightKg: w, Reps: reps})
	}
	return out
}

func logDay(n int, es ...workout.LogExercise) workout.LogDay {
	return workout.LogDay{DayNumber: n, Exercises: es}
}

func planDay(n int, es ...workout.PlanExercise) workout.PlanDay {
	return workout.PlanDay{DayNumber: n, Exercises: es}
}

// doneFixture is agentFixture with an assist machine, whose number runs backwards.
func doneFixture() *Week {
	c := agentFixture()
	c.gym.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_pullup"] = []string{"assist_stack"}
	return c
}

func ids(d workout.PlanDay) string {
	var out []string
	for _, e := range d.Exercises {
		out = append(out, e.PatternID)
	}
	return strings.Join(out, ",")
}

func TestWeekSoFarMergesLogOverPlan(t *testing.T) {
	c := doneFixture()
	plan := []workout.PlanDay{
		planDay(2, workout.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10"}),
		planDay(1, workout.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10"}),
	}
	log := &workout.Log{Days: []workout.LogDay{
		// Trained: replaces the plan day.
		logDay(1, workout.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(40))}),
		// Not trained (everything skipped): the plan day stays.
		logDay(2, workout.LogExercise{PatternID: "lat_pulldown", Outcome: "skipped"}),
		// Trained with no plan day: included.
		logDay(3, workout.LogExercise{PatternID: "leg_press", SetsLogged: sets(10, wt(80))}),
		// Not trained and no plan day: absent.
		logDay(4, workout.LogExercise{PatternID: "lateral_raise", Outcome: "skipped"}),
	}}
	got := c.WeekSoFar(plan, log)
	var days []string
	for _, d := range got {
		days = append(days, string(rune('0'+d.DayNumber))+":"+ids(d))
	}
	if want := "1:seated_chest_press 2:lat_pulldown 3:leg_press"; strings.Join(days, " ") != want {
		t.Errorf("days %v, want %s", days, want)
	}
	for _, tc := range []struct {
		name string
		day  int
		want bool
	}{
		{"day 1 trained", 1, true},
		{"day 2 skipped, the plan stands", 2, false},
		{"day 3 trained with no plan day", 3, true},
		{"day 4 skipped with no plan day", 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.Trained(tc.day); got != tc.want {
				t.Errorf("Trained(%d) = %v, want %v", tc.day, got, tc.want)
			}
		})
	}
	if got[2].Label != "Legs" {
		t.Errorf("third day's label = %q, want %q", got[2].Label, "Legs")
	}
	// Each call starts over: a second read without the log forgets the first.
	c.WeekSoFar(plan, nil)
	if c.Trained(1) {
		t.Errorf("Trained(1) = true after a read without the log, want false")
	}
}

func TestWeekSoFarReadsEntriesAsDone(t *testing.T) {
	c := doneFixture()
	log := &workout.Log{Days: []workout.LogDay{logDay(1,
		workout.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(40)), Implement: "pin_stack"},
		workout.LogExercise{PatternID: "dumbbell_fly", Outcome: "skipped"},
		workout.LogExercise{PatternID: "lateral_raise", Unplanned: true, SetsLogged: sets(12, wt(7.5))},
		workout.LogExercise{PatternID: "treadmill", CompletedWithoutSets: true},
	)}}
	got := c.WeekSoFar(nil, log)
	if len(got) != 1 {
		t.Fatalf("%d days, want 1", len(got))
	}
	es := got[0].Exercises
	if g := ids(got[0]); g != "seated_chest_press,lateral_raise,treadmill" {
		t.Fatalf("exercises %s, want seated_chest_press,lateral_raise,treadmill: skipped dropped, off-plan and cardio kept, log order", g)
	}
	if es[0].TargetSets != 1 || es[0].Implement != "pin_stack" {
		t.Errorf("got %+v, want TargetSets 1 Implement pin_stack", es[0])
	}
	if es[2].TargetSets != 0 || es[2].TargetReps != "" || es[2].TargetWeightKg != nil {
		t.Errorf("cardio got %+v, want TargetSets 0, no TargetReps, no TargetWeightKg", es[2])
	}
}

func TestWeekSoFarHeaviestLoadAndReps(t *testing.T) {
	cases := []struct {
		name   string
		id     string
		sets   []workout.LoggedSet
		weight *float64
		reps   string
	}{
		{"normal takes the largest", "seated_chest_press", []workout.LoggedSet{{WeightKg: wt(40), Reps: 10}, {WeightKg: wt(50), Reps: 10}, {WeightKg: wt(45), Reps: 10}}, wt(50), "10"},
		{"inverted takes the smallest assist", "assisted_pullup", []workout.LoggedSet{{WeightKg: wt(30), Reps: 8}, {WeightKg: wt(20), Reps: 9}, {WeightKg: wt(25), Reps: 10}}, wt(20), "8-10"},
		{"no weights gives none", "seated_chest_press", sets(12, nil, nil), nil, "12"},
		{"a nil among weights is passed over", "seated_chest_press", []workout.LoggedSet{{Reps: 10}, {WeightKg: wt(35), Reps: 10}}, wt(35), "10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := doneFixture()
			got := c.WeekSoFar(nil, &workout.Log{Days: []workout.LogDay{logDay(1, workout.LogExercise{PatternID: tc.id, SetsLogged: tc.sets})}})
			e := got[0].Exercises[0]
			if e.TargetSets != len(tc.sets) || e.TargetReps != tc.reps {
				t.Errorf("got sets %d reps %q, want sets %d reps %q", e.TargetSets, e.TargetReps, len(tc.sets), tc.reps)
			}
			switch {
			case tc.weight == nil && e.TargetWeightKg != nil:
				t.Errorf("weight %v, want none", *e.TargetWeightKg)
			case tc.weight != nil && (e.TargetWeightKg == nil || *e.TargetWeightKg != *tc.weight):
				var got any = "none"
				if e.TargetWeightKg != nil {
					got = *e.TargetWeightKg
				}
				t.Errorf("weight %v, want %v", got, *tc.weight)
			}
		})
	}
}

func TestWeekSoFarReadsTrainedDaysFromTheLog(t *testing.T) {
	c := doneFixture()
	plan := []workout.PlanDay{
		planDay(1, workout.PlanExercise{PatternID: "seated_chest_press", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(60), Implement: "pin_stack"},
			workout.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(10), Implement: "dumbbell"}),
		planDay(2, workout.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10", TargetWeightKg: wt(50), Implement: "pin_stack"}),
	}
	log := &workout.Log{Days: []workout.LogDay{
		logDay(1,
			workout.LogExercise{PatternID: "seated_chest_press", SetsLogged: sets(10, wt(55)), Implement: "pin_stack"},
			workout.LogExercise{PatternID: "dumbbell_fly", Outcome: "skipped"}),
		logDay(2, workout.LogExercise{PatternID: "lat_pulldown", Outcome: "skipped"}),
	}}
	s, err := c.DayContext(4, c.WeekSoFar(plan, log))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Trained, same day type, day 1: seated_chest_press 1x10 55@pin_stack\n",
		"Other days this week use: lat_pulldown\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("want %q in:\n%s", want, s)
		}
	}
	if col := lineOf(t, s, "seated_chest_press"); !strings.HasPrefix(col, "at most 55 (set by day 1") {
		t.Errorf("seated_chest_press's load %q, want at most the 55 trained", col)
	}
	// The skipped fly was planned at 10 and is not a limit; nor is the planned 60. Day 2 was not trained, so its plan day stands.
	for _, bad := range []string{"dumbbell_fly 3x10", "at most 60", "at most 10", "Already decided"} {
		if strings.Contains(s, bad) {
			t.Errorf("want no %q in:\n%s", bad, s)
		}
	}
}

func TestWeekSoFarWordsPlannedAndCardioDays(t *testing.T) {
	c := doneFixture()
	plan := []workout.PlanDay{planDay(1, workout.PlanExercise{PatternID: "dumbbell_fly", TargetSets: 3, TargetReps: "10"})}
	s, err := c.DayContext(4, c.WeekSoFar(plan, nil))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Already decided, same day type, day 1: dumbbell_fly 3x10\n"; !strings.Contains(s, want) {
		t.Errorf("planned day: want %q in:\n%s", want, s)
	}
	log := &workout.Log{Days: []workout.LogDay{logDay(1, workout.LogExercise{PatternID: "treadmill", CompletedWithoutSets: true})}}
	if s, err = c.DayContext(4, c.WeekSoFar(nil, log)); err != nil {
		t.Fatal(err)
	}
	if want := "Trained, same day type, day 1: treadmill\n"; !strings.Contains(s, want) {
		t.Errorf("cardio day: want %q in:\n%s", want, s)
	}
}
