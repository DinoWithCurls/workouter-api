package validate

import (
	"fmt"
	"strings"

	"workouter-api/internal/workout"
)

// reductions refuses a load going down for no stated reason.
//
// The other checks guard the upward direction, so without this one a week that
// quietly walked loads DOWN would pass clean -- and the loads rules are about
// exactly that: avoiding work must never ratchet loads down, and missing data
// is not a reason to reduce.
//
// A reduction is legitimate for three reasons, and a return and they are all visible here: a
// constraint covering the movement (`light` asks for lighter, and that is the
// whole point of it), two exposures in a row logged as hard or not completed
// with no pain, or a lighter week, which lowers loads by definition. Pain
// holds a load and never lowers it; a movement back after a week or more out
// for pain returns at its last load without pain, which may be below the one
// that hurt. Anything else is the ratchet.
//
// A lighter SECOND slot is not a reduction when another slot of the same
// movement in the week still carries the load: that is a heavy day and a light
// day, and the movement as a whole has not come down. Keeping triceps pushdown
// at 30 on day 1 and adding a lighter one on day 4 is not a drop.
func reductions(ds []workout.PlanDay, week int, f Facts) []Finding {
	if f.Lighter {
		return nil
	}
	var out []Finding
	add := adder(&out)

	covered := map[string]bool{}
	for _, c := range f.Constraints {
		if !c.InForce(week) {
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
			if !known || !comparable(e, last, f) {
				continue
			}
			now, ok1 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
			was, ok2 := effective(last.LoadKg, last.Implement, e.PatternID, f)
			if !ok1 || !ok2 || now >= was-1e-9 || heaviest[e.PatternID] >= was-1e-9 {
				continue
			}
			if last.ReturnKg > 0 {
				if back, ok := effective(last.ReturnKg, last.Implement, e.PatternID, f); ok && now >= back-1e-9 {
					// Back from pain at its last load without pain.
					continue
				}
			}
			if last.MayLower() {
				// Allowed, but one step down at most.
				at := fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1)
				if im, name := resolveImplement(e.Implement, e.PatternID, f); name != "" && f.MaxSteps > 0 {
					if n := im.Steps(*e.TargetWeightKg, last.LoadKg); n > f.MaxSteps {
						add(Error, "reduction", at,
							"%s %s -> %s drops %d steps on the %s ladder; two bad sessions in a row allow one step down. "+
								"Set targetWeightKg to %s, one step below the last %s",
							e.PatternID, kg(last.LoadKg), kg(*e.TargetWeightKg), n, name, kg(im.Below(last.LoadKg)), kg(last.LoadKg))
					}
				}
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
			} else if loaded := loadedImplements(f.MovementImplements[e.PatternID]); len(loaded) > 0 && (*e.TargetWeightKg == 0 || e.Implement == bodyweight) {
				// A load of nothing, or on bodyweight, drops the whole load; say which
				// implements carry one.
				fix += " on " + strings.Join(loaded, " or ") + "; bodyweight alone carries no load"
			}
			add(Error, "reduction", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s %s %s with nothing asking for it: one bad session or pain holds the load, and only two sessions in a row "+
					"that were hard or not completed, with no pain, may come down one step. "+
					"Set targetWeightKg to %s %s; to ease off without a reason, hold the load and lower the reps",
				e.PatternID, verb, moved, kg(last.LoadKg), fix)
		}
	}
	return out
}

const bodyweight = "bodyweight"

// loadedImplements is the implements a movement can carry a load on, in their
// listed order: everything but bodyweight.
func loadedImplements(names []string) []string {
	var out []string
	for _, n := range names {
		if n != bodyweight {
			out = append(out, n)
		}
	}
	return out
}
