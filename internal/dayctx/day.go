package dayctx

import (
	"context"
	"fmt"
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

// Rules is RULES_OF_CREATION.md as read, for the system prompt.
func (c *Context) Rules() string { return c.rules }

// Days is the training days of the week, 1..N.
func (c *Context) Days() []int {
	out := make([]int, 0, len(c.split)-1)
	for d := 1; d < len(c.split); d++ {
		out = append(out, d)
	}
	return out
}

// Budget is how many exercises a day holds.
func (c *Context) Budget(day int) int { return c.budget[day] }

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

// DayContext is get_day_context: everything one day needs, in one result, so a
// clean day is two turns (fetch, submit). Every extra tool call re-sends the
// whole conversation, which is why the limits and the decided days ride here
// instead of having tools of their own.
func (c *Context) DayContext(day int, decided []model.PlanDay) (string, error) {
	if day <= 0 || day >= len(c.split) {
		return "", fmt.Errorf("day %d is not in the schedule (days 1-%d)", day, len(c.split)-1)
	}
	lib, gym, hist, ids := c.filter(DayMuscles[c.split[day]])
	var b strings.Builder
	fmt.Fprintf(&b, "DAY %d of week %d: %s, %d exercises.\n", day, c.target, c.Label(day), c.budget[day])
	b.WriteString(c.weekState(day, ids, decided))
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

// MovementHistory is get_history: one movement's last `weeks` exposures before
// the target week, for when the three in the day context are not enough.
func (c *Context) MovementHistory(ctx context.Context, id string, weeks int) (string, error) {
	if _, ok := c.lib.ByID()[id]; !ok {
		return "", fmt.Errorf("no movement %q", id)
	}
	if weeks <= 0 || weeks > 12 {
		weeks = 6
	}
	if c.db == nil || c.target == 1 {
		return "no history", nil
	}
	all, err := c.db.History(ctx, weeks, c.target-1)
	if err != nil {
		return "", err
	}
	if len(all[id]) == 0 {
		return id + ": never trained", nil
	}
	return strings.TrimSpace(History(map[string][]store.Digest{id: all[id]}, c.lib.ByID(), c.gym.Movements)), nil
}

// neverTrained is the candidates with no history at all. The table marks them;
// there is no list of its own. Facts only: the rules say how many new movements
// a week takes and how a first session is loaded. Encouraging variety here
// would push the model to build a day of new movements and drop every lift that
// is progressing.
func (c *Context) neverTrained(lib model.Library) map[string]bool {
	out := map[string]bool{}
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
		fmt.Fprintf(&b, "Open the day with %s: it has opened every %s day for %d week(s), and an anchor holds three or four.\n", a.ID, c.split[day], a.Weeks)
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
		if (ids == nil || ids[id]) && !fixed[id] && !c.excluded[id] {
			cands = append(cands, id)
		}
	}
	sort.Strings(cands)
	var parts []string
	for _, id := range cands {
		// An unloaded movement has nothing below it, and progresses by reps.
		lc, ok := validate.NextLoad(id, c.target, f)
		if !ok || lc.Last == 0 {
			continue
		}
		s := id + " "
		if lc.Inverted {
			s += "assist "
		}
		s += trimFloat(lc.Last)
		if lc.Up > 0 {
			s += " or " + trimFloat(lc.Up)
		}
		if len(f.MovementImplements[id]) > 1 {
			s += "@" + lc.Implement
		}
		if !lc.Floor {
			s += " (may go lower)"
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return ""
	}
	return "LOADS: hold the last load or take the one step after it, both on a rung. Lower only where marked (more assist is lower): " + strings.Join(parts, ", ") + "\n"
}

// neverUsed is how many never-trained movements the week's decided days already
// use, the count the rules' limit on new movements is read against. "" when
// nothing in the day's table is new.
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
	return fmt.Sprintf("SETS PER MUSCLE, weeks %d-%d: %s\n", c.target-2, c.target-1, strings.Join(parts, ", "))
}

// opened is which movement opened this day type in each of the last three
// weeks: the anchor the rules say holds for three or four weeks. The history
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
// what he can add the same way it limits what the agent can prescribe. What
// it removes is returned too, so the app can say why a movement is missing.
func (c *Context) OffPlan(dayType string) ([]string, []LeftOut) {
	want := map[string]bool{"cardio": true}
	for _, m := range DayMuscles[dayType] {
		want[m] = true
	}
	var blocks []validate.Constraint
	for _, cs := range c.Constraints() {
		if cs.Level == validate.LevelBlock && cs.FromWeek <= c.target {
			blocks = append(blocks, cs)
		}
	}
	var out []string
	var left []LeftOut
	for _, p := range c.lib.Patterns {
		if !want[p.Muscle] {
			continue
		}
		var by []string
		for _, cs := range blocks {
			if cs.Applies(p.ID) {
				by = append(by, cs.ID)
			}
		}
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
		if cs.Level != validate.LevelBlock && cs.FromWeek <= c.target && cs.Applies(patternID) {
			out = append(out, cs)
		}
	}
	return out
}
