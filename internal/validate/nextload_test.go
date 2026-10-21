package validate

import (
	"testing"

	"workouter-api/internal/model"
)

// The loads NextLoad states must be ones the checks pass: on a rung, one step,
// and a floor only where the reduction check would refuse below it.
func TestNextLoadIsWhatTheChecksPass(t *testing.T) {
	f := gym()
	f.Implements["assist_stack"] = model.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.LastCarried = map[string]Carried{
		"lat_pulldown":        {LoadKg: 30, TopKg: 35},
		"incline_chest_press": {LoadKg: 7.5},
		"assisted_pullup":     {LoadKg: 20, Difficulty: "hard"},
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
		{"assisted_pullup", 15, "assist_stack", false}, // backwards, and hard may go lower
		{"leg_press", 0, "plate_loaded", true},         // rule 4 holds it: no step
	} {
		lc, ok := NextLoad(c.id, 6, f)
		if !ok || lc.Up != c.up || lc.Implement != c.implement || lc.Floor != c.floor {
			t.Errorf("%s: got %+v ok=%v, want up %v on %s floor %v", c.id, lc, ok, c.up, c.implement, c.floor)
		}
		if lc.Up > 0 {
			if _, on := rungOK(lc.Up, model.PlanExercise{PatternID: c.id, Implement: lc.Implement}, f); !on {
				t.Errorf("%s: %v is off the ladder", c.id, lc.Up)
			}
		}
	}

	f.Constraints = []Constraint{{ID: "knee", Level: LevelLight, Movements: map[string]bool{"lat_pulldown": true}}}
	if lc, _ := NextLoad("lat_pulldown", 6, f); lc.Up != 0 || lc.Floor {
		t.Errorf("light: %+v, want no step and no floor", lc)
	}
	f.Constraints[0].Level = LevelBlock
	if _, ok := NextLoad("lat_pulldown", 6, f); ok {
		t.Error("a blocked movement has load choices")
	}
	if _, ok := NextLoad("never_done", 6, f); ok {
		t.Error("a movement with no history has load choices")
	}
}

// A lighter week takes the rung below the last load: down a ladder, past its
// top in BeyondStep, up an assist stack, and nothing below the lowest rung.
func TestRungBelow(t *testing.T) {
	db := model.Implement{Rungs: []float64{2.5, 3, 5, 7.5}, BeyondStep: 5}
	assist := model.Implement{Rungs: []float64{5, 10, 15, 20}, Inverted: true}
	// The real stacks: one rung, then a step.
	pin := model.Implement{Rungs: []float64{5}, BeyondStep: 5}
	stack := model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	for _, c := range []struct {
		w    float64
		im   model.Implement
		want float64
	}{
		{5, db, 3},
		{3, db, 2.5},
		{2.5, db, 0},     // the lightest rung has none below
		{7.5, db, 5},     // the top rung
		{17.5, db, 12.5}, // past the top, one BeyondStep down
		{12.5, db, 7.5},  // one step past the top comes back to it
		{10, assist, 15}, // more assist is lighter
		{20, assist, 0},  // the most assist there is
		{25, pin, 20},
		{10, pin, 5},
		{5, pin, 0},
		{60, stack, 65},
		{5, stack, 10},
	} {
		if got := rungBelow(c.w, c.im); got != c.want {
			t.Errorf("rungBelow(%v, inverted=%v) = %v, want %v", c.w, c.im.Inverted, got, c.want)
		}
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
		lc, ok := NextLoad(c.id, 7, f)
		if !ok || lc.Up != c.up || lc.HoldBack != c.holdBack {
			t.Errorf("%s: got %+v ok=%v, want up %v holdBack %v", c.id, lc, ok, c.up, c.holdBack)
		}
	}

	f.Constraints = []Constraint{{ID: "shoulder", Level: LevelLight, Movements: map[string]bool{"rear_delt_fly": true}, FromWeek: 7}}
	if lc, _ := NextLoad("rear_delt_fly", 7, f); lc.Up != 0 || lc.HoldBack {
		t.Errorf("light: %+v, want no step", lc)
	}
	f.Constraints = []Constraint{
		{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7},
		{ID: "shoulder", Level: LevelLight, Movements: map[string]bool{"rear_delt_fly": true}, FromWeek: 7},
	}
	if lc, _ := NextLoad("rear_delt_fly", 7, f); lc.Up != 0 || lc.HoldBack {
		t.Errorf("hold and light: %+v, want no step", lc)
	}
	f.Constraints = []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}
	f.HeldAt = map[string]Hold{"rear_delt_fly": {LoadKg: 20, SinceWeek: 5}}
	if lc, _ := NextLoad("rear_delt_fly", 7, f); lc.Up != 0 || lc.HoldBack {
		t.Errorf("rule 4's ceiling: %+v, want no step", lc)
	}
}
