package prompt

import (
	"testing"

	"workouter-api/internal/model"
)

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
