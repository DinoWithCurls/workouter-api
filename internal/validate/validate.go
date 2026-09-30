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
	// Constraints is what he or an open issue has limited, already resolved to
	// movements by the caller. See Constraint.
	Constraints []Constraint
	// LastCarried is what each movement was last logged at before the week being
	// judged. It is what `hold` holds at, what `light` must come in under, and
	// what the step cap is a percentage OF. A movement absent from it has no
	// history, so there is no number to check against -- a first prescription is
	// not a progression.
	LastCarried map[string]Carried
	// BodyweightKg is what he weighs, and it exists here for one reason: an
	// assist stack is a counterweight, so the real load on it is bodyweight
	// MINUS the number on the pin. 0 leaves inverted implements uncompared
	// rather than compared backwards.
	BodyweightKg float64
	// MaxSteps is the most rungs a load may climb between weeks, counted on the
	// ladder of the implement it is on. 0 switches the check off.
	//
	// Ruled by him on 2026-09-16, replacing a 10% cap. A percentage cannot be met
	// by the smallest step on a light load -- 5kg is +20% on a 25kg pin stack,
	// 2.5kg is +50% on a 5kg dumbbell -- so it froze every light load forever,
	// and the rules' own escape ("add reps, then take the rung") was invisible
	// to the check. A step count is the thing the gym can actually make.
	MaxSteps int

	// Trained is every movement with any history. nil switches the novelty
	// check off (a caller that does not know).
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

// AnchorHoldWeeks is how long an anchor holds before it may rotate out.
const AnchorHoldWeeks = 3

// MaxNewPerWeek is the rules' "at most two or three movements in the week
// should be ones they have never done", at its upper end.
const MaxNewPerWeek = 3

// Carried is a load and the ladder it was on.
//
// The implement is here because a percentage across two ladders is not a
// percentage: overhead_triceps_extension at 7.5 on a dumbbell against 20 on a
// pin stack reads as +167% and is not an increase at all, it is a different
// setup. Both arms of the 2026-09-16 A/B tripped exactly that. Where either side
// does not say which implement it was -- 107 of 122 logged rows do not -- the
// comparison is skipped rather than guessed.
type Carried struct {
	LoadKg    float64
	Implement string
	// TopKg is the heaviest load of that last week, on the same implement.
	// LoadKg is the last session's, which on a heavy/light split is the light
	// one. A step is counted from TopKg. Zero means "same as LoadKg".
	TopKg float64
	// Outgrown says the history named an implement the library no longer
	// allows, so the number's basis is unknown and no load is compared to it.
	Outgrown bool
	// Pain and Difficulty are the two things that justify a load going DOWN.
	// Without them a reduction cannot be told apart from a drift, and rule 1
	// exists precisely because drift is what a missing signal looks like.
	Pain       bool
	Difficulty string
	// Incomplete says the last exposure was logged "couldn't complete". It
	// justifies a reduction the way "hard" does: the load was not finished.
	Incomplete bool
}

// Constraint is one limit on what may be prescribed, from an open issue's
// handling or from something he asked for directly.
//
// # Why the movements are resolved before they get here
//
// The knee-and-achilles handling says to avoid "deep loaded knee flexion" and
// then, in as many words, *resolve those against the movements yourself --
// there is no list*. Six weeks of generated plans resolved it wrongly: goblet
// squats, hack squats, lunges, step-ups and loaded calf raises, six or seven a
// week, in the leg day of a man whose knee cap hurts. The labels now exist
// (movement_load_patterns) and the caller turns a label into a set of movement
// ids, so neither this package nor the model ever resolves one. A check is a
// guarantee; a label the reader must apply is an instruction, and §6 says which
// of those two we are allowed to rely on.
//
// # Why there are three levels and not one
//
// Ruled by him on 2026-09-16, and it is the difference between a constraint and
// a ratchet. `block` is the only one that removes a movement, and it is used
// only when he says the word block. `light` keeps prescribing it, lower.
// `hold` keeps prescribing it at the same load -- which is what his shoulder
// entry has always said and what week 7 got wrong by dropping overhead pressing
// out of the week entirely. Holding by deleting is rule 1's downward ratchet
// wearing a caution's clothes.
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
	// wrong for failing to see the future -- the exact finding the 2026-09-15
	// calibration run produced. So an issue's FromWeek is its week PLUS ONE.
	//
	// A hold he states today for week 7 must judge week 7, or it does nothing at
	// all in the only week he asked about. So a hold's FromWeek is its week.
	// The first version of this field was one comparison for both and silently
	// switched his hold off in the week he set it.
	FromWeek int
}

// Levels, named so a typo is a compile error rather than a check that silently
// never fires.
const (
	LevelBlock = "block"
	LevelLight = "light"
	LevelHold  = "hold"
)

func (c Constraint) applies(patternID string) bool {
	return c.All || c.Movements[patternID]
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
	out = append(out, heldNotDropped(p.Days, f)...)
	sortFindings(out)
	return out
}

// heldNotDropped catches a hold carried out by deletion.
//
// "Do not increase pressing" is not "stop pressing", and week 7's generated plan
// read it as the second: no overhead press on either push day, the first week of
// seven with none. He named it himself -- *"I did shoulder press once and then
// never again. That is not correct and expected behaviour."* A held movement that
// vanishes is rule 1's downward ratchet, arriving through a caution.
//
// A warning, not an error, and only at week level. Which movement covers a
// pattern is a choice, and a week that swaps one press for another is fine; a
// week with no press at all is the thing worth saying out loud. Blocking on it
// would be the validator deciding the plan, which is §6's line.
func heldNotDropped(ds []model.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	prescribed := map[string]bool{}
	for _, d := range ds {
		for _, e := range d.Exercises {
			prescribed[e.PatternID] = true
		}
	}
	for _, c := range f.Constraints {
		if c.Level != LevelHold || c.All || len(c.Movements) == 0 {
			continue
		}
		var trained, found int
		for id := range c.Movements {
			if _, ok := f.LastCarried[id]; ok {
				trained++
			}
			if prescribed[id] {
				found++
			}
		}
		// Nothing he has ever trained: there is no habit to have dropped.
		if trained == 0 || found > 0 {
			continue
		}
		ids := make([]string, 0, len(c.Movements))
		for id := range c.Movements {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		add(Warn, "held-not-dropped", "week",
			"%s holds these, it does not remove them, and none appears this week: %s",
			c.ID, strings.Join(ids, ", "))
	}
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
	newSeen, newOrder := map[string]bool{}, []string(nil)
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
			// Name the way out. On 2026-09-29 the agent, told day 4 copied day 1,
			// raised two loads (illegal inside a week), was refused, and went
			// back to the copy.
			add(Warn, "variety", where, "identical to day %d — same movements, same loads. "+
				"Swap one or two accessory movements for others from the list; a load may not rise inside a week, so changing numbers is not the way", prev)
		} else {
			seenDays[key] = d.DayNumber
		}

		// Never-done movements across the days judged so far. Counted in day
		// order, so the day that goes past the limit is the one told. On the
		// first week-5 backtest the agent kept 18% of his real movements.
		if f.Trained != nil {
			for _, e := range d.Exercises {
				if !f.Trained[e.PatternID] && !newSeen[e.PatternID] {
					newSeen[e.PatternID] = true
					newOrder = append(newOrder, e.PatternID)
					if len(newOrder) == MaxNewPerWeek+1 {
						add(Warn, "novelty", where,
							"%s would be never-done movement number %d this week (%s); the rules allow two or three. Use a movement with history in its place",
							e.PatternID, len(newOrder), strings.Join(newOrder, ", "))
					}
				}
			}
		}

		// The anchor holds three or four weeks. A warning: which movement opens a
		// day is judgement, and a pain note can be reason to move it. On
		// 2026-09-29 the agent dropped seated_chest_press, which had opened every
		// push day for two weeks, with the fact in front of it three times.
		if a, ok := OpenWith(d.DayNumber, week, f); ok && (len(d.Exercises) == 0 || d.Exercises[0].PatternID != a.ID) {
			add(Warn, "anchor", where,
				"%s has opened every day of this type for %d week(s), and an anchor holds three or four; open the day with it",
				a.ID, a.Weeks)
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
			if h, ok := f.HeldAt[e.PatternID]; ok && (week <= 0 || h.SinceWeek < week) {
				// On an assist stack a bigger number is a smaller load, so the
				// ceiling runs the other way. review_doc item 4, and it was
				// dormant only because he has never logged one of the three
				// movements that use it.
				now, ok1 := effective(w, e.Implement, e.PatternID, f)
				ceil, ok2 := effective(h.LoadKg, "", e.PatternID, f)
				if ok1 && ok2 && now > ceil+1e-9 {
					add(Error, "pain-override", at,
						"%s at %s is above the %s last carried, under an open issue reported in week %d",
						e.PatternID, kg(now), kg(ceil), h.SinceWeek)
				}
			}
		}
	}

	out = append(out, constraints(ds, week, f)...)
	out = append(out, midWeekIncreases(ds, f)...)
	out = append(out, stepSizes(ds, f)...)
	out = append(out, reductions(ds, week, f)...)
	out = append(out, firstLoads(ds, f)...)
	return out
}

// reductions refuses a load going down for no stated reason.
//
// Every check written before this one guards the upward direction, so a week
// that quietly walked loads DOWN passed clean -- and rule 1 is about exactly
// that: "every way a person avoids work reads as missing data, and missing data
// must not read as reduce". Week 7's first clean run dropped hip_abduction and
// hip_adduction from 40 to 35 on both leg days with nothing in the history
// asking for it.
//
// A reduction is legitimate for three reasons and they are all visible here: a
// constraint covering the movement (`light` asks for lighter, and that is the
// whole point of it), pain on the last exposure, or a last exposure he called
// hard. Anything else is the ratchet.
//
// A lighter SECOND slot is not a reduction when another slot of the same
// movement in the week still carries the load: that is a heavy day and a light
// day, and the movement as a whole has not come down. Week 5 kept triceps
// pushdown at 30 on day 1 and added a lighter one on day 4 in place of an
// extension that hurt his wrists; the check called it a drop.
func reductions(ds []model.PlanDay, week int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	covered := map[string]bool{}
	for _, c := range f.Constraints {
		if week > 0 && c.FromWeek > week {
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
			if !known || last.Pain || last.Incomplete || strings.EqualFold(last.Difficulty, "hard") {
				continue
			}
			if !comparable(e, last, f) {
				continue
			}
			now, ok1 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
			was, ok2 := effective(last.LoadKg, last.Implement, e.PatternID, f)
			if !ok1 || !ok2 || now >= was-1e-9 || heaviest[e.PatternID] >= was-1e-9 {
				continue
			}
			add(Error, "reduction", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s drops %s -> %s with nothing asking for it; the last exposure reported no pain, was not hard, and was completed. "+
					"Set targetWeightKg to %s or more; to ease off without a reason, hold the load and lower the reps",
				e.PatternID, kg(was), kg(now), kg(last.LoadKg))
		}
	}
	return out
}

// firstLoads refuses a first prescription that starts at the hard end of a
// counterweighted machine.
//
// The rules tell the model a new movement gets "the lightest sensible rung", and
// on an assist stack the lightest NUMBER is the most work: 5kg of assist at 91kg
// bodyweight is an 86kg pull-up, for a man who has never logged one. Week 7 did
// exactly that. The validator's comparisons were made inversion-aware earlier
// the same day; the finding-load rule was not, and a first prescription has no
// history to compare against, so nothing caught it.
//
// The floor is FirstAssistShare of bodyweight, ruled by him on 2026-09-16:
// "around 60kg" at 91kg. Published guidance starts assistance at 50-80% of
// bodyweight, whatever allows 8-10 clean reps; he does 4-5 at 67.5. It is a
// minimum, so more assist always passes. A share, not a kilogram figure, so it
// holds for someone who is not him.
// A var so a caller can try another value (cmd/validate -assist-share).
var FirstAssistShare = 0.65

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
			// Assist at or above bodyweight leaves nothing to lift. On 2026-09-29
			// the agent, told a first dip needed 60kg of assist or more, set 100
			// on a 91kg person, and nothing refused it.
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
			// Name the number that passes. On 2026-09-16 the repair loop was told
			// only that 5kg was wrong, answered 10, then 5 again, and the week
			// was lost after three calls.
			add(Error, "first-load", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
				"%s has never been logged and %s of assist leaves %s to lift, too much of a %s bodyweight for a first session; "+
					"on this machine a BIGGER number is easier. Set targetWeightKg to %s or more, and below %s",
				e.PatternID, kg(*e.TargetWeightKg), kg(real), kg(f.BodyweightKg),
				kg(firstRungAtLeast(floor, im)), kg(f.BodyweightKg))
		}
	}
	return out
}

// OpenWith is the anchor a day should open with: the one the anchor warning
// holds it to. The agent's day facts state it from here, so the line and the
// warning cannot disagree.
func OpenWith(day, week int, f Facts) (Anchor, bool) {
	a, ok := f.Anchors[day]
	if !ok || a.Weeks >= AnchorHoldWeeks || f.Excluded[a.ID] || blocked(a.ID, week, f) {
		return Anchor{}, false
	}
	return a, true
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

// stepSizes refuses a load that climbs more than MaxSteps rungs in one week.
//
// A step is counted on the implement's own ladder (`gym-profile.json`), never as
// a percentage: pin stacks move only in 5kg, dumbbells in 2.5 with one odd 3,
// plate-loaded and Smith in 5kg total. The percentage cap of the morning of
// 2026-09-16 refused the smallest possible step on every load under 50kg, and
// he caught it. Whether the step is EARNED -- reps at the top of the range, rule 3 -- is the
// model's judgement and not checked here.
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
			// ambiguous, and 99 of 122 logged rows never recorded one.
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

// constraints checks every slot against what he or an open issue has limited.
//
// A movement already covered by rule 4's own ceiling (`HeldAt`, from an issue's
// `observedOn`) is not checked again at `hold`: the two would fire on the same
// slot for the same reason and say it twice, and the older message names the
// movement he actually reported it on.
func constraints(ds []model.PlanDay, week int, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	for _, d := range ds {
		for ei, e := range d.Exercises {
			at := fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1)
			for _, c := range f.Constraints {
				if !c.applies(e.PatternID) {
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
					// No history, and this is the hole the first version of this
					// check left wide open. "Lighter than last carried" is
					// undefined for a movement never logged, so a NEW movement
					// carrying a constrained pattern passed silently -- and in
					// week 7 that was bulgarian_split_squat and step_up, two of
					// the three things wrong with leg day, both brand new, both
					// deep knee flexion, both waved through.
					//
					// A constraint that lets in anything it has no history for is
					// not a constraint. While a joint is being held or eased, a
					// movement that loads it and has never been tried is the one
					// thing there is no evidence for at any weight.
					//
					// Only `light` and `block` refuse a new movement, and the
					// A/B run on 2026-09-16 is why. Arm A brought an overhead
					// press back specifically to stop the shoulder hold being
					// carried out by deletion -- the thing heldNotDropped exists
					// to catch -- and this check refused it for being new. Two
					// rules written the same day, pulling opposite ways on the
					// same slot.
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
					// stack was reported as being above "the 7.5kg last carried"
					// -- a dumbbell -- in both arms of the A/B.
					continue
				}
				if e.TargetWeightKg == nil {
					// He has logged it, and this week it carries no load at all.
					// Nothing to hold and nothing to lighten -- a bodyweight
					// slot is what "prefer a gentler variant" asks for, not a
					// violation of it. Checked AFTER the no-history branch on
					// purpose: a movement that is both new and unloaded is still
					// new, and a bodyweight step-up bends the knee he is
					// resting under his own weight.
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
					if w > last+1e-9 {
						add(Error, "constraint", at,
							"%s at %s is above the %s last carried; %s holds it",
							e.PatternID, kg(w), kg(last), c.ID)
					}
				case LevelLight:
					if w >= last-1e-9 {
						add(Error, "constraint", at,
							"%s at %s is not lighter than the %s last carried; %s asks for lighter",
							e.PatternID, kg(w), kg(last), c.ID)
					}
				}
			}
		}
	}
	return out
}

// midWeekIncreases finds a movement prescribed twice in one week at a higher
// load the second time.
//
// His own weeks never do it: week 6 put hip_abduction on day 3 and day 6 at 45
// both times, and seated_leg_curl at 60 both times. Week 7's generated plan made
// day 6 a copy of day 3 with a rung added to all five movements -- two increases
// in seven days, decided before he had lifted either of them. Ruled an error by
// him on 2026-09-16: a load goes up between weeks, on evidence, not inside one.
//
// Checked on whatever days it is given, which is a pair during generation and
// the whole week at the end. A pair holds days 3 and 6, so leg day's version of
// this is caught where it can still be repaired.
func midWeekIncreases(ds []model.PlanDay, f Facts) []Finding {
	var out []Finding
	add := adder(&out)

	type seen struct {
		day  int
		load float64
		slot int
	}
	first := map[string]seen{}
	// Day order, not slice order: a reply may list day 6 before day 3.
	order := make([]int, len(ds))
	for i := range ds {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return ds[order[i]].DayNumber < ds[order[j]].DayNumber })

	for _, di := range order {
		d := ds[di]
		for ei, e := range d.Exercises {
			if e.TargetWeightKg == nil {
				continue
			}
			w, ok0 := effective(*e.TargetWeightKg, e.Implement, e.PatternID, f)
			if !ok0 {
				continue
			}
			prev, ok := first[e.PatternID]
			if !ok {
				first[e.PatternID] = seen{d.DayNumber, w, ei + 1}
				continue
			}
			if w > prev.load+1e-9 {
				add(Error, "mid-week-rise", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
					"%s is %s here and %s on day %d; a load rises between weeks, not inside one",
					e.PatternID, kg(w), kg(prev.load), prev.day)
			}
		}
	}
	return out
}

// comparable says whether a prescribed load and a historical one are on the same
// ladder, and so whether the difference between them means anything.
//
// Narrower than it first looks. Skipping whenever the history's implement is
// unknown would switch every load comparison off almost everywhere: 99 of 122
// logged rows never recorded one. But a movement this gym can load only ONE way
// has no ambiguity -- an unrecorded implement on lat_pulldown can only have been
// the pin stack. So only a multi-ladder movement whose two sides cannot be
// confirmed to match is skipped.
func comparable(e model.PlanExercise, last Carried, f Facts) bool {
	if last.Outgrown {
		return false
	}
	if len(f.MovementImplements[e.PatternID]) <= 1 {
		return true
	}
	return e.Implement != "" && last.Implement != "" && e.Implement == last.Implement
}

// effective turns a prescribed or logged number into the load it actually
// represents, which for an assist stack is not the number at all.
//
// The gym profile has said so since it was written -- `inverted: true`, basis
// "Counterweight that makes the movement EASIER. It goes DOWN as you get
// stronger. This is not a load: the real load is bodyweight minus this number."
// Every load comparison added on 2026-09-16 ignored it and was therefore
// backwards on the three movements that use it: the step cap would flag 20 -> 25
// assist, which is getting EASIER, and wave through 30 -> 20, which is a 16%
// jump in real load. `light` was the worst of them -- under a pain issue it
// would have demanded LESS assistance, which is the movement getting harder.
//
// Converting here rather than branching inside four checks is the whole point:
// there is one place that knows the stack is a counterweight, and every check
// downstream compares two numbers that mean the same thing.
//
// Deliberately NOT generalised to bodyweight-relative loads. A dumbbell calf
// raise is really bodyweight plus the dumbbell, and a push-up is some fraction
// of bodyweight that nobody here can name; going down that road means inventing
// numbers. The assist stack is different because the profile states the
// arithmetic exactly. ok is false when the conversion is needed and cannot be
// made, and a comparison that cannot be made is skipped, never guessed.
func effective(load float64, implement, patternID string, f Facts) (float64, bool) {
	im, name := resolveImplement(implement, patternID, f)
	if name == "" || !im.Inverted {
		return load, true
	}
	if f.BodyweightKg <= 0 {
		return 0, false
	}
	return f.BodyweightKg - load, true
}

// resolveImplement is the ladder a slot is on: the one it names, or the only one
// the movement has. A movement with several and no name is genuinely unknown.
func resolveImplement(implement, patternID string, f Facts) (model.Implement, string) {
	if implement != "" {
		if im, ok := f.Implements[implement]; ok {
			return im, implement
		}
	}
	if names := f.MovementImplements[patternID]; len(names) == 1 {
		if im, ok := f.Implements[names[0]]; ok {
			return im, names[0]
		}
	}
	return model.Implement{}, ""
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

// blocked is whether a live constraint forbids the movement outright.
func blocked(id string, week int, f Facts) bool {
	for _, cs := range f.Constraints {
		if cs.Level == LevelBlock && (week == 0 || cs.FromWeek <= week) && (cs.All || cs.Movements[id]) {
			return true
		}
	}
	return false
}
