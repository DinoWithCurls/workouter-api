package ingest

import (
	"testing"

	"workouter-api/internal/digest"
	"workouter-api/internal/model"
)

func kg(v float64) *float64 { return &v }

var gym = model.GymProfile{
	Implements: map[string]model.Implement{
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
