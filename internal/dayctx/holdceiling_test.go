package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func TestLastCarriedReadsTheHoldCeilingAndTheFewestReps(t *testing.T) {
	c := agentFixture()
	c.gym.Implements["assist_stack"] = model.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	c.gym.Movements["assisted_pullup"] = []string{"assist_stack"}
	row := func(week int, load float64, impl string, reps ...int) store.Digest {
		d := store.Digest{Week: week, CarriedLoadKg: &load, Reps: reps, Exposures: 1}
		if impl != "" {
			d.Implement = &impl
		}
		return d
	}
	// asked is a row lifted under what its plan prescribed.
	asked := func(d store.Digest, prescribed float64) store.Digest {
		d.PrescribedWeightKg = &prescribed
		return d
	}
	unloaded := store.Digest{Week: 3, Exposures: 1}
	c.hist = map[string][]store.Digest{
		"lat_pulldown":       {row(3, 25, "", 10, 10, 10), asked(row(4, 20, "", 12, 10, 12, 0), 25)},
		"leg_press":          {row(2, 25, "", 10), asked(row(3, 20, "", 10), 25), asked(row(4, 20, "", 10), 25)},
		"lateral_raise":      {row(3, 10, "dumbbell", 10), asked(row(4, 5, "pin_stack", 10), 10)},
		"dumbbell_fly":       {row(3, 10, "", 10), asked(row(4, 5, "dumbbell", 10), 10)},
		"seated_chest_press": {row(2, 30, "", 10), unloaded, asked(row(4, 25, "", 10), 30)},
		"assisted_pullup":    {row(3, 15, "assist_stack", 8), asked(row(4, 20, "assist_stack", 8), 15)},
		"chin_up":            {row(4, 20, "assist_stack", 8)},
		"hammer_curl":        {row(3, 7.5, "", 10), row(4, 5, "", 10)},
		"pec_deck_fly":       {row(3, 25, "", 10), asked(row(4, 20, "", 10), 20)},
		"face_pull":          {row(3, 25, "", 10), asked(row(4, 20, "", 10), 15)},
	}
	c.gym.Movements["chin_up"] = []string{"assist_stack"}
	got := c.lastCarried()
	for _, w := range []struct {
		id     string
		last   float64
		hold   float64
		fewest int
	}{
		{"lat_pulldown", 20, 25, 10},       // lifted under its plan for one week: the earlier one is the ceiling; zero reps ignored
		{"leg_press", 20, 20, 10},          // two lighter weeks in a row: the lighter is the ceiling
		{"lateral_raise", 5, 5, 10},        // the older row was on another implement
		{"dumbbell_fly", 5, 5, 10},         // the older row named none, the latest names one: not the same
		{"seated_chest_press", 25, 30, 10}, // a row with no load is passed over
		{"assisted_pullup", 20, 15, 8},     // on an assist stack the heavier load is the smaller number
		{"chin_up", 20, 20, 8},             // one row is its own ceiling
		{"hammer_curl", 5, 5, 10},          // no prescription recorded: the last week is the ceiling
		{"pec_deck_fly", 20, 20, 10},       // the plan itself lowered it: a floor, not a bad day
		{"face_pull", 20, 20, 10},          // lifted heavier than asked: nothing to fall back to
	} {
		t.Run(w.id, func(t *testing.T) {
			g := got[w.id]
			if g.LoadKg != w.last || g.HoldKg != w.hold || g.FewestReps != w.fewest {
				t.Errorf("got last %v, hold %v, fewest %d; want %v, %v, %d", g.LoadKg, g.HoldKg, g.FewestReps, w.last, w.hold, w.fewest)
			}
		})
	}
}

// A hold may return to the earlier week's load, and the LOADS line says so
// without calling the return earned.
func TestLoadsLineOffersTheHeavierEarlierWeekUnderAHold(t *testing.T) {
	c := agentFixture()
	kg := func(x float64) *float64 { return &x }
	top := "8-10"
	row := func(week int, load float64) store.Digest {
		return store.Digest{Week: week, CarriedLoadKg: kg(load), Reps: []int{10, 10, 10}, PrescribedReps: &top, Exposures: 1}
	}
	under := row(4, 20)
	under.PrescribedWeightKg = kg(25)
	c.hist = map[string][]store.Digest{
		"seated_chest_press": {row(3, 25), under}, // lifted under its plan for one week
		"dumbbell_fly":       {row(3, 30), row(4, 30)},
	}
	c.holds = []hold{{ID: "all", Week: 5, Level: "hold", Scope: "everything"}}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := got[strings.Index(got, "LOADS:"):]
	line = line[:strings.Index(line, "\n")] + ","
	if !strings.Contains(line, "seated_chest_press 20 or 25 held,") {
		t.Errorf("LOADS line does not offer the earlier week's load: want %q in:\n%s", "seated_chest_press 20 or 25 held,", line)
	}
	if !strings.Contains(line, "dumbbell_fly 30,") {
		t.Errorf("a held movement with no heavier week is offered more than its load: want %q in:\n%s", "dumbbell_fly 30,", line)
	}
	if strings.Contains(line, "20 or 25 earned") {
		t.Errorf("the return to the earlier load is marked earned: want no %q in:\n%s", "20 or 25 earned", line)
	}
	// Read to the letter, an allowed step is not taken: the yardstick holds.
	if h, _ := c.Hint("seated_chest_press"); h.Earned || h.Literal() != 20 {
		t.Errorf("Hint(seated_chest_press) = earned %v literal %v, want false and 20", h.Earned, h.Literal())
	}
	const floor = "At a load held or lower, a rep range's top is at least the fewest reps done last time."
	if !strings.Contains(line, floor) {
		t.Errorf("LOADS line does not state the rep floor: want %q in:\n%s", floor, line)
	}
}
