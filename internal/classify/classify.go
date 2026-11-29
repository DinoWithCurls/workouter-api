// Package classify derives facts from a logged exercise: whether the load came
// down, whether a note mentions pain and where, and how reps fall across sets.
//
// The number does not carry the reason. A drop from 25 to 20 looks identical
// whether the person was in pain, chose to hold, or said nothing, and those
// demand different things of the next week. What separates them is the note, so
// this package stores the fact (the load came down) next to the note and leaves
// the reading of the note to the agent. Substring matching cannot read a
// sentence, so nothing here decides why a load moved.
//
// It runs once, at ingest, with the note in hand, and the answer is stored. It
// does not run at read time: re-deriving inside every request would let the
// answer change under a note edited afterwards.
package classify

import "strings"

// Body parts a note might name. Not a risk list and not a list of movements:
// this is only the vocabulary for recognising that a body part was mentioned at
// all. Which movements load it is for the open-issue constraints to say.
var bodyParts = []string{
	"knee", "kneecap", "knee cap", "ankle", "achilles", "shin", "calf",
	"shoulder", "rotator", "elbow", "wrist", "forearm", "thumb", "finger",
	"back", "lower back", "spine", "neck", "trap",
	"hip", "groin", "hamstring", "quad", "glute", "chest", "pec", "bicep",
	"tricep", "lat", "foot", "heel", "toe",
}

// Words that mean something hurt. Erring toward flagging is deliberate: the
// cost of wrongly holding a load for a week is one week; the cost of wrongly
// adding to a joint that hurts is an injury.
var painWords = []string{
	"pain", "painful", "hurt", "hurting", "hurts", "sore", "soreness",
	"flare", "flared", "flaring", "ache", "aching", "achy", "twinge",
	"tweak", "tweaked", "strain", "strained", "niggle", "discomfort",
	"uncomfortable", "pinch", "pinching", "stiff", "stiffness", "injur",
}

// Dropped says whether the load came down between two exposures. That is all
// it says, and it is arithmetic rather than judgement -- which is the point.
//
// prev is the immediately preceding EXPOSURE, not the preceding week: 5kg on
// Monday and 2.5kg on Thursday is a drop, and a week-to-week comparison cannot
// see it.
//
// inverted is an implement where a bigger number is the lighter load (an assist
// stack): there the load came down when the number went up.
func Dropped(prev, cur *float64, inverted bool) bool {
	if prev == nil || cur == nil {
		return false
	}
	if inverted {
		return *cur > *prev
	}
	return *cur < *prev
}

// Pain reports whether a note says something about the body, and where.
//
// It is a FLAG, not a ruling:
//
//   - A pain word is required. A body part alone would match "the two chest
//     press types", the name of a machine.
//   - It runs regardless of what the load did. Pain overrides the loads (P2), and pain
//     is often reported on loads that held or increased.
//
// It does not decide anything. A note such as "started feeling some lock in
// the shoulders instead of pain" cannot be resolved by a substring list. The
// digest points at the note; `openIssues` is where the ruling lives, dated and
// with a clearsWhen.
func Pain(note string) (bool, string) {
	n := strings.ToLower(note)
	if !mentions(n, painWords) {
		return false, ""
	}
	return true, Site(n)
}

// Site returns the first body part named in a note, or "" if none is.
func Site(note string) string {
	n := strings.ToLower(note)
	best, at := "", -1
	for _, p := range bodyParts {
		if i := strings.Index(n, p); i >= 0 {
			// Prefer the earliest mention, and the longest match at the same
			// position, so "knee cap" wins over "knee".
			if at == -1 || i < at || (i == at && len(p) > len(best)) {
				best, at = p, i
			}
		}
	}
	return best
}

// Slope is the least-squares gradient of reps across the working sets: reps
// per set, negative when they fall.
//
// This is the measurement that separates ordinary fatigue from a collapse.
// 15/12/10 slopes at -2.5 and is what a correct prescription looks like at the
// top of its range; 15/8/5 slopes at -5.0 and is a load that could not be held.
// The total drop does not separate them -- both fall -- and neither does the
// last set alone.
//
// Fewer than two sets has no gradient, and nil is the honest answer.
func Slope(reps []int) *float64 {
	if len(reps) < 2 {
		return nil
	}
	n := float64(len(reps))
	var sumI, sumR float64
	for i, r := range reps {
		sumI += float64(i)
		sumR += float64(r)
	}
	meanI, meanR := sumI/n, sumR/n
	var num, den float64
	for i, r := range reps {
		di := float64(i) - meanI
		num += di * (float64(r) - meanR)
		den += di * di
	}
	if den == 0 {
		return nil
	}
	s := num / den
	return &s
}

func mentions(lowered string, words []string) bool {
	for _, w := range words {
		if strings.Contains(lowered, w) {
			return true
		}
	}
	return false
}
