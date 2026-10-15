package validate

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
)

// These pin holes that let a week the validator should refuse through without
// a finding. The numbers are real ladders, reduced to what each test needs; the
// calibration against stored weeks stays with `go run ./cmd/validate -all`,
// because a test that hardcoded those weeks would be one more copy of them to
// go stale.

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
		// A name this gym does not have must not switch the rung check off.
		{"unknown implement", model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(17.3), Implement: "cable"}, 1, 1},
		// A real implement the movement cannot use must not pass any load on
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
	// A plan that put leg_press at 85 before the issue was reported in
	// the same week is not wrong for it.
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
		// A bodyweight slot on a movement that can also take a load is legal.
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

// --- constraints -----------------------------------------------------------
//
// These pin two holes a constraint check can have: a hold dated to the week it
// was set must judge that week, and a movement with no history must not be
// waved through by a constraint that has no number to compare it against.

func constrained() Facts {
	f := gym()
	f.Movements["step_up"] = true
	f.Movements["seated_calf_raise"] = true
	f.MovementImplements["step_up"] = []string{"bodyweight", "dumbbell"}
	f.MovementImplements["seated_calf_raise"] = []string{"plate_loaded"}
	f.Implements["bodyweight"] = model.Implement{Rungs: []float64{0}}
	f.LastCarried = map[string]Carried{
		"lat_pulldown": {LoadKg: 30}, "leg_press": {LoadKg: 80}, "seated_calf_raise": {LoadKg: 25},
	}
	// leg_press already carries rule 4's own ceiling in gym(); the knee
	// constraint covers it too, and the two must not both report it.
	f.HeldAt = map[string]Hold{"leg_press": {LoadKg: 80, SinceWeek: 5}}
	return f
}

func knee(level string) Constraint {
	return Constraint{
		ID:        "knee-issue",
		Level:     level,
		Movements: map[string]bool{"leg_press": true, "step_up": true, "seated_calf_raise": true},
		FromWeek:  6,
	}
}

func TestAHoldAppliesInTheWeekItWasSet(t *testing.T) {
	// The bug: FromWeek was compared the way rule 4's ceilings are, which are
	// deliberately exclusive because a plan predates the pain it is judged by.
	// A hold is the opposite -- it is said ABOUT the week being written -- so an
	// exclusive comparison would switch it off in the only week it was for.
	all := Constraint{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}
	f := constrained()
	f.Constraints = []Constraint{all}

	over := slot(7, model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"})
	if got := count(Plan(over, 7, f), "constraint"); got != 1 {
		t.Errorf("week 7 under a hold set in week 7: %d findings, want 1", got)
	}
	// And it still must not judge the week before it was set.
	if got := count(Plan(slot(6, over.Days[0].Exercises[0]), 6, f), "constraint"); got != 0 {
		t.Errorf("week 6 under a hold set in week 7: %d findings, want 0", got)
	}
	at := slot(7, model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30), Implement: "pin_stack"})
	if got := count(Plan(at, 7, f), "constraint"); got != 0 {
		t.Errorf("holding at the load last carried: %d findings, want 0", got)
	}
}

func TestAnIssueDoesNotJudgeThePlanWrittenBeforeItWasReported(t *testing.T) {
	f := constrained()
	f.Constraints = []Constraint{knee(LevelLight)} // reported week 5, FromWeek 6
	f.HeldAt = nil
	e := model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(80), Implement: "plate_loaded"}
	if got := count(Plan(slot(5, e), 5, f), "constraint"); got != 0 {
		t.Errorf("week 5, issue reported in week 5: %d findings, want 0", got)
	}
	if got := count(Plan(slot(6, e), 6, f), "constraint"); got != 1 {
		t.Errorf("week 6, issue reported in week 5: %d findings, want 1", got)
	}
}

func TestANewMovementIsRefusedByAConstraintThatHasNoHistoryForIt(t *testing.T) {
	// step_up has never been logged, so "lighter than last carried" has no
	// number. Skipping it would let bulgarian_split_squat and step_up -- both
	// new, both deep knee flexion -- through while the knee issue is open.
	f := constrained()
	f.Constraints = []Constraint{knee(LevelLight)}
	e := model.PlanExercise{PatternID: "step_up", TargetWeightKg: nil, Implement: "bodyweight"}
	if got := count(Plan(slot(7, e), 7, f), "constraint"); got != 1 {
		t.Errorf("a new movement under a knee constraint: %d findings, want 1", got)
	}
	// A blanket hold on LOADS is not a ban on new movements: it asks for no
	// increases, not for nothing to change.
	f.Constraints = []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}
	if got := count(Plan(slot(7, e), 7, f), "constraint"); got != 0 {
		t.Errorf("a new movement under a blanket load hold: %d findings, want 0", got)
	}
	// Nor is a pattern-scoped hold. Refusing a new movement under `hold` makes
	// the hold un-satisfiable: heldNotDropped demands the pattern stays in the
	// week, and every way of keeping it is either a load increase or a movement
	// with no history.
	f.Constraints = []Constraint{knee(LevelHold)}
	if got := count(Plan(slot(7, e), 7, f), "constraint"); got != 0 {
		t.Errorf("a new movement under a pattern hold: %d findings, want 0", got)
	}
}

func TestLightMeansLighterAndHoldMeansNoHigher(t *testing.T) {
	f := constrained()
	f.HeldAt = nil
	cases := []struct {
		level string
		load  float64
		want  int
	}{
		{LevelLight, 25, 1}, // the same as last carried is not lighter
		{LevelLight, 20, 0},
		{LevelHold, 25, 0}, // the same as last carried is exactly the hold
		{LevelHold, 30, 1},
		{LevelBlock, 20, 1}, // block refuses it at any load
	}
	for _, c := range cases {
		f.Constraints = []Constraint{knee(c.level)}
		e := model.PlanExercise{PatternID: "seated_calf_raise", TargetWeightKg: kgp(c.load), Implement: "plate_loaded"}
		if got := count(Plan(slot(7, e), 7, f), "constraint"); got != c.want {
			t.Errorf("%s at %v: %d findings, want %d", c.level, c.load, got, c.want)
		}
	}
}

func TestRuleFoursCeilingIsNotAlsoReportedAsAConstraint(t *testing.T) {
	f := constrained()
	f.Constraints = []Constraint{knee(LevelHold)}
	e := model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(85), Implement: "plate_loaded"}
	fs := Plan(slot(7, e), 7, f)
	if got := count(fs, "pain-override"); got != 1 {
		t.Errorf("%d pain-override findings, want 1: %v", got, fs)
	}
	if got := count(fs, "constraint"); got != 0 {
		t.Errorf("%d constraint findings on a movement rule 4 already holds, want 0", got)
	}
}

func TestALoadDoesNotRiseBetweenTwoDaysOfOneWeek(t *testing.T) {
	f := constrained()
	day := func(n int, load float64) model.PlanDay {
		return model.PlanDay{DayNumber: n, Exercises: []model.PlanExercise{{
			PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "8-10",
			TargetWeightKg: kgp(load), Implement: "pin_stack",
		}}}
	}
	rises := model.Plan{Week: 7, Days: []model.PlanDay{day(1, 30), day(2, 35)}}
	if got := count(Plan(rises, 7, f), "mid-week-rise"); got != 1 {
		t.Errorf("a load rising from day 1 to day 2: %d findings, want 1", got)
	}
	// Held across the week is the usual shape: hip_abduction on days 3 and 6 at
	// 45 both times.
	same := model.Plan{Week: 7, Days: []model.PlanDay{day(1, 30), day(2, 30)}}
	if got := count(Plan(same, 7, f), "mid-week-rise"); got != 0 {
		t.Errorf("the same load twice: %d findings, want 0", got)
	}
	// Reported on the later day whichever order the reply lists them in.
	backwards := model.Plan{Week: 7, Days: []model.PlanDay{day(2, 35), day(1, 30)}}
	fs := Plan(backwards, 7, f)
	if got := count(fs, "mid-week-rise"); got != 1 {
		t.Errorf("days listed out of order: %d findings, want 1: %v", got, fs)
	}
	if len(fs) > 0 && fs[0].Where != "day 2 slot 1" {
		t.Errorf("reported at %q, want the later day", fs[0].Where)
	}
}

func TestAHoldDoesNotRemoveTheMovementItHolds(t *testing.T) {
	// A week with no overhead press on either push day, under an issue that
	// says do not INCREASE pressing. Holding by deleting is rule 1's downward
	// ratchet wearing a caution's clothes.
	f := constrained()
	f.Constraints = []Constraint{{
		ID: "front-shoulder", Level: LevelHold, FromWeek: 6,
		Movements: map[string]bool{"lat_pulldown": true},
	}}
	absent := model.Plan{Week: 7, Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{{
		PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10",
		TargetWeightKg: kgp(80), Implement: "plate_loaded",
	}}}}}
	if got := count(Plan(absent, 7, f), "held-not-dropped"); got != 1 {
		t.Errorf("a held movement missing from the week: %d findings, want 1", got)
	}
	// Never trained: there is no habit to have dropped.
	f.LastCarried = map[string]Carried{"leg_press": {LoadKg: 80}}
	if got := count(Plan(absent, 7, f), "held-not-dropped"); got != 0 {
		t.Errorf("a held movement never logged: %d findings, want 0", got)
	}
}

func TestALoadClimbsAtMostOneStepOnItsOwnLadder(t *testing.T) {
	// A percentage cap would refuse the smallest possible step on every light
	// load: 25 -> 30 on a pin stack is +20% and is also the only way that machine
	// goes up. The limit is counted in rungs.
	f := constrained()
	f.HeldAt, f.Constraints = nil, nil
	f.MaxSteps = 1
	f.Movements["hammer_curl"] = true
	f.MovementImplements["hammer_curl"] = []string{"dumbbell"}
	f.LastCarried = map[string]Carried{
		"lat_pulldown":      {LoadKg: 25, Implement: "pin_stack"},
		"leg_press":         {LoadKg: 70, Implement: "plate_loaded"},
		"seated_calf_raise": {LoadKg: 20, Implement: "plate_loaded"},
		"hammer_curl":       {LoadKg: 5, Implement: "dumbbell"},
	}
	cases := []struct {
		name      string
		pattern   string
		load      float64
		implement string
		want      int
	}{
		{"pin stack 25 -> 30, one step (+20%)", "lat_pulldown", 30, "pin_stack", 0},
		{"pin stack 25 -> 35, two steps", "lat_pulldown", 35, "pin_stack", 1},
		{"calf raise 20 -> 25, one step (+25%)", "seated_calf_raise", 25, "plate_loaded", 0},
		{"leg press 70 -> 80, two steps", "leg_press", 80, "plate_loaded", 1},
		{"dumbbell 5 -> 7.5, one step (+50%)", "hammer_curl", 7.5, "dumbbell", 0},
		{"dumbbell 5 -> 10, two steps", "hammer_curl", 10, "dumbbell", 1},
		{"held", "lat_pulldown", 25, "pin_stack", 0},
		{"reduced", "lat_pulldown", 20, "pin_stack", 0},
	}
	for _, c := range cases {
		e := model.PlanExercise{PatternID: c.pattern, TargetWeightKg: kgp(c.load), Implement: c.implement}
		if got := count(Plan(slot(7, e), 7, f), "step-size"); got != c.want {
			t.Errorf("%s: %d step-size findings, want %d", c.name, got, c.want)
		}
	}
	// The odd 3kg pair is a real rung, so 2.5 -> 5 passes it and is two steps.
	f.LastCarried["hammer_curl"] = Carried{LoadKg: 2.5, Implement: "dumbbell"}
	curl := model.PlanExercise{PatternID: "hammer_curl", TargetWeightKg: kgp(5), Implement: "dumbbell"}
	if got := count(Plan(slot(7, curl), 7, f), "step-size"); got != 1 {
		t.Errorf("dumbbell 2.5 -> 5 across the 3kg pair: %d findings, want 1", got)
	}
	// Above the top rung the ladder continues in beyondStep: 20 -> 25 is one.
	f.LastCarried["hammer_curl"] = Carried{LoadKg: 20, Implement: "dumbbell"}
	curl.TargetWeightKg = kgp(25)
	if got := count(Plan(slot(7, curl), 7, f), "step-size"); got != 0 {
		t.Errorf("dumbbell 20 -> 25, beyond the listed rungs: %d findings, want 0", got)
	}
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30, Implement: "pin_stack"}

	// A movement with more than one ladder, where the two sides disagree: not
	// comparable, so skipped rather than reported as a +167% rise. This is the
	// overhead_triceps_extension case.
	f.LastCarried["incline_chest_press"] = Carried{LoadKg: 7.5, Implement: "dumbbell"}
	multi := model.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(30), Implement: "pin_stack"}
	if got := count(Plan(slot(7, multi), 7, f), "step-size"); got != 0 {
		t.Errorf("across two implements: %d step-size findings, want 0", got)
	}
	// Same movement, history's ladder unrecorded: still not comparable.
	f.LastCarried["incline_chest_press"] = Carried{LoadKg: 7.5}
	if got := count(Plan(slot(7, multi), 7, f), "step-size"); got != 0 {
		t.Errorf("multi-ladder movement, history ladder unknown: %d findings, want 0", got)
	}
	// But a movement this gym loads ONE way is unambiguous even with nothing
	// recorded -- otherwise the check would be off on most logged rows.
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30}
	single := model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(40), Implement: "pin_stack"}
	if got := count(Plan(slot(7, single), 7, f), "step-size"); got != 1 {
		t.Errorf("single-ladder movement, history ladder unknown: %d findings, want 1", got)
	}
}

func TestTheAssistStackRunsTheOtherWay(t *testing.T) {
	// The assist stack is a counterweight, so a bigger number is a SMALLER load.
	// A comparison that ignores that is backwards on it, and history alone would
	// not catch the regression.
	f := gym()
	f.HeldAt = nil
	f.BodyweightKg = 90
	f.MaxSteps = 1
	f.Movements["assisted_pullup"] = true
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = model.Implement{
		Rungs: []float64{5}, BeyondStep: 5, Inverted: true,
	}
	// 30kg of assist at 90kg bodyweight is 60kg of real load.
	f.LastCarried = map[string]Carried{"assisted_pullup": {LoadKg: 30, Implement: "assist_stack"}}

	at := func(assist float64) model.Plan {
		return slot(7, model.PlanExercise{
			PatternID: "assisted_pullup", TargetWeightKg: kgp(assist), Implement: "assist_stack",
		})
	}

	// MORE assist is less work. The step limit must not fire.
	if got := count(Plan(at(35), 7, f), "step-size"); got != 0 {
		t.Errorf("35kg assist (easier than 30): %d step-size findings, want 0", got)
	}
	// LESS assist is more work, counted down the stack: 30 -> 20 is two steps.
	if got := count(Plan(at(20), 7, f), "step-size"); got != 1 {
		t.Errorf("20kg assist (two steps harder): %d findings, want 1", got)
	}
	// And 30 -> 25 is one.
	if got := count(Plan(at(25), 7, f), "step-size"); got != 0 {
		t.Errorf("25kg assist (one step harder): %d findings, want 0", got)
	}

	// A hold holds the real load, so it is LESS assist that breaks it.
	f.Constraints = []Constraint{{
		ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7,
	}}
	if got := count(Plan(at(20), 7, f), "constraint"); got != 1 {
		t.Errorf("less assist under a hold: %d findings, want 1", got)
	}
	if got := count(Plan(at(35), 7, f), "constraint"); got != 0 {
		t.Errorf("more assist under a hold: %d findings, want 0", got)
	}

	// `light` asks for an easier session, which on this machine means MORE
	// assistance. Getting this backwards would have made a pain issue demand
	// the movement get harder.
	f.Constraints = []Constraint{{
		ID: "shoulder", Level: LevelLight, FromWeek: 6,
		Movements: map[string]bool{"assisted_pullup": true},
	}}
	if got := count(Plan(at(35), 7, f), "constraint"); got != 0 {
		t.Errorf("more assist under `light`: %d findings, want 0", got)
	}
	if got := count(Plan(at(20), 7, f), "constraint"); got != 1 {
		t.Errorf("less assist under `light`: %d findings, want 1", got)
	}

	// Steps are counted on the stack itself, so no bodyweight is needed.
	f.BodyweightKg = 0
	f.Constraints = nil
	if got := count(Plan(at(20), 7, f), "step-size"); got != 1 {
		t.Errorf("no bodyweight known: %d step-size findings, want 1", got)
	}
}

func TestAMidWeekRiseOnTheAssistStackIsLessAssistNotMore(t *testing.T) {
	f := gym()
	f.HeldAt, f.BodyweightKg = nil, 90
	f.Movements["assisted_pullup"] = true
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}

	day := func(n int, assist float64) model.PlanDay {
		return model.PlanDay{DayNumber: n, Exercises: []model.PlanExercise{{
			PatternID: "assisted_pullup", TargetSets: 3, TargetReps: "8-10",
			TargetWeightKg: kgp(assist), Implement: "assist_stack",
		}}}
	}
	harder := model.Plan{Week: 7, Days: []model.PlanDay{day(2, 30), day(5, 20)}}
	if got := count(Plan(harder, 7, f), "mid-week-rise"); got != 1 {
		t.Errorf("assist cut 30 -> 20 inside the week: %d findings, want 1", got)
	}
	easier := model.Plan{Week: 7, Days: []model.PlanDay{day(2, 30), day(5, 35)}}
	if got := count(Plan(easier, 7, f), "mid-week-rise"); got != 0 {
		t.Errorf("assist raised 30 -> 35 inside the week: %d findings, want 0", got)
	}
}

func TestALoadDoesNotDropForNoReason(t *testing.T) {
	// The other checks guard the upward direction, so a week that quietly
	// walked loads DOWN would pass clean: hip_abduction 40 -> 35 on both leg
	// days with nothing in the history asking for it is rule 1's ratchet.
	f := gym()
	f.HeldAt = nil
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	down := model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(25), Implement: "pin_stack"}

	if got := count(Plan(slot(7, down), 7, f), "reduction"); got != 1 {
		t.Errorf("an unexplained drop: %d findings, want 1", got)
	}

	// The four things that justify a drop, each on its own.
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30, Implement: "pin_stack", Pain: true}
	if got := count(Plan(slot(7, down), 7, f), "reduction"); got != 0 {
		t.Errorf("a drop after pain: %d findings, want 0", got)
	}
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30, Implement: "pin_stack", Difficulty: "hard"}
	if got := count(Plan(slot(7, down), 7, f), "reduction"); got != 0 {
		t.Errorf("a drop after a hard session: %d findings, want 0", got)
	}
	// A hammer_curl at 7.5kg, 10/4, "couldn't complete" -- which the difficulty
	// channel cannot hold, so it arrives with no difficulty at all.
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30, Implement: "pin_stack", Incomplete: true}
	if got := count(Plan(slot(7, down), 7, f), "reduction"); got != 0 {
		t.Errorf("a drop after a session that could not be completed: %d findings, want 0", got)
	}
	f.LastCarried["lat_pulldown"] = Carried{LoadKg: 30, Implement: "pin_stack"}
	f.Constraints = []Constraint{{
		ID: "knee", Level: LevelLight, FromWeek: 6,
		Movements: map[string]bool{"lat_pulldown": true},
	}}
	if got := count(Plan(slot(7, down), 7, f), "reduction"); got != 0 {
		t.Errorf("a drop a `light` constraint asked for: %d findings, want 0", got)
	}

	// Holding is not dropping.
	f.Constraints = nil
	same := model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30), Implement: "pin_stack"}
	if got := count(Plan(slot(7, same), 7, f), "reduction"); got != 0 {
		t.Errorf("holding the load: %d findings, want 0", got)
	}
}

// A lighter week lowers loads on purpose, so a drop needs no other reason; the
// same drop in a normal week is the ratchet.
func TestALighterWeekMayLowerALoad(t *testing.T) {
	f := gym()
	f.HeldAt = nil
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	down := slot(7, model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(25), Implement: "pin_stack"})

	if got := count(Plan(down, 7, f), "reduction"); got != 1 {
		t.Fatalf("a drop in a normal week: %d findings, want 1", got)
	}
	f.Ease = true
	if got := count(Plan(down, 7, f), "reduction"); got != 0 {
		t.Errorf("a drop in a lighter week: %d findings, want 0", got)
	}
}

func TestAFirstPrescriptionDoesNotStartAtTheHardEndOfACounterweight(t *testing.T) {
	// "The lightest sensible rung" is what the rules say, and on an assist stack
	// the lightest NUMBER is the most work: 5kg of assist at 90kg is an 85kg
	// pull-up for someone who has never logged one. A first prescription has
	// no history, so no comparison check could catch it.
	f := gym()
	f.HeldAt, f.BodyweightKg = nil, 90
	f.Movements["pull_up"] = true
	f.MovementImplements["pull_up"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}

	at := func(assist float64) model.Plan {
		return slot(7, model.PlanExercise{
			PatternID: "pull_up", TargetWeightKg: kgp(assist), Implement: "assist_stack",
		})
	}
	if got := count(Plan(at(5), 7, f), "first-load"); got != 1 {
		t.Errorf("5kg of assist (85kg to lift): %d first-load findings, want 1", got)
	}
	// Around 60kg at 90kg. 50 is under the floor, 60 and 67.5 pass.
	if got := count(Plan(at(50), 7, f), "first-load"); got != 1 {
		t.Errorf("50kg of assist, under the 65%% floor: %d findings, want 1", got)
	}
	for _, a := range []float64{60, 67.5} {
		if got := count(Plan(at(a), 7, f), "first-load"); got != 0 {
			t.Errorf("%vkg of assist: %d findings, want 0", a, got)
		}
	}
	// Assist at or past bodyweight leaves nothing to lift (100kg on a 90kg
	// person), first prescription or not.
	// A never-logged one is also told the floor, so it does not swing to a
	// value the floor refuses.
	for _, a := range []float64{90, 100} {
		fs := Plan(at(a), 7, f)
		if got := count(fs, "first-load"); got != 1 {
			t.Errorf("%vkg of assist at 90kg: %d findings, want 1", a, got)
		}
		for _, x := range fs {
			if x.Check == "first-load" && !strings.Contains(x.Message, "or more, and below") {
				t.Errorf("%vkg of assist at 90kg, never logged: %q does not name the floor", a, x.Message)
			}
		}
	}
	// Once it has been logged it is no longer a first prescription, and the
	// ordinary comparison checks take over.
	f.LastCarried = map[string]Carried{"pull_up": {LoadKg: 10, Implement: "assist_stack"}}
	if got := count(Plan(at(5), 7, f), "first-load"); got != 0 {
		t.Errorf("a movement with history: %d first-load findings, want 0", got)
	}
	if got := count(Plan(at(100), 7, f), "first-load"); got != 1 {
		t.Errorf("100kg of assist with history: %d findings, want 1", got)
	}
	for _, x := range Plan(at(100), 7, f) {
		if x.Check == "first-load" && strings.Contains(x.Message, "or more") {
			t.Errorf("100kg of assist with history: %q names a floor", x.Message)
		}
	}
	// A normal ladder is never touched by this check.
	f.LastCarried = nil
	f.Movements["leg_press"] = true
	normal := slot(7, model.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(80), Implement: "plate_loaded"})
	if got := count(Plan(normal, 7, f), "first-load"); got != 0 {
		t.Errorf("a first prescription on a normal ladder: %d findings, want 0", got)
	}
}

func TestCalibrationFalseAlarms(t *testing.T) {
	f := constrained()
	f.HeldAt, f.Constraints = nil, nil
	f.MaxSteps = 1

	// Lat pulldown: 30 on the heavy day, 20 on the light day, and the row
	// describes the light one. 35 is one step from the top, not three.
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 20, TopKg: 30}}
	e := model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"}
	if got := count(Plan(slot(4, e), 4, f), "step-size"); got != 0 {
		t.Errorf("one step above the week's top: %d step-size findings, want 0", got)
	}
	e.TargetWeightKg = kgp(40)
	if got := count(Plan(slot(4, e), 4, f), "step-size"); got != 1 {
		t.Errorf("two steps above the week's top: %d step-size findings, want 1", got)
	}

	// A Smith squat logged on an implement the library has since taken away
	// from it: the number's basis is unknown, so nothing is compared.
	f.Movements["smith_machine_squat"] = true
	f.MovementImplements["smith_machine_squat"] = []string{"smith_bar"}
	f.Implements["smith_bar"] = model.Implement{Rungs: []float64{0, 5}, BeyondStep: 5}
	f.LastCarried = map[string]Carried{"smith_machine_squat": {LoadKg: 5, Outgrown: true}}
	sq := model.PlanExercise{PatternID: "smith_machine_squat", TargetWeightKg: kgp(25), Implement: "smith_bar"}
	if got := count(Plan(slot(4, sq), 4, f), "step-size"); got != 0 {
		t.Errorf("history on an outgrown implement: %d step-size findings, want 0", got)
	}

	// Triceps pushdown: held at 30 on day 1, a lighter second slot on
	// day 4. The movement did not come down.
	f.Movements["triceps_pushdown"] = true
	f.MovementImplements["triceps_pushdown"] = []string{"pin_stack"}
	f.LastCarried = map[string]Carried{"triceps_pushdown": {LoadKg: 30}}
	push := func(w float64) model.PlanExercise {
		return model.PlanExercise{PatternID: "triceps_pushdown", TargetWeightKg: kgp(w), Implement: "pin_stack",
			TargetSets: 3, TargetReps: "10-12"}
	}
	week := model.Plan{Week: 5, Days: []model.PlanDay{
		{DayNumber: 1, Exercises: []model.PlanExercise{push(30)}},
		{DayNumber: 4, Exercises: []model.PlanExercise{push(25)}},
	}}
	if got := count(Plan(week, 5, f), "reduction"); got != 0 {
		t.Errorf("a lighter second slot beside a held one: %d reduction findings, want 0", got)
	}
	week.Days[0].Exercises[0] = push(25)
	if got := count(Plan(week, 5, f), "reduction"); got != 2 {
		t.Errorf("both slots lighter: %d reduction findings, want 2", got)
	}
}

func TestFirstRungAtLeastNamesAPassingNumber(t *testing.T) {
	stack := model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	for _, c := range []struct{ min, want float64 }{{45.5, 50}, {45, 45}, {3, 5}, {5, 5}} {
		if got := firstRungAtLeast(c.min, stack); got != c.want {
			t.Errorf("firstRungAtLeast(%v) = %v, want %v", c.min, got, c.want)
		}
	}
	dumbbell := model.Implement{Rungs: []float64{2.5, 3, 5, 7.5, 10, 12.5, 15, 17.5, 20}, BeyondStep: 5}
	if got := firstRungAtLeast(2.7, dumbbell); got != 3 {
		t.Errorf("dumbbell 2.7 -> %v, want 3", got)
	}
	if got := firstRungAtLeast(21, dumbbell); got != 25 {
		t.Errorf("dumbbell 21 -> %v, want 25", got)
	}
}

func TestAnAnchorHoldsUntilItHasHadThreeWeeks(t *testing.T) {
	f := gym()
	f.Anchors = map[int]Anchor{1: {ID: "incline_chest_press", Weeks: 2}}
	opens := func(ids ...string) model.Plan {
		var es []model.PlanExercise
		for _, id := range ids {
			w := 5.0
			if id == "lat_pulldown" {
				w = 30
			}
			es = append(es, model.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kgp(w), Implement: map[string]string{"lat_pulldown": "pin_stack", "incline_chest_press": "dumbbell"}[id]})
		}
		return model.Plan{Week: 5, Days: []model.PlanDay{{DayNumber: 1, Exercises: es}}}
	}
	if got := count(Plan(opens("lat_pulldown", "incline_chest_press"), 5, f), "anchor"); got != 1 {
		t.Errorf("anchor second after two weeks: %d warnings, want 1", got)
	}
	if got := count(Plan(opens("lat_pulldown"), 5, f), "anchor"); got != 1 {
		t.Errorf("anchor missing after two weeks: %d warnings, want 1", got)
	}
	if got := count(Plan(opens("incline_chest_press", "lat_pulldown"), 5, f), "anchor"); got != 0 {
		t.Errorf("anchor first: %d warnings, want 0", got)
	}
	f.Anchors[1] = Anchor{ID: "incline_chest_press", Weeks: 3}
	if got := count(Plan(opens("lat_pulldown"), 5, f), "anchor"); got != 0 {
		t.Errorf("three weeks held, free to rotate: %d warnings, want 0", got)
	}
	f.Anchors[1] = Anchor{ID: "incline_chest_press", Weeks: 1}
	f.Excluded = map[string]bool{"incline_chest_press": true}
	if got := count(Plan(opens("lat_pulldown"), 5, f), "anchor"); got != 0 {
		t.Errorf("an excluded anchor: %d warnings, want 0", got)
	}
	for _, fs := range [][]Finding{Plan(opens("lat_pulldown"), 5, f)} {
		for _, x := range fs {
			if x.Check == "anchor" && x.Severity != Warn {
				t.Errorf("anchor is judgement and must only warn: %v", x)
			}
		}
	}
}

// A refusal names the number that passes: told only that "calf_raise drops
// 15kg -> 0kg" was wrong, the model cannot know what would be accepted.
func TestAReductionNamesTheLoadThatPasses(t *testing.T) {
	f := gym()
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	p := slot(5, model.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(20), Implement: "pin_stack"})
	var msg string
	for _, x := range Plan(p, 5, f) {
		if x.Check == "reduction" {
			msg = x.Message
		}
	}
	if !strings.Contains(msg, "Set targetWeightKg to 30kg or more") {
		t.Errorf("reduction message does not name what passes: %q", msg)
	}
}

func TestTheFourthNeverDoneMovementOfAWeekIsNamed(t *testing.T) {
	f := gym()
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		f.Movements[id] = true
		f.MovementImplements[id] = []string{"pin_stack"}
	}
	f.Trained = map[string]bool{"lat_pulldown": true}
	ex := func(ids ...string) []model.PlanExercise {
		var out []model.PlanExercise
		for _, id := range ids {
			out = append(out, model.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: "10", TargetWeightKg: kgp(5), Implement: "pin_stack"})
		}
		return out
	}
	week := []model.PlanDay{
		{DayNumber: 1, Exercises: ex("lat_pulldown", "a", "b")},
		{DayNumber: 2, Exercises: ex("c", "a")}, // a again is not new again
		{DayNumber: 3, Exercises: ex("d", "e")},
	}
	var got []Finding
	for _, x := range Days(week, 5, f) {
		if x.Check == "novelty" {
			got = append(got, x)
		}
	}
	if len(got) != 1 || got[0].Where != "day 3" || !strings.Contains(got[0].Message, "d would be never-done movement number 4") || got[0].Severity != Warn {
		t.Errorf("novelty findings %v, want one warning on day 3 naming d", got)
	}
	// Nil is a caller that does not know; empty is a person with no history,
	// where every movement is new and the limit means nothing.
	for _, trained := range []map[string]bool{nil, {}} {
		f.Trained = trained
		for _, x := range Days(week, 5, f) {
			if x.Check == "novelty" {
				t.Errorf("Trained %v, still judged: %v", trained, x)
			}
		}
	}
}

func TestRepTopIsTheLastNumberOfARange(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"8-12", 12, true}, {"15", 15, true}, {"30 s", 30, true}, {"8 each side", 8, true}, {"AMRAP", 0, false}, {"", 0, false},
	} {
		if got, ok := RepTop(c.in); got != c.want || ok != c.ok {
			t.Errorf("RepTop(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
