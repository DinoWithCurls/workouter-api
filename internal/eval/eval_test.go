package eval

import (
	"fmt"
	"math"
	"reflect"
	"testing"

	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

func kg(v float64) *float64 { return &v }

func ex(id string, load float64, implement string) workout.PlanExercise {
	return workout.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: "10", TargetWeightKg: kg(load), Implement: implement}
}

func day(n int, es ...workout.PlanExercise) workout.PlanDay {
	return workout.PlanDay{DayNumber: n, Exercises: es}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestRepeatIdenticalSamplesAgreeCompletely(t *testing.T) {
	w := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, "")), day(2, ex("c", 5, ""))}
	r := Repeat([]Sample{{Days: w, Complete: true}, {Days: w, Complete: true}, {Days: w, Complete: true}})
	if r.Clean != 3 || !near(float64(r.WeekOverlap), 1) || !near(r.LoadAgreement(), 1) {
		t.Fatalf("got clean=%d week=%v load=%v, want 3, 1, 1", r.Clean, r.WeekOverlap, r.LoadAgreement())
	}
	for _, d := range r.Days {
		t.Run(fmt.Sprintf("day %d", d.Day), func(t *testing.T) {
			if !near(float64(d.Overlap), 1) {
				t.Errorf("overlap %v, want 1", d.Overlap)
			}
		})
	}
	if r.Days[0].Distinct != 2 {
		t.Errorf("day 1 distinct = %d, want 2", r.Days[0].Distinct)
	}
}

// Two runs with the same prompt can share few movements on a day.
func TestRepeatCountsOverlapAndLoads(t *testing.T) {
	a := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 5, ""))}
	b := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 25, ""), ex("d", 5, ""))}
	r := Repeat([]Sample{{Days: a, Complete: true}, {Days: b, Complete: true, Errors: 1}})
	if r.Clean != 1 {
		t.Errorf("clean = %d, want 1", r.Clean)
	}
	// {a,b,c} vs {a,b,d}: 2 shared of 4.
	if !near(float64(r.Days[0].Overlap), 0.5) || r.Days[0].Distinct != 4 {
		t.Errorf("day overlap %v distinct %d, want 0.5 and 4", r.Days[0].Overlap, r.Days[0].Distinct)
	}
	if r.SharedSlots != 2 || r.SameLoad != 1 {
		t.Errorf("shared %d same %d, want 2 and 1", r.SharedSlots, r.SameLoad)
	}
}

func TestRepeatSkipsDaysASampleNeverReached(t *testing.T) {
	full := []workout.PlanDay{day(1, ex("a", 10, "")), day(3, ex("z", 10, ""))}
	part := []workout.PlanDay{day(1, ex("a", 10, ""))}
	r := Repeat([]Sample{{Days: full, Complete: true}, {Days: part}})
	if r.Complete != 1 {
		t.Errorf("complete = %d, want 1", r.Complete)
	}
	// Only day 1 is common, and it is identical.
	if !near(float64(r.WeekOverlap), 1) {
		t.Errorf("week overlap %v, want 1 over the common day", r.WeekOverlap)
	}
	d3 := r.Days[1]
	if d3.Day != 3 || d3.Samples != 1 || !math.IsNaN(float64(d3.Overlap)) {
		t.Errorf("day 3 = %+v, want one sample and no overlap", d3)
	}
}

func facts() validate.Facts {
	return validate.Facts{
		MovementImplements: map[string][]string{
			"lat_pulldown":    {"pin_stack"},
			"assisted_pullup": {"assist_stack"},
			"incline_press":   {"dumbbell", "pin_stack"},
		},
		Implements: map[string]workout.Implement{
			"pin_stack":    {},
			"dumbbell":     {},
			"assist_stack": {Inverted: true},
		},
		LastCarried: map[string]validate.Carried{
			"lat_pulldown":    {LoadKg: 30, TopKg: 35},
			"assisted_pullup": {LoadKg: 50},
			"incline_press":   {LoadKg: 7.5, Implement: "dumbbell"},
		},
	}
}

func TestCompareDirections(t *testing.T) {
	real := []workout.PlanDay{day(2,
		ex("lat_pulldown", 40, ""),           // 35 top -> 40: up
		ex("assisted_pullup", 45, ""),        // less assist: harder, up
		ex("incline_press", 20, "pin_stack"), // other ladder: no direction
		ex("face_pull", 10, ""),              // never logged: new
	)}
	gen := []workout.PlanDay{day(2,
		ex("lat_pulldown", 35, ""),          // hold
		ex("assisted_pullup", 55, ""),       // more assist: down
		ex("incline_press", 10, "dumbbell"), // up
		ex("face_pull", 10, ""),             // new
	)}
	b := Compare(7, gen, real, facts())
	want := map[string][2]string{
		"lat_pulldown":    {Up, Hold},
		"assisted_pullup": {Up, Down},
		"incline_press":   {"", Up},
		"face_pull":       {New, New},
	}
	for _, r := range b.Rows {
		t.Run(r.Movement, func(t *testing.T) {
			w := want[r.Movement]
			if r.RealMove != w[0] || r.GenMove != w[1] {
				t.Errorf("real %q gen %q, want %q %q", r.RealMove, r.GenMove, w[0], w[1])
			}
		})
	}
	// incline_press has no real direction, so three rows are compared and one agrees.
	if b.MoveCompared != 3 || b.SameMove != 1 {
		t.Errorf("compared %d same %d, want 3 and 1", b.MoveCompared, b.SameMove)
	}
	if b.SameLoad != 1 || b.Recall() != 1 {
		t.Errorf("same load %d recall %v, want 1 and 1", b.SameLoad, b.Recall())
	}
}

// A day the sample never reached is listed, and scored in none of the numbers.
func TestCompareLeavesOutTheDaysTheSampleDidNotReach(t *testing.T) {
	real := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 10, "")), day(2, ex("c", 10, ""))}
	gen := []workout.PlanDay{day(1, ex("a", 10, ""), ex("x", 10, ""))}
	b := Compare(5, gen, real, validate.Facts{})
	if b.RealSlots != 2 || b.Recalled != 1 || !reflect.DeepEqual(b.NotReached, []int{2}) {
		t.Errorf("real %d recalled %d not reached %v, want 2, 1 and [2]", b.RealSlots, b.Recalled, b.NotReached)
	}
	// {a,b} vs {a,x}: 1 of 3.
	if !near(float64(b.WeekOverlap), 1.0/3) {
		t.Errorf("week overlap %v, want 1/3", b.WeekOverlap)
	}
	if len(b.Days) != 1 || b.Days[0].Day != 1 {
		t.Errorf("days %+v, want day 1 only", b.Days)
	}
}

// Keeping fewer of the real plan's movements cannot score higher: a movement not kept is a
// miss in SameLoadOfReal, though it leaves SameLoad's denominator.
func TestSameLoadOfRealCountsAMovementNotKeptAsAMiss(t *testing.T) {
	real := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 30, ""), ex("d", 40, ""))}
	for _, c := range []struct {
		name     string
		gen      []workout.PlanDay
		load, of float64
	}{
		{"all kept, one load wrong", []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 30, ""), ex("d", 45, ""))}, 0.75, 0.75},
		{"one kept at the real load, the rest dropped", []workout.PlanDay{day(1, ex("a", 10, ""))}, 1, 0.25},
		{"nothing of the real plan kept", []workout.PlanDay{day(1, ex("x", 10, ""))}, math.NaN(), 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := Compare(5, c.gen, real, validate.Facts{})
			got := b.SameLoadOfReal()
			if !near(got, c.of) {
				t.Errorf("SameLoadOfReal = %v, want %v", got, c.of)
			}
			if lm := b.LoadMatch(); !(math.IsNaN(lm) && math.IsNaN(c.load)) && !near(lm, c.load) {
				t.Errorf("LoadMatch = %v, want %v", lm, c.load)
			}
		})
	}
}
