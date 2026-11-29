package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

func hintFixture() *Week {
	c := agentFixture()
	kg := func(x float64) *float64 { return &x }
	target := func(s string) *string { return &s }
	day := 1
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "pec_deck_fly", Muscle: "chest"})
	c.gym.Movements["pec_deck_fly"] = []string{"pin_stack"}
	c.hist = map[string][]store.Digest{
		// At the top of its range: the step is earned.
		"seated_chest_press": {{Week: 4, Day: &day, CarriedLoadKg: kg(20), Reps: []int{10, 10, 10}, PrescribedReps: target("8-10"), Exposures: 1}},
		// Short of the top, and hard two weeks in a row: a step is on offer, not earned, and a drop is allowed.
		"pec_deck_fly": {{Week: 3, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}, {Week: 4, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}},
	}
	return c
}

func TestAllowedLoadIsTheColumn(t *testing.T) {
	for _, c := range []struct {
		name      string
		ease      bool
		id        string
		last, up  float64
		earned    bool
		literal   float64
		floor     bool
		wantInCol string
	}{
		{"earned step", false, "seated_chest_press", 20, 25, true, 25, true, "20; 25 earned: step up"},
		{"step on offer but not earned", false, "pec_deck_fly", 25, 30, false, 25, false, "25; 30 not earned, or lower"},
		// Up is still worked out on a lighter week; the column leaves it out and Literal ignores it.
		{"lighter week: the rung below, no step", true, "seated_chest_press", 20, 25, false, 15, true, "take 15 (a rung below 20)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := hintFixture()
			if c.ease {
				ctx.SetPhase("ease")
			}
			h, ok := ctx.AllowedLoad(c.id)
			if !ok {
				t.Fatalf("AllowedLoad(%q) has no entry, want one", c.id)
			}
			if h.Last != c.last || h.Up != c.up || h.Earned != c.earned || h.Literal() != c.literal || h.Floor != c.floor {
				t.Errorf("AllowedLoad(%q) = last %v up %v earned %v literal %v floor %v, want %v %v %v %v %v",
					c.id, h.Last, h.Up, h.Earned, h.Literal(), h.Floor, c.last, c.up, c.earned, c.literal, c.floor)
			}
			// The column is built from the same AllowedLoad: it must say what AllowedLoad says.
			got, err := ctx.DayContext(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if col := lineOf(t, got, c.id); !strings.HasPrefix(col, c.wantInCol) {
				t.Errorf("%s's allowed load %q, want it to start %q", c.id, col, c.wantInCol)
			}
		})
	}
}

func TestAllowedLoadHasNoEntryWhereTheColumnHasNone(t *testing.T) {
	c := hintFixture()
	kg := func(x float64) *float64 { return &x }
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, Reps: []int{12}}} // trained, but no load carried
	c.hist["dumbbell_fly"] = []store.Digest{{Week: 4, CarriedLoadKg: kg(0), Reps: []int{12}}}
	c.excluded = map[string]bool{"pec_deck_fly": true}
	for _, id := range []string{"pec_deck_fly", "lateral_raise", "dumbbell_fly", "never_trained", "no_such_movement"} {
		t.Run(id, func(t *testing.T) {
			if h, ok := c.AllowedLoad(id); ok {
				t.Errorf("AllowedLoad(%q) = %+v, want no entry", id, h)
			}
		})
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lateral_raise", "dumbbell_fly"} {
		if col := lineOf(t, got, id); strings.Contains(col, "earned") || col[0] >= '1' && col[0] <= '9' {
			t.Errorf("%s's allowed load %q gives a load, which AllowedLoad refuses", id, col)
		}
	}
}

// ", or lower" and the gate's floor follow the last two sessions: only two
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
			h, _ := ctx.AllowedLoad("pec_deck_fly")
			if h.Floor == c.mayGoLower {
				t.Errorf("AllowedLoad floor = %v, want %v", h.Floor, !c.mayGoLower)
			}
			got, err := ctx.DayContext(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			if col := lineOf(t, got, "pec_deck_fly"); strings.Contains(col, ", or lower") != c.mayGoLower {
				t.Errorf("pec_deck_fly's allowed load %q says \", or lower\" = %v, want %v", col, !c.mayGoLower, c.mayGoLower)
			}
		})
	}
}

// An earned step is told as an instruction, parallel to the not-earned mark, and
// is never offered with "or"; the checker reads the old wording as a miss.
func TestEarnedStepIsAnInstruction(t *testing.T) {
	h, ok := hintFixture().AllowedLoad("seated_chest_press")
	if !ok || !h.Earned {
		t.Fatalf("AllowedLoad = %+v, %v, want an earned step", h, ok)
	}
	col, note := h.text()
	if want := "20; 25 earned: step up"; col != want || note != "" {
		t.Fatalf("column = %q, note = %q, want %q and no note", col, note, want)
	}
	if strings.Contains(col, ", or 25") {
		t.Errorf("column %q offers the earned step with \"or\"", col)
	}
	if got := allowedLoadMisses(h, col); len(got) != 0 {
		t.Errorf("the right wording has misses: %v", got)
	}
	old := "20, or 25 earned"
	got := strings.Join(allowedLoadMisses(h, old), "\n")
	if !strings.Contains(got, `lacks "; 25 earned: step up"`) || !strings.Contains(got, `has ", or 25"`) {
		t.Errorf("the old wording %q gave misses %q, want it to lack the instruction and to have the offer", old, got)
	}
}

// The column tells an earned step to be taken and names a step that is on the
// ladder but not earned as not earned, and the carried facts the gate warns
// from say the same as the allowed load.
func TestAllowedLoadColumnWordsTheStep(t *testing.T) {
	ctx := hintFixture()
	for _, c := range []struct {
		id, want string
	}{
		{"seated_chest_press", "20; 25 earned: step up"},
		{"pec_deck_fly", "25; 30 not earned, or lower"},
	} {
		h, ok := ctx.AllowedLoad(c.id)
		if !ok {
			t.Fatalf("AllowedLoad(%q) has no entry", c.id)
		}
		if got, _ := h.text(); got != c.want {
			t.Errorf("%s column = %q, want %q", c.id, got, c.want)
		}
		if got := ctx.Facts().LastCarried[c.id]; got.Earned != h.Earned {
			t.Errorf("%s: Facts say earned %v, AllowedLoad says %v", c.id, got.Earned, h.Earned)
		}
	}
	lc := ctx.Facts().LastCarried["pec_deck_fly"]
	if lc.RepTop != 10 || len(lc.Reps) != 3 || lc.Reps[0] != 8 {
		t.Errorf("the reps behind the verdict: top %d reps %v, want 10 and 8/8/8", lc.RepTop, lc.Reps)
	}
}
