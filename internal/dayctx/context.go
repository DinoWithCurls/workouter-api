package dayctx

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// DayMuscles is the muscle groups each day type trains: push days chest,
// shoulders and arms; pull days back, arms, shoulders and forearms; leg days
// legs, core and cardio. A day type not listed is not filtered: the whole
// library goes to it.
//
// A push day needs only push movements, their ladders and their history, which
// keeps the prompt small.
var DayMuscles = map[string][]string{
	"push": {"chest", "shoulders", "arms"},
	"pull": {"back", "arms", "shoulders", "forearms"},
	"legs": {"legs", "core", "cardio"},
}

// Context is what the builder reads from the store for one target week. It is
// read once, and every request for that week is assembled from it, so two
// requests for the same week cannot be built from two different reads. The
// validator's facts come from the same read for the same reason.
type Context struct {
	target     int
	rules      string
	prompt     string
	sections   personParts
	lib        model.Library
	gym        model.GymProfile
	person     string
	excluded   map[string]bool
	neverFirst map[string]bool
	issues     []openIssue
	holds      []hold
	bodyweight float64
	hist       map[string][]store.Digest
	plans      map[int]model.Plan
	// phase is the kind of week the caller says this is: see Phase.
	phase string
	// db serves what a tool fetches beyond the first read: deeper history.
	db *store.DB

	// trained is the day numbers the last WeekSoFar read from the log, which
	// weekState words differently from a planned day.
	trained map[int]bool

	// secondDayLight is the movements whose second day of a type may go a rung
	// lighter: see SecondDayLight.
	secondDayLight map[string]bool

	// split is the day type by day number; split[0] is unused.
	split []string
	// budget is the session budget in exercises, by day number.
	budget map[int]int
}

type openIssue struct {
	ID           string   `json:"id"`
	Text         string   `json:"text"`
	Handling     string   `json:"handling"`
	Week         int      `json:"week"`
	FromWeek     int      `json:"fromWeek"`
	ObservedOn   []string `json:"observedOn"`
	LoadPatterns []string `json:"loadPatterns"`
	Level        string   `json:"level"`
}

// hold is something the user asked for, as opposed to something an injury
// imposes. `scope` is "everything" or "patterns"; `level` is the user's word and
// the code never escalates it -- see validate.Constraint.
type hold struct {
	ID           string   `json:"id"`
	Text         string   `json:"text"`
	Week         int      `json:"week"`
	Scope        string   `json:"scope"`
	Level        string   `json:"level"`
	LoadPatterns []string `json:"loadPatterns"`
	Movements    []string `json:"movements"`
}

// Load reads the week. targetWeek 0 means the week is not known, and the latest
// history is used; targetWeek 1 has no history before it.
func (s Source) Load(ctx context.Context, personID string, targetWeek int) (*Context, error) {
	c := &Context{target: targetWeek, rules: strings.TrimSpace(string(s.Rules)), db: s.DB}
	var err error
	if c.prompt, err = PromptVersion(s.Prompt); err != nil {
		return nil, err
	}
	if c.lib, err = s.DB.Library(ctx); err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	if c.gym, err = s.DB.GymProfile(ctx); err != nil {
		return nil, fmt.Errorf("gym profile: %w", err)
	}
	raw := s.Profile
	if raw == nil {
		if raw, err = s.DB.Person(ctx, personID); err != nil {
			return nil, err
		}
	}
	if c.person, err = Person(raw, targetWeek); err != nil {
		return nil, err
	}
	if c.sections, err = personSections(raw, targetWeek); err != nil {
		return nil, err
	}
	if c.excluded, err = ExcludedMovements(raw); err != nil {
		return nil, err
	}
	if c.secondDayLight, err = SecondDayLight(raw, c.lib.ByID()); err != nil {
		return nil, err
	}
	var p struct {
		Schedule struct {
			Split         []string `json:"split"`
			DaysPerWeek   int      `json:"daysPerWeek"`
			SessionBudget struct {
				Weekday  struct{ Exercises int } `json:"weekday"`
				Saturday struct{ Exercises int } `json:"saturday"`
			} `json:"sessionBudget"`
		} `json:"schedule"`
		Deferred struct {
			PatternIDs []string `json:"patternIds"`
		} `json:"deferredInPractice"`
		OpenIssues []openIssue `json:"openIssues"`
		Holds      []hold      `json:"holds"`
		Body       struct {
			WeightKg float64 `json:"weightKg"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("person: %w", err)
	}
	c.split = []string{""}
	for d := 1; d <= p.Schedule.DaysPerWeek && d <= len(p.Schedule.Split); d++ {
		c.split = append(c.split, strings.ToLower(p.Schedule.Split[d-1]))
	}
	c.budget = map[int]int{}
	for d := 1; d < len(c.split); d++ {
		n := p.Schedule.SessionBudget.Weekday.Exercises
		// The last training day of the week is the long one.
		if d == len(c.split)-1 {
			n = p.Schedule.SessionBudget.Saturday.Exercises
		}
		if n > 0 {
			c.budget[d] = n
		}
	}
	c.neverFirst = map[string]bool{}
	for _, id := range p.Deferred.PatternIDs {
		c.neverFirst[id] = true
	}
	c.issues = p.OpenIssues
	c.holds = p.Holds
	// Only the assist stack needs it: its number is a counterweight, so the real
	// load is bodyweight minus the pin. A single figure in the profile rather
	// than a per-week log, so it can go stale.
	c.bodyweight = p.Body.WeightKg

	c.hist = map[string][]store.Digest{}
	if targetWeek != 1 {
		// History reads an upper bound of 0 or less as "no bound", which is what
		// an unknown week wants.
		if c.hist, err = s.DB.History(ctx, HistoryCap, targetWeek-1); err != nil {
			return nil, fmt.Errorf("history: %w", err)
		}
	}
	if c.plans, _, err = s.DB.Weeks(ctx); err != nil {
		return nil, fmt.Errorf("weeks: %w", err)
	}
	return c, nil
}

func (c *Context) Target() int { return c.target }

// Label is what a day is called: its day type, capitalised.
func (c *Context) Label(day int) string {
	if day <= 0 || day >= len(c.split) || c.split[day] == "" {
		return fmt.Sprintf("Day %d", day)
	}
	t := c.split[day]
	return strings.ToUpper(t[:1]) + t[1:]
}

// filter keeps the movements whose muscle group is in keep, their ladders, and
// their history. A movement outside the day type keeps no history line, pain or
// not: its note cannot change a day that cannot prescribe it, and the validator
// reads the whole store, not this. nil keeps all.
func (c *Context) filter(keep []string) (model.Library, model.GymProfile, map[string][]store.Digest, map[string]bool) {
	if keep == nil {
		return c.lib, c.gym, c.hist, nil
	}
	want := map[string]bool{}
	for _, m := range keep {
		want[m] = true
	}
	lib := model.Library{Version: c.lib.Version}
	ids := map[string]bool{}
	for _, p := range c.lib.Patterns {
		if want[p.Muscle] {
			lib.Patterns = append(lib.Patterns, p)
			ids[p.ID] = true
		}
	}
	gym := model.GymProfile{ID: c.gym.ID, Name: c.gym.Name, Implements: map[string]model.Implement{}, Movements: map[string][]string{}}
	for id := range ids {
		gym.Movements[id] = c.gym.Movements[id]
		for _, im := range c.gym.Movements[id] {
			gym.Implements[im] = c.gym.Implements[im]
		}
	}
	hist := map[string][]store.Digest{}
	for id, rows := range c.hist {
		if ids[id] {
			hist[id] = rows
		}
	}
	return lib, gym, hist, ids
}

// outForPain is the OUT FOR PAIN list for a request: candidates this request
// can prescribe, which ids limits; nil means every movement.
func (c *Context) outForPain(hist map[string][]store.Digest, ids map[string]bool) []Parked {
	candidates := hist
	if ids != nil {
		candidates = map[string][]store.Digest{}
		for id, rows := range hist {
			if ids[id] {
				candidates[id] = rows
			}
		}
	}
	return OutForPain(candidates, c.plans, c.target)
}

// constraintText is the resolved form of every live constraint, narrowed to the
// movements this request could actually prescribe.
//
// It sits in the day's facts and not in the person block for the same reason
// the library does: a push day has no use for the movements a knee issue rules
// out on leg day. Filtered, it costs a line or two.
//
// The list is the point. An entry's handling says "deep loaded knee flexion",
// and a reader asked to resolve that itself resolves it wrongly. Naming the
// movements makes it a fact rather than a judgement -- and the validator checks
// the same resolved list, so the model cannot be marked wrong for a reading
// nobody gave it.
func (c *Context) constraintText(ids map[string]bool) string {
	var lines []string
	for _, cs := range c.Constraints() {
		if !cs.InForce(c.target) {
			continue
		}
		verb := map[string]string{
			validate.LevelHold:  "do not go above what HISTORY shows for",
			validate.LevelLight: "prescribe LIGHTER than history shows for",
			validate.LevelBlock: "do not prescribe at all",
		}[cs.Level]
		if verb == "" {
			continue
		}
		if cs.All {
			lines = append(lines, fmt.Sprintf("- %s: %s any movement.", cs.ID, verb))
			continue
		}
		var named []string
		for id := range cs.Movements {
			if ids == nil || ids[id] {
				named = append(named, id)
			}
		}
		if len(named) == 0 {
			continue
		}
		sort.Strings(named)
		lines = append(lines, fmt.Sprintf("- %s: %s %s.", cs.ID, verb, strings.Join(named, ", ")))
	}
	if len(lines) == 0 {
		return ""
	}
	return "CONSTRAINTS — already resolved to movements; do not re-interpret them.\n" +
		strings.Join(lines, "\n") + "\n"
}

// WeekSoFar is the week's other days as the planner should read them: every day
// in the plan or the log, by day number. A trained day is the day as done,
// planned work and off-plan work alike, and skipped work left out, so work not
// done neither caps nor steers a later day; any other day is its plan day.
func (c *Context) WeekSoFar(plan []model.PlanDay, log *model.Log) []model.PlanDay {
	c.trained = map[int]bool{}
	byDay := map[int]model.PlanDay{}
	for _, d := range plan {
		byDay[d.DayNumber] = d
	}
	if log != nil {
		for _, d := range log.Days {
			if d.Trained() {
				c.trained[d.DayNumber] = true
				byDay[d.DayNumber] = c.asDone(d)
			}
		}
	}
	out := make([]model.PlanDay, 0, len(byDay))
	for _, d := range byDay {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DayNumber < out[j].DayNumber })
	return out
}

// Trained is whether the last WeekSoFar read day n from the log.
func (c *Context) Trained(day int) bool { return c.trained[day] }

// asDone is a trained log day as a plan day: what was done, one exercise per
// entry that has sets or was done without them.
func (c *Context) asDone(d model.LogDay) model.PlanDay {
	pd := model.PlanDay{DayNumber: d.DayNumber, Label: c.Label(d.DayNumber)}
	for _, e := range d.Exercises {
		x := model.PlanExercise{PatternID: e.PatternID, Implement: e.Implement}
		if len(e.SetsLogged) > 0 {
			x.TargetSets = len(e.SetsLogged)
			lo, hi := e.SetsLogged[0].Reps, e.SetsLogged[0].Reps
			for _, s := range e.SetsLogged {
				lo, hi = min(lo, s.Reps), max(hi, s.Reps)
				// The heaviest load is the largest number, or the smallest
				// where the number is the assist.
				if s.WeightKg != nil && (x.TargetWeightKg == nil ||
					(!c.inverted(x) && *s.WeightKg > *x.TargetWeightKg) ||
					(c.inverted(x) && *s.WeightKg < *x.TargetWeightKg)) {
					w := *s.WeightKg
					x.TargetWeightKg = &w
				}
			}
			x.TargetReps = strconv.Itoa(lo)
			if lo != hi {
				x.TargetReps += "-" + strconv.Itoa(hi)
			}
		} else if !e.CompletedWithoutSets {
			continue
		}
		pd.Exercises = append(pd.Exercises, x)
	}
	return pd
}

// weekInfo is weekState's facts before they are words: the same-type days, the
// movements every other day uses, and the loads the earlier days fix. v1 renders
// it as lines in weekState; v2 as its own header and in each movement's line.
type weekInfo struct {
	// Same is one entry per decided day of this day's type, by day number.
	Same []sameDay
	// Others is the movements the days of other types use, sorted.
	Others []string
	// Fixed is the loads earlier days fix for candidates of this day.
	Fixed []fixedLoad
	// Decided is whether any other day is decided at all.
	Decided bool
}

type sameDay struct {
	Trained bool
	Day     int
	// Parts is the day's movements, as the line writes them.
	Parts []string
}

// fixedLoad is a load an earlier day of the week fixed for a candidate of this
// day. The week's loads do not rise, so it is a ceiling (a floor of assist on an
// assist stack).
type fixedLoad struct {
	ID       string
	Kg       float64
	Inverted bool
	Day      int
	// Implement is the ladder the earlier day's slot is on; "" where it names
	// none and the movement has several.
	Implement string
}

// weekState is what a request needs from the days already decided this week:
// any day of the same type, one line each, so this one is a variation and not a
// copy; the movements every other day uses, for the week's count of new ones;
// and the loads those days fix for this one. A trained day is read from its
// log, and is worded as trained.
//
// The limits are the same arithmetic the mid-week-rise check does, stated: the
// model left to work the limit out of raw decided days gets refused for it, and
// each refusal costs a turn. Only candidates of this day are listed, from
// earlier days, first prescription wins, as the check reads it.
func (c *Context) weekState(day int, ids map[string]bool, decided []model.PlanDay) string {
	w := c.weekInfo(day, ids, decided)
	if !w.Decided {
		return "No other day of this week is decided yet.\n"
	}
	var b strings.Builder
	for _, s := range w.Same {
		state := "Already decided"
		if s.Trained {
			state = "Trained"
		}
		fmt.Fprintf(&b, "%s, same day type, day %d: %s\n", state, s.Day, strings.Join(s.Parts, " | "))
	}
	// Stated, not left to the variety warning: a day of the same type is
	// otherwise copied, and the refusal costs a repair turn.
	if len(w.Same) > 0 {
		b.WriteString("This day may not copy it: swap one or two accessory movements (a load may not rise to make it differ).\n")
	}
	if len(w.Others) > 0 {
		fmt.Fprintf(&b, "Other days this week use: %s\n", strings.Join(w.Others, ", "))
	}
	var limits []string
	for _, f := range w.Fixed {
		if f.Inverted {
			limits = append(limits, fmt.Sprintf("%s assist at least %s", f.ID, trimFloat(f.Kg)))
		} else {
			limits = append(limits, fmt.Sprintf("%s at most %s", f.ID, trimFloat(f.Kg)))
		}
	}
	if len(limits) > 0 {
		fmt.Fprintf(&b, "Loads fixed by earlier days (a load does not rise inside a week): %s\n", strings.Join(limits, ", "))
	}
	return b.String()
}

func (c *Context) weekInfo(day int, ids map[string]bool, decided []model.PlanDay) weekInfo {
	var w weekInfo
	if len(decided) == 0 {
		return w
	}
	w.Decided = true
	ds := append([]model.PlanDay(nil), decided...)
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].DayNumber < ds[j].DayNumber })
	others := map[string]bool{}
	for _, d := range ds {
		if d.DayNumber > 0 && d.DayNumber < len(c.split) && c.split[d.DayNumber] == c.split[day] {
			parts := make([]string, len(d.Exercises))
			for i, e := range d.Exercises {
				parts[i] = e.PatternID
				if e.TargetSets == 0 {
					continue
				}
				parts[i] += fmt.Sprintf(" %dx%s", e.TargetSets, e.TargetReps)
				if e.TargetWeightKg != nil {
					parts[i] += " " + trimFloat(*e.TargetWeightKg)
					if e.Implement != "" {
						parts[i] += "@" + e.Implement
					}
				}
			}
			w.Same = append(w.Same, sameDay{Trained: c.trained[d.DayNumber], Day: d.DayNumber, Parts: parts})
			continue
		}
		for _, e := range d.Exercises {
			others[e.PatternID] = true
		}
	}
	for id := range others {
		w.Others = append(w.Others, id)
	}
	sort.Strings(w.Others)
	seen := map[string]bool{}
	for _, d := range ds {
		if d.DayNumber >= day {
			continue
		}
		for _, e := range d.Exercises {
			if seen[e.PatternID] || e.TargetWeightKg == nil || (ids != nil && !ids[e.PatternID]) {
				continue
			}
			seen[e.PatternID] = true
			w.Fixed = append(w.Fixed, fixedLoad{ID: e.PatternID, Kg: *e.TargetWeightKg, Inverted: c.inverted(e), Day: d.DayNumber, Implement: c.slotImplement(e)})
		}
	}
	return w
}

// slotImplement is the implement a slot's number is on: the one it names, or
// the only one its movement has, else "".
func (c *Context) slotImplement(e model.PlanExercise) string {
	if e.Implement != "" {
		return e.Implement
	}
	if names := c.gym.Movements[e.PatternID]; len(names) == 1 {
		return names[0]
	}
	return ""
}

// inverted is whether a slot's number runs backwards.
func (c *Context) inverted(e model.PlanExercise) bool {
	return c.gym.Implements[c.slotImplement(e)].Inverted
}

// Facts is what internal/validate checks this week's days against, from the same
// store read as the requests, so the agent and cmd/validate cannot judge a week
// by two different sets of facts. Rule 4's ceilings are as of the target week:
// for a movement an open issue was observed on, the load last carried before it.
// `observedOn` and nothing wider -- it is explicitly not a risk list.
func (c *Context) Facts() validate.Facts {
	f := validate.Facts{
		Movements:          map[string]bool{},
		MovementImplements: c.gym.Movements,
		Implements:         c.gym.Implements,
		Excluded:           c.excluded,
		NeverFirst:         c.neverFirst,
		HeldAt:             map[string]validate.Hold{},
		ExercisesPerDay:    c.budget,
		Days:               len(c.split) - 1,
		Ease:               c.Ease(),
	}
	for _, p := range c.lib.Patterns {
		f.Movements[p.ID] = true
	}
	for _, is := range c.issues {
		for _, id := range is.ObservedOn {
			if rows := c.hist[id]; len(rows) > 0 && rows[len(rows)-1].CarriedLoadKg != nil {
				f.HeldAt[id] = validate.Hold{LoadKg: *rows[len(rows)-1].CarriedLoadKg, SinceWeek: is.Week}
			}
		}
	}
	f.Constraints = c.Constraints()
	f.LastCarried = c.lastCarried()
	// Out for pain a week or more: it may come back at its last load without pain.
	for _, p := range c.outForPain(c.hist, nil) {
		if lc, ok := f.LastCarried[p.MovementID]; ok && p.WeeksAway >= 1 && p.PainFreeKg > 0 {
			lc.ReturnKg = p.PainFreeKg
			f.LastCarried[p.MovementID] = lc
		}
	}
	f.LastSets = c.lastSets()
	f.MaxSteps = MaxSteps
	f.BodyweightKg = c.bodyweight
	f.Anchors = c.anchors()
	f.Trained = map[string]bool{}
	for id, rows := range c.hist {
		if len(rows) > 0 {
			f.Trained[id] = true
		}
	}
	return f
}

// Constraints resolves what the user asked for and what open issues impose into
// sets of movement ids, so validate never has to resolve a label and the model
// is never asked to.
//
// An issue with no `loadPatterns` contributes nothing here and is still covered
// by HeldAt: adding labels to an entry sharpens it, and leaving them off leaves
// it exactly where it was. That is what lets the labels arrive one issue at a
// time.
func (c *Context) Constraints() []validate.Constraint {
	byPattern := map[string][]string{}
	for _, p := range c.lib.Patterns {
		for _, lp := range p.LoadPatterns {
			byPattern[lp] = append(byPattern[lp], p.ID)
		}
	}
	resolve := func(patterns, movements []string) map[string]bool {
		out := map[string]bool{}
		for _, lp := range patterns {
			for _, id := range byPattern[lp] {
				out[id] = true
			}
		}
		for _, id := range movements {
			out[id] = true
		}
		return out
	}

	var out []validate.Constraint
	for _, h := range c.holds {
		lv := strings.ToLower(strings.TrimSpace(h.Level))
		if lv == "" || h.Week <= 0 {
			continue
		}
		// A hold is for the plan week it was said for, and ends with it.
		cs := validate.Constraint{ID: h.ID, Level: lv, FromWeek: h.Week, ToWeek: h.Week}
		if strings.EqualFold(h.Scope, "everything") {
			cs.All = true
		} else {
			cs.Movements = resolve(h.LoadPatterns, h.Movements)
			if len(cs.Movements) == 0 {
				continue
			}
		}
		out = append(out, cs)
	}
	for _, is := range c.issues {
		lv := strings.ToLower(strings.TrimSpace(is.Level))
		if lv == "" || len(is.LoadPatterns) == 0 {
			continue
		}
		ms := resolve(is.LoadPatterns, nil)
		if len(ms) == 0 {
			continue
		}
		out = append(out, validate.Constraint{
			ID: is.ID, Level: lv, Movements: ms, FromWeek: issueFrom(is.Week, is.FromWeek),
		})
	}
	return out
}

// lastCarried is the load each movement was last logged at before the target
// week. It is the number a lighter load must come in under, and what a hold
// holds at (HoldKg, which looks one week further back). Read from the same
// history the prompt carries, so the model and the check are looking at the
// same figure.
func (c *Context) lastCarried() map[string]validate.Carried {
	out := map[string]validate.Carried{}
	for id, rows := range c.hist {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].CarriedLoadKg != nil {
				held := c.holdKg(id, rows[:i+1])
				c := validate.Carried{
					LoadKg:     *rows[i].CarriedLoadKg,
					TopKg:      *rows[i].CarriedLoadKg,
					Pain:       rows[i].PainFlag,
					Outgrown:   rows[i].ImplementOutgrown,
					Incomplete: rows[i].Incomplete,
				}
				if t := rows[i].TopLoadKg; t != nil && *t > c.TopKg {
					c.TopKg = *t
				}
				if rows[i].Difficulty != nil {
					c.Difficulty = *rows[i].Difficulty
				}
				if i > 0 {
					p := rows[i-1]
					diff := ""
					if p.Difficulty != nil {
						diff = *p.Difficulty
					}
					c.PrevUnderperformed = validate.Underperformed(p.PainFlag, p.Incomplete, diff)
				}
				// Usually null, because the app does not send it. An unknown
				// ladder means the comparison is skipped, not assumed.
				if rows[i].Implement != nil {
					c.Implement = *rows[i].Implement
				}
				for _, r := range rows[i].Reps {
					if r > 0 && (c.FewestReps == 0 || r < c.FewestReps) {
						c.FewestReps = r
					}
				}
				c.HoldKg = held
				c.Earned = earned(rows)
				c.Reps = rows[i].Reps
				if rows[i].PrescribedReps != nil {
					c.RepTop, _ = validate.RepTop(*rows[i].PrescribedReps)
				}
				out[id] = c
				break
			}
		}
	}
	return out
}

// lastSets is the sets that carry over, by day number and movement: see
// carriedSets.
func (c *Context) lastSets() map[int]map[string]int {
	out := map[int]map[string]int{}
	for day := 1; day < len(c.split); day++ {
		if sets := c.carriedSets(day); len(sets) > 0 {
			out[day] = sets
		}
	}
	return out
}

// holdKg is the heaviest load of the last two weeks that carry one, the older
// counted only when the latest was lifted lighter than its plan asked and on the
// same implement as the older, with rows ending at the latest. One session
// lifted under its prescription, an illness or a bad day, is not the load a
// hold falls back to: it takes two in a row to move it. A load the plan itself
// lowered is a floor and stays the ceiling. Heaviest follows the ladder, so on
// an assist stack it is the smallest number.
func (c *Context) holdKg(id string, rows []store.Digest) float64 {
	implement := func(r store.Digest) string {
		if r.Implement != nil {
			return *r.Implement
		}
		return ""
	}
	last := rows[len(rows)-1]
	held := *last.CarriedLoadKg
	name := implement(last)
	if ns := c.gym.Movements[id]; name == "" && len(ns) == 1 {
		name = ns[0]
	}
	heavier := func(a, b float64) bool {
		if c.gym.Implements[name].Inverted {
			return a < b
		}
		return a > b
	}
	if last.PrescribedWeightKg == nil || !heavier(*last.PrescribedWeightKg, held) {
		return held
	}
	for i := len(rows) - 2; i >= 0; i-- {
		r := rows[i]
		if r.CarriedLoadKg == nil {
			continue
		}
		if !r.ImplementOutgrown && implement(r) == implement(last) && heavier(*r.CarriedLoadKg, held) {
			held = *r.CarriedLoadKg
		}
		break
	}
	return held
}

// MaxSteps is the most rungs a load may climb in one week, on its implement's
// ladder. It matches rule 1 of RULES_OF_CREATION.md, and the two are meant to be
// read together: the rules tell the model, this tells the repair loop.
const MaxSteps = 1

// FirstWeek is whether nothing has been trained before the target week: no
// movement has a history row.
func (c *Context) FirstWeek() bool {
	for _, rows := range c.hist {
		if len(rows) > 0 {
			return false
		}
	}
	return true
}

// Phase is the kind of week being planned: "build" or "ease". The target
// week's own stored plan decides, since its first day recorded what the week
// is. Failing that, the phase the caller set. Failing that, a first week is
// "ease" (the skill's Week 1) and any other "build": a lighter week is chosen
// when a week starts and does not carry on into the next.
func (c *Context) Phase() string {
	if p := c.plans[c.target].Phase; p != "" {
		return p
	}
	if c.phase != "" {
		return c.phase
	}
	if c.FirstWeek() {
		return "ease"
	}
	return "build"
}

// SetPhase is the phase the caller was asked for. Call it before Facts or
// DayContext, which read it.
func (c *Context) SetPhase(p string) { c.phase = p }

func (c *Context) Ease() bool { return c.Phase() == "ease" }

// Rest is how long to rest between sets of a movement: what the latest stored
// plan that prescribed it said, and otherwise the usual rest for its muscle
// group.
func (c *Context) Rest(patternID string) int {
	best, rest := 0, -1
	for w, p := range c.plans {
		if w >= c.target || w <= best {
			continue
		}
		for _, d := range p.Days {
			for _, e := range d.Exercises {
				if e.PatternID == patternID {
					best, rest = w, e.RestSeconds
				}
			}
		}
	}
	if rest >= 0 {
		return rest
	}
	return restByMuscle[c.lib.ByID()[patternID].Muscle]
}

// restByMuscle is the usual rest per muscle group in the stored weeks, except
// legs, whose most common value (45s) belongs to the abduction and calf machines
// and is too short for a new compound.
var restByMuscle = map[string]int{
	"arms": 60, "shoulders": 60, "core": 60, "forearms": 60,
	"back": 90, "chest": 90, "legs": 90, "cardio": 0,
}
