package validate

import (
	"fmt"
	"math"

	"workouter-api/internal/model"
)

// FirstAssistShare is the least assist a never-logged movement on an assist
// stack may start at, as a share of bodyweight. Published guidance starts
// assistance at 50-80% of bodyweight, whatever allows 8-10 clean reps. It is a
// minimum, so more assist always passes. A share, not a kilogram figure, so it
// holds for someone who is not him. A var so a caller can try another value
// (cmd/validate -assist-share).
var FirstAssistShare = 0.65

// firstLoads refuses a first prescription that starts at the hard end of a
// counterweighted machine.
//
// The rules tell the model a new movement gets "the lightest sensible rung", and
// on an assist stack the lightest NUMBER is the most work: 5kg of assist at 91kg
// bodyweight is an 86kg pull-up, for a man who has never logged one. A first
// prescription has no history to compare against, so only this check catches it.
func firstLoads(ds []model.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)
	if f.BodyweightKg <= 0 {
		return nil
	}
	for _, d := range ds {
		for ei, e := range d.Exercises {
			if e.TargetWeightKg == nil {
				continue
			}
			im, name := resolveImplement(e.Implement, e.PatternID, f)
			if name == "" || !im.Inverted {
				continue
			}
			// Assist at or above bodyweight leaves nothing to lift, and "at least
			// this much assist" alone would accept it.
			if f.BodyweightKg > 0 && *e.TargetWeightKg >= f.BodyweightKg {
				add(Error, "first-load", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
					"%s: %s of assist is at least the %s bodyweight and leaves nothing to lift. Set targetWeightKg below %s",
					e.PatternID, kg(*e.TargetWeightKg), kg(f.BodyweightKg), kg(f.BodyweightKg))
				continue
			}
			if _, logged := f.LastCarried[e.PatternID]; logged {
				continue
			}
			real := f.BodyweightKg - *e.TargetWeightKg
			floor := f.BodyweightKg * FirstAssistShare
			if *e.TargetWeightKg >= floor-1e-9 {
				continue
			}
			// Name the number that passes. Told only that 5kg was wrong, the
			// model oscillated between values.
			add(Error, "first-load", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s has never been logged and %s of assist leaves %s to lift, too much of a %s bodyweight for a first session; "+
					"on this machine a BIGGER number is easier. Set targetWeightKg to %s or more, and below %s",
				e.PatternID, kg(*e.TargetWeightKg), kg(real), kg(f.BodyweightKg),
				kg(firstRungAtLeast(floor, im)), kg(f.BodyweightKg))
		}
	}
	return out
}

// FirstAssist is the least assist a never-logged movement on an inverted ladder
// may start at, on a rung: the number the first-load refusal names. Only for a
// movement with one implement, as the check resolves an unnamed one.
func FirstAssist(id string, f Facts) (float64, bool) {
	if f.BodyweightKg <= 0 {
		return 0, false
	}
	if _, logged := f.LastCarried[id]; logged {
		return 0, false
	}
	im, name := resolveImplement("", id, f)
	if name == "" || !im.Inverted {
		return 0, false
	}
	return firstRungAtLeast(f.BodyweightKg*FirstAssistShare, im), true
}

// firstRungAtLeast is the smallest number on im's ladder that is at least min.
func firstRungAtLeast(min float64, im model.Implement) float64 {
	top := 0.0
	for _, r := range im.Rungs {
		if r >= min-1e-9 {
			return r
		}
		top = math.Max(top, r)
	}
	if im.BeyondStep <= 0 {
		return min
	}
	return top + math.Ceil((min-top)/im.BeyondStep-1e-9)*im.BeyondStep
}
