package daycontext

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// What the agent's tools return. The agent fetches its facts through tools, so
// these blocks are served on request instead of stuffed into one prompt. Rules
// are not among them: they go in whole, in the system prompt, because a rule the
// model did not think to fetch fails silently.

// Rules is the rules document as read (RULES.md): the rules alone, which is
// what the ceiling counts.
func (wk *Week) Rules() string { return wk.rules }

// System is the system message: the rules, a blank line, then the static
// block, which is the same for every day of the target week.
func (wk *Week) System() string {
	return wk.rules + "\n\n" + wk.WeekContext()
}

// Days is the training days of the week, 1..N.
func (wk *Week) Days() []int {
	out := make([]int, 0, len(wk.split)-1)
	for d := 1; d < len(wk.split); d++ {
		out = append(out, d)
	}
	return out
}

// ProfileExerciseCount is how many exercises the profile gives a day.
func (wk *Week) ProfileExerciseCount(day int) int { return wk.budget[day] }

// ExerciseCount is how many exercises a day's message asks for: the size of last week's
// same day, else the budget.
func (wk *Week) ExerciseCount(day int) int {
	if n := len(wk.lastWeekExercises(day)); n > 0 {
		return n
	}
	return wk.budget[day]
}

// ExerciseCountRange is the sizes a submitted day may have: from the smaller to the
// larger of last week's size and the budget, ignoring either when it is 0.
// 0, 0 when neither is known.
func (wk *Week) ExerciseCountRange(day int) (lo, hi int) {
	last, budget := len(wk.lastWeekExercises(day)), wk.budget[day]
	switch {
	case last == 0:
		return budget, budget
	case budget == 0:
		return last, last
	}
	return min(last, budget), max(last, budget)
}

// exerciseCountNote says a day's size is not its budget but last week's: "" when they
// agree or there is no budget. It does not name the budget, which the model
// reads as the size to plan.
func (wk *Week) exerciseCountNote(day int) string {
	if size, budget := wk.ExerciseCount(day), wk.budget[day]; budget > 0 && size != budget {
		return ", as last week"
	}
	return ""
}

// Candidates is every movement a day may use: its day type's muscle groups,
// excluded movements removed, read from the store on every run. A movement
// appended to the library reaches the agent with no code change.
func (wk *Week) Candidates(day int) (movements, implements []string) {
	if day <= 0 || day >= len(wk.split) {
		return nil, nil
	}
	lib, gym, _, _ := wk.filter(DayMuscles[wk.split[day]])
	seen := map[string]bool{}
	for _, p := range lib.Patterns {
		if wk.excluded[p.ID] {
			continue
		}
		movements = append(movements, p.ID)
		for _, im := range gym.Movements[p.ID] {
			if !seen[im] {
				seen[im] = true
				implements = append(implements, im)
			}
		}
	}
	sort.Strings(movements)
	sort.Strings(implements)
	return movements, implements
}

// easeLine is the skill's lighter week, said once on the day it applies to.
const easeLine = "LIGHTER WEEK (his choice): each load a rung below its last where there is one, 2-3 sets, 12-15+ reps, effort about 5-6 of 10.\n"

// firstWeekLine is the skill's Week 1 rule, sent only the week it applies
// (the rules document is at its token ceiling).
const firstWeekLine = "FIRST WEEK: nothing trained yet, so every load is a finding load: the lightest sensible rung, 2-3 sets, 12-15 reps, effort about 5-6 of 10. Fill every slot from MOVEMENTS.\n"

// firstWeekSlots is what each day type covers, one movement per job, in the
// order a short day keeps them. With history the week carries over and the
// slots come from last week; a first week has none, and without this a leg
// day comes out as four squats.
var firstWeekSlots = map[string]string{
	"push": "chest press; shoulder press or lateral raise; triceps; incline press; fly; rear delts (face_pull, rear_delt_fly)",
	"pull": "pulldown or assisted pull-up; row; curl; second row (chest_supported_row, single_arm_row); straight_arm_pulldown; rear delts (face_pull, rear_delt_fly). Triceps and dip are push work",
	"legs": "squat or leg press; hinge (romanian_deadlift); hamstring curl; single-leg (bulgarian_split_squat, walking_lunge, step_up) or leg_extension; calf raise; core",
	"full": "squat or leg press; chest press; row or pulldown; hinge or hamstring curl; shoulder press; core",
}

// DayContext is get_day_context: everything one day needs, in one result, so a
// clean day is two turns (fetch, submit). Every extra tool call re-sends the
// whole conversation, which is why the limits and the decided days ride here
// instead of having tools of their own.
func (wk *Week) DayContext(day int, decided []workout.PlanDay) (string, error) {
	if day <= 0 || day >= len(wk.split) {
		return "", fmt.Errorf("day %d is not in the schedule (days 1-%d)", day, len(wk.split)-1)
	}
	f, err := wk.dayFacts(day, decided)
	if err != nil {
		return "", err
	}
	return f.render(), nil
}

// What MovementHistory answers when there is nothing to show; the agent reads
// these to tell a lifter "no history yet".
const (
	noHistory    = "no history"
	neverTrained = ": never trained"
)

// NoHistory is whether a MovementHistory answer says the movement has none.
func NoHistory(answer string) bool {
	return answer == noHistory || strings.HasSuffix(answer, neverTrained)
}

// HistoryWeeks is how many weeks get_history looks back for a request of
// `weeks`: the default where the request is missing or out of range.
func HistoryWeeks(weeks int) int {
	if weeks <= 0 || weeks > 12 {
		return 6
	}
	return weeks
}

// MovementName is a movement's display name, "" for an id not in the library.
func (wk *Week) MovementName(id string) string { return wk.lib.ByID()[id].Name }

// MovementHistory is get_history: the last `weeks` weeks one movement was
// trained in before the target week, for when the three in the day context are
// not enough.
func (wk *Week) MovementHistory(ctx context.Context, id string, weeks int) (string, error) {
	if _, ok := wk.lib.ByID()[id]; !ok {
		return "", fmt.Errorf("no movement %q", id)
	}
	weeks = HistoryWeeks(weeks)
	if wk.db == nil || wk.target == 1 {
		return noHistory, nil
	}
	all, err := wk.db.History(ctx, weeks, wk.target-1)
	if err != nil {
		return "", err
	}
	if len(all[id]) == 0 {
		return id + neverTrained, nil
	}
	return wk.historyLine(id, all[id]), nil
}

// neverTrained is the candidates with no history at all: the day's NEW list. Facts only: the rules say how many new movements
// a week takes and how a first session is loaded. Encouraging variety here
// would push the model to build a day of new movements and drop every lift that
// is progressing. Empty on a first week, where everything is new and marking
// it says nothing.
func (wk *Week) neverTrained(lib workout.Library) map[string]bool {
	out := map[string]bool{}
	if wk.FirstWeek() {
		return out
	}
	for _, p := range lib.Patterns {
		if !wk.excluded[p.ID] && len(wk.hist[p.ID]) == 0 {
			out[p.ID] = true
		}
	}
	return out
}

// AllowedLoad is what a movement's allowed-load column says: the loads the checks
// pass without a reason, and whether the column marks the step earned. The
// column and anything that reads it literally are both built from it, so the
// two cannot drift apart.
type AllowedLoad struct {
	validate.LoadChoice
	// Lighter is a lighter week: no step is offered, and the rung below is the load.
	Lighter bool
	// Earned marks Up as the step the movement's rows earned (L1). It is never
	// set for a step that is only allowed (HoldBack), or on a lighter week.
	Earned bool
}

// Literal is the load the line gives when read to the letter: on a lighter week
// the rung below, else the last load; on any other week the step where it is
// earned, else the last load. Difficulty, pain and notes, which the line leaves
// to the agent, play no part.
func (h AllowedLoad) Literal() float64 {
	switch {
	case h.Lighter && h.Down > 0:
		return h.Down
	case h.Earned:
		return h.Up
	}
	return h.Last
}

// AllowedLoad is the allowed-load hint for a movement. ok is false where there is none:
// a movement that is excluded, has no comparable history or no load to step
// from (an unloaded movement progresses by reps), or is blocked.
func (wk *Week) AllowedLoad(id string) (AllowedLoad, bool) { return wk.allowedLoad(id, wk.Facts()) }

func (wk *Week) allowedLoad(id string, f validate.Facts) (AllowedLoad, bool) {
	if wk.excluded[id] || len(wk.hist[id]) == 0 {
		return AllowedLoad{}, false
	}
	lc, ok := validate.NextLoad(id, wk.target, f)
	if !ok || lc.Last == 0 {
		return AllowedLoad{}, false
	}
	return AllowedLoad{LoadChoice: lc, Lighter: f.Lighter, Earned: lc.Up > 0 && !f.Lighter && !lc.HoldBack && earned(wk.hist[id])}, true
}

// earned is the step's trigger (L1) read off a movement's rows, oldest first: every
// set of the latest row reached the top of its prescribed range, or some did
// and every set of the row before did, that row at the same load on the same
// implement as the latest. It states the arithmetic only; whether the load
// steps is still the agent's call, with difficulty, pain and notes. A row with
// no target cannot meet either clause.
func earned(rows []store.Digest) bool {
	if len(rows) == 0 {
		return false
	}
	all, some := atTop(rows[len(rows)-1])
	if all {
		return true
	}
	if !some || len(rows) < 2 {
		return false
	}
	last, before := rows[len(rows)-1], rows[len(rows)-2]
	if !sameSetup(last, before) {
		return false
	}
	prev, _ := atTop(before)
	return prev
}

// sameSetup says whether two rows were lifted at the same load on the same
// implement; a load or implement named on one row only is not the same.
func sameSetup(a, b store.Digest) bool {
	if (a.CarriedLoadKg == nil) != (b.CarriedLoadKg == nil) || (a.Implement == nil) != (b.Implement == nil) {
		return false
	}
	if a.CarriedLoadKg != nil && math.Abs(*a.CarriedLoadKg-*b.CarriedLoadKg) > 1e-9 {
		return false
	}
	return a.Implement == nil || *a.Implement == *b.Implement
}

// atTop says whether every set of a row reached the top of the range it was
// prescribed, and whether at least one did.
func atTop(g store.Digest) (all, some bool) {
	if len(g.Reps) == 0 || g.PrescribedReps == nil {
		return false, false
	}
	top, ok := validate.RepTop(*g.PrescribedReps)
	if !ok {
		return false, false
	}
	all = true
	for _, r := range g.Reps {
		if r >= top {
			some = true
		} else {
			all = false
		}
	}
	return all, some
}

// MaxSwapsPerWeek is the rules' allowance for swapping carried-over movements
// across the whole week, beyond what pain or a hold forces.
const MaxSwapsPerWeek = 2

// lastWeekExercises is the previous week's plan for a day number, in plan
// order. nil for week 1, or when that week has no plan or no such day.
func (wk *Week) lastWeekExercises(day int) []workout.PlanExercise {
	for _, d := range wk.plans[wk.target-1].Days {
		if d.DayNumber == day && len(d.Exercises) > 0 {
			return d.Exercises
		}
	}
	return nil
}

// lastWeekIDs is the movement ids of the previous week's plan for a day number,
// in plan order. nil for week 1, or when that week has no plan or no such day.
func (wk *Week) lastWeekIDs(day int) []string {
	var ids []string
	for _, e := range wk.lastWeekExercises(day) {
		ids = append(ids, e.PatternID)
	}
	return ids
}

// carriedSets is the sets that carry over, by movement, for last week's day
// number: those of the latest plan before the target week that is not a lighter
// week and whose same-numbered day holds the movement. A lighter week sets its
// own sets on purpose, so the build week after it goes back to the build week
// before. A movement no such plan holds has no entry.
func (wk *Week) carriedSets(day int) map[string]int {
	out := map[string]int{}
	for _, last := range wk.lastWeekExercises(day) {
		for w := wk.target - 1; w >= 1; w-- {
			p, ok := wk.plans[w]
			if !ok || p.Phase == "ease" {
				continue
			}
			if sets := setsOf(p, day, last.PatternID); sets > 0 {
				out[last.PatternID] = sets
				break
			}
		}
	}
	return out
}

// setsOf is the sets a plan's day number prescribes a movement, 0 where it
// does not hold it.
func setsOf(p workout.Plan, day int, id string) int {
	for _, d := range p.Days {
		if d.DayNumber != day {
			continue
		}
		for _, e := range d.Exercises {
			if e.PatternID == id {
				return e.TargetSets
			}
		}
	}
	return 0
}

// swapsMade is how many of last week's movements the decided days (any day but
// this one) dropped without being forced.
func (wk *Week) swapsMade(day int, decided []workout.PlanDay) int {
	var others []workout.PlanDay
	for _, d := range decided {
		if d.DayNumber != day {
			others = append(others, d)
		}
	}
	n, _ := wk.Swaps(day, others)
	return n
}

// forcedOut says whether a movement is out of the week by something other
// than the agent's choice: excluded, out for pain, or blocked by an open issue
// or hold for the target week.
func (wk *Week) forcedOut() func(id string) bool {
	forced := map[string]bool{}
	for id := range wk.excluded {
		forced[id] = true
	}
	for _, p := range OutForPain(wk.hist, wk.plans, wk.target) {
		forced[p.MovementID] = true
	}
	cs := wk.Constraints()
	return func(id string) bool {
		return forced[id] || len(validate.BlockedBy(id, wk.target, cs)) > 0
	}
}

// freeDrops is how many of last week's movements for a day may go without
// counting as swaps: a day that holds fewer exercises than last week's did has
// to drop that many, whatever the agent prefers. The forced ones are taken off
// first, so a day that shrank by pain and by budget is not credited twice.
// 0 when the day has no budget.
func (wk *Week) freeDrops(day int, forced func(string) bool) int {
	if wk.budget[day] <= 0 {
		return 0
	}
	n := 0
	ids := wk.lastWeekIDs(day)
	for _, id := range ids {
		if !forced(id) {
			n++
		}
	}
	if free := n - wk.budget[day]; free > 0 {
		return free
	}
	return 0
}

// KeptMovements is last week's movements for a day that nothing forces out, in plan
// order, and how many of them a smaller day may drop without counting. It is
// what a refused swap is told to keep: the refusal alone names only the one
// that went, and a model that does not know the rest drops another.
func (wk *Week) KeptMovements(day int) (ids []string, freeDrops int) {
	forced := wk.forcedOut()
	for _, id := range wk.lastWeekIDs(day) {
		if !forced(id) {
			ids = append(ids, id)
		}
	}
	return ids, wk.freeDrops(day, forced)
}

// Swaps counts the week's unforced swaps: the movements of last week's same day
// that each of days dropped, other than the ones that are excluded, out for
// pain, or blocked by an open issue or hold for the target week, and other than
// the drops a smaller day forces (freeDrops). dropped is the ones the day
// numbered day dropped, in last week's plan order, when it dropped more than it
// was free to. This is the one counting rule: the swaps line states it and
// the submit gate enforces it.
func (wk *Week) Swaps(day int, days []workout.PlanDay) (total int, dropped []string) {
	forced := wk.forcedOut()
	for _, d := range days {
		kept := map[string]bool{}
		for _, e := range d.Exercises {
			kept[e.PatternID] = true
		}
		var drops []string
		for _, id := range wk.lastWeekIDs(d.DayNumber) {
			if !kept[id] && !forced(id) {
				drops = append(drops, id)
			}
		}
		n := len(drops) - wk.freeDrops(d.DayNumber, forced)
		if n <= 0 {
			continue
		}
		total += n
		if d.DayNumber == day {
			dropped = drops
		}
	}
	return total, dropped
}

// anchors is, for each day of the target week, the movement that opened every
// day of its type in each of the weeks just before, and for how many weeks.
// A week with no plan, or whose days of the type opened differently, ends it.
func (wk *Week) anchors() map[int]validate.Anchor {
	out := map[int]validate.Anchor{}
	if wk.target <= 1 {
		return out
	}
	for d := 1; d < len(wk.split); d++ {
		id, weeks := "", 0
		for w := wk.target - 1; w >= 1; w-- {
			first, same := "", true
			for _, pd := range wk.plans[w].Days {
				if pd.DayNumber <= 0 || pd.DayNumber >= len(wk.split) || wk.split[pd.DayNumber] != wk.split[d] || len(pd.Exercises) == 0 {
					continue
				}
				if first == "" {
					first = pd.Exercises[0].PatternID
				} else if pd.Exercises[0].PatternID != first {
					same = false
				}
			}
			if first == "" || !same || (id != "" && first != id) {
				break
			}
			id, weeks = first, weeks+1
		}
		if weeks > 0 {
			out[d] = validate.Anchor{ID: id, Weeks: weeks}
		}
	}
	return out
}

// LeftOut is a movement of the day's type that OffPlan does not offer, and
// why: excluded from every plan, or blocked by these open issues and holds.
type LeftOut struct {
	PatternID string
	Excluded  bool
	BlockedBy []string
}

// OffPlan is what a day of this type offers beyond its plan: the type's
// movements plus cardio, which any day offers (a rest day offers cardio only),
// less what is excluded or blocked for the target week. An open injury limits
// what can be logged off-plan the same way it limits what the agent can
// prescribe. What it removes is returned too, so the app can say why a movement
// is missing.
func (wk *Week) OffPlan(dayType string) ([]string, []LeftOut) {
	want := map[string]bool{"cardio": true}
	for _, m := range DayMuscles[dayType] {
		want[m] = true
	}
	cs := wk.Constraints()
	var out []string
	var left []LeftOut
	for _, p := range wk.lib.Patterns {
		if !want[p.Muscle] {
			continue
		}
		by := validate.BlockedBy(p.ID, wk.target, cs)
		if wk.excluded[p.ID] || len(by) > 0 {
			left = append(left, LeftOut{PatternID: p.ID, Excluded: wk.excluded[p.ID], BlockedBy: by})
			continue
		}
		out = append(out, p.ID)
	}
	sort.Strings(out)
	sort.Slice(left, func(i, j int) bool { return left[i].PatternID < left[j].PatternID })
	return out, left
}

// Implements is what a movement can be loaded with, in the order the gym
// profile lists them.
func (wk *Week) Implements(patternID string) []string { return wk.gym.Movements[patternID] }

// Limits is the open issues and holds that limit a movement in the target week
// without removing it, each as its id and level, so the app can say why a load
// is held.
func (wk *Week) Limits(patternID string) []validate.Constraint {
	var out []validate.Constraint
	for _, cs := range wk.Constraints() {
		if cs.Level != validate.LevelBlock && cs.InForce(wk.target) && cs.Applies(patternID) {
			out = append(out, cs)
		}
	}
	return out
}
