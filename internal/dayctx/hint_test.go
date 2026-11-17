package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func hintFixture() *Context {
	c := agentFixture()
	kg := func(x float64) *float64 { return &x }
	target := func(s string) *string { return &s }
	day := 1
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "pec_deck_fly", Muscle: "chest"})
	c.gym.Movements["pec_deck_fly"] = []string{"pin_stack"}
	c.hist = map[string][]store.Digest{
		// At the top of its range: the step is earned.
		"seated_chest_press": {{Week: 4, Day: &day, CarriedLoadKg: kg(20), Reps: []int{10, 10, 10}, PrescribedReps: target("8-10"), Exposures: 1}},
		// Short of the top, and hard two weeks in a row: a step is on offer, not earned, and a drop is allowed.
		"pec_deck_fly": {{Week: 3, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}, {Week: 4, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}},
	}
	return c
}

func TestHintIsTheLoadsLineForAMovement(t *testing.T) {
	for _, c := range []struct {
		name       string
		ease       bool
		id         string
		last, up   float64
		earned     bool
		literal    float64
		floor      bool
		wantInLine string
	}{
		{"earned step", false, "seated_chest_press", 20, 25, true, 25, true, "seated_chest_press 20 or 25 earned"},
		{"step on offer but not earned", false, "pec_deck_fly", 25, 30, false, 25, false, "pec_deck_fly 25 or 30 (may go lower)"},
		// Up is still worked out on a lighter week; the line leaves it out and Literal ignores it.
		{"lighter week: the rung below, no step", true, "seated_chest_press", 20, 25, false, 15, true, "seated_chest_press 20→15"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := hintFixture()
			if c.ease {
				ctx.SetPhase("ease")
			}
			h, ok := ctx.Hint(c.id)
			if !ok {
				t.Fatalf("Hint(%q) has no entry, want one", c.id)
			}
			if h.Last != c.last || h.Up != c.up || h.Earned != c.earned || h.Literal() != c.literal || h.Floor != c.floor {
				t.Errorf("Hint(%q) = last %v up %v earned %v literal %v floor %v, want %v %v %v %v %v",
					c.id, h.Last, h.Up, h.Earned, h.Literal(), h.Floor, c.last, c.up, c.earned, c.literal, c.floor)
			}
			// The line is built from the same hint: it must say what Hint says.
			got, err := ctx.DayContext(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if line := loadsLine(got) + ","; !strings.Contains(line, c.wantInLine) {
				t.Errorf("LOADS line: want %q in:\n%s", c.wantInLine, line)
			}
		})
	}
}

func TestHintHasNoEntryWhereTheLoadsLineHasNone(t *testing.T) {
	c := hintFixture()
	kg := func(x float64) *float64 { return &x }
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, Reps: []int{12}}} // trained, but no load carried
	c.hist["dumbbell_fly"] = []store.Digest{{Week: 4, CarriedLoadKg: kg(0), Reps: []int{12}}}
	c.excluded = map[string]bool{"pec_deck_fly": true}
	for _, id := range []string{"pec_deck_fly", "lateral_raise", "dumbbell_fly", "never_trained", "no_such_movement"} {
		t.Run(id, func(t *testing.T) {
			if h, ok := c.Hint(id); ok {
				t.Errorf("Hint(%q) = %+v, want no entry", id, h)
			}
		})
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"pec_deck_fly", "lateral_raise", "dumbbell_fly"} {
		if strings.Contains(loadsLine(got), id+" ") {
			t.Errorf("LOADS line has %q, which Hint refuses:\n%s", id, loadsLine(got))
		}
	}
}

// "(may go lower)" and the gate's floor follow the last two sessions: only two
// in a row that were hard or not completed, with no pain, lift the floor.
func TestLowerLoadIsOfferedAfterTwoBadSessionsInARow(t *testing.T) {
	kg := func(x float64) *float64 { return &x }
	hard := func(s string) *string { return &s }
	day := 1
	row := func(week int, mod func(*store.Digest)) store.Digest {
		d := store.Digest{Week: week, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: hard("8-10"), Exposures: 1}
		mod(&d)
		return d
	}
	clean := func(*store.Digest) {}
	hardRow := func(d *store.Digest) { d.Difficulty = hard("hard") }
	incomplete := func(d *store.Digest) { d.Incomplete = true }
	pain := func(d *store.Digest) { d.PainFlag = true; d.Difficulty = hard("hard") }
	for _, c := range []struct {
		name        string
		prev, last  func(*store.Digest)
		mayGoLower  bool
		underBefore bool
	}{
		{"hard once", clean, hardRow, false, false},
		{"incomplete once", clean, incomplete, false, false},
		{"pain and hard once", clean, pain, false, false},
		{"hard, then clean", hardRow, clean, false, true},
		{"hard twice", hardRow, hardRow, true, true},
		{"hard then incomplete", hardRow, incomplete, true, true},
		{"pain, then hard", pain, hardRow, false, false},
		{"hard twice, pain on the last", hardRow, pain, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := hintFixture()
			ctx.hist["pec_deck_fly"] = []store.Digest{row(3, c.prev), row(4, c.last)}
			if got := ctx.lastCarried()["pec_deck_fly"].PrevUnderperformed; got != c.underBefore {
				t.Errorf("PrevUnderperformed = %v, want %v", got, c.underBefore)
			}
			h, _ := ctx.Hint("pec_deck_fly")
			if h.Floor == c.mayGoLower {
				t.Errorf("Hint floor = %v, want %v", h.Floor, !c.mayGoLower)
			}
			got, err := ctx.DayContext(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if has := strings.Contains(loadsLine(got), "(may go lower)"); has != c.mayGoLower {
				t.Errorf("LOADS line has (may go lower) = %v, want %v:\n%s", has, c.mayGoLower, loadsLine(got))
			}
		})
	}
}

// The column offers a step with "or" only where it is earned; a step that is
// on the ladder but not earned is named as not earned, and the carried facts
// the gate warns from say the same as the hint.
func TestHintColumnWordsTheStep(t *testing.T) {
	ctx := hintFixture()
	for _, c := range []struct {
		id, want string
	}{
		{"seated_chest_press", "20, or 25 earned"},
		{"pec_deck_fly", "25; 30 not earned, or lower"},
	} {
		h, ok := ctx.Hint(c.id)
		if !ok {
			t.Fatalf("Hint(%q) has no entry", c.id)
		}
		if got, _ := h.text(); got != c.want {
			t.Errorf("%s column = %q, want %q", c.id, got, c.want)
		}
		if got := ctx.Facts().LastCarried[c.id]; got.Earned != h.Earned {
			t.Errorf("%s: Facts say earned %v, the hint says %v", c.id, got.Earned, h.Earned)
		}
	}
	lc := ctx.Facts().LastCarried["pec_deck_fly"]
	if lc.RepTop != 10 || len(lc.Reps) != 3 || lc.Reps[0] != 8 {
		t.Errorf("the reps behind the verdict: top %d reps %v, want 10 and 8/8/8", lc.RepTop, lc.Reps)
	}
}
