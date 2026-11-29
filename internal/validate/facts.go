package validate

import (
	"strings"

	"workouter-api/internal/workout"
)

// Facts is everything the checks query, assembled from the store and the person
// by the caller, so this package has no database and no filesystem.
type Facts struct {
	// Movements is every legal patternId.
	Movements map[string]bool
	// MovementImplements is what each movement can be loaded on.
	MovementImplements map[string][]string
	// Implements is the ladders. A load must land on a rung of one of them.
	Implements map[string]workout.Implement
	// Excluded is patternIds that must never be prescribed.
	Excluded map[string]bool
	// NeverFirst is deferredInPractice: fine mid-session, never leading.
	NeverFirst map[string]bool
	// HeldAt is the ceiling a pain hold imposes (P2, P3): the last load carried on a movement
	// an open issue was reported on, before the week being judged, and the week
	// that issue was reported.
	//
	// The week matters: an issue reported during week 5 must not judge week 5's
	// plan, which was written before the issue existed. Checking a plan against
	// an issue that did not exist yet marks a week wrong for failing to see the
	// future.
	HeldAt map[string]Hold
	// ExercisesPerDay is the session budget by day number. A day not in the
	// map is not checked, because a missing budget is not a violated one.
	ExercisesPerDay map[int]int
	// Days is how many days the week should have.
	Days int
	// Lighter is a lighter week, chosen by the person: loads come down on purpose,
	// so a load going down needs no other reason.
	Lighter bool
	// Constraints is what the person or an open issue has limited, already resolved to
	// movements by the caller. See Constraint.
	Constraints []Constraint
	// LastCarried is what each movement was last logged at before the week being
	// judged. It is what `hold` holds at, what `light` must come in under, and
	// what the step cap is a percentage OF. A movement absent from it has no
	// history, so there is no number to check against -- a first prescription is
	// not a progression.
	LastCarried map[string]Carried
	// LastSets is last week's planned sets by day number and movement, for the
	// check that sets carry over. nil where there is no last week.
	LastSets map[int]map[string]int
	// BodyweightKg is the person's weight, and it exists here for one reason: an
	// assist stack is a counterweight, so the real load on it is bodyweight
	// MINUS the number on the pin. 0 leaves inverted implements uncompared
	// rather than compared backwards.
	BodyweightKg float64
	// MaxSteps is the most rungs a load may climb between weeks, counted on the
	// ladder of the implement it is on. 0 switches the check off.
	//
	// A step count rather than a percentage, because a percentage cannot be met
	// by the smallest step on a light load: 5kg is +20% on a 25kg pin stack,
	// 2.5kg is +50% on a 5kg dumbbell, so a percentage cap freezes every light
	// load. A step count is what the gym can actually make.
	MaxSteps int

	// Trained is every movement with any history. nil switches the novelty
	// check off (a caller that does not know), and so does empty: a person with
	// no history, where every movement is new and the limit means nothing.
	Trained map[string]bool

	// Anchors is, by day number of the week being judged, the movement that
	// opened every day of that day's type in each of the last Weeks weeks.
	Anchors map[int]Anchor
}

// Anchor is a day type's opening compound and how long it has held. The rules
// hold an anchor three or four weeks: it carries the progression thread.
type Anchor struct {
	ID    string
	Weeks int
}

// AnchorHoldWeeks is how long an anchor stays before it may rotate out.
const AnchorHoldWeeks = 3

// MaxNewPerWeek is the rules' "at most two or three movements in the week
// should be ones they have never done", at its upper end.
const MaxNewPerWeek = 3

// Carried is a load and the ladder it was on.
//
// The implement is here because a comparison across two ladders means nothing:
// overhead_triceps_extension at 7.5 on a dumbbell against 20 on a pin stack
// reads as +167% and is not an increase at all, it is a different setup. Where
// either side does not say which implement it was (most logged rows do not),
// the comparison is skipped rather than guessed.
type Carried struct {
	LoadKg    float64
	Implement string
	// TopKg is the heaviest load of that last week, on the same implement.
	// LoadKg is the heaviest session's, the one the history row shows. A step
	// is counted from TopKg. Zero means "same as LoadKg".
	TopKg float64
	// Outgrown says the history named an implement the library no longer
	// allows, so the number's basis is unknown and no load is compared to it.
	Outgrown bool
	// Pain, Difficulty and Incomplete say how the last exposure went. Pain
	// holds a load and never lowers it; only an exposure without pain that was
	// hard or not completed counts as underperforming, and two in a row lower
	// a load.
	Pain       bool
	Difficulty string
	// Incomplete says the last exposure was logged "couldn't complete".
	Incomplete bool
	// PrevUnderperformed says the exposure before the last underperformed.
	PrevUnderperformed bool
	// ReturnKg is, for a movement out for pain a week or more, the last load it
	// carried without pain: it may come back there, below a heavier load that
	// hurt. 0 otherwise.
	ReturnKg float64
	// FewestReps is the fewest reps of any set in that last exposure, zeros
	// ignored; 0 when it logged none.
	FewestReps int
	// Earned says the reps met the step's trigger (L1): every set of the latest
	// exposure reached the top of its range, or the one before did and some of
	// the latest. Reps and RepTop are what it was read from, for the finding.
	Earned bool
	Reps   []int
	RepTop int
	// HoldKg is the heaviest load of the last two weeks that carried one, the
	// older counted only when the latest was lifted under its prescription and
	// on the same implement. It is what a hold's ceiling is: one session under
	// the plan moves nothing, two in a row move it.
	// On an inverted ladder heaviest is the smallest number. Zero means the
	// same as LoadKg.
	HoldKg float64
}

// Underperformed is an exposure logged hard or not completed, with no pain.
func Underperformed(pain, incomplete bool, difficulty string) bool {
	return !pain && (incomplete || strings.EqualFold(difficulty, "hard"))
}

// MayLower says a load below the last one is allowed: the last exposure and
// the one before it both underperformed.
func (c Carried) MayLower() bool {
	return Underperformed(c.Pain, c.Incomplete, c.Difficulty) && c.PrevUnderperformed
}

func (c Carried) heldAt() float64 {
	if c.HoldKg == 0 {
		return c.LoadKg
	}
	return c.HoldKg
}

// Constraint is one limit on what may be prescribed, from an open issue's
// handling or from something the person asked for directly.
//
// # Why the movements are resolved before they get here
//
// An issue's handling says things like "avoid deep loaded knee flexion", which
// only means something once resolved against the movements, and left to the
// reader to resolve it gets resolved wrongly. The labels live in the store
// (movement_load_patterns) and the caller turns a label into a set of movement
// ids, so neither this package nor the model ever resolves one. A check is a
// guarantee; a label the reader must apply is an instruction.
//
// # Why there are three levels and not one
//
// The levels are the difference between a constraint and a ratchet. `block` is
// the only one that removes a movement, and it is used only when the person says
// the word block. `light` keeps prescribing it, lower. `hold` keeps prescribing it
// at the same load. Holding by deleting is the downward ratchet wearing a
// caution's clothes.
type Constraint struct {
	// ID is the issue or hold this came from, quoted in the finding.
	ID string
	// Level is "block", "light" or "hold".
	Level string
	// Movements is what it applies to. Empty with All false constrains nothing.
	Movements map[string]bool
	// All is scope "everything": every movement, whatever it loads.
	All bool
	// FromWeek is the first week this constraint judges, INCLUSIVE, and the
	// caller does the arithmetic because the two sources date differently.
	//
	// An issue reported in week 5 must not judge week 5's plan: the plan was
	// written before the pain was reported, and marking it wrong is marking it
	// wrong for failing to see the future. So an issue's FromWeek is its week
	// PLUS ONE.
	//
	// A hold stated now for week 7 must judge week 7, or it does nothing in the
	// only week it was asked about. So a hold's FromWeek is its week.
	FromWeek int
	// ToWeek is the last week this constraint judges, INCLUSIVE; 0 is open. An
	// ask lasts the plan week it was said for, so a hold ends with its week.
	ToWeek int
}

// InForce says the constraint judges week. An unknown week (0) fails closed:
// every constraint counts.
func (c Constraint) InForce(week int) bool {
	return week <= 0 || (c.FromWeek <= week && (c.ToWeek == 0 || week <= c.ToWeek))
}

// Levels, named so a typo is a compile error rather than a check that silently
// never fires.
const (
	LevelBlock = "block"
	LevelLight = "light"
	LevelHold  = "hold"
)

// Applies is whether the constraint covers the movement.
func (c Constraint) Applies(patternID string) bool {
	return c.All || c.Movements[patternID]
}

// Hold is one movement's rule-4 ceiling and when it started applying.
type Hold struct {
	LoadKg float64
	// SinceWeek is the week the issue was reported. The check applies to a
	// plan for a LATER week only.
	SinceWeek int
}
