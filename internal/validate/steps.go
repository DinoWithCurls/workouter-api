package validate

import (
	"fmt"
	"math"

	"workouter-api/internal/model"
)

// stepSizes refuses a load that climbs more than MaxSteps rungs in one week.
//
// A step is counted on the implement's own ladder (`gym-profile.json`), never as
// a percentage: pin stacks move only in 5kg, dumbbells in 2.5 with one odd 3,
// plate-loaded and Smith in 5kg total. A percentage cap would refuse the
// smallest possible step on every load under 50kg. Whether the step is EARNED
// (reps at the top of the range, rule 3) is the model's judgement and not
// checked here.
//
// On an assist stack the ladder is read backwards: a smaller number is the
// heavier set, so the steps are counted downward.
func stepSizes(ds []model.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)
	if f.MaxSteps <= 0 {
		return nil
	}
	for _, d := range ds {
		for ei, e := range d.Exercises {
			if e.TargetWeightKg == nil {
				continue
			}
			last, known := f.LastCarried[e.PatternID]
			if !known {
				continue
			}
			// Two ladders are not comparable -- the overhead_triceps_extension
			// case, 7.5 on a dumbbell against 20 on a pin stack. Only a
			// movement with more than one ladder AND unconfirmed sides is
			// skipped; an unrecorded implement on a one-ladder movement is not
			// ambiguous, and most logged rows never recorded one.
			if !comparable(e, last, f) {
				continue
			}
			im, name := resolveImplement(e.Implement, e.PatternID, f)
			if name == "" {
				continue
			}
			base := last.LoadKg
			if !im.Inverted && last.TopKg > base {
				base = last.TopKg
			}
			was, now := base, *e.TargetWeightKg
			if im.Inverted {
				was, now = now, was
			}
			n := stepsBetween(was, now, im)
			if n <= f.MaxSteps {
				continue
			}
			add(Error, "step-size", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s %s -> %s climbs %d steps on the %s ladder; the most in one week is %d. Take one step, or hold the load and raise the reps",
				e.PatternID, kg(base), kg(*e.TargetWeightKg), n, name, f.MaxSteps)
		}
	}
	return out
}

// stepsBetween counts the rungs of im strictly above lo and at or below hi. A
// load that is not itself on the ladder still counts the rungs it passes.
func stepsBetween(lo, hi float64, im model.Implement) int {
	const eps = 1e-9
	if hi <= lo+eps || len(im.Rungs) == 0 {
		return 0
	}
	n := 0
	top := math.Inf(-1)
	for _, r := range im.Rungs {
		if r > lo+eps && r <= hi+eps {
			n++
		}
		top = math.Max(top, r)
	}
	if hi > top+eps {
		if im.BeyondStep <= 0 {
			return n + 1
		}
		for v := top + im.BeyondStep; v <= hi+eps; v += im.BeyondStep {
			if v > lo+eps {
				n++
			}
		}
	}
	return n
}
