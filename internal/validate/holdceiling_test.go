package validate

import (
	"testing"

	"workouter-api/internal/workout"
)

// holdFacts is rear_delt_fly on a pin stack and assisted_pullup on an assist
// stack, each under a hold on everything, with the given carried loads.
func holdFacts(c map[string]Carried) Facts {
	f := gym()
	f.HeldAt = nil
	f.BodyweightKg = 80
	f.Movements["rear_delt_fly"] = true
	f.MovementImplements["rear_delt_fly"] = []string{"pin_stack"}
	f.Movements["hip_abduction"] = true
	f.MovementImplements["hip_abduction"] = []string{"pin_stack"}
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.Constraints = []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}
	f.LastCarried = c
	return f
}

func TestAHoldsCeilingIsTheHeavierOfTheLastTwoWeeks(t *testing.T) {
	for _, c := range []struct {
		name string
		last Carried
		load float64
		want int
	}{
		// 25 then a lighter 20: HoldKg is 25.
		{"back up to the earlier week's load", Carried{LoadKg: 20, HoldKg: 25}, 25, 0},
		{"the last load", Carried{LoadKg: 20, HoldKg: 25}, 20, 0},
		{"past the earlier week's load", Carried{LoadKg: 20, HoldKg: 25}, 30, 1},
		// Two lighter weeks in a row: the ceiling is the lighter one.
		{"two lighter weeks lower it", Carried{LoadKg: 20, HoldKg: 20}, 25, 1},
		// A row built without HoldKg holds at the last load.
		{"no HoldKg is the last load", Carried{LoadKg: 20}, 25, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := holdFacts(map[string]Carried{"rear_delt_fly": c.last})
			p := slot(7, workout.PlanExercise{PatternID: "rear_delt_fly", TargetWeightKg: kgp(c.load), Implement: "pin_stack"})
			fs := Plan(p, 7, f)
			if got := count(fs, "constraint"); got != c.want {
				t.Errorf("%d constraint findings, want %d: %v", got, c.want, fs)
			}
		})
	}
}

func TestTheHoldMessageNamesTheCeiling(t *testing.T) {
	f := holdFacts(map[string]Carried{"rear_delt_fly": {LoadKg: 20, HoldKg: 25}})
	p := slot(7, workout.PlanExercise{PatternID: "rear_delt_fly", TargetWeightKg: kgp(30), Implement: "pin_stack"})
	want := "rear_delt_fly at 30kg is above the 25kg it is held at; hold-all holds it"
	for _, x := range Plan(p, 7, f) {
		if x.Check == "constraint" && x.Message == want {
			return
		}
	}
	t.Errorf("want a constraint finding %q in %v", want, Plan(p, 7, f))
}

// On an assist stack the heavier load is the smaller number, so the ceiling is
// the smaller assist of the two weeks.
func TestAHoldsCeilingOnAnAssistStackIsTheSmallerNumber(t *testing.T) {
	for _, c := range []struct {
		name   string
		assist float64
		want   int
	}{
		{"the ceiling: less assist than last week's 20", 15, 0},
		{"last week's assist", 20, 0},
		{"less assist than the ceiling is a heavier load", 10, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := holdFacts(map[string]Carried{"assisted_pullup": {LoadKg: 20, HoldKg: 15, Implement: "assist_stack"}})
			p := slot(7, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(c.assist), Implement: "assist_stack"})
			if got := count(Plan(p, 7, f), "constraint"); got != c.want {
				t.Errorf("assist %v: %d findings, want %d", c.assist, got, c.want)
			}
		})
	}
}

// Only a hold uses the older week: light still asks for lighter than the last
// load, and rule 4's own ceiling is untouched.
func TestOnlyAHoldReadsTheEarlierWeek(t *testing.T) {
	f := holdFacts(map[string]Carried{"rear_delt_fly": {LoadKg: 20, HoldKg: 25}})
	f.Constraints = []Constraint{{ID: "shoulder", Level: LevelLight, Movements: map[string]bool{"rear_delt_fly": true}, FromWeek: 7}}
	for _, c := range []struct {
		name string
		load float64
		want int
	}{
		{"lighter than the last load", 15, 0},
		{"the last load", 20, 1},
		{"the earlier week's load", 25, 1},
	} {
		t.Run("light, "+c.name, func(t *testing.T) {
			p := slot(7, workout.PlanExercise{PatternID: "rear_delt_fly", TargetWeightKg: kgp(c.load), Implement: "pin_stack"})
			if got := count(Plan(p, 7, f), "constraint"); got != c.want {
				t.Errorf("light at %v: %d findings, want %d", c.load, got, c.want)
			}
		})
	}
	f.Constraints = nil
	f.HeldAt = map[string]Hold{"rear_delt_fly": {LoadKg: 20, SinceWeek: 5}}
	p := slot(7, workout.PlanExercise{PatternID: "rear_delt_fly", TargetWeightKg: kgp(25), Implement: "pin_stack"})
	if got := count(Plan(p, 7, f), "pain-override"); got != 1 {
		t.Errorf("rule 4's ceiling: %d pain-override findings, want 1", got)
	}
}
