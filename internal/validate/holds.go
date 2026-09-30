package validate

import (
	"sort"
	"strings"

	"workouter-api/internal/model"
)

// heldNotDropped catches a hold carried out by deletion.
//
// "Do not increase pressing" is not "stop pressing". A held movement that
// vanishes from the week is rule 1's downward ratchet, arriving through a
// caution.
//
// A warning, not an error, and only at week level. Which movement covers a
// pattern is a choice, and a week that swaps one press for another is fine; a
// week with no press at all is the thing worth saying out loud. Blocking on it
// would be the validator deciding the plan.
func heldNotDropped(ds []model.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	prescribed := map[string]bool{}
	for _, d := range ds {
		for _, e := range d.Exercises {
			prescribed[e.PatternID] = true
		}
	}
	for _, c := range f.Constraints {
		if c.Level != LevelHold || c.All || len(c.Movements) == 0 {
			continue
		}
		var trained, found int
		for id := range c.Movements {
			if _, ok := f.LastCarried[id]; ok {
				trained++
			}
			if prescribed[id] {
				found++
			}
		}
		// Nothing he has ever trained: there is no habit to have dropped.
		if trained == 0 || found > 0 {
			continue
		}
		ids := make([]string, 0, len(c.Movements))
		for id := range c.Movements {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		add(Warn, "held-not-dropped", "week",
			"%s holds these, it does not remove them, and none appears this week: %s",
			c.ID, strings.Join(ids, ", "))
	}
	return out
}
