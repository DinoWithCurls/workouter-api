package eval

import (
	"fmt"
	"math"

	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// A plan is what the person was told to lift, and the log is what they lifted.
// Scoring a generated load only against the plan calls a load wrong that the
// log shows was within reach, and right one they could not complete.
// LoggedLoad is the log's side of it, so a load can be graded against what was
// done.

// LoggedLoad is what the person did on one movement in a week: the load
// carried, on what, and whether the exposure was clean.
type LoggedLoad struct {
	Kg        float64
	Implement string
	// Clean says every set reached the bottom of the range it was prescribed,
	// with no pain flagged, the exposure completed, and not called hard. Any
	// other exposure is a miss.
	Clean bool
}

func (l LoggedLoad) String() string {
	if l.Kg == 0 {
		return ""
	}
	outcome := "clean"
	if !l.Clean {
		outcome = "missed"
	}
	return fmt.Sprintf("%g %s", l.Kg, outcome)
}

// How a generated load stands against what was lifted, on the same implement.
const (
	AsLifted    = "as lifted"
	MatchedMiss = "matched a miss"
	// OnePast is one rung beyond a clean exposure: what the rules would have
	// the person step to.
	OnePast   = "one step past clean"
	TooHeavy  = "too heavy"
	Under     = "under"
	EasedMiss = "eased a miss"
	// Unscored is a slot the log cannot grade: movement not lifted that week, no
	// load prescribed, or a different implement (so a different number).
	Unscored = "unscored"
)

// LoadClasses is the classes in the order they are reported.
var LoadClasses = []string{AsLifted, OnePast, Under, MatchedMiss, EasedMiss, TooHeavy, Unscored}

// Classify grades a generated exercise's load against what was lifted on the
// movement. The week's log has one exposure per movement, so a movement on two
// days is graded against the same one.
func Classify(e workout.PlanExercise, l LoggedLoad, f validate.Facts) string {
	if e.TargetWeightKg == nil || l.Kg == 0 {
		return Unscored
	}
	have, was := implementOf(e.Implement, e.PatternID, f), implementOf(l.Implement, e.PatternID, f)
	if have != was {
		return Unscored
	}
	im := f.Implements[have]
	g := *e.TargetWeightKg
	switch {
	case math.Abs(g-l.Kg) < 0.01:
		if l.Clean {
			return AsLifted
		}
		return MatchedMiss
	case (g > l.Kg) != im.Inverted:
		if l.Clean && im.Steps(l.Kg, g) == 1 {
			return OnePast
		}
		return TooHeavy
	case l.Clean:
		return Under
	}
	return EasedMiss
}

// implementOf is the implement a name stands for, the movement's first where
// none is named, as the history legend reads it.
func implementOf(name, id string, f validate.Facts) string {
	if name == "" {
		if impls := f.MovementImplements[id]; len(impls) > 0 {
			return impls[0]
		}
	}
	return name
}

// LoadClassCounts counts a sample's exercises by class.
func LoadClassCounts(days []workout.PlanDay, lifted map[string]LoggedLoad, f validate.Facts) map[string]int {
	out := map[string]int{}
	for _, d := range days {
		for _, e := range d.Exercises {
			out[Classify(e, lifted[e.PatternID], f)]++
		}
	}
	return out
}
