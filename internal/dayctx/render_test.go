package dayctx

import (
	"strings"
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
			t.Fatalf("Ladders is not deterministic: got\n%q\nwant the first call's\n%q", got, first)
		}
	}
}

func TestShortBasisKeepsTheDefiningClause(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"the defining clause is kept", "The plates only, on a free bar. The bar is NOT counted — unreliably marked. It cancels.",
			"The plates only, on a free bar. The bar is NOT counted — unreliably marked."},
		{"one sentence", "One sentence only.", "One sentence only."},
		{"two sentences", "Rungs of 2.5 exist. Nothing more.", "Rungs of 2.5 exist. Nothing more."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := shortBasis(c.in, 2); got != c.want {
				t.Errorf("shortBasis(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
		})
	}
}

// Every implement says what its number counts; only an inverted one says more.
func TestLaddersSayWhatTheNumberCounts(t *testing.T) {
	gym := model.GymProfile{Implements: map[string]model.Implement{
		"dumbbell":     {Basis: "The weight of one dumbbell, not the pair.", Rungs: []float64{2.5, 3, 5, 7.5}, BeyondStep: 5},
		"assist_stack": {Basis: "Counterweight. It goes DOWN as you get stronger.", Rungs: []float64{5}, BeyondStep: 5, Inverted: true},
		"pin_stack":    {Basis: "The number the pin is set to.", Rungs: []float64{5}, BeyondStep: 5},
		"barbell":      {Basis: "The plates only, on a free bar.", Rungs: []float64{0, 5}, BeyondStep: 5},
		"cardio":       {Basis: "Not loaded. Measured in time."},
		"plate_loaded": {Basis: "Every plate, both sides added together. A 20 on each end is 40.", Rungs: []float64{5}, BeyondStep: 5},
	}}
	got := Ladders(gym)
	for _, want := range []string{
		"dumbbell: 2.5 3 5 7.5 then +5  (The weight of one dumbbell, not the pair.)\n",
		"assist_stack: 5 then +5  (Counterweight. It goes DOWN as you get stronger.)\n",
		"pin_stack: 5 then +5  (The number the pin is set to.)\n",
		"barbell: 0 5 then +5  (The plates only, on a free bar.)\n",
		"cardio: Not loaded. Measured in time.\n",
		"plate_loaded: 5 then +5  (Every plate, both sides added together.)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
}

// The table carries the id, the muscle and the implements; the name is gone
// and a movement with no history is marked.
func TestMovementTableHasNoNamesAndMarksNewOnes(t *testing.T) {
	lib := model.Library{Patterns: []model.Pattern{
		{ID: "seated_chest_press", Muscle: "chest", Name: "Seated Chest Press"},
		{ID: "dumbbell_fly", Muscle: "chest", Name: "Dumbbell Fly"},
		{ID: "cable_crossover", Muscle: "chest", Name: "Cable Crossover"},
	}}
	gym := model.GymProfile{Movements: map[string][]string{
		"seated_chest_press": {"pin_stack", "plate_loaded"}, "dumbbell_fly": {"dumbbell"}, "cable_crossover": {"pin_stack"},
	}}
	got := ProjectLibrary(lib, gym, map[string]bool{"cable_crossover": true}, map[string]bool{"dumbbell_fly": true})
	want := "MOVEMENTS — id | muscle | implements | NEW = never trained\n" +
		"seated_chest_press | chest | pin_stack,plate_loaded\n" +
		"dumbbell_fly | chest | dumbbell | NEW\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// With nothing marked there is nothing to explain: the header drops the legend.
func TestMovementTableWithNothingNewHasNoLegend(t *testing.T) {
	lib := model.Library{Patterns: []model.Pattern{{ID: "dumbbell_fly", Muscle: "chest"}}}
	gym := model.GymProfile{Movements: map[string][]string{"dumbbell_fly": {"dumbbell"}}}
	got := ProjectLibrary(lib, gym, nil, map[string]bool{})
	if want := "MOVEMENTS — id | muscle | implements\ndumbbell_fly | chest | dumbbell\n"; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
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
