package validate

import (
	"fmt"
	"strings"

	"workouter-api/internal/model"
)

// reductions refuses a load going down for no stated reason.
//
// The other checks guard the upward direction, so without this one a week that
// quietly walked loads DOWN would pass clean -- and rule 1 is about exactly
// that: "every way a person avoids work reads as missing data, and missing data
// must not read as reduce".
//
// A reduction is legitimate for four reasons and they are all visible here: a
// constraint covering the movement (`light` asks for lighter, and that is the
// whole point of it), pain on the last exposure, a last exposure logged as
// hard or not completed, or a lighter week, which lowers loads by definition.
// Anything else is the ratchet.
//
// A lighter SECOND slot is not a reduction when another slot of the same
// movement in the week still carries the load: that is a heavy day and a light
// day, and the movement as a whole has not come down. Keeping triceps pushdown
// at 30 on day 1 and adding a lighter one on day 4 is not a drop.
func reductions(ds []model.PlanDay, week int, f Facts) []Finding {
	if f.Ease {
		return nil
	}
	var out []Finding
	add := adder(&out)

	covered := map[string]bool{}
	for _, c := range f.Constraints {
		if week > 0 && c.FromWeek > week {
			continue
		}
		if c.Level != LevelLight && c.Level != LevelBlock {
			continue
		}
		if c.All {
			return nil
		}
		for id := range c.Movements {
			covered[id] = true
		}
	}

	heaviest := map[string]float64{}
	for _, d := range ds {
		for _, e := range d.Exercises {
			if e.TargetWeightKg == nil {
				continue
			}
			if w, ok := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f); ok {
				if cur, seen := heaviest[e.PatternID]; !seen || w > cur {
					heaviest[e.PatternID] = w
				}
			}
		}
	}

	for _, d := range ds {
		for ei, e := range d.Exercises {
			if e.TargetWeightKg == nil || covered[e.PatternID] {
				continue
			}
			last, known := f.LastCarried[e.PatternID]
			if !known || last.Pain || last.Incomplete || strings.EqualFold(last.Difficulty, "hard") {
				continue
			}
			if !comparable(e, last, f) {
				continue
			}
			now, ok1 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
			was, ok2 := effective(last.LoadKg, last.Implement, e.PatternID, f)
			if !ok1 || !ok2 || now >= was-1e-9 || heaviest[e.PatternID] >= was-1e-9 {
				continue
			}
			// The model wrote assist numbers, so it is told assist numbers: the
			// effective loads above decide the refusal, but "or more" against
			// them is backwards on a machine where more assist is lighter.
			verb, moved := "drops", fmt.Sprintf("%s -> %s", kg(was), kg(now))
			fix := "or more"
			if onAssistStack(e.Implement, e.PatternID, f) {
				verb, moved = "goes", fmt.Sprintf("%s -> %s of assist, a lighter load,", kg(last.LoadKg), kg(*e.TargetWeightKg))
				fix = "or less (on an assist stack less assist is heavier)"
			}
			add(Error, "reduction", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s %s %s with nothing asking for it; the last exposure reported no pain, was not hard, and was completed. "+
					"Set targetWeightKg to %s %s; to ease off without a reason, hold the load and lower the reps",
				e.PatternID, verb, moved, kg(last.LoadKg), fix)
		}
	}
	return out
}
