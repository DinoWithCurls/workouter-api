package prompt

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// DayMuscles is the muscle groups each day type trains, read off his real weeks
// 3-6 on 2026-09-15: push days trained chest, shoulders and arms; pull days
// back, arms and shoulders; leg days legs, core and cardio. forearms appear in
// no real week and go with pull. A day type not listed is not filtered: the
// whole library goes to it.
//
// This is what makes a pair request fit. A push pair needs only push movements,
// their ladders and their history, which takes ~1,300-1,600 tokens off the
// prompt -- the room the week request never had for its reasoning.
var DayMuscles = map[string][]string{
	"push": {"chest", "shoulders", "arms"},
	"pull": {"back", "arms", "shoulders", "forearms"},
	"legs": {"legs", "core", "cardio"},
}

// Context is what the builder reads from the store for one target week. It is
// read once, and every request for that week is assembled from it -- the pairs
// that became the unit on 2026-09-15, or the whole week they replaced -- so two
// requests for the same week cannot be built from two different reads. The
// validator's facts come from the same read for the same reason.
type Context struct {
	target     int
	rules      string
	notesRules string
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
	// db serves what a tool fetches beyond the first read: deeper history.
	db *store.DB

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
	ObservedOn   []string `json:"observedOn"`
	LoadPatterns []string `json:"loadPatterns"`
	Level        string   `json:"level"`
}

// hold is something he asked for, as opposed to something an injury imposes.
// `scope` is "everything" or "patterns"; `level` is his word and the code never
// escalates it -- see validate.Constraint.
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
	c := &Context{target: targetWeek, rules: strings.TrimSpace(string(s.Rules)), notesRules: strings.TrimSpace(string(s.NotesRules)), db: s.DB}
	var err error
	if c.lib, err = s.DB.Library(ctx); err != nil {
		return nil, fmt.Errorf("library: %w", err)
	}
	if c.gym, err = s.DB.GymProfile(ctx); err != nil {
		return nil, fmt.Errorf("gym profile: %w", err)
	}
	raw, err := s.DB.Person(ctx, personID)
	if err != nil {
		return nil, err
	}
	if c.person, err = Person(raw, targetWeek); err != nil {
		return nil, err
	}
	if c.excluded, err = ExcludedMovements(raw); err != nil {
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
		// Saturday is the last training day of the six and is the long one.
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
	// load is bodyweight minus the pin. A single figure in the profile, because
	// `bodyweight_log` was deferred until the app calls setWeekMeta even once,
	// and it never has -- so this drifts as he does, and nothing will notice.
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

// Target is the week being decided.
func (c *Context) Target() int { return c.target }

// Pairs is the unit of a generation request since 2026-09-15: the days of one
// type, decided together, in the order the types first appear -- push 1+4, pull
// 2+5, legs 3+6 on his split. Measured that day: the whole week in one request
// finished 0 of 3 times; pairs finished 6 of 6, at half the tokens of single
// days, and "day 4 is a variation on day 1" is decided inside one request.
func (c *Context) Pairs() [][]int {
	var order []string
	byType := map[string][]int{}
	for d := 1; d < len(c.split); d++ {
		t := c.split[d]
		if _, ok := byType[t]; !ok {
			order = append(order, t)
		}
		byType[t] = append(byType[t], d)
	}
	out := make([][]int, 0, len(order))
	for _, t := range order {
		out = append(out, byType[t])
	}
	return out
}

// Label is what a day is called: its day type, capitalised.
func (c *Context) Label(day int) string {
	if day <= 0 || day >= len(c.split) || c.split[day] == "" {
		return fmt.Sprintf("Day %d", day)
	}
	t := c.split[day]
	return strings.ToUpper(t[:1]) + t[1:]
}

// Pair assembles the request for days of one type. decided is the days of this
// week already decided, which the request carries so the rest of the week is
// not decided blind.
// WorstCase stands in for the days the other pairs will have decided by the
// time this pair is asked: the latest stored week's days outside `days`. The
// task block lists what other days use, so a pair measured with nothing decided
// is measured small. On 2026-09-16 `budget` passed days 3/6 at 425 tokens and
// the real request, last in the week, was refused at 504 after two pairs had
// already been paid for.
func (c *Context) WorstCase(days []int) []model.PlanDay {
	best := 0
	for w := range c.plans {
		if w < c.target && w > best {
			best = w
		}
	}
	in := map[int]bool{}
	for _, d := range days {
		in[d] = true
	}
	var out []model.PlanDay
	for _, d := range c.plans[best].Days {
		if !in[d.DayNumber] {
			out = append(out, d)
		}
	}
	return out
}

// Preflight builds every pair at its worst case and returns the first budget
// failure, so a week that cannot finish is refused before anything is spent.
func (c *Context) Preflight() error {
	for _, days := range c.Pairs() {
		if _, err := c.Pair(days, c.WorstCase(days)); err != nil {
			return fmt.Errorf("days %v, measured with the other days decided: %w", days, err)
		}
	}
	return nil
}

func (c *Context) Pair(days []int, decided []model.PlanDay) (Request, error) {
	if len(days) == 0 {
		return Request{}, fmt.Errorf("pair: no days")
	}
	for _, d := range days {
		if d <= 0 || d >= len(c.split) {
			return Request{}, fmt.Errorf("pair: day %d is not in the schedule", d)
		}
		if c.split[d] != c.split[days[0]] {
			return Request{}, fmt.Errorf("pair: days %v are not all %s days", days, c.split[days[0]])
		}
	}
	lib, gym, hist, ids := c.filter(DayMuscles[c.split[days[0]]])
	req := c.request(lib, gym, hist, c.pairTask(days, decided, c.outForPain(hist, ids), ids))
	return req, req.Check()
}

// Whole is the whole week in one request. It was the unit until 2026-09-15 and
// is kept so cmd/budget can show why it stopped being one.
func (c *Context) Whole() (Request, error) {
	task := Task(c.target)
	if out := OutForPainText(c.outForPain(c.hist, nil)); out != "" {
		task += "\n" + strings.TrimSpace(out)
	}
	req := c.request(c.lib, c.gym, c.hist, task)
	return req, req.Check()
}

// filter keeps the movements whose muscle group is in keep, their ladders, and
// their history. History lines that mention pain are kept whatever movement they
// are on: an issue is scoped to a body part, not to a day type. nil keeps all.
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
		pain := false
		for _, r := range rows {
			pain = pain || r.PainFlag
		}
		if ids[id] || pain {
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

// request assembles the blocks.
func (c *Context) request(lib model.Library, gym model.GymProfile, hist map[string][]store.Digest, task string) Request {
	return Request{Blocks: []Block{
		{Name: "rules", Text: c.rules},
		{Name: "person", Text: strings.TrimSpace(c.person)},
		{Name: "library", Text: strings.TrimSpace(ProjectLibrary(lib, gym, c.excluded))},
		{Name: "ladders", Text: strings.TrimSpace(Ladders(gym))},
		{Name: "history", Text: strings.TrimSpace(History(hist, c.lib.ByID(), c.gym.Movements))},
		{Name: "task", Text: task},
	}}
}

const slotShape = `"exercises":[{"patternId":"<id from MOVEMENTS>","targetSets":<n>,"targetReps":"<n or low-high>","targetWeightKg":<rung or null>,"implement":"<one of that movement's implements>"}]`

const taskTail = `Every slot carries all five fields. targetReps is one target for every set
-- "10" or "8-10" -- never a number per set. targetWeightKg is null only where the
movement has no ladder above. Emit it compact -- no line breaks, no spaces
between tokens. Decisions only: no notes, no coachNotes, no prose. A second
pass writes those and it must not be able to change a number.`

// pairTask is agent 1's brief for days of one type.
//
// "targetReps is one target for every set" is spelled out because the history
// shows logged reps as 10/9/8, and the first weeks of 2026-09-15 copied that shape
// into targets as "10-9-8", which the app would prefill as 8 on every set.
//
// The OUT FOR PAIN list sits here, in the task, and not at the end of the history
// block where it started: in the first two generated weeks of 2026-09-15 the model
// brought back nothing on it, with lying_triceps_extension due back and no open
// issue anywhere near a wrist.
func (c *Context) pairTask(days []int, decided []model.PlanDay, parked []Parked, ids map[string]bool) string {
	var b strings.Builder
	b.WriteString("TASK\n")
	label := c.Label(days[0])
	if len(days) == 1 {
		fmt.Fprintf(&b, "Decide day %d of week %d: %s, %d exercises.\n", days[0], c.target, label, c.budget[days[0]])
	} else {
		parts := make([]string, len(days))
		for i, d := range days {
			parts[i] = fmt.Sprintf("day %d has %d exercises", d, c.budget[d])
		}
		nums := make([]string, len(days))
		for i, d := range days {
			nums[i] = fmt.Sprint(d)
		}
		fmt.Fprintf(&b, "Decide days %s of week %d, all %s: %s. Each later day is a variation on the earlier one, not a copy.\n",
			strings.Join(nums, " and "), c.target, label, strings.Join(parts, ", "))
	}
	b.WriteString(weekState(c.split, days, decided))
	b.WriteString(c.constraintText(ids))
	b.WriteString(OutForPainText(parked))
	b.WriteString("Reply with one JSON object and nothing else. Its shape, where every <...> is yours to fill:\n")
	shapes := make([]string, len(days))
	for i, d := range days {
		shapes[i] = fmt.Sprintf(`{"dayNumber":%d,"label":"%s",%s}`, d, c.Label(d), slotShape)
	}
	fmt.Fprintf(&b, `{"days":[%s]}`+"\n", strings.Join(shapes, ","))
	b.WriteString(taskTail)
	return b.String()
}

// constraintText is the resolved form of every live constraint, narrowed to the
// movements this request could actually prescribe.
//
// It sits in the task and not in the person block for the same reason the
// library does: a push request has no use for the fourteen movements a knee
// issue rules out on leg day, and the person block is at 722 of its 800 tokens
// with no room to carry them. Filtered, it costs a line or two.
//
// The list is the point. The knee entry's handling has always said "deep loaded
// knee flexion", and six weeks of plans show that a reader asked to resolve that
// itself resolves it wrongly. Naming the movements makes it a fact rather than a
// judgement -- and the validator checks the same resolved list, so the model
// cannot be marked wrong for a reading nobody gave it.
func (c *Context) constraintText(ids map[string]bool) string {
	var lines []string
	for _, cs := range c.Constraints() {
		if c.target > 0 && cs.FromWeek > c.target {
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

// weekState is what a request needs from the days already decided this week:
// any day of the same type in full, so this one is a variation and not a copy,
// and the movements every other day uses, for the week's count of new ones.
func weekState(split []string, days []int, decided []model.PlanDay) string {
	if len(decided) == 0 {
		return "No other day of this week is decided yet.\n"
	}
	var same []model.PlanDay
	others := map[string]bool{}
	for _, d := range decided {
		if d.DayNumber > 0 && d.DayNumber < len(split) && split[d.DayNumber] == split[days[0]] {
			same = append(same, d)
			continue
		}
		for _, e := range d.Exercises {
			others[e.PatternID] = true
		}
	}
	var b strings.Builder
	if len(same) > 0 {
		js, _ := json.Marshal(same)
		fmt.Fprintf(&b, "Already decided, same day type: %s\n", js)
	}
	if len(others) > 0 {
		ids := make([]string, 0, len(others))
		for id := range others {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		fmt.Fprintf(&b, "Other days this week use: %s\n", strings.Join(ids, ", "))
	}
	return b.String()
}

// Facts is what internal/validate checks this week's days against, from the same
// store read as the requests, so the generator and cmd/validate cannot judge a
// week by two different sets of facts. Rule 4's ceilings are as of the target
// week: for a movement he reported an open issue on, the load last carried before
// it. `observedOn` and nothing wider -- it is explicitly not a risk list.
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
	f.MaxSteps = MaxSteps
	f.BodyweightKg = c.bodyweight
	f.Anchors = c.anchors()
	return f
}

// Constraints resolves what he asked for and what his open issues impose into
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
		if lv == "" {
			continue
		}
		// A hold applies from the week he set it, inclusive: he said it about
		// this week.
		cs := validate.Constraint{ID: h.ID, Level: lv, FromWeek: h.Week}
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
		// An issue applies from the week AFTER it was reported: the plan for the
		// week it was reported in was written before the pain existed.
		out = append(out, validate.Constraint{
			ID: is.ID, Level: lv, Movements: ms, FromWeek: is.Week + 1,
		})
	}
	return out
}

// lastCarried is the load each movement was last logged at before the target
// week. It is the number a hold holds at and the one a lighter load must come in
// under. Read from the same history the prompt carries, so the model and the
// check are looking at the same figure.
func (c *Context) lastCarried() map[string]validate.Carried {
	out := map[string]validate.Carried{}
	for id, rows := range c.hist {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].CarriedLoadKg != nil {
				c := validate.Carried{
					LoadKg:   *rows[i].CarriedLoadKg,
					TopKg:    *rows[i].CarriedLoadKg,
					Pain:     rows[i].PainFlag,
					Outgrown: rows[i].ImplementOutgrown,
				}
				if t := rows[i].TopLoadKg; t != nil && *t > c.TopKg {
					c.TopKg = *t
				}
				if rows[i].Difficulty != nil {
					c.Difficulty = *rows[i].Difficulty
				}
				// Null on 99 of 122 rows: the app has never sent it. An unknown
				// ladder means the comparison is skipped, not assumed.
				if rows[i].Implement != nil {
					c.Implement = *rows[i].Implement
				}
				out[id] = c
				break
			}
		}
	}
	return out
}

// MaxSteps is the most rungs a load may climb in one week, on its implement's
// ladder. It matches rule 1 of RULES_OF_CREATION.md, and the two are meant to be
// read together: the rules tell the model, this tells the repair loop.
const MaxSteps = 1

// Returning is the movements OUT FOR PAIN lists for the target week that have
// actually been away -- at least one week with no plan prescribing them. The
// renderer and agent 2's facts say "back after time out" from it.
//
// A movement whose pain was logged LAST week has not been out: it is simply
// next up. On 2026-09-28 both notes writers told him the incline press and
// leg press were "back after time out" in week 6, the week straight after the
// pain, because this counted a zero-week absence as one.
func (c *Context) Returning() map[string]bool {
	out := map[string]bool{}
	for _, p := range OutForPain(c.hist, c.plans, c.target) {
		if p.WeeksAway >= 1 {
			out[p.MovementID] = true
		}
	}
	return out
}

// Phase is the phase of the latest stored plan before the target week, which a
// generated week carries on until something decides a phase change.
func (c *Context) Phase() string {
	best, phase := 0, "build"
	for w, p := range c.plans {
		if w < c.target && w > best && p.Phase != "" {
			best, phase = w, p.Phase
		}
	}
	return phase
}

// Rest is how long to rest between sets of a movement: what his latest stored
// plan that prescribed it said, and otherwise what his real weeks 3-6 used for
// that muscle group.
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

// restByMuscle is the rest his weeks 3-6 gave each muscle group most often,
// except legs, whose most common value (45s) belongs to the abduction and calf
// machines and is too short for a new compound.
var restByMuscle = map[string]int{
	"arms": 60, "shoulders": 60, "core": 60, "forearms": 60,
	"back": 90, "chest": 90, "legs": 90, "cardio": 0,
}
