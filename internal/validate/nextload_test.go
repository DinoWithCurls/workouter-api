package validate

import (
	"testing"

	"workouter-api/internal/workout"
)

// The loads NextLoad states must be ones the checks pass: on a rung, one step,
// and a floor only where the reduction check would refuse below it.
func TestNextLoadIsWhatTheChecksPass(t *testing.T) {
	f := gym()
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.LastCarried = map[string]Carried{
		"lat_pulldown":        {LoadKg: 30, TopKg: 35},
		"incline_chest_press": {LoadKg: 7.5},
		"assisted_pullup":     {LoadKg: 20, Difficulty: "hard", PrevUnderperformed: true},
		"leg_press":           {LoadKg: 80},
	}
	for _, c := range []struct {
		id        string
		up        float64
		implement string
		floor     bool
	}{
		{"lat_pulldown", 40, "pin_stack", true},        // a step is counted from the week's top
		{"incline_chest_press", 10, "dumbbell", true},  // unrecorded: the first implement
		{"assisted_pullup", 15, "assist_stack", false}, // backwards, and two hard in a row may go lower
		{"leg_press", 0, "plate_loaded", true},         // rule 4 holds it: no step
	} {
		t.Run(c.id, func(t *testing.T) {
			lc, ok := NextLoad(c.id, 6, f)
			if !ok || lc.Up != c.up || lc.Implement != c.implement || lc.Floor != c.floor {
				t.Errorf("got %+v ok=%v, want up %v on %s floor %v", lc, ok, c.up, c.implement, c.floor)
			}
			if lc.Up > 0 {
				if _, on := rungOK(lc.Up, workout.PlanExercise{PatternID: c.id, Implement: lc.Implement}, f); !on {
					t.Errorf("%v is off the ladder: want %s on a rung of %s", lc.Up, c.id, lc.Implement)
				}
			}
		})
	}

	f.Constraints = []Constraint{{ID: "knee", Level: LevelLight, Movements: map[string]bool{"lat_pulldown": true}}}
	if lc, _ := NextLoad("lat_pulldown", 6, f); lc.Up != 0 || lc.Floor {
		t.Errorf("light: %+v, want no step and no floor", lc)
	}
	// One bad session, or pain, keeps the floor; two in a row without pain lifts it.
	for _, c := range []struct {
		name  string
		carry Carried
		floor bool
	}{
		{"one hard", Carried{LoadKg: 30, Difficulty: "hard"}, true},
		{"one incomplete", Carried{LoadKg: 30, Incomplete: true}, true},
		{"one pain", Carried{LoadKg: 30, Pain: true}, true},
		{"hard then clean", Carried{LoadKg: 30, PrevUnderperformed: true}, true},
		{"hard twice", Carried{LoadKg: 30, Difficulty: "hard", PrevUnderperformed: true}, false},
		{"incomplete twice", Carried{LoadKg: 30, Incomplete: true, PrevUnderperformed: true}, false},
		{"hard, then pain", Carried{LoadKg: 30, Difficulty: "hard", Pain: true, PrevUnderperformed: true}, true},
	} {
		g := gym()
		g.LastCarried = map[string]Carried{"lat_pulldown": c.carry}
		if lc, _ := NextLoad("lat_pulldown", 6, g); lc.Floor != c.floor {
			t.Errorf("%s: floor %v, want %v", c.name, lc.Floor, c.floor)
		}
	}
	f.Constraints[0].Level = LevelBlock
	if _, ok := NextLoad("lat_pulldown", 6, f); ok {
		t.Error("a blocked movement has load choices: got ok=true, want false")
	}
	if _, ok := NextLoad("never_done", 6, f); ok {
		t.Error("a movement with no history has load choices: got ok=true, want false")
	}
}

// Under a hold, the load an earlier, heavier week carried is still allowed: it
// is offered as Up, marked so it is never read as earned. A light constraint,
// or an even history, offers nothing.
func TestNextLoadUnderAHoldOffersTheHeavierEarlierWeek(t *testing.T) {
	f := holdFacts(map[string]Carried{
		"rear_delt_fly":   {LoadKg: 20, HoldKg: 25},
		"lat_pulldown":    {LoadKg: 30, HoldKg: 30},
		"assisted_pullup": {LoadKg: 20, HoldKg: 15, Implement: "assist_stack"},
		"hip_abduction":   {LoadKg: 25, HoldKg: 40},
	})
	for _, c := range []struct {
		id       string
		up       float64
		holdBack bool
	}{
		{"rear_delt_fly", 25, true},
		{"lat_pulldown", 0, false},    // the last week was the heaviest: no step under a hold
		{"assisted_pullup", 15, true}, // less assist is the heavier load
		{"hip_abduction", 30, true},   // three rungs back: one step toward it
	} {
		t.Run(c.id, func(t *testing.T) {
			lc, ok := NextLoad(c.id, 7, f)
			if !ok || lc.Up != c.up || lc.HoldBack != c.holdBack {
				t.Errorf("got %+v ok=%v, want up %v holdBack %v", lc, ok, c.up, c.holdBack)
			}
		})
	}

	holdAll := Constraint{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}
	light := Constraint{ID: "shoulder", Level: LevelLight, Movements: map[string]bool{"rear_delt_fly": true}, FromWeek: 7}
	for _, c := range []struct {
		name   string
		cs     []Constraint
		heldAt map[string]Hold
	}{
		{"light", []Constraint{light}, nil},
		{"hold and light", []Constraint{holdAll, light}, nil},
		{"rule 4's ceiling", []Constraint{holdAll}, map[string]Hold{"rear_delt_fly": {LoadKg: 20, SinceWeek: 5}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.Constraints = c.cs
			f.HeldAt = c.heldAt
			if lc, _ := NextLoad("rear_delt_fly", 7, f); lc.Up != 0 || lc.HoldBack {
				t.Errorf("got %+v, want no step", lc)
			}
		})
	}
}
