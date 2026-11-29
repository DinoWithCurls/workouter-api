package store

import (
	"context"
	"testing"

	"workouter-api/internal/workout"
)

func TestWeekIndex(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	day := func(n int) workout.PlanDay {
		return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{{PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10"}}}
	}
	for _, p := range []struct {
		week, day int
		phase     string
	}{{1, 1, ""}, {1, 2, ""}, {2, 1, "deload"}, {3, 1, ""}} {
		if err := db.PutPlanDay(ctx, p.week, day(p.day), p.phase); err != nil {
			t.Fatal(err)
		}
	}
	for _, l := range []struct {
		week, day int
		doc       string
	}{
		// Two sets on the plan and one off-plan.
		{1, 1, `{"dayNumber": 1, "exercises": [
			{"patternId": "leg_press", "setsLogged": [{"reps": 10, "weightKg": 100}, {"reps": 9, "weightKg": 100}]},
			{"patternId": "face_pull", "unplanned": true, "setsLogged": [{"reps": 12, "weightKg": 20}]}]}`},
		// Skipped only: logged, not trained.
		{1, 2, `{"dayNumber": 2, "exercises": [{"patternId": "leg_press", "setsLogged": null, "outcome": "skipped"}]}`},
		// Cardio done without sets: trained.
		{1, 3, `{"dayNumber": 3, "exercises": [{"patternId": "treadmill", "setsLogged": [], "completedWithoutSets": true}]}`},
		// A log with no plan.
		{4, 1, `{"dayNumber": 1, "exercises": [{"patternId": "leg_press", "setsLogged": [{"reps": 10, "weightKg": 100}]}]}`},
	} {
		if _, _, err := db.PutDayLog(ctx, l.week, l.day, []byte(l.doc), ""); err != nil {
			t.Fatal(err)
		}
	}

	got, err := db.WeekIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []WeekInfo{
		{Week: 1, Plan: "generated", Log: "app", PlanDays: 2, Phase: "build", TrainedDays: 2, Sets: 3},
		{Week: 2, Plan: "generated", PlanDays: 1, Phase: "deload"},
		{Week: 3, Plan: "generated", PlanDays: 1, Phase: "deload"},
		{Week: 4, Log: "app", Phase: "deload", TrainedDays: 1, Sets: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d weeks, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("week %d:\n got %+v\nwant %+v", want[i].Week, got[i], want[i])
		}
	}
}
