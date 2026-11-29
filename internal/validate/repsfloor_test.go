package validate

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

// repsFacts is the gym with a movement on a dumbbell and one on an assist
// stack, both last done with the given reps.
func repsFacts(reps int, c Carried) Facts {
	f := gym()
	f.HeldAt = nil
	f.BodyweightKg = 80
	f.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5, 10, 15, 20, 25}, Inverted: true}
	f.MovementImplements["assisted_pullup"] = []string{"assist_stack"}
	f.LastCarried = map[string]Carried{
		"lat_pulldown":    c,
		"assisted_pullup": {LoadKg: 20, Implement: "assist_stack", FewestReps: reps},
	}
	return f
}

func withReps(p workout.Plan, reps string) workout.Plan {
	p.Days[0].Exercises[0].TargetReps = reps
	return p
}

func TestARepRangeDoesNotComeDownAtAHeldOrLowerLoad(t *testing.T) {
	for _, c := range []struct {
		name  string
		last  Carried
		load  *float64
		reps  string
		ease  bool
		tweak func(*Facts)
		want  int
	}{
		{"10-12 to 8-10 after 12 on every set", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "8-10", false, nil, 1},
		{"a single count below the fewest", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "10", false, nil, 1},
		{"a lighter load is held to it too", Carried{LoadKg: 30, FewestReps: 12}, kgp(25), "8-10", false, nil, 1},
		{"12-15 after 12, 10, 10 stays above", Carried{LoadKg: 30, FewestReps: 10}, kgp(30), "10-12", false, nil, 0},
		{"8-10 after 12, 12, 10: the top is the fewest", Carried{LoadKg: 30, FewestReps: 10}, kgp(30), "8-10", false, nil, 0},
		{"a step up exempts it", Carried{LoadKg: 30, FewestReps: 12}, kgp(35), "8-10", false, nil, 0},
		{"a lighter week exempts it", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "8-10", true, nil, 0},
		{"pain on the last row exempts it", Carried{LoadKg: 30, FewestReps: 12, Pain: true}, kgp(30), "8-10", false, nil, 0},
		{"a time target is skipped", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "20 min", false, nil, 0},
		{"seconds are skipped", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "30s", false, nil, 0},
		{"each side is skipped", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "8 each side", false, nil, 0},
		{"no reps logged last time", Carried{LoadKg: 30}, kgp(30), "8-10", false, nil, 0},
		{"no history", Carried{LoadKg: 30, FewestReps: 12}, kgp(30), "8-10", false, func(f *Facts) { f.LastCarried = nil }, 0},
		{"an outgrown implement has no basis", Carried{LoadKg: 30, FewestReps: 12, Outgrown: true}, kgp(30), "8-10", false, nil, 0},
		{"no load is comparable to a last load of 0", Carried{LoadKg: 0, FewestReps: 12}, nil, "8-10", false, nil, 1},
		{"no load is not comparable to a loaded last time", Carried{LoadKg: 30, FewestReps: 12}, nil, "8-10", false, nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := repsFacts(12, c.last)
			f.Lighter = c.ease
			if c.tweak != nil {
				c.tweak(&f)
			}
			p := withReps(slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: c.load, Implement: "pin_stack"}), c.reps)
			fs := Plan(p, 7, f)
			if got := count(fs, "reps-lowered"); got != c.want {
				t.Errorf("%d reps-lowered findings, want %d: %v", got, c.want, fs)
			}
		})
	}
}

// On an assist stack a bigger number is a lighter load, so the range may come
// down only with MORE assist.
func TestTheRepFloorReadsAnAssistStackBackwards(t *testing.T) {
	for _, c := range []struct {
		name   string
		assist float64
		want   int
	}{
		{"the same assist", 20, 1},
		{"more assist is a lighter load: still not above", 25, 1},
		{"less assist is a heavier load", 15, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := repsFacts(12, Carried{LoadKg: 30, FewestReps: 12})
			f.LastCarried["assisted_pullup"] = Carried{LoadKg: 20, Implement: "assist_stack", FewestReps: 12}
			// A step up is exempt on a ladder; on a stack that is less assist.
			p := withReps(slot(7, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(c.assist), Implement: "assist_stack"}), "8-10")
			if got := count(Plan(p, 7, f), "reps-lowered"); got != c.want {
				t.Errorf("assist %v: %d findings, want %d", c.assist, got, c.want)
			}
		})
	}
}

func TestTheRepFloorMessageNamesWhatIsAsked(t *testing.T) {
	f := repsFacts(12, Carried{LoadKg: 30, FewestReps: 12})
	p := withReps(slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30), Implement: "pin_stack"}), "8-10")
	var got []Finding
	for _, x := range Plan(p, 7, f) {
		if x.Check == "reps-lowered" {
			got = append(got, x)
		}
	}
	want := "lat_pulldown asks for at most 10 reps at 30kg, fewer than the 12 done on every set last time; at a load held or lower the range does not come down"
	if len(got) != 1 || got[0].Severity != Error || got[0].Where != "day 1 slot 1" || got[0].Message != want {
		t.Errorf("got %+v, want one error at day 1 slot 1: %s", got, want)
	}
	if !strings.Contains(want, "30kg") {
		t.Fatalf("test message lost its load: want %q in %q", "30kg", want)
	}
}

// Most history rows record no implement. On a movement with two ladders that
// row was lifted on the first, so a slot on the first is compared and a slot
// on the other is not.
func TestTheRepFloorReadsAnUnrecordedImplementAsTheMovementsFirst(t *testing.T) {
	for _, c := range []struct {
		name      string
		implement string
		want      int
	}{
		{"the movement's first implement", "dumbbell", 1}, // incline_chest_press lists the dumbbell first
		{"its other implement", "barbell", 0},
		{"no implement named", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := repsFacts(12, Carried{LoadKg: 7.5, FewestReps: 12})
			f.LastCarried["incline_chest_press"] = Carried{LoadKg: 7.5, FewestReps: 12}
			p := withReps(slot(7, workout.PlanExercise{PatternID: "incline_chest_press", TargetWeightKg: kgp(7.5), Implement: c.implement}), "8-10")
			if got := count(Plan(p, 7, f), "reps-lowered"); got != c.want {
				t.Errorf("implement %q: %d reps-lowered findings, want %d", c.implement, got, c.want)
			}
		})
	}
}
