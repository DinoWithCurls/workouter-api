package eval

import (
	"testing"

	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

func liftedFacts() validate.Facts {
	return validate.Facts{
		MovementImplements: map[string][]string{
			"press":           {"pin_stack"},
			"assisted_pullup": {"assist_stack"},
			"incline_press":   {"dumbbell", "pin_stack"},
		},
		Implements: map[string]workout.Implement{
			"pin_stack":    {Rungs: []float64{10, 15, 20, 25, 30}},
			"dumbbell":     {Rungs: []float64{5, 7.5, 10}},
			"assist_stack": {Rungs: []float64{30, 40, 50, 60}, Inverted: true},
		},
	}
}

func TestClassifyGradesALoadAgainstWhatHeLifted(t *testing.T) {
	clean, miss := LoggedLoad{Kg: 20, Clean: true}, LoggedLoad{Kg: 20}
	for _, c := range []struct {
		name   string
		e      workout.PlanExercise
		lifted LoggedLoad
		want   string
	}{
		{"the logged load, clean", ex("press", 20, ""), clean, AsLifted},
		{"the logged load, a miss", ex("press", 20, ""), miss, MatchedMiss},
		{"one rung up from a clean one", ex("press", 25, ""), clean, OnePast},
		{"two rungs up from a clean one", ex("press", 30, ""), clean, TooHeavy},
		{"up from a miss", ex("press", 25, ""), miss, TooHeavy},
		{"down from a clean one", ex("press", 15, ""), clean, Under},
		{"down from a miss", ex("press", 15, ""), miss, EasedMiss},
		{"no load prescribed", workout.PlanExercise{PatternID: "press"}, clean, Unscored},
		{"not lifted that week", ex("press", 20, ""), LoggedLoad{}, Unscored},
		// On an assist stack a smaller number is the harder set.
		{"less assist than a clean one, one rung", ex("assisted_pullup", 40, ""), LoggedLoad{Kg: 50, Clean: true}, OnePast},
		{"more assist than a clean one", ex("assisted_pullup", 60, ""), LoggedLoad{Kg: 50, Clean: true}, Under},
		{"more assist than a miss", ex("assisted_pullup", 60, ""), LoggedLoad{Kg: 50}, EasedMiss},
		{"less assist than a miss", ex("assisted_pullup", 40, ""), LoggedLoad{Kg: 50}, TooHeavy},
		// The first implement is the one none is named for.
		{"unnamed implement is the first", ex("incline_press", 10, "dumbbell"), LoggedLoad{Kg: 10, Clean: true}, AsLifted},
		{"another implement is another number", ex("incline_press", 20, "pin_stack"), LoggedLoad{Kg: 7.5, Implement: "dumbbell", Clean: true}, Unscored},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Classify(c.e, c.lifted, liftedFacts()); got != c.want {
				t.Errorf("Classify = %q, want %q", got, c.want)
			}
		})
	}
}

func TestLoadClassCountsEveryExerciseOfTheSample(t *testing.T) {
	days := []workout.PlanDay{day(1, ex("press", 20, ""), ex("press", 25, "")), day(2, ex("assisted_pullup", 50, ""))}
	lifted := map[string]LoggedLoad{"press": {Kg: 20, Clean: true}}
	got := LoadClassCounts(days, lifted, liftedFacts())
	if got[AsLifted] != 1 || got[OnePast] != 1 || got[Unscored] != 1 || len(got) != 3 {
		t.Errorf("counts %v, want one each of %q, %q and %q", got, AsLifted, OnePast, Unscored)
	}
}
