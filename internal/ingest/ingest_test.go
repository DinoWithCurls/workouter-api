package ingest

import (
	"testing"

	"workouter-api/internal/digest"
	"workouter-api/internal/workout"
)

func kg(v float64) *float64 { return &v }

var gym = workout.GymProfile{
	Implements: map[string]workout.Implement{
		"plate_loaded": {},
		"dumbbell":     {},
		"assist_stack": {Inverted: true},
	},
	Movements: map[string][]string{
		"leg_press":     {"plate_loaded"},
		"curl":          {"dumbbell", "plate_loaded"},
		"assisted_pull": {"assist_stack"},
	},
}

func ex(week, day int, load float64, order int) digest.Exposure {
	return digest.Exposure{Week: week, Day: day, WeightKg: kg(load), Reps: []int{10}, Order: order}
}

func TestLaterNeedsAGreaterOrderOnBothSides(t *testing.T) {
	for _, c := range []struct {
		name      string
		prev, cur int
		want      bool
	}{
		{"done later", 2, 4, true},
		{"same place", 3, 3, false},
		{"done earlier", 4, 2, false},
		{"earlier one not recorded", 0, 4, false},
		{"this one not recorded", 2, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, c.prev), ex(2, 1, 100, c.cur)}, gym)
			if got[2].later != c.want {
				t.Errorf("later = %v, want %v", got[2].later, c.want)
			}
		})
	}
}

func TestLaterIsJudgedAcrossAWeekBoundary(t *testing.T) {
	got := flagWeeks("leg_press", []digest.Exposure{ex(1, 4, 100, 2), ex(2, 1, 100, 5)}, gym)
	if got[1].later || !got[2].later {
		t.Errorf("later by week = %v, want only week 2", got)
	}
}

// A collapsed week's row shows its last exposure, so only that one decides.
func TestLaterOfACollapsedWeekIsTheShownExposures(t *testing.T) {
	// The middle one came later than the first; the last came earlier than the middle.
	got := flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, 2), ex(1, 3, 100, 5), ex(1, 5, 100, 1)}, gym)
	if got[1].later {
		t.Error("a week whose shown exposure was not later was marked later because an earlier one was: later = true, want false")
	}
	// And the other way round.
	got = flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, 5), ex(1, 3, 100, 1), ex(1, 5, 100, 3)}, gym)
	if !got[1].later {
		t.Error("a week whose shown exposure was later was not marked: later = false, want true")
	}
}

func TestDroppedReadsTheDirectionOfTheImplement(t *testing.T) {
	for _, c := range []struct {
		name      string
		id        string
		impl      string
		prev, cur float64
		want      bool
	}{
		{"a lighter load", "curl", "dumbbell", 20, 15, true},
		{"a heavier load", "curl", "dumbbell", 15, 20, false},
		{"less assist is harder", "assisted_pull", "assist_stack", 30, 20, false},
		{"more assist is lighter", "assisted_pull", "assist_stack", 20, 30, true},
		{"the only implement, none recorded", "assisted_pull", "", 20, 30, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := ex(1, 1, c.prev, 0), ex(2, 1, c.cur, 0)
			a.Implement, b.Implement = c.impl, c.impl
			if got := flagWeeks(c.id, []digest.Exposure{a, b}, gym)[2].dropped; got != c.want {
				t.Errorf("dropped = %v, want %v", got, c.want)
			}
		})
	}
}

func TestChangingImplementIsNotADrop(t *testing.T) {
	a, b := ex(1, 1, 30, 0), ex(2, 1, 20, 0)
	a.Implement, b.Implement = "plate_loaded", "dumbbell"
	if flagWeeks("curl", []digest.Exposure{a, b}, gym)[2].dropped {
		t.Error("30kg on one implement to 20kg on another was called a drop: dropped = true, want false")
	}
	// The next exposure is measured from the new implement's load.
	c := ex(3, 1, 15, 0)
	c.Implement = "dumbbell"
	if !flagWeeks("curl", []digest.Exposure{a, b, c}, gym)[3].dropped {
		t.Error("20kg to 15kg on the same implement after a change was not a drop: dropped = false, want true")
	}
}

func TestDroppedStillCountsAnyExposureInTheWeek(t *testing.T) {
	got := flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, 0), ex(2, 1, 90, 0), ex(2, 4, 90, 0)}, gym)
	if !got[2].dropped {
		t.Errorf("a load that fell on day 1 and held on day 4: dropped = %v, want true for the week", got[2].dropped)
	}
}

// A week's row shows its heaviest exposure on the implement the last one was
// lifted on: the smallest number on an assist stack, the later of two equal,
// and the last where the last carried no load.
func TestHeaviestIsTheWeeksHeaviestLoadOnTheLastsImplement(t *testing.T) {
	on := func(e digest.Exposure, impl string) digest.Exposure { e.Implement = impl; return e }
	asked := func(e digest.Exposure, kg float64) digest.Exposure { e.Prescribed = &kg; return e }
	noLoad := digest.Exposure{Week: 1, Day: 5, Reps: []int{10}}
	for _, c := range []struct {
		name string
		id   string
		exs  []digest.Exposure
		want int
	}{
		{"one session", "leg_press", []digest.Exposure{ex(1, 1, 100, 0)}, 0},
		{"heavy then light", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), ex(1, 4, 90, 0)}, 0},
		{"light then heavy", "leg_press", []digest.Exposure{ex(1, 1, 90, 0), ex(1, 4, 100, 0)}, 1},
		{"heaviest in the middle", "leg_press", []digest.Exposure{ex(1, 1, 90, 0), ex(1, 3, 100, 0), ex(1, 5, 95, 0)}, 1},
		{"two at the same load: the last", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), ex(1, 4, 100, 0)}, 1},
		{"three at the top: the last of them", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), ex(1, 3, 100, 0), ex(1, 5, 90, 0)}, 1},
		{"a last session lowered below its plan: the last", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), asked(ex(1, 4, 90, 0), 100)}, 1},
		{"a light day that met its plan: the heavy one", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), asked(ex(1, 4, 90, 0), 90)}, 0},
		{"a last session lifted over its plan is still the lighter", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), asked(ex(1, 4, 90, 0), 80)}, 0},
		{"an assist stack lowered below its plan: more assist, the last", "assisted_pull", []digest.Exposure{ex(1, 1, 40, 0), asked(ex(1, 4, 50, 0), 40)}, 1},
		{"an assist stack, two at the same assist: the last", "assisted_pull", []digest.Exposure{ex(1, 1, 40, 0), ex(1, 4, 40, 0)}, 1},
		{"an assist stack: the least assist is the heavier", "assisted_pull", []digest.Exposure{ex(1, 1, 40, 0), ex(1, 4, 50, 0)}, 0},
		{"another implement is not compared", "curl", []digest.Exposure{on(ex(1, 1, 20, 0), "plate_loaded"), on(ex(1, 4, 10, 0), "dumbbell")}, 1},
		{"the last carried no load", "leg_press", []digest.Exposure{ex(1, 1, 100, 0), noLoad}, 1},
		{"an earlier one carried none", "leg_press", []digest.Exposure{noLoad, ex(1, 4, 90, 0)}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := heaviest(c.id, c.exs, gym); got != c.want {
				t.Errorf("heaviest = %d, want %d", got, c.want)
			}
		})
	}
}

// The later flag describes the exposure the row shows, which is no longer
// always the week's last.
func TestLaterFollowsTheHeavierExposureNotTheLast(t *testing.T) {
	// Week 1's heavy day came later in its session than the exposure before it
	// (none); week 2's heavy day came first, and its light day later.
	got := flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, 1), ex(2, 1, 100, 1), ex(2, 4, 90, 3)}, gym)
	if got[2].later || got[2].shown != 0 {
		t.Errorf("week 2: later = %v, shown = %d, want the heavy day, not later", got[2].later, got[2].shown)
	}
	got = flagWeeks("leg_press", []digest.Exposure{ex(1, 1, 100, 1), ex(2, 1, 100, 4), ex(2, 4, 90, 1)}, gym)
	if !got[2].later || got[2].shown != 0 {
		t.Errorf("week 2: later = %v, shown = %d, want the heavy day, later than week 1's", got[2].later, got[2].shown)
	}
}
