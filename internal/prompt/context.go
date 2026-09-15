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
	lib        model.Library
	gym        model.GymProfile
	person     string
	excluded   map[string]bool
	neverFirst map[string]bool
	issues     []openIssue
	hist       map[string][]store.Digest
	plans      map[int]model.Plan

	// split is the day type by day number; split[0] is unused.
	split []string
	// budget is the session budget in exercises, by day number.
	budget map[int]int
}

type openIssue struct {
	Week       int      `json:"week"`
	ObservedOn []string `json:"observedOn"`
}

// Load reads the week. targetWeek 0 means the week is not known, and the latest
// history is used; targetWeek 1 has no history before it.
func (s Source) Load(ctx context.Context, personID string, targetWeek int) (*Context, error) {
	c := &Context{target: targetWeek, rules: strings.TrimSpace(string(s.Rules))}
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
	if c.person, err = Person(raw); err != nil {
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
	req := c.request(lib, gym, hist, c.pairTask(days, decided, c.outForPain(hist, ids)))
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
func (c *Context) pairTask(days []int, decided []model.PlanDay, parked []Parked) string {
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
	return f
}

// Returning is the movements OUT FOR PAIN lists for the target week, across the
// whole library. The renderer marks a returning exercise's note from it.
func (c *Context) Returning() map[string]bool {
	out := map[string]bool{}
	for _, p := range OutForPain(c.hist, c.plans, c.target) {
		out[p.MovementID] = true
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
