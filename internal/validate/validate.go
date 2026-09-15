// Package validate is the check that runs between agent 1 and agent 2.
//
// §4 puts it there for a reason: agent 1 emits ~255 tokens of machine-readable
// decisions, and that is the cheapest possible place to find out the week is
// wrong -- before a second call is spent writing prose about it. Everything
// here is a query over the store or over the person, never a judgement: a
// check is a guarantee and an instruction is a hope (§6).
//
// # The calibration rule, and it is not optional
//
// Ruled on 2026-08-30 and carried in review_doc.md ever since: calibrate
// against real week 4, which is known-good. **If a check fails week 4, the
// check is wrong, not the week.** Six weeks of plans he actually trained are
// sitting in the store, and a validator that has never been run against them
// is a list of opinions. `go run ./cmd/validate -all` runs it against every
// one.
//
// # What is deliberately NOT checked
//
// Whether a load should have gone up. That is the judgement §6 leaves with the
// model, and encoding it here would be the third attempt this project has made
// at teaching code to read a training decision. The two before it were deleted
// the same day they were written.
package validate

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/model"
)

// Severity separates "this week is illegal" from "this week is odd".
//
// The split matters because only one of them may block. A rung violation is
// arithmetic and an off-rung load cannot be lifted; a repeated day is a
// judgement call that happens to be almost always wrong. Blocking on the
// second kind is how a validator starts rejecting weeks a human would accept.
type Severity string

const (
	// Error means the week cannot be trained as written.
	Error Severity = "error"
	// Warn means it can be trained and probably should not be.
	Warn Severity = "warn"
)

// Finding is one thing wrong, located precisely enough to fix.
type Finding struct {
	Severity Severity
	Check    string
	Where    string
	Message  string
}

func (f Finding) String() string {
	return fmt.Sprintf("%-5s %-16s %-22s %s", f.Severity, f.Check, f.Where, f.Message)
}

// Facts is everything the checks query. Assembled from the store and the
// person by the caller, so this package has no database and no filesystem and
// can be run against a plan from anywhere.
type Facts struct {
	// Movements is every legal patternId.
	Movements map[string]bool
	// MovementImplements is what each movement can be loaded on.
	MovementImplements map[string][]string
	// Implements is the ladders. A load must land on a rung of one of them.
	Implements map[string]model.Implement
	// Excluded is patternIds that must never be prescribed.
	Excluded map[string]bool
	// NeverFirst is deferredInPractice: fine mid-session, never leading.
	NeverFirst map[string]bool
	// HeldAt is the ceiling rule 4 imposes: the last load carried on a movement
	// he reported an open issue on, before the week being judged, and the week
	// that issue was reported.
	//
	// The week is not decoration. Week 5's plan prescribed leg_press at 85
	// against 80 carried, and the knee-and-achilles issue that would forbid
	// that was reported DURING week 5 -- after the plan was written. Checking
	// a plan against an issue that did not exist yet is the validator marking
	// a week wrong for failing to see the future, and it is exactly what the
	// calibration run caught.
	HeldAt map[string]Hold
	// ExercisesPerDay is the session budget by day number. A day not in the
	// map is not checked, because a missing budget is not a violated one.
	ExercisesPerDay map[int]int
	// Days is how many days the week should have.
	Days int
}

// Hold is one movement's rule-4 ceiling and when it started applying.
type Hold struct {
	LoadKg float64
	// SinceWeek is the week the issue was reported. The check applies to a
	// plan for a LATER week only.
	SinceWeek int
}

// Plan runs every check and returns findings ordered worst-first.
//
// target is the week the plan was asked for, and it comes from the caller, not
// from the plan. The model echoes `week` back, and an echo that is missing or
// wrong is a finding about the reply, not the week to judge it against. Rule 4
// used to compare against p.Week, so a reply that left `week` out switched the
// pain-override check off without a word.
//
// 0 means the caller does not know the week either. Then every open issue
// applies: the check fails closed, because a load wrongly held costs a week and
// a load wrongly raised on a joint that hurts costs more than that.
func Plan(p model.Plan, target int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	week := target
	switch {
	case p.Week <= 0 && target > 0:
		add(Error, "week-shape", "week", "no week; it was asked for week %d", target)
	case p.Week <= 0:
		add(Error, "week-shape", "week", "no week, and the caller did not say which week was asked for")
	case target > 0 && p.Week != target:
		add(Error, "week-shape", "week", "says week %d; it was asked for week %d", p.Week, target)
	case target <= 0:
		week = p.Week
	}

	// A warning. Week 1 has five days because it was the first week back, and
	// a validator that calls a real trained week illegal for that is wrong
	// about what the schedule is: it is what he aims at, not a contract.
	if f.Days > 0 && len(p.Days) != f.Days {
		add(Warn, "week-shape", "week", "%d days, the schedule says %d", len(p.Days), f.Days)
	}

	// Numbered 1 to N, each once. The app's import refuses anything else
	// (src/schema/index.ts), so a week that passed here and failed there would
	// be judged legal and never reach the phone.
	if msg := dayNumbering(p.Days); msg != "" {
		add(Error, "week-shape", "week", "%s", msg)
	}

	out = append(out, days(p.Days, week, f)...)
	sortFindings(out)
	return out
}

// Days runs the checks that belong to days rather than to a whole week. It is
// what a request deciding some of a week's days -- a pair, since 2026-09-15 --
// is judged by before the next request is sent: the week-level checks (a week
// number, 1..N numbering, the day count) cannot pass on part of a week.
//
// week is the week the days belong to; 0 applies every open issue.
func Days(ds []model.PlanDay, week int, f Facts) []Finding {
	out := days(ds, week, f)
	sortFindings(out)
	return out
}

func days(ds []model.PlanDay, week int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	seenDays := map[string]int{}
	for di, d := range ds {
		where := fmt.Sprintf("day %d", d.DayNumber)
		if d.DayNumber <= 0 {
			where = fmt.Sprintf("day[%d]", di)
			add(Error, "week-shape", where, "no dayNumber")
		}

		// `sessionBudget` is a budget and not a count. Every real week from 3
		// onward runs six exercises on leg day against a weekday budget of
		// five, and seven on Saturday against a budget of eight. Under is
		// never a fault; over is worth saying once, quietly.
		if want, ok := f.ExercisesPerDay[d.DayNumber]; ok && len(d.Exercises) > want {
			add(Warn, "session-budget", where,
				"%d exercises, the session budget says %d", len(d.Exercises), want)
		}

		// Two days with an identical exercise list is the variety failure the
		// first real generation made, and it made it three times in one week.
		// A warning and not an error: it is legal, it is just not a plan.
		key := dayKey(d)
		if prev, ok := seenDays[key]; ok {
			add(Warn, "variety", where, "identical to day %d — same movements, same loads", prev)
		} else {
			seenDays[key] = d.DayNumber
		}

		inDay := map[string]bool{}
		for ei, e := range d.Exercises {
			at := fmt.Sprintf("%s slot %d", where, ei+1)

			switch {
			case e.PatternID == "":
				add(Error, "movement", at, "no patternId")
			case f.Excluded[e.PatternID]:
				add(Error, "excluded", at, "%s is excluded and must never be prescribed", e.PatternID)
			case len(f.Movements) > 0 && !f.Movements[e.PatternID]:
				add(Error, "movement", at, "%s is not in the library", e.PatternID)
			}

			if inDay[e.PatternID] {
				add(Error, "duplicate", at, "%s appears twice in this day", e.PatternID)
			}
			inDay[e.PatternID] = true

			if ei == 0 && f.NeverFirst[e.PatternID] {
				add(Warn, "never-first", at, "%s must not lead a session", e.PatternID)
			}

			// A named implement is checked before anything trusts it. Agent 1
			// names one on every slot, and the rung check used to take the name
			// at its word: one this gym does not have switched the check off,
			// and a real but wrong one passed any load its own ladder had.
			if e.Implement != "" && !usable(e.PatternID, e.Implement, f) {
				if _, ok := f.Implements[e.Implement]; !ok {
					add(Error, "implement", at, "%s is not an implement in this gym", e.Implement)
				} else {
					add(Error, "implement", at, "%s cannot be loaded on %s here, only on %s",
						e.PatternID, e.Implement, strings.Join(f.MovementImplements[e.PatternID], "/"))
				}
			}

			// "15", "8-10", "20 min", "45s" and "10 each side" are the shapes his
			// real weeks prescribe, and all are legal: a fixed count is a fixed
			// count, and a plank is measured in seconds. Empty is an error, and
			// so is any other shape, because the app prefills the last number it
			// finds -- "12-10-8", which a generated week wrote on 2026-09-15 to
			// mean three sets, would prefill 8 on every one of them. Whether a
			// BAND is right for the slot's intent is §6's rep-band check, which
			// cannot exist until the skeleton does.
			switch r := strings.TrimSpace(e.TargetReps); {
			case r == "":
				add(Error, "reps", at, "no targetReps")
			case !repShape.MatchString(r):
				add(Error, "reps", at, "targetReps %q is not a count, a range, a time or N each side; the app would read it as %s", r, lastNumber(r))
			case downhill(r):
				add(Error, "reps", at, "targetReps %q runs downhill; a range is low-high, and the app prefills the high end", r)
			}
			if e.TargetSets <= 0 {
				add(Error, "sets", at, "targetSets is %d", e.TargetSets)
			}

			if e.TargetWeightKg == nil {
				// Only a fault where no implement the slot could be on allows an
				// absent load. Cardio and timed work have no ladder; a plank and
				// a bodyweight row have one that starts at zero, and "0 means
				// bodyweight alone" is what the basis says. Week 1 ends leg day
				// with a 30-second plank at a null weight, and that is a correct
				// prescription.
				if nullIllegal(e, f) {
					add(Error, "load", at, "no targetWeightKg")
				}
				continue
			}
			w := *e.TargetWeightKg
			if impl, ok := rungOK(w, e, f); !ok {
				add(Error, "rung", at, "%s at %s is not on a rung of %s",
					e.PatternID, kg(w), impl)
			}
			if h, ok := f.HeldAt[e.PatternID]; ok && (week <= 0 || h.SinceWeek < week) && w > h.LoadKg+1e-9 {
				add(Error, "pain-override", at,
					"%s at %s is above the %s last carried, under an open issue reported in week %d",
					e.PatternID, kg(w), kg(h.LoadKg), h.SinceWeek)
			}
		}
	}

	return out
}

func adder(out *[]Finding) func(s Severity, check, where, msg string, args ...any) {
	return func(s Severity, check, where, msg string, args ...any) {
		*out = append(*out, Finding{s, check, where, fmt.Sprintf(msg, args...)})
	}
}

func sortFindings(out []Finding) {
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Severity == Error && out[j].Severity == Warn
	})
}

// Errors counts the findings that mean the week cannot be trained.
func Errors(fs []Finding) int {
	n := 0
	for _, f := range fs {
		if f.Severity == Error {
			n++
		}
	}
	return n
}

// rungOK asks whether a load exists on this gym's floor.
//
// The check is the WEAKEST honest form of itself, and that is the §12 defect
// rather than a shortcut here: 107 of 122 logged rows do not say what implement
// their number means, so a prescription that names no implement can only be
// checked against every implement the movement can use. A load is accepted if
// ANY of them has that rung. When the app exports the effective implement, the
// `e.Implement` branch below becomes the one that runs and the check gets
// strictly sharper without changing shape.
//
// A named implement narrows the check only when this movement can be loaded on
// it. Any other name is already an `implement` finding, and the load is then
// judged against the movement's real ladders rather than against whichever
// ladder the name points at -- which is how 7.5 on a pin-stack-only movement
// used to pass, by calling itself a dumbbell.
func rungOK(w float64, e model.PlanExercise, f Facts) (string, bool) {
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
		if onLadder(w, im) {
			return n, true
		}
	}
	if len(tried) == 0 {
		return "", true
	}
	return strings.Join(tried, "/"), false
}

// usable says whether an implement exists in this gym and this movement can be
// loaded on it. A movement the gym profile maps to nothing can take any
// implement that exists: there is no list for it to be off.
func usable(patternID, implement string, f Facts) bool {
	if _, ok := f.Implements[implement]; !ok {
		return false
	}
	legal := f.MovementImplements[patternID]
	return len(legal) == 0 || slices.Contains(legal, implement)
}

// dayNumbering describes days that are not numbered 1 to N each once, or
// returns "". A day with no number is reported where it sits, by the day loop,
// and not a second time here.
func dayNumbering(days []model.PlanDay) string {
	nums := make([]int, 0, len(days))
	for _, d := range days {
		if d.DayNumber <= 0 {
			return ""
		}
		nums = append(nums, d.DayNumber)
	}
	sort.Ints(nums)
	for i, n := range nums {
		if n != i+1 {
			return fmt.Sprintf("days are numbered %v; the app imports only 1 to %d, each once", nums, len(nums))
		}
	}
	return ""
}

// repShape is every targetReps shape his real weeks use, and nothing the app
// would misread.
var repShape = regexp.MustCompile(`^\d+(\s*-\s*\d+)?(\s*(s|sec|secs|seconds|min|mins|minutes)|\s+each side)?$`)

var numbers = regexp.MustCompile(`\d+`)

// lastNumber is what the app's parseTargetReps prefills from a targetReps.
func lastNumber(r string) string {
	ns := numbers.FindAllString(r, -1)
	if len(ns) == 0 {
		return "no number at all"
	}
	return ns[len(ns)-1]
}

// downhill reports a range written high-low, which the app would prefill at
// its low end.
func downhill(r string) bool {
	ns := numbers.FindAllString(r, -1)
	if len(ns) != 2 {
		return false
	}
	lo, _ := strconv.Atoi(ns[0])
	hi, _ := strconv.Atoi(ns[1])
	return lo > hi
}

func onLadder(w float64, im model.Implement) bool {
	for _, r := range im.Rungs {
		if math.Abs(r-w) < 1e-9 {
			return true
		}
	}
	if im.BeyondStep > 0 && len(im.Rungs) > 0 {
		top := im.Rungs[len(im.Rungs)-1]
		if w > top {
			steps := (w - top) / im.BeyondStep
			return math.Abs(steps-math.Round(steps)) < 1e-9
		}
	}
	return false
}

// nullIllegal says whether an absent load is wrong for this slot.
//
// It used to ask whether the MOVEMENT had any real ladder, which made a null
// load an error on anything with a loaded option -- walking_lunge can take a
// dumbbell, so a bodyweight lunge was refused, and a generated week hit exactly
// that on 2026-09-15. The question is whether the slot could be on an implement
// where no load is legal: the implement it names, when it names one this
// movement can use, and otherwise any of the movement's own.
//
// A ladder with exactly one rung and no step beyond it is not a ladder: that is
// `cardio`, whose rungs are [0] and whose basis reads "Not loaded. Measured in
// time." An implement with a zero rung takes an absent load too.
func nullIllegal(e model.PlanExercise, f Facts) bool {
	names := f.MovementImplements[e.PatternID]
	if e.Implement != "" && usable(e.PatternID, e.Implement, f) {
		names = []string{e.Implement}
	}
	if len(names) == 0 {
		return false
	}
	for _, n := range names {
		im, ok := f.Implements[n]
		if !ok || (len(im.Rungs) <= 1 && im.BeyondStep == 0) || hasRung(im, 0) {
			return false
		}
	}
	return true
}

func hasRung(im model.Implement, w float64) bool {
	for _, r := range im.Rungs {
		if math.Abs(r-w) < 1e-9 {
			return true
		}
	}
	return false
}

func dayKey(d model.PlanDay) string {
	parts := make([]string, 0, len(d.Exercises))
	for _, e := range d.Exercises {
		parts = append(parts, fmt.Sprintf("%s@%s", e.PatternID, kg(deref(e.TargetWeightKg))))
	}
	return strings.Join(parts, ",")
}

func deref(f *float64) float64 {
	if f == nil {
		return math.NaN()
	}
	return *f
}

func kg(w float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", w), "0"), ".") + "kg"
}
