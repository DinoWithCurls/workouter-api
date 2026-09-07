package prompt

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
)

// The budget assertion is the Phase 3 deliverable, so the thing worth testing
// is that it FIRES, names the block, and refuses to be quietly satisfied. The
// numbers themselves are measured by `go run ./cmd/budget` against the real
// store; a test that hardcoded them would be one more place for a figure to go
// stale, which is the failure this whole session is about.

func TestCheckNamesTheBlockThatIsOver(t *testing.T) {
	r := Request{Blocks: []Block{
		{Name: "ladders", Text: strings.Repeat("rung ", 1000)}, // ceiling 400
	}}
	err := r.Check()
	if err == nil {
		t.Fatal("a block far over its ceiling passed Check")
	}
	if !strings.Contains(err.Error(), "ladders") {
		t.Errorf("the error must name the block; got %q", err)
	}
}

func TestCheckRejectsAnUnbudgetedBlock(t *testing.T) {
	r := Request{Blocks: []Block{{Name: "candidates", Text: "hi"}}}
	err := r.Check()
	if err == nil {
		t.Fatal("a block with no Ledger entry passed Check")
	}
	if !strings.Contains(err.Error(), "candidates") {
		t.Errorf("the error must name the unbudgeted block; got %q", err)
	}
}

func TestCheckPassesWhenEveryBlockFits(t *testing.T) {
	r := Request{Blocks: []Block{
		{Name: "rules", Text: "hold the load when reps miss the target."},
		{Name: "task", Text: "decide week 7."},
	}}
	if err := r.Check(); err != nil {
		t.Fatalf("a small request failed the budget: %v", err)
	}
}

// Every ledger entry carries its growth term. A ceiling without one is a
// number nobody can argue with later, which is how 400 for `person` survived
// a week of being a plan rather than a measurement.
func TestEveryCeilingStatesItsGrowthTerm(t *testing.T) {
	for _, c := range Ledger {
		if strings.TrimSpace(c.Growth) == "" {
			t.Errorf("ledger entry %q has no growth term", c.Block)
		}
		if c.Max <= 0 {
			t.Errorf("ledger entry %q has ceiling %d", c.Block, c.Max)
		}
	}
}

// Ladders and the library are rendered from maps. A builder that asserts a
// token budget has to produce the same bytes for the same inputs, or the
// number it asserts is one of several it might have produced.
func TestLaddersAreDeterministic(t *testing.T) {
	gym := fixtureGym()
	first := Ladders(gym)
	for i := 0; i < 50; i++ {
		if got := Ladders(gym); got != first {
			t.Fatalf("Ladders is not deterministic:\n%q\nvs\n%q", first, got)
		}
	}
}

func TestShortBasisKeepsTheDefiningClause(t *testing.T) {
	cases := []struct{ in, want string }{
		{"The plates only, on a free bar. The bar is NOT counted — unreliably marked. It cancels.",
			"The plates only, on a free bar. The bar is NOT counted — unreliably marked."},
		{"One sentence only.", "One sentence only."},
		{"Rungs of 2.5 exist. Nothing more.", "Rungs of 2.5 exist. Nothing more."},
	}
	for _, c := range cases {
		if got := shortBasis(c.in); got != c.want {
			t.Errorf("shortBasis(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func fixtureGym() model.GymProfile {
	return model.GymProfile{
		Implements: map[string]model.Implement{
			"dumbbell":    {Basis: "The weight of one dumbbell, not the pair.", Rungs: []float64{2.5, 5}, BeyondStep: 5},
			"pin_stack":   {Basis: "The number the pin is set to. Base resistance is not modelled.", Rungs: []float64{5}},
			"cardio":      {Basis: "Not loaded. Measured in time."},
			"plate_loade": {Basis: "Both sides added together. A 20 on each end is 40.", Rungs: []float64{5}},
		},
	}
}
