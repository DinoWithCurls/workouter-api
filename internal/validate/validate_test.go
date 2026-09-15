package validate

import (
	"testing"

	"workouter-api/internal/model"
)

// These pin the holes found in review on 2026-09-15. Each one let a week the
// validator should refuse through without a finding, and each was reproduced
// before it was fixed. The numbers are this gym's real ladders, reduced to what
// each test needs; the calibration against his six real weeks stays with
// `go run ./cmd/validate -all`, because a test that hardcoded those weeks would
// be one more copy of them to go stale.

func kgp(x float64) *float64 { return &x }

func gym() Facts {
	return Facts{
		Movements: map[string]bool{
			"lat_pulldown": true, "leg_press": true, "incline_chest_press": true,
		},
		MovementImplements: map[string][]string{
			"lat_pulldown":        {"pin_stack"},
			"leg_press":           {"plate_loaded"},
			"incline_chest_press": {"dumbbell", "barbell", "pin_stack"},
		},
		Implements: map[string]model.Implement{
			"pin_stack":    {Rungs: []float64{5}, BeyondStep: 5},
			"plate_loaded": {Rungs: []float64{5}, BeyondStep: 5},
			"barbell":      {Rungs: []float64{0, 5}, BeyondStep: 5},
			"dumbbell":     {Rungs: []float64{2.5, 3, 5, 7.5, 10, 12.5, 15, 17.5, 20}, BeyondStep: 5},
		},
		HeldAt: map[string]Hold{"leg_press": {LoadKg: 80, SinceWeek: 5}},
	}
}

// slot is a week of one day holding one exercise, with sets and reps filled in
// so that only the thing under test can produce a finding.
func slot(week int, e model.PlanExercise) model.Plan {
	e.TargetSets, e.TargetReps = 3, "8-10"
	return model.Plan{Week: week, Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{e}}}}
}

func count(fs []Finding, check string) int {
	n := 0
	for _, f := range fs {
		if f.Check == check {
			n++
		}
	}
	return n
}

func TestANamedImplementIsCheckedBeforeItIsTrusted(t *testing.T) {
	cases := []struct {
		name            string
		e               model.PlanExercise
		implement, rung int
	}{
		// A name this gym does not have used to switch the rung check off.
		{"unknown implement", model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(17.3), Implement: "cable"}, 1, 1},
		// A real implement the movement cannot use used to pass any load on
		// that implement's ladder: 7.5 is a dumbbell, not a pin setting.
		{"foreign implement", model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(7.5), Implement: "dumbbell"}, 1, 1},
		{"legal implement, on its rung", model.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(7.5), Implement: "dumbbell"}, 0, 0},
		// Legal for the movement, but 7.5 is not a setting its pin stack has.
		{"legal implement, off its rung", model.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(7.5), Implement: "pin_stack"}, 0, 1},
		{"no implement named", model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30)}, 0, 0},
	}
	for _, c := range cases {
		fs := Plan(slot(7, c.e), 7, gym())
		if got := count(fs, "implement"); got != c.implement {
			t.Errorf("%s: %d implement findings, want %d: %v", c.name, got, c.implement, fs)
		}
		if got := count(fs, "rung"); got != c.rung {
			t.Errorf("%s: %d rung findings, want %d: %v", c.name, got, c.rung, fs)
		}
	}
}

func TestAMissingWeekDoesNotSwitchRule4Off(t *testing.T) {
	over := model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(200)}

	fs := Plan(slot(0, over), 7, gym())
	if count(fs, "week-shape") != 1 || count(fs, "pain-override") != 1 {
		t.Errorf("no week, asked for week 7: want a week-shape and a pain-override finding, got %v", fs)
	}

	// Neither the reply nor the caller knows the week: every open issue applies.
	fs = Plan(slot(0, over), 0, gym())
	if count(fs, "week-shape") != 1 || count(fs, "pain-override") != 1 {
		t.Errorf("no week anywhere: rule 4 must fail closed, got %v", fs)
	}
}

func TestTheAskedForWeekWinsOverTheEcho(t *testing.T) {
	// A reply that claims week 3 -- before the issue -- is still a week-7 plan.
	fs := Plan(slot(3, model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(200)}), 7, gym())
	if count(fs, "week-shape") != 1 || count(fs, "pain-override") != 1 {
		t.Errorf("claims week 3, asked for 7: want a week-shape and a pain-override finding, got %v", fs)
	}
}

func TestAHoldDoesNotReachBackBeforeTheIssue(t *testing.T) {
	// Week 5's real plan put leg_press at 85 before the issue was reported in
	// week 5. The calibration run caught a check that called that wrong.
	fs := Plan(slot(5, model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(85)}), 5, gym())
	if n := count(fs, "pain-override"); n != 0 {
		t.Errorf("a plan written before the issue was reported was held to it: %v", fs)
	}
}

func TestDaysAreNumberedTheWayTheAppImportsThem(t *testing.T) {
	day := func(n int) model.PlanDay {
		return model.PlanDay{DayNumber: n, Exercises: []model.PlanExercise{
			{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10", TargetWeightKg: kgp(30)},
		}}
	}
	cases := []struct {
		name string
		days []int
		want int
	}{
		{"1..N", []int{1, 2}, 0},
		{"out of order is still 1..N", []int{2, 1}, 0},
		{"duplicate", []int{1, 1}, 1},
		{"gap", []int{1, 3}, 1},
	}
	for _, c := range cases {
		p := model.Plan{Week: 7}
		for _, n := range c.days {
			p.Days = append(p.Days, day(n))
		}
		if got := count(Plan(p, 7, gym()), "week-shape"); got != c.want {
			t.Errorf("%s %v: %d week-shape findings, want %d", c.name, c.days, got, c.want)
		}
	}
}

func TestANullLoadIsJudgedOnTheImplementTheSlotIsOn(t *testing.T) {
	f := gym()
	f.Movements["walking_lunge"] = true
	f.MovementImplements["walking_lunge"] = []string{"bodyweight", "dumbbell"}
	f.Implements["bodyweight"] = model.Implement{Rungs: []float64{0, 2.5}, BeyondStep: 2.5}

	cases := []struct {
		name string
		e    model.PlanExercise
		want int
	}{
		// A generated week on 2026-09-15 was refused for exactly this.
		{"bodyweight lunge, no implement named", model.PlanExercise{PatternID: "walking_lunge"}, 0},
		{"bodyweight lunge, bodyweight named", model.PlanExercise{PatternID: "walking_lunge", Implement: "bodyweight"}, 0},
		{"lunge on a dumbbell with no load", model.PlanExercise{PatternID: "walking_lunge", Implement: "dumbbell"}, 1},
		{"pin-stack movement with no load", model.PlanExercise{PatternID: "lat_pulldown"}, 1},
	}
	for _, c := range cases {
		if got := count(Plan(slot(7, c.e), 7, f), "load"); got != c.want {
			t.Errorf("%s: %d load findings, want %d", c.name, got, c.want)
		}
	}
}

func TestAPairIsJudgedWithoutTheWeekLevelChecks(t *testing.T) {
	day := func(n int, e model.PlanExercise) model.PlanDay {
		e.TargetSets, e.TargetReps = 3, "8-10"
		return model.PlanDay{DayNumber: n, Exercises: []model.PlanExercise{e}}
	}
	pair := []model.PlanDay{
		day(1, model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30)}),
		day(4, model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(200)}),
	}
	fs := Days(pair, 7, gym())
	if n := count(fs, "week-shape"); n != 0 {
		t.Errorf("days 1 and 4 are a legal pair, not a gapped week: %v", fs)
	}
	if n := count(fs, "pain-override"); n != 1 {
		t.Errorf("the day checks still apply to a pair: %v", fs)
	}
}

func TestRepsAreAShapeTheAppReadsTheWayTheyWereMeant(t *testing.T) {
	cases := []struct {
		reps string
		want int
	}{
		{"15", 0}, {"8-10", 0}, {"8 - 10", 0}, {"20 min", 0}, {"45s", 0}, {"10 each side", 0},
		{"", 1},
		// A generated week wrote per-set schemes; the app would prefill 8 on every set.
		{"12-10-8", 1},
		{"10-8", 1},
		{"to failure", 1},
	}
	for _, c := range cases {
		e := model.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: c.reps, TargetWeightKg: kgp(30)}
		p := model.Plan{Week: 7, Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{e}}}}
		if got := count(Plan(p, 7, gym()), "reps"); got != c.want {
			t.Errorf("targetReps %q: %d reps findings, want %d", c.reps, got, c.want)
		}
	}
}
