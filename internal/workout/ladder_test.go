package workout_test

import (
	"testing"

	"workouter-api/internal/workout"
)

// The ladders the methods below are checked on. Every comparison in a method has
// a row on each side of it: 1e-10 is within its epsilon, 1e-7 is outside.
var (
	dumbbell      = workout.Implement{Rungs: []float64{2.5, 3, 5, 7.5, 10, 12.5, 15, 17.5, 20}, BeyondStep: 5}
	shortDumbbell = workout.Implement{Rungs: []float64{2.5, 3, 5, 7.5}, BeyondStep: 5}
	pinStack      = workout.Implement{Rungs: []float64{5}, BeyondStep: 5} // the real stacks: one rung, then a step
	barbell       = workout.Implement{Rungs: []float64{0, 5}, BeyondStep: 5}
	assist        = workout.Implement{Rungs: []float64{5, 10, 15, 20}, Inverted: true}
	invStack      = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	fixed         = workout.Implement{Rungs: []float64{10, 15}} // no step past the top
	empty         = workout.Implement{}
	emptyStep     = workout.Implement{BeyondStep: 5}
)

func TestOn(t *testing.T) {
	for _, c := range []struct {
		name string
		im   workout.Implement
		w    float64
		want bool
	}{
		{"on a rung", dumbbell, 5, true},
		{"rung plus within eps", dumbbell, 5 + 1e-10, true},
		{"rung minus within eps", dumbbell, 5 - 1e-10, true},
		{"rung plus outside eps", dumbbell, 5 + 1e-7, false},
		{"rung minus outside eps", dumbbell, 5 - 1e-7, false},
		{"between rungs", dumbbell, 4, false},
		{"below the bottom", dumbbell, 1, false},
		{"zero below the bottom", dumbbell, 0, false},
		{"at the top", dumbbell, 20, true},
		{"top plus within eps", dumbbell, 20 + 1e-10, true},
		{"top plus outside eps", dumbbell, 20 + 1e-7, false},
		{"one step past the top", dumbbell, 25, true},
		{"two steps past the top", dumbbell, 30, true},
		{"on the grid plus within eps", dumbbell, 25 + 1e-10, true},
		{"on the grid minus within eps", dumbbell, 25 - 1e-10, true},
		{"on the grid plus outside eps", dumbbell, 25 + 1e-7, false},
		{"on the grid minus outside eps", dumbbell, 25 - 1e-7, false},
		{"half a step past the top", dumbbell, 22.5, false},
		{"a fifth of a step past the top", dumbbell, 21, false},
		{"one step past a top off the step grid", workout.Implement{Rungs: []float64{3}, BeyondStep: 5}, 8, true},
		{"pin stack rung", pinStack, 5, true},
		{"pin stack step", pinStack, 10, true},
		{"pin stack between", pinStack, 7.5, false},
		{"pin stack step plus outside eps", pinStack, 15 + 1e-7, false},
		{"pin stack below", pinStack, 2, false},
		{"barbell zero rung", barbell, 0, true},
		{"barbell zero minus within eps", barbell, -1e-10, true},
		{"barbell between", barbell, 2.5, false},
		{"zero rung plus exactly eps", barbell, 1e-9, false},
		{"zero rung minus exactly eps", barbell, -1e-9, false},
		{"barbell past the top", barbell, 10, true},
		{"no step: a rung", fixed, 10, true},
		{"no step: the top", fixed, 15, true},
		{"no step: past the top", fixed, 20, false},
		{"no step: top plus outside eps", fixed, 15 + 1e-7, false},
		{"no step: between", fixed, 12.5, false},
		{"no step: below", fixed, 5, false},
		{"no rungs", empty, 5, false},
		{"no rungs, zero", empty, 0, false},
		{"a step and no rungs", emptyStep, 5, false},
		{"a step and no rungs, zero", emptyStep, 0, false},
		{"inverted rung", assist, 10, true},
		{"inverted rung plus within eps", assist, 10 + 1e-10, true},
		{"inverted rung plus outside eps", assist, 10 + 1e-7, false},
		{"inverted between", assist, 12, false},
		{"inverted past the top, no step", assist, 25, false},
		{"inverted below", assist, 2, false},
		{"inverted stack rung", invStack, 5, true},
		{"inverted stack step", invStack, 10, true},
		{"inverted stack between", invStack, 12.5, false},
		{"inverted stack step plus outside eps", invStack, 10 + 1e-7, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.On(c.w); got != c.want {
				t.Errorf("On(%v) = %v, want %v", c.w, got, c.want)
			}
		})
	}
}

func TestOnZero(t *testing.T) {
	for _, c := range []struct {
		name string
		im   workout.Implement
		want bool
	}{
		{"a zero rung", barbell, true},
		{"dumbbell", dumbbell, false},
		{"pin stack", pinStack, false},
		{"assist stack", assist, false},
		{"no rungs", empty, false},
		{"a step and no rungs", emptyStep, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.On(0); got != c.want {
				t.Errorf("On(0) = %v, want %v", got, c.want)
			}
		})
	}
}

func TestNext(t *testing.T) {
	for _, c := range []struct {
		name string
		im   workout.Implement
		w    float64
		want float64
	}{
		{"below the bottom", dumbbell, 1, 2.5},
		{"zero, below the bottom", dumbbell, 0, 2.5},
		{"on a rung", dumbbell, 5, 7.5},
		{"on the first rung", dumbbell, 2.5, 3},
		{"rung minus within eps counts as on it", dumbbell, 5 - 1e-10, 7.5},
		{"rung minus outside eps", dumbbell, 5 - 1e-7, 5},
		{"rung plus within eps", dumbbell, 5 + 1e-10, 7.5},
		{"rung minus exactly eps", dumbbell, 5 - 1e-9, 7.5},
		{"rung plus outside eps", dumbbell, 5 + 1e-7, 7.5},
		{"between rungs", dumbbell, 4, 5},
		{"just under the top", dumbbell, 20 - 1e-7, 20},
		{"at the top, with a step", dumbbell, 20, 25},
		{"top minus within eps", dumbbell, 20 - 1e-10, 25},
		{"top plus within eps", dumbbell, 20 + 1e-10, 25},
		{"top plus outside eps", dumbbell, 20 + 1e-7, 25},
		{"half a step past the top", dumbbell, 22.5, 25},
		{"one step past the top", dumbbell, 25, 30},
		{"two steps past the top", dumbbell, 30, 35},
		{"off the grid past the top", dumbbell, 27, 30},
		{"one step past minus within eps", dumbbell, 25 - 1e-10, 30},
		{"one step past minus outside eps", dumbbell, 25 - 1e-7, 25},
		{"one step past plus within eps", dumbbell, 25 + 1e-10, 30},
		{"pin stack from zero", pinStack, 0, 5},
		{"pin stack from the rung", pinStack, 5, 10},
		{"pin stack off the grid", pinStack, 7, 10},
		{"pin stack on the grid", pinStack, 10, 15},
		{"barbell below zero", barbell, -1, 0},
		{"barbell from zero", barbell, 0, 5},
		{"barbell from the top", barbell, 5, 10},
		{"no step: below", fixed, 5, 10},
		{"no step: between", fixed, 12, 15},
		{"no step: at the top", fixed, 15, 0},
		{"no step: past the top", fixed, 20, 0},
		{"no rungs", empty, 5, 0},
		{"a step and no rungs", emptyStep, 5, 0},

		{"inverted: above every rung", assist, 25, 20},
		{"inverted: on a rung", assist, 15, 10},
		{"inverted: on the top rung", assist, 20, 15},
		{"inverted: rung plus within eps", assist, 15 + 1e-10, 10},
		{"inverted: rung plus outside eps", assist, 15 + 1e-7, 15},
		{"inverted: rung plus exactly eps", assist, 15 + 1e-9, 10},
		{"inverted: rung minus within eps", assist, 15 - 1e-10, 10},
		{"inverted: rung minus outside eps", assist, 15 - 1e-7, 10},
		{"inverted: between rungs", assist, 12, 10},
		{"inverted: the lowest rung", assist, 5, 0},
		{"inverted: lowest plus within eps", assist, 5 + 1e-10, 0},
		{"inverted: lowest plus outside eps", assist, 5 + 1e-7, 5},
		{"inverted: below the bottom", assist, 3, 0},
		{"inverted stack: far past the top", invStack, 100, 5},
		{"inverted stack: the rung", invStack, 5, 0},
		{"inverted: a zero rung is not a next", workout.Implement{Rungs: []float64{0, 10}, Inverted: true}, 10, 0},
		{"inverted: no rungs", workout.Implement{Inverted: true}, 10, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.Next(c.w); got != c.want {
				t.Errorf("Next(%v) = %v, want %v (inverted=%v)", c.w, got, c.want, c.im.Inverted)
			}
		})
	}
}

// A lighter week takes the rung below the last load: down a ladder, past its
// top in BeyondStep, up an assist stack, and nothing below the lowest rung.
func TestBelow(t *testing.T) {
	for _, c := range []struct {
		name string
		im   workout.Implement
		w    float64
		want float64
	}{
		{"a rung", shortDumbbell, 5, 3},
		{"the next rung down", shortDumbbell, 3, 2.5},
		{"the lightest rung has none below", shortDumbbell, 2.5, 0},
		{"the top rung", shortDumbbell, 7.5, 5},
		{"past the top, one BeyondStep down", shortDumbbell, 17.5, 12.5},
		{"one step past the top comes back to it", shortDumbbell, 12.5, 7.5},
		{"more assist is lighter", assist, 10, 15},
		{"the most assist there is", assist, 20, 0},
		{"pin stack past the top", pinStack, 25, 20},
		{"pin stack above the rung", pinStack, 10, 5},
		{"pin stack at the rung", pinStack, 5, 0},
		{"inverted stack far past the top", invStack, 60, 65},
		{"inverted stack at the rung", invStack, 5, 10},

		{"rung plus within eps", dumbbell, 5 + 1e-10, 3},
		{"rung plus outside eps", dumbbell, 5 + 1e-7, 5},
		{"rung minus within eps", dumbbell, 5 - 1e-10, 3},
		{"rung plus exactly eps", dumbbell, 5 + 1e-9, 3},
		{"the top rung of a long ladder", dumbbell, 20, 17.5},
		{"top plus within eps", dumbbell, 20 + 1e-10, 17.5},
		{"top plus outside eps", dumbbell, 20 + 1e-7, 20},
		{"one step past the top", dumbbell, 25, 20},
		{"one step past plus within eps", dumbbell, 25 + 1e-10, 20},
		{"one step past plus outside eps", dumbbell, 25 + 1e-7, 20 + 1e-7},
		{"one step past plus exactly eps", dumbbell, 25 + 1e-9, 20},
		{"two steps past the top", dumbbell, 30, 25},
		{"barbell from five goes to zero", barbell, 5, 0},
		{"barbell from zero", barbell, 0, 0},
		{"barbell one step past", barbell, 10, 5},
		{"barbell two steps past", barbell, 12, 7},
		{"no step: above the top", fixed, 30, 15},
		{"no step: at the top", fixed, 15, 10},
		{"no step: the bottom", fixed, 10, 0},
		{"no rungs", empty, 10, 0},
		{"a step and no rungs", emptyStep, 10, 0},

		{"inverted: rung minus within eps", assist, 10 - 1e-10, 15},
		{"inverted: rung minus outside eps", assist, 10 - 1e-7, 10},
		{"inverted: rung minus exactly eps", assist, 10 - 1e-9, 15},
		{"inverted: top minus within eps", assist, 20 - 1e-10, 0},
		{"inverted: top minus outside eps", assist, 20 - 1e-7, 20},
		{"inverted: between rungs", assist, 12, 15},
		{"inverted: below the bottom", assist, 3, 5},
		{"inverted: no step past the top", assist, 25, 0},
		{"inverted stack: just past the rung", invStack, 7, 12},
		{"inverted stack: below the rung", invStack, 3, 5},
		{"inverted: a step and no rungs", workout.Implement{BeyondStep: 5, Inverted: true}, 10, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.Below(c.w); got != c.want {
				t.Errorf("Below(%v) = %v, want %v (inverted=%v)", c.w, got, c.want, c.im.Inverted)
			}
		})
	}
}

func TestAtLeast(t *testing.T) {
	for _, c := range []struct {
		name string
		im   workout.Implement
		min  float64
		want float64
	}{
		{"stack: between steps", invStack, 45.5, 50},
		{"stack: on a step", invStack, 45, 45},
		{"stack: below the rung", invStack, 3, 5},
		{"stack: on the rung", invStack, 5, 5},
		{"dumbbell: between rungs", dumbbell, 2.7, 3},
		{"dumbbell: past the top", dumbbell, 21, 25},

		{"on a rung", dumbbell, 7.5, 7.5},
		{"rung plus within eps", dumbbell, 7.5 + 1e-10, 7.5},
		{"rung plus outside eps", dumbbell, 7.5 + 1e-7, 10},
		{"rung plus exactly eps", dumbbell, 7.5 + 1e-9, 7.5},
		{"rung minus outside eps", dumbbell, 7.5 - 1e-7, 7.5},
		{"below the bottom", dumbbell, 1, 2.5},
		{"zero", dumbbell, 0, 2.5},
		{"at the top", dumbbell, 20, 20},
		{"top plus within eps", dumbbell, 20 + 1e-10, 20},
		{"top plus outside eps", dumbbell, 20 + 1e-7, 25},
		{"one step past the top", dumbbell, 25, 25},
		{"one step past plus within eps", dumbbell, 25 + 1e-10, 25},
		{"one step past plus outside eps", dumbbell, 25 + 1e-7, 30},
		{"one step past minus within eps", dumbbell, 25 - 1e-10, 25},
		{"half a step past the top", dumbbell, 22.5, 25},
		{"no step: a rung", fixed, 15, 15},
		{"no step: between", fixed, 11, 15},
		{"no step: top plus within eps", fixed, 15 + 1e-10, 15},
		{"no step: top plus outside eps", fixed, 15 + 1e-7, 15 + 1e-7},
		{"no step: past the top is the number itself", fixed, 20, 20},
		{"no step: fractional past the top", fixed, 15.5, 15.5},
		{"barbell: zero", barbell, 0, 0},
		{"barbell: between", barbell, 3, 5},
		{"barbell: past the top", barbell, 7, 10},
		{"assist: between rungs", assist, 12, 15},
		{"assist: past the top, no step", assist, 21, 21},
		{"no rungs", empty, 5, 5},
		{"no rungs, fractional", empty, 5.5, 5.5},
		{"a step and no rungs: off the grid", emptyStep, 12, 15},
		{"a step and no rungs: on the grid", emptyStep, 10, 10},
		{"a step and no rungs: on the grid plus within eps", emptyStep, 10 + 1e-10, 10},
		{"a step and no rungs: on the grid plus outside eps", emptyStep, 10 + 1e-7, 15},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.AtLeast(c.min); got != c.want {
				t.Errorf("AtLeast(%v) = %v, want %v", c.min, got, c.want)
			}
		})
	}
}

func TestSteps(t *testing.T) {
	for _, c := range []struct {
		name     string
		im       workout.Implement
		from, to float64
		want     int
	}{
		{"the same load", dumbbell, 5, 5, 0},
		{"to is from plus within eps", dumbbell, 5, 5 + 1e-10, 0},
		{"to is from plus outside eps, no rung between", dumbbell, 5, 5 + 1e-7, 0},
		{"lighter", dumbbell, 10, 5, 0},
		{"one rung up", dumbbell, 5, 7.5, 1},
		{"a rung at from is not counted", dumbbell, 5, 10, 2},
		{"a rung at to is counted", dumbbell, 3, 5, 1},
		{"a rung at from plus within eps is not counted", dumbbell, 5 - 1e-10, 7.5, 1},
		{"a rung at from plus outside eps is counted", dumbbell, 5 - 1e-7, 7.5, 2},
		{"a rung at to plus within eps is counted", dumbbell, 3, 7.5 - 1e-10, 2},
		{"a rung at to plus outside eps is not counted", dumbbell, 3, 7.5 - 1e-7, 1},
		{"a rung at from plus exactly eps is not counted", dumbbell, 5 - 1e-9, 7.5, 1},
		{"a rung at to plus exactly eps is counted", dumbbell, 3, 7.5 - 1e-9, 2},
		{"to is from plus exactly eps, a rung inside the window", barbell, -2e-9, -1e-9, 0},
		{"off the ladder at both ends still counts the rungs passed", dumbbell, 4, 8, 2},
		{"off the ladder, one rung", dumbbell, 4, 6, 1},
		{"no rung between", dumbbell, 5.5, 7, 0},
		{"the whole ladder", dumbbell, 0, 20, 9},
		{"a step to the top and past it", dumbbell, 15, 30, 4},
		{"from the top to one step past", dumbbell, 20, 25, 1},
		{"from the top to the top plus within eps", dumbbell, 20, 20 + 1e-10, 0},
		{"from the top to the top plus outside eps", dumbbell, 20, 20 + 1e-7, 0},
		{"from off the grid past the top", dumbbell, 22, 30, 2},
		{"both on the grid past the top", dumbbell, 25, 30, 1},

		{"no step: to a rung", fixed, 10, 15, 1},
		{"no step: past the top counts one more", fixed, 10, 20, 2},
		{"no step: from the bottom past the top", fixed, 5, 20, 3},
		{"no step: from the top past the top", fixed, 15, 20, 1},
		{"no step: from off the rungs past the top", fixed, 12, 20, 2},
		{"no step: to the top plus within eps", fixed, 10, 15 + 1e-10, 1},
		{"no step: to the top plus outside eps", fixed, 10, 15 + 1e-7, 2},
		{"no step: to the top plus exactly eps", fixed, 10, 15 + 1e-9, 1},
		{"no step: both past the top", fixed, 20, 25, 1},

		{"pin stack: rung to step", pinStack, 5, 10, 1},
		{"pin stack: three steps", pinStack, 5, 20, 3},
		{"pin stack: off the grid at the end", pinStack, 5, 22, 3},
		{"pin stack: both on the grid past the top", pinStack, 25, 35, 2},
		{"pin stack: from off the grid", pinStack, 27, 35, 2},
		{"pin stack: from the grid to the grid", pinStack, 20, 30, 2},
		{"pin stack: from a step minus within eps", pinStack, 20 - 1e-10, 30, 2},
		{"pin stack: from a step minus outside eps", pinStack, 20 - 1e-7, 30, 3},
		{"pin stack: to a step minus within eps", pinStack, 20, 30 - 1e-10, 2},
		{"pin stack: to a step minus outside eps", pinStack, 20, 30 - 1e-7, 1},
		{"pin stack: from a step minus exactly eps", pinStack, 25 - 1e-9, 35, 2},
		{"pin stack: to a step minus exactly eps", pinStack, 20, 30 - 1e-9, 2},
		{"barbell: off zero", barbell, 0, 5, 1},
		{"barbell: past the top", barbell, 0, 10, 2},
		{"barbell: lighter", barbell, 5, 0, 0},

		{"no rungs", empty, 5, 20, 0},
		{"a step and no rungs", emptyStep, 5, 20, 0},

		{"inverted: two rungs", assist, 20, 10, 2},
		{"inverted: one rung", assist, 20, 15, 1},
		{"inverted: more assist is lighter", assist, 10, 20, 0},
		{"inverted: off the ladder counts the rung left", assist, 20, 12, 2},
		{"inverted: to a rung minus within eps", assist, 20, 15 + 1e-10, 1},
		{"inverted: the same load", assist, 10, 10, 0},
		{"inverted stack: past the top", invStack, 35, 25, 2},
		{"inverted stack: to the rung", invStack, 10, 5, 1},
		{"inverted stack: lighter", invStack, 5, 10, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.im.Steps(c.from, c.to); got != c.want {
				t.Errorf("Steps(%v, %v) = %d, want %d (inverted=%v)", c.from, c.to, got, c.want, c.im.Inverted)
			}
		})
	}
}
