package validate

import (
	"fmt"
	"strings"
	"testing"

	"workouter-api/internal/workout"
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
		Implements: map[string]workout.Implement{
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
func slot(week int, e workout.PlanExercise) workout.Plan {
	e.TargetSets, e.TargetReps = 3, "8-10"
	return workout.Plan{Week: week, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{e}}}}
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
		e               workout.PlanExercise
		implement, rung int
	}{
		// A name this gym does not have must not switch the rung check off.
		{"unknown implement", workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(17.3), Implement: "cable"}, 1, 1},
		// A real implement the movement cannot use must not pass any load on
		// that implement's ladder: 7.5 is a dumbbell, not a pin setting.
		{"foreign implement", workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(7.5), Implement: "dumbbell"}, 1, 1},
		{"legal implement, on its rung", workout.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(7.5), Implement: "dumbbell"}, 0, 0},
		// Legal for the movement, but 7.5 is not a setting its pin stack has.
		{"legal implement, off its rung", workout.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(7.5), Implement: "pin_stack"}, 0, 1},
		{"no implement named", workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30)}, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs := Plan(slot(7, c.e), 7, gym())
			if got := count(fs, "implement"); got != c.implement {
				t.Errorf("%d implement findings, want %d: %v", got, c.implement, fs)
			}
			if got := count(fs, "rung"); got != c.rung {
				t.Errorf("%d rung findings, want %d: %v", got, c.rung, fs)
			}
		})
	}
}

func TestRule4JudgesTheWeekItWasAskedFor(t *testing.T) {
	over := workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(200)}
	for _, c := range []struct {
		name  string
		plan  workout.Plan
		asked int
	}{
		{"no week in the reply, asked for week 7", slot(0, over), 7},
		// Neither the reply nor the caller knows the week: every open issue applies.
		{"no week anywhere, rule 4 fails closed", slot(0, over), 0},
		// A reply that claims week 3 -- before the issue -- is still a week-7 plan.
		{"the reply claims week 3, asked for 7", slot(3, over), 7},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := Plan(c.plan, c.asked, gym())
			if count(fs, "week-shape") != 1 || count(fs, "pain-override") != 1 {
				t.Errorf("got %v, want a week-shape and a pain-override finding", fs)
			}
		})
	}
}

func TestAHoldDoesNotReachBackBeforeTheIssue(t *testing.T) {
	// A plan that put leg_press at 85 before the issue was reported in
	// the same week is not wrong for it.
	fs := Plan(slot(5, workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(85)}), 5, gym())
	if n := count(fs, "pain-override"); n != 0 {
		t.Errorf("a plan written before the issue was reported was held to it: %d pain-override findings, want 0: %v", n, fs)
	}
}

func TestDaysAreNumberedTheWayTheAppImportsThem(t *testing.T) {
	day := func(n int) workout.PlanDay {
		return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{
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
		t.Run(c.name, func(t *testing.T) {
			p := workout.Plan{Week: 7}
			for _, n := range c.days {
				p.Days = append(p.Days, day(n))
			}
			if got := count(Plan(p, 7, gym()), "week-shape"); got != c.want {
				t.Errorf("days %v: %d week-shape findings, want %d", c.days, got, c.want)
			}
		})
	}
}

func TestANullLoadIsJudgedOnTheImplementTheSlotIsOn(t *testing.T) {
	f := gym()
	f.Movements["walking_lunge"] = true
	f.MovementImplements["walking_lunge"] = []string{"bodyweight", "dumbbell"}
	f.Implements["bodyweight"] = workout.Implement{Rungs: []float64{0, 2.5}, BeyondStep: 2.5}
	f.Movements["hand_grip"] = true
	f.MovementImplements["hand_grip"] = []string{"fixed_spring"}
	f.Implements["fixed_spring"] = workout.Implement{Rungs: []float64{20}}

	cases := []struct {
		name string
		e    workout.PlanExercise
		want int
	}{
		// A bodyweight slot on a movement that can also take a load is legal.
		{"bodyweight lunge, no implement named", workout.PlanExercise{PatternID: "walking_lunge"}, 0},
		{"bodyweight lunge, bodyweight named", workout.PlanExercise{PatternID: "walking_lunge", Implement: "bodyweight"}, 0},
		{"lunge on a dumbbell with no load", workout.PlanExercise{PatternID: "walking_lunge", Implement: "dumbbell"}, 1},
		{"pin-stack movement with no load", workout.PlanExercise{PatternID: "lat_pulldown"}, 1},
		// One rung and no step beyond it is not a ladder: there is no load to name.
		{"one fixed setting with no load", workout.PlanExercise{PatternID: "hand_grip"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := count(Plan(slot(7, c.e), 7, f), "load"); got != c.want {
				t.Errorf("%d load findings, want %d", got, c.want)
			}
		})
	}
}

func TestAPairIsJudgedWithoutTheWeekLevelChecks(t *testing.T) {
	day := func(n int, e workout.PlanExercise) workout.PlanDay {
		e.TargetSets, e.TargetReps = 3, "8-10"
		return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{e}}
	}
	pair := []workout.PlanDay{
		day(1, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30)}),
		day(4, workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(200)}),
	}
	fs := Days(pair, 7, gym())
	if n := count(fs, "week-shape"); n != 0 {
		t.Errorf("days 1 and 4 are a legal pair, not a gapped week: %d week-shape findings, want 0: %v", n, fs)
	}
	if n := count(fs, "pain-override"); n != 1 {
		t.Errorf("the day checks still apply to a pair: %d pain-override findings, want 1: %v", n, fs)
	}
}

func TestRepsAreAShapeTheAppReadsTheWayTheyWereMeant(t *testing.T) {
	cases := []struct {
		name string
		reps string
		want int
	}{
		{"a number", "15", 0},
		{"a range", "8-10", 0},
		{"a range with spaces", "8 - 10", 0},
		{"minutes", "20 min", 0},
		{"seconds", "45s", 0},
		{"each side", "10 each side", 0},
		{"empty", "", 1},
		// A per-set scheme: the app would prefill 8 on every set.
		{"a scheme of three sets", "12-10-8", 1},
		{"a scheme of two sets", "10-8", 1},
		{"to failure", "to failure", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := workout.PlanExercise{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: c.reps, TargetWeightKg: kgp(30)}
			p := workout.Plan{Week: 7, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{e}}}}
			if got := count(Plan(p, 7, gym()), "reps"); got != c.want {
				t.Errorf("targetReps %q: %d reps findings, want %d", c.reps, got, c.want)
			}
		})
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
	f.Implements["bodyweight"] = workout.Implement{Rungs: []float64{0}}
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
	// FromWeek must not be compared the way rule 4's ceilings are, which are
	// deliberately exclusive because a plan predates the pain it is judged by.
	// A hold is the opposite -- it is said ABOUT the week being written -- so an
	// exclusive comparison would switch it off in the only week it was for.
	all := Constraint{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}
	f := constrained()
	f.Constraints = []Constraint{all}

	over := workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"}
	for _, c := range []struct {
		name string
		plan workout.Plan
		week int
		want int
	}{
		{"week 7 under a hold set in week 7", slot(7, over), 7, 1},
		// And it still must not judge the week before it was set.
		{"week 6 under a hold set in week 7", slot(6, over), 6, 0},
		{"holding at the load last carried", slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30), Implement: "pin_stack"}), 7, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := count(Plan(c.plan, c.week, f), "constraint"); got != c.want {
				t.Errorf("%d constraint findings, want %d", got, c.want)
			}
		})
	}
}

func TestAnIssueDoesNotJudgeThePlanWrittenBeforeItWasReported(t *testing.T) {
	f := constrained()
	f.Constraints = []Constraint{knee(LevelLight)} // reported week 5, FromWeek 6
	f.HeldAt = nil
	e := workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(80), Implement: "plate_loaded"}
	for _, c := range []struct {
		name string
		week int
		want int
	}{
		{"week 5, issue reported in week 5", 5, 0},
		{"week 6, issue reported in week 5", 6, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := count(Plan(slot(c.week, e), c.week, f), "constraint"); got != c.want {
				t.Errorf("%d constraint findings, want %d", got, c.want)
			}
		})
	}
}

func TestANewMovementIsRefusedByAConstraintThatHasNoHistoryForIt(t *testing.T) {
	// step_up has never been logged, so "lighter than last carried" has no
	// number. Skipping it would let bulgarian_split_squat and step_up -- both
	// new, both deep knee flexion -- through while the knee issue is open.
	e := workout.PlanExercise{PatternID: "step_up", TargetWeightKg: nil, Implement: "bodyweight"}
	for _, c := range []struct {
		name string
		cs   []Constraint
		want int
	}{
		{"a knee constraint", []Constraint{knee(LevelLight)}, 1},
		// A blanket hold on LOADS is not a ban on new movements: it asks for no
		// increases, not for nothing to change.
		{"a blanket load hold", []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}, 0},
		// Nor is a pattern-scoped hold. Refusing a new movement under `hold` makes
		// the hold un-satisfiable: heldNotDropped demands the pattern stays in the
		// week, and every way of keeping it is either a load increase or a movement
		// with no history.
		{"a pattern hold", []Constraint{knee(LevelHold)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := constrained()
			f.Constraints = c.cs
			if got := count(Plan(slot(7, e), 7, f), "constraint"); got != c.want {
				t.Errorf("a new movement under %s: %d constraint findings, want %d", c.name, got, c.want)
			}
		})
	}
}

func TestLightMeansLighterAndHoldMeansNoHigher(t *testing.T) {
	f := constrained()
	f.HeldAt = nil
	cases := []struct {
		name  string
		level string
		load  float64
		want  int
	}{
		{"light at the last load is not lighter", LevelLight, 25, 1},
		{"light below the last load", LevelLight, 20, 0},
		{"hold at the last load is exactly the hold", LevelHold, 25, 0},
		{"hold above the last load", LevelHold, 30, 1},
		{"block refuses it at any load", LevelBlock, 20, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f.Constraints = []Constraint{knee(c.level)}
			e := workout.PlanExercise{PatternID: "seated_calf_raise", TargetWeightKg: kgp(c.load), Implement: "plate_loaded"}
			if got := count(Plan(slot(7, e), 7, f), "constraint"); got != c.want {
				t.Errorf("%s at %v: %d findings, want %d", c.level, c.load, got, c.want)
			}
		})
	}
}

func TestRuleFoursCeilingIsNotAlsoReportedAsAConstraint(t *testing.T) {
	f := constrained()
	f.Constraints = []Constraint{knee(LevelHold)}
	e := workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(85), Implement: "plate_loaded"}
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
	day := func(n int, load float64) workout.PlanDay {
		return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{{
			PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "8-10",
			TargetWeightKg: kgp(load), Implement: "pin_stack",
		}}}
	}
	for _, c := range []struct {
		name string
		days []workout.PlanDay
		want int
	}{
		{"a load rising from day 1 to day 2", []workout.PlanDay{day(1, 30), day(2, 35)}, 1},
		// Held across the week is the usual shape: hip_abduction on days 3 and 6 at
		// 45 both times.
		{"the same load twice", []workout.PlanDay{day(1, 30), day(2, 30)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := workout.Plan{Week: 7, Days: c.days}
			if got := count(Plan(p, 7, f), "mid-week-rise"); got != c.want {
				t.Errorf("%d mid-week-rise findings, want %d", got, c.want)
			}
		})
	}
	// Reported on the later day whichever order the reply lists them in.
	backwards := workout.Plan{Week: 7, Days: []workout.PlanDay{day(2, 35), day(1, 30)}}
	fs := Plan(backwards, 7, f)
	if got := count(fs, "mid-week-rise"); got != 1 {
		t.Errorf("days listed out of order: %d findings, want 1: %v", got, fs)
	}
	if len(fs) > 0 && fs[0].Where != "day 2 slot 1" {
		t.Errorf("reported at %q, want the later day, %q", fs[0].Where, "day 2 slot 1")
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
	absent := workout.Plan{Week: 7, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{{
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
	f.LastCarried = nil
	cases := []struct {
		name      string
		pattern   string
		last      Carried // what the movement was last carried at
		load      float64
		implement string
		want      int
	}{
		{"pin stack 25 -> 30, one step (+20%)", "lat_pulldown", Carried{LoadKg: 25, Implement: "pin_stack"}, 30, "pin_stack", 0},
		{"pin stack 25 -> 35, two steps", "lat_pulldown", Carried{LoadKg: 25, Implement: "pin_stack"}, 35, "pin_stack", 1},
		{"calf raise 20 -> 25, one step (+25%)", "seated_calf_raise", Carried{LoadKg: 20, Implement: "plate_loaded"}, 25, "plate_loaded", 0},
		{"leg press 70 -> 80, two steps", "leg_press", Carried{LoadKg: 70, Implement: "plate_loaded"}, 80, "plate_loaded", 1},
		{"dumbbell 5 -> 7.5, one step (+50%)", "hammer_curl", Carried{LoadKg: 5, Implement: "dumbbell"}, 7.5, "dumbbell", 0},
		{"dumbbell 5 -> 10, two steps", "hammer_curl", Carried{LoadKg: 5, Implement: "dumbbell"}, 10, "dumbbell", 1},
		{"held", "lat_pulldown", Carried{LoadKg: 25, Implement: "pin_stack"}, 25, "pin_stack", 0},
		{"reduced", "lat_pulldown", Carried{LoadKg: 25, Implement: "pin_stack"}, 20, "pin_stack", 0},
		// The odd 3kg pair is a real rung, so 2.5 -> 5 passes it and is two steps.
		{"dumbbell 2.5 -> 5 across the 3kg pair", "hammer_curl", Carried{LoadKg: 2.5, Implement: "dumbbell"}, 5, "dumbbell", 1},
		// Above the top rung the ladder continues in beyondStep: 20 -> 25 is one.
		{"dumbbell 20 -> 25, beyond the listed rungs", "hammer_curl", Carried{LoadKg: 20, Implement: "dumbbell"}, 25, "dumbbell", 0},
		// A movement with more than one ladder, where the two sides disagree: not
		// comparable, so skipped rather than reported as a +167% rise. This is the
		// overhead_triceps_extension case.
		{"across two implements", "incline_chest_press", Carried{LoadKg: 7.5, Implement: "dumbbell"}, 30, "pin_stack", 0},
		// Same movement, history's ladder unrecorded: still not comparable.
		{"multi-ladder movement, history ladder unknown", "incline_chest_press", Carried{LoadKg: 7.5}, 30, "pin_stack", 0},
		// But a movement this gym loads ONE way is unambiguous even with nothing
		// recorded -- otherwise the check would be off on most logged rows.
		{"single-ladder movement, history ladder unknown", "lat_pulldown", Carried{LoadKg: 30}, 40, "pin_stack", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f.LastCarried = map[string]Carried{c.pattern: c.last}
			e := workout.PlanExercise{PatternID: c.pattern, TargetWeightKg: kgp(c.load), Implement: c.implement}
			if got := count(Plan(slot(7, e), 7, f), "step-size"); got != c.want {
				t.Errorf("%d step-size findings, want %d", got, c.want)
			}
		})
	}
}

func TestTheAssistStackRunsTheOtherWay(t *testing.T) {
	// The assist stack is a counterweight, so a bigger number is a SMALLER load.
	// A comparison that ignores that is backwards on it, and history alone would
	// not catch the regression.
	hold := []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}
	// `light` asks for an easier session, which on this machine means MORE
	// assistance. Getting this backwards would have made a pain issue demand
	// the movement get harder.
	light := []Constraint{{
		ID: "shoulder", Level: LevelLight, FromWeek: 6,
		Movements: map[string]bool{"assisted_pullup": true},
	}}
	for _, c := range []struct {
		name       string
		cs         []Constraint
		bodyweight float64
		assist     float64
		check      string
		want       int
	}{
		// MORE assist is less work. The step limit must not fire.
		{"35kg assist (easier than 30)", nil, 90, 35, "step-size", 0},
		// LESS assist is more work, counted down the stack: 30 -> 20 is two steps.
		{"20kg assist (two steps harder)", nil, 90, 20, "step-size", 1},
		// And 30 -> 25 is one.
		{"25kg assist (one step harder)", nil, 90, 25, "step-size", 0},
		// A hold holds the real load, so it is LESS assist that breaks it.
		{"less assist under a hold", hold, 90, 20, "constraint", 1},
		{"more assist under a hold", hold, 90, 35, "constraint", 0},
		{"more assist under `light`", light, 90, 35, "constraint", 0},
		{"less assist under `light`", light, 90, 20, "constraint", 1},
		// Steps are counted on the stack itself, so no bodyweight is needed.
		{"no bodyweight known", nil, 0, 20, "step-size", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := gym()
			f.HeldAt = nil
			f.BodyweightKg = c.bodyweight
			f.MaxSteps = 1
			f.Movements["assisted_pullup"] = true
			f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
			f.Implements["assist_stack"] = workout.Implement{
				Rungs: []float64{5}, BeyondStep: 5, Inverted: true,
			}
			// 30kg of assist at 90kg bodyweight is 60kg of real load.
			f.LastCarried = map[string]Carried{"assisted_pullup": {LoadKg: 30, Implement: "assist_stack"}}
			f.Constraints = c.cs
			p := slot(7, workout.PlanExercise{
				PatternID: "assisted_pullup", TargetWeightKg: kgp(c.assist), Implement: "assist_stack",
			})
			if got := count(Plan(p, 7, f), c.check); got != c.want {
				t.Errorf("%d %s findings, want %d", got, c.check, c.want)
			}
		})
	}
}

func TestAMidWeekRiseOnTheAssistStackIsLessAssistNotMore(t *testing.T) {
	f := gym()
	f.HeldAt, f.BodyweightKg = nil, 90
	f.Movements["assisted_pullup"] = true
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}

	day := func(n int, assist float64) workout.PlanDay {
		return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{{
			PatternID: "assisted_pullup", TargetSets: 3, TargetReps: "8-10",
			TargetWeightKg: kgp(assist), Implement: "assist_stack",
		}}}
	}
	for _, c := range []struct {
		name string
		days []workout.PlanDay
		want int
	}{
		{"assist cut 30 -> 20 inside the week", []workout.PlanDay{day(2, 30), day(5, 20)}, 1},
		{"assist raised 30 -> 35 inside the week", []workout.PlanDay{day(2, 30), day(5, 35)}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := workout.Plan{Week: 7, Days: c.days}
			if got := count(Plan(p, 7, f), "mid-week-rise"); got != c.want {
				t.Errorf("%d mid-week-rise findings, want %d", got, c.want)
			}
		})
	}
}

func TestALoadDoesNotDropForNoReason(t *testing.T) {
	// The other checks guard the upward direction, so a week that quietly
	// walked loads DOWN would pass clean: hip_abduction 40 -> 35 on both leg
	// days with nothing in the history asking for it is rule 1's ratchet.
	last := Carried{LoadKg: 30, Implement: "pin_stack"}
	pain, hard, incomplete := last, last, last
	pain.Pain = true
	hard.Difficulty = "hard"
	// A hammer_curl at 7.5kg, 10/4, "couldn't complete" -- which the difficulty
	// channel cannot hold, so it arrives with no difficulty at all.
	incomplete.Incomplete = true
	hardTwice, incompleteTwice, hardThenIncomplete := hard, incomplete, hard
	hardTwice.PrevUnderperformed = true
	incompleteTwice.PrevUnderperformed = true
	hardThenIncomplete.PrevUnderperformed = true
	hardThenIncomplete.Incomplete = true
	painNow, painBefore := hardTwice, hardTwice
	painNow.Pain = true                   // hard twice, but the last had pain
	painBefore.PrevUnderperformed = false // pain before: it was not an underperformance
	// Out for pain: it hurt at 30 and was last fine at 20.
	returning := pain
	returning.ReturnKg = 20
	light := []Constraint{{
		ID: "knee", Level: LevelLight, FromWeek: 6,
		Movements: map[string]bool{"lat_pulldown": true},
	}}
	for _, c := range []struct {
		name string
		last Carried
		cs   []Constraint
		load float64
		want int
	}{
		{"an unexplained drop", last, nil, 25, 1},
		// What justifies a drop: two bad sessions in a row without pain, one
		// step; or a `light` constraint. One bad session or pain holds.
		{"a drop after pain", pain, nil, 25, 1},
		{"a drop after a hard session", hard, nil, 25, 1},
		{"a drop after a session that could not be completed", incomplete, nil, 25, 1},
		{"a drop after hard twice, one step", hardTwice, nil, 25, 0},
		{"a drop after incomplete twice, one step", incompleteTwice, nil, 25, 0},
		{"a drop after hard then incomplete, one step", hardThenIncomplete, nil, 25, 0},
		{"a drop after hard twice, two steps", hardTwice, nil, 20, 1},
		{"a drop after hard twice and pain on the last", painNow, nil, 25, 1},
		{"a drop after pain and then hard", painBefore, nil, 25, 1},
		{"a drop a `light` constraint asked for", last, light, 25, 0},
		// Back from pain at its last load without pain, though the one that hurt was heavier.
		{"a return at the last load without pain", returning, nil, 20, 0},
		{"a return under the last load without pain", returning, nil, 15, 1},
		// Holding is not dropping.
		{"holding the load", last, nil, 30, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := gym()
			f.HeldAt, f.MaxSteps = nil, 1
			f.LastCarried = map[string]Carried{"lat_pulldown": c.last}
			f.Constraints = c.cs
			e := workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(c.load), Implement: "pin_stack"}
			if got := count(Plan(slot(7, e), 7, f), "reduction"); got != c.want {
				t.Errorf("%d reduction findings, want %d", got, c.want)
			}
		})
	}
}

// A lighter week lowers loads on purpose, so a drop needs no other reason; the
// same drop in a normal week is the ratchet.
func TestALighterWeekMayLowerALoad(t *testing.T) {
	down := slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(25), Implement: "pin_stack"})
	for _, c := range []struct {
		name string
		ease bool
		want int
	}{
		{"a drop in a normal week", false, 1},
		{"a drop in a lighter week", true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := gym()
			f.HeldAt = nil
			f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
			f.Lighter = c.ease
			if got := count(Plan(down, 7, f), "reduction"); got != c.want {
				t.Errorf("%d reduction findings, want %d", got, c.want)
			}
		})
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
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}

	at := func(assist float64) workout.Plan {
		return slot(7, workout.PlanExercise{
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
				t.Errorf("%vkg of assist at 90kg, never logged: want %q in %q", a, "or more, and below", x.Message)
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
			t.Errorf("100kg of assist with history: want no %q in %q", "or more", x.Message)
		}
	}
	// A normal ladder is never touched by this check.
	f.LastCarried = nil
	f.Movements["leg_press"] = true
	normal := slot(7, workout.PlanExercise{PatternID: "leg_press", TargetWeightKg: kgp(80), Implement: "plate_loaded"})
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
	e := workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"}
	if got := count(Plan(slot(4, e), 4, f), "step-size"); got != 0 {
		t.Errorf("one step above the week's top: %d step-size findings, want 0", got)
	}
	e.TargetWeightKg = kgp(40)
	if got := count(Plan(slot(4, e), 4, f), "step-size"); got != 1 {
		t.Errorf("two steps above the week's top: %d step-size findings, want 1", got)
	}

	// A Smith squat logged on an implement the library no longer allows for
	// it: the number's basis is unknown, so nothing is compared.
	f.Movements["smith_machine_squat"] = true
	f.MovementImplements["smith_machine_squat"] = []string{"smith_bar"}
	f.Implements["smith_bar"] = workout.Implement{Rungs: []float64{0, 5}, BeyondStep: 5}
	f.LastCarried = map[string]Carried{"smith_machine_squat": {LoadKg: 5, Outgrown: true}}
	sq := workout.PlanExercise{PatternID: "smith_machine_squat", TargetWeightKg: kgp(25), Implement: "smith_bar"}
	if got := count(Plan(slot(4, sq), 4, f), "step-size"); got != 0 {
		t.Errorf("history on an outgrown implement: %d step-size findings, want 0", got)
	}

	// Triceps pushdown: held at 30 on day 1, a lighter second slot on
	// day 4. The movement did not come down.
	f.Movements["triceps_pushdown"] = true
	f.MovementImplements["triceps_pushdown"] = []string{"pin_stack"}
	f.LastCarried = map[string]Carried{"triceps_pushdown": {LoadKg: 30}}
	push := func(w float64) workout.PlanExercise {
		return workout.PlanExercise{PatternID: "triceps_pushdown", TargetWeightKg: kgp(w), Implement: "pin_stack",
			TargetSets: 3, TargetReps: "10-12"}
	}
	week := workout.Plan{Week: 5, Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{push(30)}},
		{DayNumber: 4, Exercises: []workout.PlanExercise{push(25)}},
	}}
	if got := count(Plan(week, 5, f), "reduction"); got != 0 {
		t.Errorf("a lighter second slot beside a held one: %d reduction findings, want 0", got)
	}
	week.Days[0].Exercises[0] = push(25)
	if got := count(Plan(week, 5, f), "reduction"); got != 2 {
		t.Errorf("both slots lighter: %d reduction findings, want 2", got)
	}
}

func TestAnAnchorHoldsUntilItHasHadThreeWeeks(t *testing.T) {
	opens := func(ids ...string) workout.Plan {
		var es []workout.PlanExercise
		for _, id := range ids {
			w := 5.0
			if id == "lat_pulldown" {
				w = 30
			}
			es = append(es, workout.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kgp(w), Implement: map[string]string{"lat_pulldown": "pin_stack", "incline_chest_press": "dumbbell"}[id]})
		}
		return workout.Plan{Week: 5, Days: []workout.PlanDay{{DayNumber: 1, Exercises: es}}}
	}
	for _, c := range []struct {
		name     string
		ids      []string
		weeks    int
		excluded map[string]bool
		want     int
	}{
		{"anchor second after two weeks", []string{"lat_pulldown", "incline_chest_press"}, 2, nil, 1},
		{"anchor missing after two weeks", []string{"lat_pulldown"}, 2, nil, 1},
		{"anchor first", []string{"incline_chest_press", "lat_pulldown"}, 2, nil, 0},
		{"three weeks held, free to rotate", []string{"lat_pulldown"}, 3, nil, 0},
		{"an excluded anchor", []string{"lat_pulldown"}, 1, map[string]bool{"incline_chest_press": true}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := gym()
			f.Anchors = map[int]Anchor{1: {ID: "incline_chest_press", Weeks: c.weeks}}
			f.Excluded = c.excluded
			fs := Plan(opens(c.ids...), 5, f)
			if got := count(fs, "anchor"); got != c.want {
				t.Errorf("%d anchor warnings, want %d", got, c.want)
			}
			for _, x := range fs {
				if x.Check == "anchor" && x.Severity != Warn {
					t.Errorf("anchor is judgement and must only warn: got severity %v, want %v in %v", x.Severity, Warn, x)
				}
			}
		})
	}
}

// A refusal names the number that passes: told only that "calf_raise drops
// 15kg -> 0kg" was wrong, the model cannot know what would be accepted.
func TestAReductionNamesTheLoadThatPasses(t *testing.T) {
	f := gym()
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	p := slot(5, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(20), Implement: "pin_stack"})
	var msg string
	for _, x := range Plan(p, 5, f) {
		if x.Check == "reduction" {
			msg = x.Message
		}
	}
	for _, want := range []string{"lat_pulldown drops 30kg -> 20kg with", "Set targetWeightKg to 30kg or more;"} {
		if !strings.Contains(msg, want) {
			t.Errorf("reduction message: want %q in %q", want, msg)
		}
	}
	if strings.Contains(msg, "assist") {
		t.Errorf("a plain implement's refusal talks about assist: %q", msg)
	}
}

// A movement with a loaded and an unloaded implement: a drop to nothing, or onto
// bodyweight, is told which implements carry the load. An ordinary drop keeps
// the plain text.
func TestAReductionToBodyweightNamesTheImplementsThatCarryTheLoad(t *testing.T) {
	const plain = "Set targetWeightKg to %s or more; to ease off"
	f := gym()
	f.Movements["calf_raise"] = true
	f.MovementImplements["calf_raise"] = []string{"bodyweight", "dumbbell", "barbell"}
	f.Movements["plank"] = true
	f.MovementImplements["plank"] = []string{"bodyweight"}
	for _, c := range []struct {
		name, id, lastImpl, implement string
		last, load                    float64
		want                          string
	}{
		{"onto bodyweight", "calf_raise", "bodyweight", "bodyweight", 15, 0,
			"Set targetWeightKg to 15kg or more on dumbbell or barbell; bodyweight alone carries no load; to ease off"},
		{"to zero on a loaded implement", "calf_raise", "dumbbell", "dumbbell", 15, 0,
			"Set targetWeightKg to 15kg or more on dumbbell or barbell; bodyweight alone carries no load; to ease off"},
		{"an ordinary drop", "calf_raise", "dumbbell", "dumbbell", 10, 7.5, fmt.Sprintf(plain, "10kg")},
		{"a drop to bodyweight with a load above zero", "calf_raise", "bodyweight", "bodyweight", 15, 5,
			"Set targetWeightKg to 15kg or more on dumbbell or barbell; bodyweight alone carries no load; to ease off"},
		{"no loaded implement to name", "plank", "bodyweight", "bodyweight", 15, 0, fmt.Sprintf(plain, "15kg")},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.LastCarried = map[string]Carried{c.id: {LoadKg: c.last, Implement: c.lastImpl}}
			p := slot(5, workout.PlanExercise{PatternID: c.id, TargetWeightKg: kgp(c.load), Implement: c.implement})
			var msg string
			for _, x := range Plan(p, 5, f) {
				if x.Check == "reduction" {
					msg = x.Message
				}
			}
			if !strings.Contains(msg, c.want) {
				t.Errorf("reduction message: want %q in %q", c.want, msg)
			}
			if strings.Count(msg, "bodyweight alone") > 1 {
				t.Errorf("the implements are named twice: %q", msg)
			}
		})
	}
}

// On an assist stack the refusal speaks in the numbers written on the machine:
// 40 -> 50 of assist is easier, and the way back is 40 or LESS. Printed as the
// effective loads (50kg -> 40kg at 90kg bodyweight) with "or more", it sends
// the model the wrong way.
func TestAReductionOnAnAssistStackNamesTheMachinesNumbersAndDirection(t *testing.T) {
	f := gym()
	f.HeldAt, f.BodyweightKg = nil, 90
	f.Movements["assisted_pullup"] = true
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	f.LastCarried = map[string]Carried{"assisted_pullup": {LoadKg: 40, Implement: "assist_stack"}}
	p := slot(5, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(50), Implement: "assist_stack"})
	var msg string
	for _, x := range Plan(p, 5, f) {
		if x.Check == "reduction" {
			msg = x.Message
		}
	}
	for _, want := range []string{
		"assisted_pullup goes 40kg -> 50kg of assist, a lighter load, with nothing asking for it: one bad session or pain holds the load",
		"two sessions in a row that were hard or not completed, with no pain, may come down one step.",
		"Set targetWeightKg to 40kg or less (on an assist stack less assist is heavier);",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("reduction message: want %q in %q", want, msg)
		}
	}
	for _, bad := range []string{"or more", "drops", "50kg -> 40kg", "30kg", "60kg"} {
		if strings.Contains(msg, bad) {
			t.Errorf("reduction message carries %q, an effective number or the wrong direction: %q", bad, msg)
		}
	}
}

// Two bad sessions in a row allow one step down on an assist stack too, where
// down is more assist.
func TestAReductionAfterTwoBadSessionsIsOneStepOnAnAssistStack(t *testing.T) {
	f := gym()
	f.HeldAt, f.BodyweightKg, f.MaxSteps = nil, 90, 1
	f.Movements["assisted_pullup"] = true
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	f.LastCarried = map[string]Carried{"assisted_pullup": {
		LoadKg: 40, Implement: "assist_stack", Difficulty: "hard", PrevUnderperformed: true,
	}}
	for _, c := range []struct {
		assist float64
		want   int
	}{{45, 0}, {50, 1}} {
		p := slot(5, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(c.assist), Implement: "assist_stack"})
		if got := count(Plan(p, 5, f), "reduction"); got != c.want {
			t.Errorf("40 -> %v of assist: %d reduction findings, want %d", c.assist, got, c.want)
		}
	}
}

func TestTheFourthNeverDoneMovementOfAWeekIsNamed(t *testing.T) {
	f := gym()
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		f.Movements[id] = true
		f.MovementImplements[id] = []string{"pin_stack"}
	}
	f.Trained = map[string]bool{"lat_pulldown": true}
	ex := func(ids ...string) []workout.PlanExercise {
		var out []workout.PlanExercise
		for _, id := range ids {
			out = append(out, workout.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: "10", TargetWeightKg: kgp(5), Implement: "pin_stack"})
		}
		return out
	}
	week := []workout.PlanDay{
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
	for _, c := range []struct {
		name    string
		trained map[string]bool
	}{{"nil", nil}, {"empty", map[string]bool{}}} {
		t.Run("Trained is "+c.name, func(t *testing.T) {
			f.Trained = c.trained
			for _, x := range Days(week, 5, f) {
				if x.Check == "novelty" {
					t.Errorf("Trained %v, still judged: got %v, want no novelty findings", c.trained, x)
				}
			}
		})
	}
}

func TestRepBottomIsTheFirstNumberOfARange(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want int
		ok   bool
	}{
		{"a range", "8-12", 8, true},
		{"a number", "15", 15, true},
		{"seconds", "30 s", 30, true},
		{"a word", "AMRAP", 0, false},
		{"empty", "", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := RepBottom(c.in); got != c.want || ok != c.ok {
				t.Errorf("RepBottom(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestRepTopIsTheLastNumberOfARange(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want int
		ok   bool
	}{
		{"a range", "8-12", 12, true},
		{"a number", "15", 15, true},
		{"seconds", "30 s", 30, true},
		{"each side", "8 each side", 8, true},
		{"a word", "AMRAP", 0, false},
		{"empty", "", 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, ok := RepTop(c.in); got != c.want || ok != c.ok {
				t.Errorf("RepTop(%q) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}
