package validate

import (
	"fmt"
	"sort"

	"workouter-api/internal/workout"
)

// midWeekIncreases finds a movement prescribed twice in one week at a higher
// load the second time.
//
// Real weeks never do it: a movement on two days of a week is at the same
// load both times. A load goes up between weeks, on evidence, not inside one,
// so a rise decided before the first session has been lifted is an error.
//
// Checked on whatever days it is given: the days decided so far plus the one
// being submitted during generation, the whole week at the end. So the rise is
// caught where it can still be repaired.
func midWeekIncreases(ds []workout.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	type seen struct {
		day  int
		load float64
		slot int
		// raw is the number as written, which differs from load on an assist stack.
		raw float64
	}
	first := map[string]seen{}
	// Day order, not slice order: a reply may list day 6 before day 3.
	order := make([]int, len(ds))
	for i := range ds {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return ds[order[i]].DayNumber < ds[order[j]].DayNumber })

	for _, di := range order {
		d := ds[di]
		for ei, e := range d.Exercises {
			if e.TargetWeightKg == nil {
				continue
			}
			w, ok0 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
			if !ok0 {
				continue
			}
			prev, ok := first[e.PatternID]
			if !ok {
				first[e.PatternID] = seen{d.DayNumber, w, ei + 1, *e.TargetWeightKg}
				continue
			}
			if w > prev.load+1e-9 {
				at := fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1)
				if onAssistStack(e.Implement, e.PatternID, f) {
					add(Error, "mid-week-rise", at,
						"%s is %s of assist here and %s of assist on day %d; less assist is a rise, and a load rises between weeks, not inside one",
						e.PatternID, kg(*e.TargetWeightKg), kg(prev.raw), prev.day)
				} else {
					add(Error, "mid-week-rise", at,
						"%s is %s here and %s on day %d; a load rises between weeks, not inside one",
						e.PatternID, kg(w), kg(prev.load), prev.day)
				}
			}
		}
	}
	return out
}
