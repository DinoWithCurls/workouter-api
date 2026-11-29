package daycontext

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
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

// Week is what the builder reads from the store for one target week. It is
// read once, and every request for that week is assembled from it, so two
// requests for the same week cannot be built from two different reads. The
// validator's facts come from the same read for the same reason.
type Week struct {
	target     int
	rules      string
	sections   personParts
	lib        workout.Library
	gym        workout.GymProfile
	excluded   map[string]bool
	neverFirst map[string]bool
	issues     []openIssue
	holds      []hold
	bodyweight float64
	hist       map[string][]store.Digest
	plans      map[int]workout.Plan
	// phase is the kind of week the caller says this is: see Phase.
	phase string
	// db serves what a tool fetches beyond the first read: deeper history.
	db *store.DB

	// trained is the day numbers the last WeekSoFar read from the log, which
	// the week-so-far lines word differently from a planned day.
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

// hold is something the person asked for, as opposed to something an injury
// imposes. `scope` is "everything" or "patterns"; `level` is the person's word and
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
func (s Source) Load(ctx context.Context, personID string, targetWeek int) (*Week, error) {
	c := &Week{target: targetWeek, rules: strings.TrimSpace(string(s.Rules)), db: s.DB}
	var err error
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

// TargetWeek is the number of the week being planned.
func (wk *Week) TargetWeek() int { return wk.target }

// DayLabel is what a day is called: its day type, capitalised.
func (wk *Week) DayLabel(day int) string {
	if day <= 0 || day >= len(wk.split) || wk.split[day] == "" {
		return fmt.Sprintf("Day %d", day)
	}
	t := wk.split[day]
	return strings.ToUpper(t[:1]) + t[1:]
}

// filter keeps the movements whose muscle group is in keep, their ladders, and
// their history. A movement outside the day type keeps no history line, pain or
// not: its note cannot change a day that cannot prescribe it, and the validator
// reads the whole store, not this. nil keeps all.
func (wk *Week) filter(keep []string) (workout.Library, workout.GymProfile, map[string][]store.Digest, map[string]bool) {
	if keep == nil {
		return wk.lib, wk.gym, wk.hist, nil
	}
	want := map[string]bool{}
	for _, m := range keep {
		want[m] = true
	}
	lib := workout.Library{Version: wk.lib.Version}
	ids := map[string]bool{}
	for _, p := range wk.lib.Patterns {
		if want[p.Muscle] {
			lib.Patterns = append(lib.Patterns, p)
			ids[p.ID] = true
		}
	}
	gym := workout.GymProfile{ID: wk.gym.ID, Name: wk.gym.Name, Implements: map[string]workout.Implement{}, Movements: map[string][]string{}}
	for id := range ids {
		gym.Movements[id] = wk.gym.Movements[id]
		for _, im := range wk.gym.Movements[id] {
			gym.Implements[im] = wk.gym.Implements[im]
		}
	}
	hist := map[string][]store.Digest{}
	for id, rows := range wk.hist {
		if ids[id] {
			hist[id] = rows
		}
	}
	return lib, gym, hist, ids
}

// outForPain is the OUT FOR PAIN list for a request: candidates this request
// can prescribe, which ids limits; nil means every movement.
func (wk *Week) outForPain(hist map[string][]store.Digest, ids map[string]bool) []Parked {
	candidates := hist
	if ids != nil {
		candidates = map[string][]store.Digest{}
		for id, rows := range hist {
			if ids[id] {
				candidates[id] = rows
			}
		}
	}
	return OutForPain(candidates, wk.plans, wk.target)
}

// WeekSoFar is the week's other days as the planner should read them: every day
// in the plan or the log, by day number. A trained day is the day as done,
// planned work and off-plan work alike, and skipped work left out, so work not
// done neither caps nor steers a later day; any other day is its plan day.
func (wk *Week) WeekSoFar(plan []workout.PlanDay, log *workout.Log) []workout.PlanDay {
	wk.trained = map[int]bool{}
	byDay := map[int]workout.PlanDay{}
	for _, d := range plan {
		byDay[d.DayNumber] = d
	}
	if log != nil {
		for _, d := range log.Days {
			if d.Trained() {
				wk.trained[d.DayNumber] = true
				byDay[d.DayNumber] = wk.asDone(d)
			}
		}
	}
	out := make([]workout.PlanDay, 0, len(byDay))
	for _, d := range byDay {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DayNumber < out[j].DayNumber })
	return out
}

// Trained is whether the last WeekSoFar read day n from the log.
func (wk *Week) Trained(day int) bool { return wk.trained[day] }

// asDone is a trained log day as a plan day: what was done, one exercise per
// entry that has sets or was done without them.
func (wk *Week) asDone(d workout.LogDay) workout.PlanDay {
	pd := workout.PlanDay{DayNumber: d.DayNumber, Label: wk.DayLabel(d.DayNumber)}
	for _, e := range d.Exercises {
		x := workout.PlanExercise{PatternID: e.PatternID, Implement: e.Implement}
		if len(e.SetsLogged) > 0 {
			x.TargetSets = len(e.SetsLogged)
			lo, hi := e.SetsLogged[0].Reps, e.SetsLogged[0].Reps
			for _, s := range e.SetsLogged {
				lo, hi = min(lo, s.Reps), max(hi, s.Reps)
				// The heaviest load is the largest number, or the smallest
				// where the number is the assist.
				if s.WeightKg != nil && (x.TargetWeightKg == nil ||
					(!wk.inverted(x) && *s.WeightKg > *x.TargetWeightKg) ||
					(wk.inverted(x) && *s.WeightKg < *x.TargetWeightKg)) {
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

// weekInfo is what a day needs from the days already decided this week, before
// it is words: the same-type days, the movements every other day uses, and the
// loads the earlier days fix. The day message says it in WEEK SO FAR and in
// each movement's line. A trained day is read from its log.
type weekInfo struct {
	// Same is one entry per decided day of this day's type, by day number.
	Same []sameDay
	// Others is the movements the days of other types use, sorted.
	Others []string
	// Fixed is the loads earlier days fix for candidates of this day.
	Fixed []fixedLoad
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

func (wk *Week) weekInfo(day int, ids map[string]bool, decided []workout.PlanDay) weekInfo {
	var w weekInfo
	if len(decided) == 0 {
		return w
	}
	ds := append([]workout.PlanDay(nil), decided...)
	sort.SliceStable(ds, func(i, j int) bool { return ds[i].DayNumber < ds[j].DayNumber })
	others := map[string]bool{}
	for _, d := range ds {
		if d.DayNumber > 0 && d.DayNumber < len(wk.split) && wk.split[d.DayNumber] == wk.split[day] {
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
			w.Same = append(w.Same, sameDay{Trained: wk.trained[d.DayNumber], Day: d.DayNumber, Parts: parts})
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
			w.Fixed = append(w.Fixed, fixedLoad{ID: e.PatternID, Kg: *e.TargetWeightKg, Inverted: wk.inverted(e), Day: d.DayNumber, Implement: wk.slotImplement(e)})
		}
	}
	return w
}

// slotImplement is the implement a slot's number is on: the one it names, or
// the only one its movement has, else "".
func (wk *Week) slotImplement(e workout.PlanExercise) string {
	if e.Implement != "" {
		return e.Implement
	}
	if names := wk.gym.Movements[e.PatternID]; len(names) == 1 {
		return names[0]
	}
	return ""
}

// inverted is whether a slot's number runs backwards.
func (wk *Week) inverted(e workout.PlanExercise) bool {
	return wk.gym.Implements[wk.slotImplement(e)].Inverted
}

// Facts is what internal/validate checks this week's days against, from the same
// store read as the requests, so the agent and cmd/validate cannot judge a week
// by two different sets of facts. The pain holds' ceilings are as of the target week:
// for a movement an open issue was observed on, the load last carried before it.
// `observedOn` and nothing wider -- it is explicitly not a risk list.
func (wk *Week) Facts() validate.Facts {
	f := validate.Facts{
		Movements:          map[string]bool{},
		MovementImplements: wk.gym.Movements,
		Implements:         wk.gym.Implements,
		Excluded:           wk.excluded,
		NeverFirst:         wk.neverFirst,
		HeldAt:             map[string]validate.Hold{},
		ExercisesPerDay:    wk.budget,
		Days:               len(wk.split) - 1,
		Lighter:            wk.Lighter(),
	}
	for _, p := range wk.lib.Patterns {
		f.Movements[p.ID] = true
	}
	for _, is := range wk.issues {
		for _, id := range is.ObservedOn {
			if rows := wk.hist[id]; len(rows) > 0 && rows[len(rows)-1].CarriedLoadKg != nil {
				f.HeldAt[id] = validate.Hold{LoadKg: *rows[len(rows)-1].CarriedLoadKg, SinceWeek: is.Week}
			}
		}
	}
	f.Constraints = wk.Constraints()
	f.LastCarried = wk.lastCarried()
	// Out for pain a week or more: it may come back at its last load without pain.
	for _, p := range wk.outForPain(wk.hist, nil) {
		if lc, ok := f.LastCarried[p.MovementID]; ok && p.WeeksAway >= 1 && p.PainFreeKg > 0 {
			lc.ReturnKg = p.PainFreeKg
			f.LastCarried[p.MovementID] = lc
		}
	}
	f.LastSets = wk.lastSets()
	f.MaxSteps = MaxSteps
	f.BodyweightKg = wk.bodyweight
	f.Anchors = wk.anchors()
	f.Trained = map[string]bool{}
	for id, rows := range wk.hist {
		if len(rows) > 0 {
			f.Trained[id] = true
		}
	}
	return f
}

// Constraints resolves what the person asked for and what open issues impose into
// sets of movement ids, so validate never has to resolve a label and the model
// is never asked to.
//
// An issue with no `loadPatterns` contributes nothing here and is still covered
// by HeldAt: adding labels to an entry sharpens it, and leaving them off leaves
// it exactly where it was. That is what lets the labels arrive one issue at a
// time.
func (wk *Week) Constraints() []validate.Constraint {
	byPattern := map[string][]string{}
	for _, p := range wk.lib.Patterns {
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
	for _, h := range wk.holds {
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
	for _, is := range wk.issues {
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
func (wk *Week) lastCarried() map[string]validate.Carried {
	out := map[string]validate.Carried{}
	for id, rows := range wk.hist {
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].CarriedLoadKg != nil {
				held := wk.holdKg(id, rows[:i+1])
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
func (wk *Week) lastSets() map[int]map[string]int {
	out := map[int]map[string]int{}
	for day := 1; day < len(wk.split); day++ {
		if sets := wk.carriedSets(day); len(sets) > 0 {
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
func (wk *Week) holdKg(id string, rows []store.Digest) float64 {
	implement := func(r store.Digest) string {
		if r.Implement != nil {
			return *r.Implement
		}
		return ""
	}
	last := rows[len(rows)-1]
	held := *last.CarriedLoadKg
	name := implement(last)
	if ns := wk.gym.Movements[id]; name == "" && len(ns) == 1 {
		name = ns[0]
	}
	heavier := func(a, b float64) bool {
		if wk.gym.Implements[name].Inverted {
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
// ladder. It matches L2 of RULES.md, and the two are meant to be read
// together: the rules tell the model, this tells the repair loop.
const MaxSteps = 1

// FirstWeek is whether nothing has been trained before the target week: no
// movement has a history row.
func (wk *Week) FirstWeek() bool {
	for _, rows := range wk.hist {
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
func (wk *Week) Phase() string {
	if p := wk.plans[wk.target].Phase; p != "" {
		return p
	}
	if wk.phase != "" {
		return wk.phase
	}
	if wk.FirstWeek() {
		return "ease"
	}
	return "build"
}

// SetPhase is the phase the caller was asked for. Call it before Facts or
// DayContext, which read it.
func (wk *Week) SetPhase(p string) { wk.phase = p }

// Lighter is whether the week being planned is a lighter one (phase "ease").
func (wk *Week) Lighter() bool { return wk.Phase() == "ease" }

// Rest is how long to rest between sets of a movement: what the latest stored
// plan that prescribed it said, and otherwise the usual rest for its muscle
// group.
func (wk *Week) Rest(patternID string) int {
	best, rest := 0, -1
	for w, p := range wk.plans {
		if w >= wk.target || w <= best {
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
	return restByMuscle[wk.lib.ByID()[patternID].Muscle]
}

// restByMuscle is the usual rest per muscle group in the stored weeks, except
// legs, whose most common value (45s) belongs to the abduction and calf machines
// and is too short for a new compound.
var restByMuscle = map[string]int{
	"arms": 60, "shoulders": 60, "core": 60, "forearms": 60,
	"back": 90, "chest": 90, "legs": 90, "cardio": 0,
}
