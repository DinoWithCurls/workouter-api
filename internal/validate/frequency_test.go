package validate

import (
	"testing"

	"workouter-api/internal/workout"
)

func TestAMovementIsOnAtMostTwoDaysOfAWeek(t *testing.T) {
	f := gym()
	day := func(n int, ids ...string) workout.PlanDay {
		d := workout.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id})
		}
		return d
	}
	where := func(ds ...workout.PlanDay) []string {
		var out []string
		for _, fd := range Days(ds, 7, f) {
			if fd.Check == "frequency" {
				out = append(out, fd.Where+": "+fd.Message)
			}
		}
		return out
	}

	if got := where(day(1, "dip"), day(4, "dip")); len(got) != 0 {
		t.Errorf("twice a week: %v, want none", got)
	}

	// The third day is told, at the slot, with every day it is on.
	got := where(day(1, "bench", "dip"), day(2, "dip"), day(4, "bench", "dip"))
	want := "day 4 slot 2: dip is on 3 days this week (days 1, 2, 4); a movement is trained at most twice a week"
	if len(got) != 1 || got[0] != want {
		t.Errorf("a third day: %v, want [%s]", got, want)
	}

	// A fourth day is told as well, so the day being planned always sees it.
	if got := where(day(1, "dip"), day(2, "dip"), day(4, "dip"), day(5, "dip")); len(got) != 2 {
		t.Errorf("four days: %v, want the third and fourth told", got)
	}

	// Two slots on one day are one day (the duplicate check's business).
	if got := where(day(1, "dip", "dip"), day(2, "dip")); len(got) != 0 {
		t.Errorf("one day twice: %v, want none", got)
	}

	// Day order, not the order the reply lists them in.
	got = where(day(5, "dip"), day(1, "dip"), day(2, "dip"))
	if len(got) != 1 || got[0][:len("day 5 slot 1")] != "day 5 slot 1" {
		t.Errorf("days listed out of order: %v, want the error on day 5", got)
	}
}
