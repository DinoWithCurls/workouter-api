package validate

import (
	"strings"

	"workouter-api/internal/workout"
)

// rungOK asks whether a load exists on this gym's floor.
//
// The check is the weakest honest form of itself: a prescription that names no
// implement can only be checked against every implement the movement can use,
// and a load is accepted if ANY of them has that rung. A prescription that
// names one is checked against that ladder alone, which is strictly sharper.
//
// A named implement narrows the check only when this movement can be loaded on
// it. Any other name is already an `implement` finding, and the load is then
// judged against the movement's real ladders rather than against whichever
// ladder the name points at -- otherwise 7.5 on a pin-stack-only movement would
// pass by calling itself a dumbbell.
func rungOK(w float64, e workout.PlanExercise, f Facts) (string, bool) {
	names := f.MovementImplements[e.PatternID]
	if e.Implement != "" && usable(e.PatternID, e.Implement, f) {
		names = []string{e.Implement}
	}
	if len(names) == 0 {
		// Nothing known about how this movement loads. Not a violation --
		// there is no ladder to be off.
		return "", true
	}
	var tried []string
	for _, n := range names {
		im, ok := f.Implements[n]
		if !ok {
			continue
		}
		tried = append(tried, n)
		if im.On(w) {
			return n, true
		}
	}
	if len(tried) == 0 {
		return "", true
	}
	return strings.Join(tried, "/"), false
}

// nullIllegal says whether an absent load is wrong for this slot.
//
// The question is whether the slot could be on an implement where no load is
// legal: the implement it names, when it names one this movement can use, and
// otherwise any of the movement's own. Asking instead whether the MOVEMENT has
// any real ladder would refuse a bodyweight walking_lunge, which can also take
// a dumbbell.
//
// A ladder with exactly one rung and no step beyond it is not a ladder: that is
// `cardio`, whose rungs are [0] and whose basis reads "Not loaded. Measured in
// time." An implement with a zero rung takes an absent load too.
func nullIllegal(e workout.PlanExercise, f Facts) bool {
	names := f.MovementImplements[e.PatternID]
	if e.Implement != "" && usable(e.PatternID, e.Implement, f) {
		names = []string{e.Implement}
	}
	if len(names) == 0 {
		return false
	}
	for _, n := range names {
		im, ok := f.Implements[n]
		if !ok || (len(im.Rungs) <= 1 && im.BeyondStep == 0) || im.On(0) {
			return false
		}
	}
	return true
}
