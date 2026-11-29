package validate

import (
	"fmt"
	"strings"

	"workouter-api/internal/workout"
)

// unearnedSteps warns where a load steps up from what the movement last
// carried and L3 does not allow it: the reps have not earned the step, or
// they have and the last session was hard or hurt. A warning, not an error:
// the person may have asked for heavier, which the facts do not carry, and the
// agent can keep the step by submitting it again.
//
// A step that is only allowed (the hold's way back, HoldBack) is not judged,
// and neither is a lighter week or a load some constraint already limits.
func unearnedSteps(ds []workout.PlanDay, week int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)
	if f.Lighter {
		return nil
	}
	for _, d := range ds {
		for ei, e := range d.Exercises {
			last, known := f.LastCarried[e.PatternID]
			if e.TargetWeightKg == nil || !known || !comparable(e, last, f) {
				continue
			}
			im, name := resolveImplement(e.Implement, e.PatternID, f)
			if name == "" {
				continue
			}
			lc, ok := NextLoad(e.PatternID, week, f)
			if !ok || lc.Up == 0 || lc.HoldBack {
				continue
			}
			base := last.LoadKg
			if !im.Inverted && last.TopKg > base {
				base = last.TopKg
			}
			w := *e.TargetWeightKg
			if !heavierThan(w, base, im) {
				continue
			}
			show := func(x float64) string {
				if im.Inverted {
					return "assist " + kg(x)
				}
				return kg(x)
			}
			why := ""
			switch {
			case !last.Earned:
				why = "not earned"
				if last.RepTop > 0 && len(last.Reps) > 0 {
					parts := make([]string, len(last.Reps))
					for i, r := range last.Reps {
						parts[i] = fmt.Sprint(r)
					}
					why += fmt.Sprintf(" (every set must reach %d; last %s)", last.RepTop, strings.Join(parts, "/"))
				}
			case last.Pain:
				why = "but the last session had pain"
			case strings.EqualFold(last.Difficulty, "hard"):
				why = "but the last session was hard"
			default:
				continue
			}
			add(Warn, "unearned", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s: %s steps up from %s, %s: hold %s unless they asked for heavier",
				e.PatternID, show(w), show(base), why, show(base))
		}
	}
	return out
}
