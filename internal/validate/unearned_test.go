package validate

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

func unearned(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Check == "unearned" {
			out = append(out, f)
		}
	}
	return out
}

// A step up is judged by rule 3: the reps earn it, unless the last session was
// hard or hurt. The warning says what would pass.
func TestAStepUpWarnsUnlessRule3AllowsIt(t *testing.T) {
	f := gym()
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Movements["assisted_pullup"] = true
	short := Carried{LoadKg: 30, Implement: "pin_stack", Reps: []int{12, 10, 8}, RepTop: 12}
	earned := Carried{LoadKg: 30, Implement: "pin_stack", Reps: []int{12, 12, 12}, RepTop: 12, Earned: true}
	hard := earned
	hard.Difficulty = "hard"
	pain := earned
	pain.Pain = true
	for _, c := range []struct {
		name    string
		id      string
		last    Carried
		load    float64
		implm   string
		ease    bool
		warning string
	}{
		{"short of the top", "lat_pulldown", short, 35, "pin_stack", false,
			"lat_pulldown: 35kg steps up from 30kg, not earned (every set must reach 12; last 12/10/8): hold 30kg unless they asked for heavier"},
		{"earned", "lat_pulldown", earned, 35, "pin_stack", false, ""},
		{"earned but hard", "lat_pulldown", hard, 35, "pin_stack", false,
			"lat_pulldown: 35kg steps up from 30kg, but the last session was hard: hold 30kg unless they asked for heavier"},
		{"earned but pain", "lat_pulldown", pain, 35, "pin_stack", false,
			"lat_pulldown: 35kg steps up from 30kg, but the last session had pain: hold 30kg unless they asked for heavier"},
		{"held", "lat_pulldown", short, 30, "pin_stack", false, ""},
		{"lowered", "lat_pulldown", short, 25, "pin_stack", false, ""},
		{"a lighter week judges no step", "lat_pulldown", short, 35, "pin_stack", true, ""},
		{"no rep target to judge by", "lat_pulldown", Carried{LoadKg: 30, Implement: "pin_stack"}, 35, "pin_stack", false,
			"lat_pulldown: 35kg steps up from 30kg, not earned: hold 30kg unless they asked for heavier"},
		// A step is counted from the week's top, not the last session's load.
		{"the week's top is the base", "lat_pulldown", Carried{LoadKg: 30, TopKg: 35, Implement: "pin_stack"}, 35, "pin_stack", false, ""},
		// Less assist is heavier.
		{"less assist, not earned", "assisted_pullup", Carried{LoadKg: 20, Implement: "assist_stack", Reps: []int{6, 6}, RepTop: 8}, 15, "assist_stack", false,
			"assisted_pullup: assist 15kg steps up from assist 20kg, not earned (every set must reach 8; last 6/6): hold assist 20kg unless they asked for heavier"},
		{"less assist, earned", "assisted_pullup", Carried{LoadKg: 20, Implement: "assist_stack", Earned: true}, 15, "assist_stack", false, ""},
		{"more assist is a hold or lower, not a step", "assisted_pullup", Carried{LoadKg: 20, Implement: "assist_stack"}, 25, "assist_stack", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.Lighter = c.ease
			f.LastCarried = map[string]Carried{c.id: c.last}
			e := workout.PlanExercise{PatternID: c.id, TargetWeightKg: kgp(c.load), Implement: c.implm}
			got := unearned(Plan(slot(7, e), 7, f))
			if c.warning == "" {
				if len(got) != 0 {
					t.Fatalf("want no warning, got %v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Severity != Warn || got[0].Message != c.warning || got[0].Where != "day 1 slot 1" {
				t.Errorf("got %+v, want one warning %q at day 1 slot 1", got, c.warning)
			}
		})
	}
}

// A warning never refuses the plan.
func TestAnUnearnedStepIsNotAnError(t *testing.T) {
	f := gym()
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	e := workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"}
	if n := Errors(Plan(slot(7, e), 7, f)); n != 0 {
		t.Errorf("%d errors for one unearned step, want 0", n)
	}
}

// The way back under a hold, and a load some constraint limits, are not steps
// the reps are asked to earn: the step is allowed, or refused by its own check.
func TestAStepTheHoldAllowsIsNotJudgedByTheReps(t *testing.T) {
	f := gym()
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, HoldKg: 40, Implement: "pin_stack"}}
	f.Constraints = []Constraint{{ID: "ask", Level: LevelHold, Movements: map[string]bool{"lat_pulldown": true}, FromWeek: 7}}
	e := workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"}
	if got := unearned(Plan(slot(7, e), 7, f)); len(got) != 0 {
		t.Errorf("a step back toward the hold's ceiling warned: %v", got)
	}
	f.Constraints = []Constraint{{ID: "ask", Level: LevelLight, Movements: map[string]bool{"lat_pulldown": true}, FromWeek: 7}}
	e.TargetWeightKg = kgp(35)
	got := Plan(slot(7, e), 7, f)
	if n := len(unearned(got)); n != 0 {
		t.Errorf("a load a light ask limits warned as unearned: %v", got)
	}
	if !strings.Contains(strings.Join(messages(got), "\n"), "light") {
		t.Errorf("the light ask no longer refuses the step: %v", got)
	}
}

func messages(fs []Finding) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Message)
	}
	return out
}
