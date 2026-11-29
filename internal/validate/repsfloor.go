package validate

import (
	"fmt"
	"regexp"

	"workouter-api/internal/workout"
)

// countRange is a rep target that is a plain count or a low-high range, the
// only shapes whose top means "reps to reach". "20 min" and "30s" are time,
// "10 each side" is counted per side, and none of them compare to a set.
var countRange = regexp.MustCompile(`^\s*\d+(?:\s*-\s*\d+)?\s*$`)

// repsLowered refuses a rep range that comes down at a load that did not go
// up.
//
// L3 raises the load once the top of the range is reached; it never lowers
// the range to make the same load look easier. A movement done 12, 12, 12 at a
// load and prescribed 8-10 at that load is being walked backwards, which no
// other check sees: the load is held, so reduction is silent, and the reps are
// a legal shape. The range may stay or rise at a held or lower load; it comes
// down only with the load (a step up, a lighter week, or pain).
func repsLowered(ds []workout.PlanDay, f Facts) []Finding {
	if f.Lighter {
		return nil
	}
	var out []Finding
	add := adder(&out)

	for _, d := range ds {
		for ei, e := range d.Exercises {
			last, known := f.LastCarried[e.PatternID]
			if !known || last.FewestReps <= 0 || last.Pain || !sameLadder(e, last, f) {
				continue
			}
			top, ok := RepTop(e.TargetReps)
			if !ok || !countRange.MatchString(e.TargetReps) || top >= last.FewestReps {
				continue
			}
			at := "bodyweight"
			if e.TargetWeightKg == nil {
				// An unloaded slot is only comparable to an unloaded last time.
				if last.LoadKg != 0 {
					continue
				}
			} else {
				now, ok1 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
				was, ok2 := effective(last.LoadKg, e.Implement, e.PatternID, f)
				// Same ladder, so the slot's implement reads the last load too.
				// Effective is bodyweight less the number on an assist stack, so
				// "not above" is the same comparison on both ladders.
				if !ok1 || !ok2 || now > was+1e-9 {
					continue
				}
				at = kg(*e.TargetWeightKg)
			}
			add(Error, "reps-lowered", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s asks for at most %d reps at %s, fewer than the %d done on every set last time; at a load held or lower the range does not come down",
				e.PatternID, top, at, last.FewestReps)
		}
	}
	return out
}

// sameLadder is comparable, widened by one case: a history row that never
// recorded its implement was lifted on the movement's first, as the history
// legend reads it. Most logged rows record none, so without this a movement
// with two ladders (a pin stack and plate-loaded) would never be compared.
func sameLadder(e workout.PlanExercise, last Carried, f Facts) bool {
	if comparable(e, last, f) {
		return true
	}
	names := f.MovementImplements[e.PatternID]
	return !last.Outgrown && last.Implement == "" && len(names) > 0 && e.Implement == names[0]
}
