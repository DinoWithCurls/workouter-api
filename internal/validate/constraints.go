package validate

import (
	"fmt"

	"workouter-api/internal/model"
)

// constraints checks every slot against what the user or an open issue has
// limited.
//
// A movement already covered by rule 4's own ceiling (`HeldAt`, from an issue's
// `observedOn`) is not checked again at `hold`: the two would fire on the same
// slot for the same reason and say it twice, and the pain-override message
// names the movement it was actually reported on.
func constraints(ds []model.PlanDay, week int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	for _, d := range ds {
		for ei, e := range d.Exercises {
			at := fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1)
			for _, c := range f.Constraints {
				if !c.Applies(e.PatternID) {
					continue
				}
				// FromWeek is inclusive and already carries the difference
				// between an issue and a hold. An unknown week fails closed.
				if week > 0 && c.FromWeek > week {
					continue
				}
				if c.Level == LevelBlock {
					add(Error, "constraint", at,
						"%s is blocked while %s is open", e.PatternID, c.ID)
					continue
				}
				lastC, known := f.LastCarried[e.PatternID]
				last := lastC.LoadKg
				if !known {
					// No history. "Lighter than last carried" is undefined for a
					// movement never logged, so without this branch a NEW movement
					// carrying a constrained pattern would pass silently.
					//
					// A constraint that lets in anything it has no history for is
					// not a constraint. While a joint is being eased, a movement that
					// loads it and has never been tried is the one thing there is no
					// evidence for at any weight.
					//
					// Only `light` and `block` refuse a new movement. Refusing one
					// under `hold` would pull against heldNotDropped, which exists
					// to catch a hold carried out by deletion: bringing the held
					// pattern back into the week would be refused for being new.
					//
					// `hold` means do not increase the load. A movement with no
					// history has no load to increase, so it violates nothing;
					// refusing it makes the hold un-satisfiable, because every
					// way of keeping the pattern in the week is either an
					// increase or a new movement. `light` and `block` are about
					// the joint rather than the number, and there a movement
					// never tried is the one thing no evidence covers.
					//
					// Not applied to `All` either: a blanket hold on loads would
					// turn "add no weight" into "change nothing".
					if !c.All && c.Level != LevelHold {
						add(Error, "constraint", at,
							"%s is new — no logged history — and loads what %s covers; not the week to introduce it",
							e.PatternID, c.ID)
					}
					continue
				}
				if !comparable(e, lastC, f) {
					// The hold and the lighter-than rule are both comparisons of
					// two numbers, and two numbers on two different ladders do
					// not compare. overhead_triceps_extension at 20 on a pin
					// stack is not above "the 7.5kg last carried" -- a dumbbell.
					continue
				}
				if e.TargetWeightKg == nil {
					// It has been logged, and this week it carries no load at all.
					// Nothing to hold and nothing to lighten -- a bodyweight
					// slot is what "prefer a gentler variant" asks for, not a
					// violation of it. Checked AFTER the no-history branch on
					// purpose: a movement that is both new and unloaded is still
					// new, and a bodyweight step-up still bends a knee that is
					// being rested.
					continue
				}
				w, okNow := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
				lastEff, okWas := effective(last, lastC.Implement, e.PatternID, f)
				if !okNow || !okWas {
					continue
				}
				last = lastEff
				switch c.Level {
				case LevelHold:
					if _, dup := f.HeldAt[e.PatternID]; dup {
						continue
					}
					// One session lifted under its plan does not become the
					// load the hold caps at; see Carried.HoldKg.
					ceil, okCeil := effective(lastC.heldAt(), lastC.Implement, e.PatternID, f)
					if okCeil && w > ceil+1e-9 {
						if onAssistStack(e.Implement, e.PatternID, f) {
							add(Error, "constraint", at,
								"%s at %s of assist is less assist than the %s of assist it is held at (less assist is heavier); %s holds it",
								e.PatternID, kg(*e.TargetWeightKg), kg(lastC.heldAt()), c.ID)
						} else {
							add(Error, "constraint", at,
								"%s at %s is above the %s it is held at; %s holds it",
								e.PatternID, kg(w), kg(ceil), c.ID)
						}
					}
				case LevelLight:
					if w >= last-1e-9 {
						if onAssistStack(e.Implement, e.PatternID, f) {
							add(Error, "constraint", at,
								"%s at %s of assist is not more assist than the %s of assist last carried; %s asks for lighter (more assist)",
								e.PatternID, kg(*e.TargetWeightKg), kg(lastC.LoadKg), c.ID)
						} else {
							add(Error, "constraint", at,
								"%s at %s is not lighter than the %s last carried; %s asks for lighter",
								e.PatternID, kg(w), kg(last), c.ID)
						}
					}
				}
			}
		}
	}
	return out
}

// BlockedBy is the ids of the constraints that forbid a movement outright in
// week, in the order given. An unknown week (0) fails closed: every block counts.
func BlockedBy(id string, week int, cs []Constraint) []string {
	var by []string
	for _, c := range cs {
		if c.Level == LevelBlock && (week <= 0 || c.FromWeek <= week) && c.Applies(id) {
			by = append(by, c.ID)
		}
	}
	return by
}
