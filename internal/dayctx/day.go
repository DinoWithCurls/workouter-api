package dayctx

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// What the agent's tools return. The agent fetches its facts through tools, so
// these blocks are served on request instead of stuffed into one prompt. Rules
// are not among them: they go in whole, in the system prompt, because a rule the
// model did not think to fetch fails silently.

// Rules is the rules document as read (RULES_OF_CREATION.md, or RULES_V2.md
// under prompt v2): the rules alone, which is what the ceilings count.
func (c *Context) Rules() string { return c.rules }

// System is the system message. v1: the rules. v2: the rules, a blank line, then
// the static block, which is the same for every day of the target week.
func (c *Context) System() string {
	if c.prompt != PromptV2 {
		return c.rules
	}
	return c.rules + "\n\n" + c.StaticBlock()
}

// Prompt is the prompt version this context renders, "v1" or "v2".
func (c *Context) Prompt() string {
	if c.prompt == "" {
		return PromptV1
	}
	return c.prompt
}

// Days is the training days of the week, 1..N.
func (c *Context) Days() []int {
	out := make([]int, 0, len(c.split)-1)
	for d := 1; d < len(c.split); d++ {
		out = append(out, d)
	}
	return out
}

// Budget is how many exercises the profile gives a day.
func (c *Context) Budget(day int) int { return c.budget[day] }

// Size is how many exercises a day's message asks for: the size of last week's
// same day, else the budget.
func (c *Context) Size(day int) int {
	if n := len(c.lastWeekExercises(day)); n > 0 {
		return n
	}
	return c.budget[day]
}

// SizeRange is the sizes a submitted day may have: from the smaller to the
// larger of last week's size and the budget, ignoring either when it is 0.
// 0, 0 when neither is known.
func (c *Context) SizeRange(day int) (lo, hi int) {
	last, budget := len(c.lastWeekExercises(day)), c.budget[day]
	switch {
	case last == 0:
		return budget, budget
	case budget == 0:
		return last, last
	}
	return min(last, budget), max(last, budget)
}

// sizeNote says a day's size is not its budget but last week's: "" when they
// agree or there is no budget. It does not name the budget, which the model
// reads as the size to plan.
func (c *Context) sizeNote(day int) string {
	if size, budget := c.Size(day), c.budget[day]; budget > 0 && size != budget {
		return ", as last week"
	}
	return ""
}

// Candidates is every movement a day may use: its day type's muscle groups,
// excluded movements removed, read from the store on every run. A movement
// appended to the library reaches the agent with no code change.
func (c *Context) Candidates(day int) (movements, implements []string) {
	if day <= 0 || day >= len(c.split) {
		return nil, nil
	}
	lib, gym, _, _ := c.filter(DayMuscles[c.split[day]])
	seen := map[string]bool{}
	for _, p := range lib.Patterns {
		if c.excluded[p.ID] {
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
func (c *Context) DayContext(day int, decided []model.PlanDay) (string, error) {
	if day <= 0 || day >= len(c.split) {
		return "", fmt.Errorf("day %d is not in the schedule (days 1-%d)", day, len(c.split)-1)
	}
	if c.prompt == PromptV2 {
		f, err := c.dayFacts(day, decided)
		if err != nil {
			return "", err
		}
		return f.render(), nil
	}
	lib, gym, hist, ids := c.filter(DayMuscles[c.split[day]])
	// An excluded movement is never due back and has no history worth sending.
	// hist may be c.hist itself, so it is copied, not edited.
	kept := map[string][]store.Digest{}
	for id, rows := range hist {
		if !c.excluded[id] {
			kept[id] = rows
		}
	}
	hist = kept
	var b strings.Builder
	fmt.Fprintf(&b, "DAY %d of week %d: %s, %d exercises%s.\n", day, c.target, c.Label(day), c.Size(day), c.sizeNote(day))
	if c.FirstWeek() {
		b.WriteString(firstWeekLine)
		if slots, ok := firstWeekSlots[c.split[day]]; ok {
			fmt.Fprintf(&b, "SLOTS: one movement per job, jobs in this order until the day is full: %s. A job gets a second movement only once every job has one.\n", slots)
		}
	} else if c.Ease() {
		b.WriteString(easeLine)
	}
	b.WriteString(c.weekState(day, ids, decided))
	b.WriteString(c.lastWeek(day, decided))
	b.WriteString(c.dayLimits(day, ids))
	b.WriteString(c.loadChoices(day, ids, decided))
	b.WriteString(c.constraintText(ids))
	b.WriteString(OutForPainText(c.outForPain(hist, ids)))
	b.WriteString(c.opened(day))
	never := c.neverTrained(lib)
	b.WriteString(c.neverUsed(never, decided))
	b.WriteString(c.muscleSets())
	for _, s := range []string{c.person, ProjectLibrary(lib, gym, c.excluded, never), Ladders(gym), History(hist, c.lib.ByID(), c.gym.Movements)} {
		if s = strings.TrimSpace(s); s != "" {
			b.WriteString("\n" + s + "\n")
		}
	}
	return b.String(), nil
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
func (c *Context) MovementName(id string) string { return c.lib.ByID()[id].Name }

// MovementHistory is get_history: the last `weeks` weeks one movement was
// trained in before the target week, for when the three in the day context are
// not enough.
func (c *Context) MovementHistory(ctx context.Context, id string, weeks int) (string, error) {
	if _, ok := c.lib.ByID()[id]; !ok {
		return "", fmt.Errorf("no movement %q", id)
	}
	weeks = HistoryWeeks(weeks)
	if c.db == nil || c.target == 1 {
		return noHistory, nil
	}
	all, err := c.db.History(ctx, weeks, c.target-1)
	if err != nil {
		return "", err
	}
	if len(all[id]) == 0 {
		return id + neverTrained, nil
	}
	if c.prompt == PromptV2 {
		return c.historyV2(id, all[id]), nil
	}
	return strings.TrimSpace(History(map[string][]store.Digest{id: all[id]}, c.lib.ByID(), c.gym.Movements)), nil
}

// neverTrained is the candidates with no history at all. The table marks them;
// there is no list of its own. Facts only: the rules say how many new movements
// a week takes and how a first session is loaded. Encouraging variety here
// would push the model to build a day of new movements and drop every lift that
// is progressing. Empty on a first week, where everything is new and marking
// it says nothing.
func (c *Context) neverTrained(lib model.Library) map[string]bool {
	out := map[string]bool{}
	if c.FirstWeek() {
		return out
	}
	for _, p := range lib.Patterns {
		if !c.excluded[p.ID] && len(c.hist[p.ID]) == 0 {
			out[p.ID] = true
		}
	}
	return out
}

// dayLimits states what the anchor warning and the first-load refusal would
// otherwise say after a submission, and each refusal costs a whole extra turn.
// The facts are also in the message as OPENED lines and a NEW marker, but the
// model does not derive the limit from them, so the limit is stated.
func (c *Context) dayLimits(day int, ids map[string]bool) string {
	f := c.Facts()
	var b strings.Builder
	if a, ok := validate.OpenWith(day, c.target, f); ok && (ids == nil || ids[a.ID]) {
		fmt.Fprintf(&b, "Open the day with %s: it has opened every %s day for %d week(s), and an anchor stays three or four weeks.\n", a.ID, c.split[day], a.Weeks)
	}
	var cands []string
	for id := range ids {
		cands = append(cands, id)
	}
	sort.Strings(cands)
	for _, id := range cands {
		if v, ok := validate.FirstAssist(id, f); ok {
			fmt.Fprintf(&b, "%s is NEW: a first session starts at %s assist or more, below %s.\n", id, trimFloat(v), trimFloat(f.BodyweightKg))
		}
	}
	return b.String()
}

// Hint is what the LOADS line says about one movement: the loads the checks
// pass without a reason, and whether the line marks the step earned. The line
// and anything that reads it literally are both built from it, so the two
// cannot drift apart.
type Hint struct {
	validate.LoadChoice
	// Ease is a lighter week: no step is offered, and the rung below is the load.
	Ease bool
	// Earned marks Up as rule 3's step, met by the movement's rows. It is never
	// set for a step that is only allowed (HoldBack), or on a lighter week.
	Earned bool
}

// Literal is the load the line gives when read to the letter: on a lighter week
// the rung below, else the last load; on any other week the step where it is
// earned, else the last load. Difficulty, pain and notes, which the line leaves
// to the agent, play no part.
func (h Hint) Literal() float64 {
	switch {
	case h.Ease && h.Down > 0:
		return h.Down
	case h.Earned:
		return h.Up
	}
	return h.Last
}

// Hint is the LOADS entry for a movement. ok is false where the line has none:
// a movement that is excluded, has no comparable history or no load to step
// from (an unloaded movement progresses by reps), or is blocked.
func (c *Context) Hint(id string) (Hint, bool) { return c.hint(id, c.Facts()) }

func (c *Context) hint(id string, f validate.Facts) (Hint, bool) {
	if c.excluded[id] || len(c.hist[id]) == 0 {
		return Hint{}, false
	}
	lc, ok := validate.NextLoad(id, c.target, f)
	if !ok || lc.Last == 0 {
		return Hint{}, false
	}
	return Hint{LoadChoice: lc, Ease: f.Ease, Earned: lc.Up > 0 && !f.Ease && !lc.HoldBack && earned(c.hist[id])}, true
}

// loadChoices states, for each candidate with history, the loads the checks
// pass without a reason: the last one, and one step on its ladder. Left to read
// them off the history, the model drops loads with nothing asking for it and
// picks numbers between rungs, and each refusal costs a repair turn. A load an
// earlier day fixed is left to that day's limit line.
func (c *Context) loadChoices(day int, ids map[string]bool, decided []model.PlanDay) string {
	fixed := map[string]bool{}
	for _, d := range decided {
		if d.DayNumber < day {
			for _, e := range d.Exercises {
				fixed[e.PatternID] = true
			}
		}
	}
	f := c.Facts()
	var cands []string
	for id := range c.hist {
		if (ids == nil || ids[id]) && !fixed[id] {
			cands = append(cands, id)
		}
	}
	sort.Strings(cands)
	var parts []string
	for _, id := range cands {
		h, ok := c.hint(id, f)
		if !ok {
			continue
		}
		s := id + " "
		if h.Inverted {
			s += "assist "
		}
		s += trimFloat(h.Last)
		// A lighter week has no step to offer and no floor to keep: it takes
		// the rung below.
		if h.Ease && h.Down > 0 {
			s += "→" + trimFloat(h.Down)
		}
		if h.Up > 0 && !h.Ease {
			s += " or " + trimFloat(h.Up)
		}
		if len(f.MovementImplements[id]) > 1 {
			s += "@" + h.Implement
		}
		if h.HoldBack && !h.Ease {
			s += " held"
		} else if h.Earned {
			s += " earned"
		}
		if !h.Floor && !h.Ease {
			s += " (may go lower)"
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return ""
	}
	if f.Ease {
		return "LOADS: last→the rung below. This week take the rung below; where none is shown, hold (more assist is lower): " + strings.Join(parts, ", ") + "\n"
	}
	return "LOADS: hold the last load or take the one step after it, both on a rung. earned = rule 3 is met, both clauses already checked: take that step unless difficulty, pain or a note says hold. held = last week was lifted under its plan; the hold allows the week before's load. At a load held or lower, a rep range's top is at least the fewest reps done last time. Lower only where marked (more assist is lower): " + strings.Join(parts, ", ") + "\n"
}

// earned is rule 3's trigger read off a movement's rows, oldest first: every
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

// neverUsed is how many never-trained movements the week's decided days already
// use, the count the rules' limit on new movements is read against. "" when
// nothing in the day's table is new (always so on a first week).
func (c *Context) neverUsed(never map[string]bool, decided []model.PlanDay) string {
	if len(never) == 0 {
		return ""
	}
	used := map[string]bool{}
	for _, d := range decided {
		for _, e := range d.Exercises {
			if len(c.hist[e.PatternID]) == 0 {
				used[e.PatternID] = true
			}
		}
	}
	if left := validate.MaxNewPerWeek - len(used); left > 0 {
		return fmt.Sprintf("NEW movements: this day may use at most %d (the week has used %d of %d)\n", left, len(used), validate.MaxNewPerWeek)
	}
	return fmt.Sprintf("NEW movements: none on this day; the week has used all %d. Every movement must have history\n", validate.MaxNewPerWeek)
}

// muscleSets is the whole body's working sets per muscle group over the two
// weeks before the target, so a day can see what the week has been starving.
func (c *Context) muscleSets() string {
	if c.target <= 1 {
		return ""
	}
	byID := c.lib.ByID()
	sets := map[string]int{}
	for id, rows := range c.hist {
		for _, r := range rows {
			if r.Week >= c.target-2 && r.Week < c.target {
				n := r.Exposures
				if n < 1 {
					n = 1
				}
				sets[byID[id].Muscle] += len(r.Reps) * n
			}
		}
	}
	var parts []string
	for _, m := range []string{"chest", "shoulders", "back", "arms", "forearms", "legs", "core", "cardio"} {
		parts = append(parts, fmt.Sprintf("%s %d", m, sets[m]))
	}
	return fmt.Sprintf("SETS PER MUSCLE, weeks %d-%d (a record, not a quota to divide): %s\n", c.target-2, c.target-1, strings.Join(parts, ", "))
}

// MaxSwapsPerWeek is the rules' allowance for swapping carried-over movements
// across the whole week, beyond what pain or a hold forces.
const MaxSwapsPerWeek = 2

// lastWeekExercises is the previous week's plan for a day number, in plan
// order. nil for week 1, or when that week has no plan or no such day.
func (c *Context) lastWeekExercises(day int) []model.PlanExercise {
	for _, d := range c.plans[c.target-1].Days {
		if d.DayNumber == day && len(d.Exercises) > 0 {
			return d.Exercises
		}
	}
	return nil
}

// lastWeekIDs is the movement ids of the previous week's plan for a day number,
// in plan order. nil for week 1, or when that week has no plan or no such day.
func (c *Context) lastWeekIDs(day int) []string {
	var ids []string
	for _, e := range c.lastWeekExercises(day) {
		ids = append(ids, e.PatternID)
	}
	return ids
}

// carriedSets is the sets that carry over, by movement, for last week's day
// number: those of the latest plan before the target week that is not a lighter
// week and whose same-numbered day holds the movement. A lighter week sets its
// own sets on purpose, so the build week after it goes back to the build week
// before. A movement no such plan holds has no entry.
func (c *Context) carriedSets(day int) map[string]int {
	out := map[string]int{}
	for _, last := range c.lastWeekExercises(day) {
		for w := c.target - 1; w >= 1; w-- {
			p, ok := c.plans[w]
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
func setsOf(p model.Plan, day int, id string) int {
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

// lastWeek is the LAST WEEK line, for the rule that the week carries over: the
// movements of lastWeekIDs with their carriedSets (a lighter week of its own
// sets none), the excluded ones apart, and how many swaps the week's decided
// days have already spent. Loads and reps are in the history lines, and every
// token here is paid on every turn.
// "" for week 1, or when that week has no plan or no such day.
func (c *Context) lastWeek(day int, decided []model.PlanDay) string {
	var carried, gone []string
	sets := c.carriedSets(day)
	withSets := false
	for _, e := range c.lastWeekExercises(day) {
		n, ok := sets[e.PatternID]
		switch {
		case c.excluded[e.PatternID]:
			gone = append(gone, e.PatternID)
		case c.Ease() || !ok:
			carried = append(carried, e.PatternID)
		default:
			carried = append(carried, fmt.Sprintf("%s x%d", e.PatternID, n))
			withSets = true
		}
	}
	if carried == nil && gone == nil {
		return ""
	}
	s := fmt.Sprintf("LAST WEEK, day %d: %s", day, strings.Join(carried, ", "))
	if withSets {
		s += "; sets carry over with the movement"
	}
	if len(gone) > 0 {
		s += "; excluded now, drop them (not a swap): " + strings.Join(gone, ", ")
	}
	if free := c.freeDrops(day, c.forcedOut()); free > 0 {
		s += fmt.Sprintf("; if this day goes down to its budget of %d, %d of them may go without counting", c.budget[day], free)
	}
	n := c.swapsMade(day, decided)
	if k := MaxSwapsPerWeek - n; k > 0 {
		s += fmt.Sprintf("; this day may swap at most %d of them (the week has used %d of %d; pain or a hold does not count)", k, n, MaxSwapsPerWeek)
	} else {
		s += "; this day may swap none of them (the week has used both; pain or a hold does not count)"
	}
	return s + "\n"
}

// swapsMade is how many of last week's movements the decided days (any day but
// this one) dropped without being forced.
func (c *Context) swapsMade(day int, decided []model.PlanDay) int {
	var others []model.PlanDay
	for _, d := range decided {
		if d.DayNumber != day {
			others = append(others, d)
		}
	}
	n, _ := c.Swaps(day, others)
	return n
}

// forcedOut says whether a movement is out of the week by something other
// than the agent's choice: excluded, out for pain, or blocked by an open issue
// or hold for the target week.
func (c *Context) forcedOut() func(id string) bool {
	forced := map[string]bool{}
	for id := range c.excluded {
		forced[id] = true
	}
	for _, p := range OutForPain(c.hist, c.plans, c.target) {
		forced[p.MovementID] = true
	}
	cs := c.Constraints()
	return func(id string) bool {
		return forced[id] || len(validate.BlockedBy(id, c.target, cs)) > 0
	}
}

// freeDrops is how many of last week's movements for a day may go without
// counting as swaps: a day that holds fewer exercises than last week's did has
// to drop that many, whatever the agent prefers. The forced ones are taken off
// first, so a day that shrank by pain and by budget is not credited twice.
// 0 when the day has no budget.
func (c *Context) freeDrops(day int, forced func(string) bool) int {
	if c.budget[day] <= 0 {
		return 0
	}
	n := 0
	ids := c.lastWeekIDs(day)
	for _, id := range ids {
		if !forced(id) {
			n++
		}
	}
	if free := n - c.budget[day]; free > 0 {
		return free
	}
	return 0
}

// Keep is last week's movements for a day that nothing forces out, in plan
// order, and how many of them a smaller day may drop without counting. It is
// what a refused swap is told to keep: the refusal alone names only the one
// that went, and a model that does not know the rest drops another.
func (c *Context) Keep(day int) (ids []string, free int) {
	forced := c.forcedOut()
	for _, id := range c.lastWeekIDs(day) {
		if !forced(id) {
			ids = append(ids, id)
		}
	}
	return ids, c.freeDrops(day, forced)
}

// Swaps counts the week's unforced swaps: the movements of last week's same day
// that each of days dropped, other than the ones that are excluded, out for
// pain, or blocked by an open issue or hold for the target week, and other than
// the drops a smaller day forces (freeDrops). dropped is the ones the day
// numbered day dropped, in last week's plan order, when it dropped more than it
// was free to. This is the one counting rule: the LAST WEEK line states it and
// the submit gate enforces it.
func (c *Context) Swaps(day int, days []model.PlanDay) (total int, dropped []string) {
	forced := c.forcedOut()
	for _, d := range days {
		kept := map[string]bool{}
		for _, e := range d.Exercises {
			kept[e.PatternID] = true
		}
		var drops []string
		for _, id := range c.lastWeekIDs(d.DayNumber) {
			if !kept[id] && !forced(id) {
				drops = append(drops, id)
			}
		}
		n := len(drops) - c.freeDrops(d.DayNumber, forced)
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

// opened is which movement opened this day type in each of the last three
// weeks: the anchor the rules say stays for three or four weeks. The history
// lines cannot show it; they merge a week's days and say nothing of order.
func (c *Context) opened(day int) string {
	var parts []string
	for w := c.target - 3; w < c.target; w++ {
		p, ok := c.plans[w]
		if !ok {
			continue
		}
		var first []string
		for _, d := range p.Days {
			if d.DayNumber > 0 && d.DayNumber < len(c.split) && c.split[d.DayNumber] == c.split[day] && len(d.Exercises) > 0 {
				first = append(first, fmt.Sprintf("d%d %s", d.DayNumber, d.Exercises[0].PatternID))
			}
		}
		if len(first) > 0 {
			parts = append(parts, fmt.Sprintf("w%d %s", w, strings.Join(first, ", ")))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("OPENED %s DAYS: %s\n", strings.ToUpper(c.split[day]), strings.Join(parts, "; "))
}

// anchors is, for each day of the target week, the movement that opened every
// day of its type in each of the weeks just before, and for how many weeks.
// A week with no plan, or whose days of the type opened differently, ends it.
func (c *Context) anchors() map[int]validate.Anchor {
	out := map[int]validate.Anchor{}
	if c.target <= 1 {
		return out
	}
	for d := 1; d < len(c.split); d++ {
		id, weeks := "", 0
		for w := c.target - 1; w >= 1; w-- {
			first, same := "", true
			for _, pd := range c.plans[w].Days {
				if pd.DayNumber <= 0 || pd.DayNumber >= len(c.split) || c.split[pd.DayNumber] != c.split[d] || len(pd.Exercises) == 0 {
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
func (c *Context) OffPlan(dayType string) ([]string, []LeftOut) {
	want := map[string]bool{"cardio": true}
	for _, m := range DayMuscles[dayType] {
		want[m] = true
	}
	cs := c.Constraints()
	var out []string
	var left []LeftOut
	for _, p := range c.lib.Patterns {
		if !want[p.Muscle] {
			continue
		}
		by := validate.BlockedBy(p.ID, c.target, cs)
		if c.excluded[p.ID] || len(by) > 0 {
			left = append(left, LeftOut{PatternID: p.ID, Excluded: c.excluded[p.ID], BlockedBy: by})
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
func (c *Context) Implements(patternID string) []string { return c.gym.Movements[patternID] }

// Limits is the open issues and holds that limit a movement in the target week
// without removing it, each as its id and level, so the app can say why a load
// is held.
func (c *Context) Limits(patternID string) []validate.Constraint {
	var out []validate.Constraint
	for _, cs := range c.Constraints() {
		if cs.Level != validate.LevelBlock && cs.InForce(c.target) && cs.Applies(patternID) {
			out = append(out, cs)
		}
	}
	return out
}
