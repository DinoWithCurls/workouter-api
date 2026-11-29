package validate

import (
	"fmt"
	"strings"

	"workouter-api/internal/workout"
)

// setsChanged warns of a movement kept from last week's same day with a
// different number of sets, one finding a day.
//
// Sets carry over with the movement; only a lighter week or a first week sets
// them afresh. A warning and not an error: a change can be judgement, a pain
// note or a day that shrank. It does not apply where there is no last week to
// compare with, or on a lighter week.
func setsChanged(ds []workout.PlanDay, f Facts) []Finding {
	if f.Lighter {
		return nil
	}
	var out []Finding
	add := adder(&out)

	for _, d := range ds {
		last := f.LastSets[d.DayNumber]
		var changed []string
		for _, e := range d.Exercises {
			if was, ok := last[e.PatternID]; ok && e.TargetSets > 0 && e.TargetSets != was {
				changed = append(changed, fmt.Sprintf("%s %d (last week %d)", e.PatternID, e.TargetSets, was))
			}
		}
		if len(changed) > 0 {
			add(Warn, "sets", fmt.Sprintf("day %d", d.DayNumber),
				"sets differ from last week's for kept movements: %s; sets carry over with the movement unless there is a reason",
				strings.Join(changed, ", "))
		}
	}
	return out
}
