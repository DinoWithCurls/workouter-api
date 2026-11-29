package validate

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"workouter-api/internal/workout"
)

// Plan runs every check and returns findings ordered worst-first.
//
// target is the week the plan was asked for, and it comes from the caller, not
// from the plan. The model echoes `week` back, and an echo that is missing or
// wrong is a finding about the reply, not the week to judge it against.
// Comparing against p.Week would let a reply that leaves `week` out switch the
// pain-override check off without a word.
//
// 0 means the caller does not know the week either. Then every open issue
// applies: the check fails closed, because a load wrongly held costs a week and
// a load wrongly raised on a joint that hurts costs more than that.
func Plan(p workout.Plan, target int, f Facts) []Finding {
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

	// A warning: a real trained week can have fewer days than the schedule (a
	// first week back), and a validator that calls it illegal is wrong about what
	// the schedule is. It is what the person aims at, not a contract.
	if f.Days > 0 && len(p.Days) != f.Days {
		add(Warn, "week-shape", "week", "%d days, the schedule says %d", len(p.Days), f.Days)
	}

	// Numbered 1 to N, each once. The app's import refuses anything else, so a
	// week that passed here and failed there would be judged legal and never
	// reach the phone.
	if msg := dayNumbering(p.Days); msg != "" {
		add(Error, "week-shape", "week", "%s", msg)
	}

	out = append(out, days(p.Days, week, f)...)
	out = append(out, heldNotDropped(p.Days, f)...)
	sortFindings(out)
	return out
}

// Days runs the checks that belong to days rather than to a whole week. It is
// what a request deciding some of a week's days is judged by before the next
// request is sent: the week-level checks (a week number, 1..N numbering, the
// day count) cannot pass on part of a week.
//
// week is the week the days belong to; 0 applies every open issue.
func Days(ds []workout.PlanDay, week int, f Facts) []Finding {
	out := days(ds, week, f)
	sortFindings(out)
	return out
}

func days(ds []workout.PlanDay, week int, f Facts) []Finding {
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

		// `sessionBudget` is a budget and not a count. Real weeks run a
		// session a little over or under it. Under is never a fault; over is
		// worth saying once, quietly.
		if want, ok := f.ExercisesPerDay[d.DayNumber]; ok && len(d.Exercises) > want {
			add(Warn, "session-budget", where,
				"%d exercises, the session budget says %d", len(d.Exercises), want)
		}

		// Two days with an identical exercise list is a variety failure. A
		// warning and not an error: it is legal, it is just not a plan.
		key := dayKey(d)
		if prev, ok := seenDays[key]; ok {
			// Name the way out: told only that a day is a copy, the agent raises
			// loads, which is illegal inside a week, and goes back to the copy.
			add(Warn, "variety", where, "identical to day %d — same movements, same loads. "+
				"Swap one or two accessory movements for others from the list; a load may not rise inside a week, so changing numbers is not the way", prev)
		} else {
			seenDays[key] = d.DayNumber
		}

		// Never-done movements across the days judged so far. Counted in day
		// order, so the day that goes past the limit is the one told.
		if len(f.Trained) > 0 {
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

		// The anchor stays three or four weeks. A warning: which movement opens a
		// day is judgement, and a pain note can be reason to move it.
		if a, ok := OpenWith(d.DayNumber, week, f); ok && (len(d.Exercises) == 0 || d.Exercises[0].PatternID != a.ID) {
			add(Warn, "anchor", where,
				"%s has opened every day of this type for %d week(s), and an anchor stays three or four weeks; open the day with it",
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

			// A named implement is checked before anything trusts it. The rung
			// check takes the name at its word, so one this gym does not have
			// would switch the check off, and a real but wrong one would pass any
			// load its own ladder had.
			if e.Implement != "" && !usable(e.PatternID, e.Implement, f) {
				if _, ok := f.Implements[e.Implement]; !ok {
					add(Error, "implement", at, "%s is not an implement in this gym", e.Implement)
				} else {
					add(Error, "implement", at, "%s cannot be loaded on %s here, only on %s",
						e.PatternID, e.Implement, strings.Join(f.MovementImplements[e.PatternID], "/"))
				}
			}

			// "15", "8-10", "20 min", "45s" and "10 each side" are the shapes real
			// weeks prescribe, and all are legal: a fixed count is a fixed
			// count, and a plank is measured in seconds. Empty is an error, and
			// so is any other shape, because the app prefills the last number it
			// finds -- "12-10-8", meant as three sets, would prefill 8 on every
			// one of them. Whether a BAND is right for the slot's intent is
			// judgement and is not checked here.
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
				// bodyweight alone" is what the basis says. A 30-second plank at
				// a null weight is a correct prescription.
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
				// ceiling runs the other way.
				now, ok1 := effective(w, e.Implement, e.PatternID, f)
				ceil, ok2 := effective(h.LoadKg, "", e.PatternID, f)
				if ok1 && ok2 && now > ceil+1e-9 {
					if onAssistStack(e.Implement, e.PatternID, f) {
						add(Error, "pain-override", at,
							"%s at %s of assist is less assist than the %s of assist last carried (heavier), under an open issue reported in week %d",
							e.PatternID, kg(w), kg(h.LoadKg), h.SinceWeek)
					} else {
						add(Error, "pain-override", at,
							"%s at %s is above the %s last carried, under an open issue reported in week %d",
							e.PatternID, kg(now), kg(ceil), h.SinceWeek)
					}
				}
			}
		}
	}

	out = append(out, constraints(ds, week, f)...)
	out = append(out, midWeekIncreases(ds, f)...)
	out = append(out, movementFrequency(ds)...)
	out = append(out, stepSizes(ds, f)...)
	out = append(out, unearnedSteps(ds, week, f)...)
	out = append(out, reductions(ds, week, f)...)
	out = append(out, repsLowered(ds, f)...)
	out = append(out, firstLoads(ds, f)...)
	out = append(out, setsChanged(ds, f)...)
	return out
}

// OpenWith is the anchor a day should open with: the one the anchor warning
// holds it to. The agent's day facts state it from here, so the line and the
// warning cannot disagree.
func OpenWith(day, week int, f Facts) (Anchor, bool) {
	a, ok := f.Anchors[day]
	if !ok || a.Weeks >= AnchorHoldWeeks || f.Excluded[a.ID] || len(BlockedBy(a.ID, week, f.Constraints)) > 0 {
		return Anchor{}, false
	}
	return a, true
}

// dayNumbering describes days that are not numbered 1 to N each once, or
// returns "". A day with no number is reported where it sits, by the day loop,
// and not a second time here.
func dayNumbering(days []workout.PlanDay) string {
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

func dayKey(d workout.PlanDay) string {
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
