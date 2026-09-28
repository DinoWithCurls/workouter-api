// Package classify turns "the load came down" into "the load came down, and
// here is why" -- the judgement the retired one-shot design doc (git history, before 2026-09-28) §8.3 is about.
//
// The whole point is that the number does not carry the reason. A drop from
// 25 to 20 looks identical whether he was in pain, said to hold, or said
// nothing at all, and those three demand three different things of the next
// week. What separates them is the note.
//
// This runs ONCE, at ingest, with the note in hand, and the answer is stored.
// It deliberately does not run at read time: re-deriving a judgement inside
// every generation request means the answer can change under a note that was
// edited afterwards, and nothing would say which rule produced which week.
package classify

import "strings"

// The four outcomes. These strings are checked by week_digests.drop_class;
// adding one is a migration.
// There are no drop CLASSES any more. Three passes were made at encoding "why
// did the load move" into a column and all three were wrong in a different
// way, because the reason lives in a sentence and substring matching cannot
// read one. What is stored now is the fact -- the load came down -- next to
// the note that says why. At Phase 5 a model reads the note; that is what the
// model is for.

// Body parts he might name. Not a risk list and not a list of movements --
// that was the kneeSensitive boolean and it was deleted on 2026-08-06 for
// hardcoding one person's joint into shared data. This is only the vocabulary
// for recognising that a body part was mentioned at all; which movements load
// it is the coach's problem, not this list's.
var bodyParts = []string{
	"knee", "kneecap", "knee cap", "ankle", "achilles", "shin", "calf",
	"shoulder", "rotator", "elbow", "wrist", "forearm", "thumb", "finger",
	"back", "lower back", "spine", "neck", "trap",
	"hip", "groin", "hamstring", "quad", "glute", "chest", "pec", "bicep",
	"tricep", "lat", "foot", "heel", "toe",
}

// Words that mean something hurt. A body part alone is enough (he may say
// "knee again"), and a pain word alone is enough too (site unknown, but the
// report is real). Erring toward pain_override is deliberate: the cost of
// wrongly holding a load for a week is one week; the cost of wrongly adding to
// a joint that hurts is his training.
var painWords = []string{
	"pain", "painful", "hurt", "hurting", "hurts", "sore", "soreness",
	"flare", "flared", "flaring", "ache", "aching", "achy", "twinge",
	"tweak", "tweaked", "strain", "strained", "niggle", "discomfort",
	"uncomfortable", "pinch", "pinching", "stiff", "stiffness", "injur",
}

// Words that mean he chose to stay put. Distinct from pain: a deliberate hold
// is a consolidation to be counted toward rule 3, and pain is an override that
// must not be.
// Dropped says whether the load came down between two exposures. That is all
// it says, and it is arithmetic rather than judgement -- which is the point.
//
// prev is the immediately preceding EXPOSURE, not the preceding week: 5kg on
// Monday and 2.5kg on Thursday is a drop, and a week-to-week comparison cannot
// see it.
func Dropped(prev, cur *float64) bool {
	return prev != nil && cur != nil && *cur < *prev
}

// Pain reports whether a note says something about his body, and where.
//
// It is a FLAG, not a ruling. Corrected 2026-09-07 after the first ingest got
// this wrong in both directions:
//
//   - A pain word is now REQUIRED. A body part alone matched "the two chest
//     press types" -- the name of a machine -- and declared a pain override.
//   - It runs regardless of what the load did. Rule 4 is an override; three of
//     the five real reports in weeks 1-5 sit on loads that held or increased,
//     and tying pain to a drop made all three invisible.
//
// What it deliberately does NOT do is decide anything. One real note reads
// "started feeling some lock in the shoulders instead of pain", and no
// substring list resolves that negation. The digest points a human at the
// note; `openIssues` is where the ruling lives, dated and with a clearsWhen,
// maintained by him. That is not a stopgap -- it is the right owner.
func Pain(note string) (bool, string) {
	n := strings.ToLower(note)
	if !mentions(n, painWords) {
		return false, ""
	}
	return true, Site(n)
}

// Site returns the first body part named in a note, or "" if none is. It is
// not used by week_digests, which has no column for it: pain is scoped to a
// body part and crosses movements, and that scoping belongs to `issues`, which
// is deferred (§9). This exists so that when `issues` lands, the vocabulary is
// already here and already tested.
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
// top of its range; 15/8/5 slopes at -5.0 and is a load he could not hold.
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
