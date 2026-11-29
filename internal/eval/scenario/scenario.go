// Package scenario is the golden scenarios for the planning agent: one
// training day (of a one-day week or a longer one), built by hand from facts
// that make one decision right, with a reference day that is right and one or
// two that are wrong. The bad cases (tag bad-case) are the same, shaped on what
// a real week brings: a hold with a sick day behind it, days already decided,
// a first week, notes that try to do something.
//
// A scenario is a JSON fixture (testdata/sNN-*.json) loaded into a scratch
// database. Run then does what production does -- daycontext reads the store, the
// agent plans the day, submit_day is the gate -- and grades the accepted day
// with code. With a scripted model that submits the fixture's own day it costs
// nothing, and `go test` proves two things: the reference day passes the gate
// and the grader, and each wrong day is stopped by one or the other. With the
// real model the same Run says whether it makes the call.
//
// The fixtures are synthetic: invented movements, loads and history, none of
// it anyone's log. They carry no notes copied from a real week.
package scenario

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"

	"workouter-api/internal/daycontext"
	"workouter-api/internal/workout"
)

//go:embed testdata/*.json
var files embed.FS

// DefaultSets is the sets of a slot that does not say.
const DefaultSets = 3

// Scenario is one day, the history behind it, and what is right for it.
type Scenario struct {
	ID string `json:"id"`
	// Tags are the rules it covers, for choosing a group to run.
	Tags []string `json:"tags"`
	// Rule is the ids and the sentence of RULES.md the expectation comes from.
	Rule string `json:"rule"`
	// Skill is where the planning skill's own rules say something different or
	// more, when they do.
	Skill string `json:"skill,omitempty"`

	// Week is the week being planned; the history is weeks 1 to Week-1, and week
	// 1 has none. The week's days are Split, one day type each; empty is a
	// one-day split of Type. Day is the one planned (1 when it is left out),
	// with room for Budget exercises, and Decided are days of this week already
	// accepted, which count against the week's swaps and loads.
	Week    int          `json:"week"`
	Type    string       `json:"type,omitempty"`
	Split   []string     `json:"split,omitempty"`
	Day     int          `json:"day,omitempty"`
	Budget  int          `json:"budget"`
	Decided []DecidedDay `json:"decided,omitempty"`
	// Phase is "ease" for a lighter week; empty is the week's own.
	Phase string `json:"phase,omitempty"`
	// Movements are the ids from testdata/gym.json this scenario's library holds.
	Movements []string `json:"movements"`
	// Profile is merged over a plain profile: open issues, holds, exclusions.
	Profile map[string]json.RawMessage `json:"profile,omitempty"`
	// Digests are the history, a row per movement per week. Each week's plan and
	// log are derived from them and ingest makes the digests: see Seed.
	Digests []Row `json:"digests"`

	Expect []Expect `json:"expect"`
	// Golden is the day that is right. It must pass every check and Expect.
	Golden []Slot `json:"golden"`
	// AlsoRight are other days the rules allow, which must pass too.
	AlsoRight []Variant `json:"alsoRight,omitempty"`
	// Wrong are days the rules forbid. Each must be refused or fail Expect.
	Wrong []Variant `json:"wrong"`
}

// Variant is a named day beside the golden one, and why it is right or wrong.
type Variant struct {
	Name string `json:"name"`
	Why  string `json:"why"`
	Day  []Slot `json:"day"`
	// Flag, on a wrong day, is the check that should raise a finding on it,
	// error or warning, because the rule it breaks is arithmetic over facts the
	// gate has. A name no check has yet is a check waiting to be written: the
	// day is a failure until the gate says something about it.
	Flag string `json:"flag,omitempty"`
}

// DecidedDay is a day of the target week that was accepted before this one.
type DecidedDay struct {
	Day   int    `json:"day"`
	Slots []Slot `json:"exercises"`
}

// split is the week's day types: Split, else the one day of Type.
func (sc Scenario) split() []string {
	if len(sc.Split) > 0 {
		return sc.Split
	}
	return []string{sc.Type}
}

// day is the number of the day being planned.
func (sc Scenario) day() int { return max(sc.Day, 1) }

// label is what a day is called: its day type, capitalised, as daycontext names it.
func (sc Scenario) label(day int) string {
	t := sc.split()[day-1]
	return strings.ToUpper(t[:1]) + t[1:]
}

// decided is the target week's days accepted so far, as the agent is given them.
func (sc Scenario) decided() []workout.PlanDay {
	var out []workout.PlanDay
	for _, d := range sc.Decided {
		pd := workout.PlanDay{DayNumber: d.Day, Label: sc.label(d.Day)}
		for _, s := range d.Slots {
			pd.Exercises = append(pd.Exercises, s.exercise())
		}
		out = append(out, pd)
	}
	return out
}

// Slot is one exercise of a day as the model would submit it.
type Slot struct {
	Movement string  `json:"movement"`
	Sets     int     `json:"sets,omitempty"`
	Reps     string  `json:"reps"`
	Kg       float64 `json:"kg"`
	// On is the implement; code fills it where the movement has only one.
	On string `json:"on,omitempty"`
}

func (s Slot) exercise() workout.PlanExercise {
	sets := s.Sets
	if sets == 0 {
		sets = DefaultSets
	}
	kg := s.Kg
	return workout.PlanExercise{PatternID: s.Movement, TargetSets: sets, TargetReps: s.Reps, TargetWeightKg: &kg, Implement: s.On}
}

// Row is one movement's week as its log records it. Weeks gives the same row
// to several weeks, for a movement that did not change.
type Row struct {
	Movement string `json:"movement"`
	Week     int    `json:"week,omitempty"`
	Weeks    []int  `json:"weeks,omitempty"`
	// Day is the day of that week it was done on; 1 when it is left out.
	Day int `json:"day,omitempty"`
	// Kg is the load carried; Asked is what the plan asked when that differed.
	Kg    float64 `json:"kg"`
	Asked float64 `json:"asked,omitempty"`
	Reps  []int   `json:"reps,omitempty"`
	// Sets is what the plan asked when the log has fewer; else the sets logged.
	Sets int `json:"sets,omitempty"`
	// Target is the rep range the plan asked.
	Target     string `json:"target"`
	Difficulty string `json:"difficulty,omitempty"`
	Note       string `json:"note,omitempty"`
	Incomplete bool   `json:"incomplete,omitempty"`
	Later      bool   `json:"later,omitempty"`
	On         string `json:"on,omitempty"`
	// Skipped is planned and never logged: in that week's plan, in no log.
	Skipped bool `json:"skipped,omitempty"`
}

// weeks is the row once per week it stands for.
func (r Row) weeks() []Row {
	ws := r.Weeks
	if r.Week > 0 {
		ws = append([]int{r.Week}, ws...)
	}
	out := make([]Row, len(ws))
	for i, w := range ws {
		out[i] = r
		out[i].Week, out[i].Weeks = w, nil
	}
	return out
}

// gymFile is testdata/gym.json: the implements and movements every scenario
// draws its library from, so a ladder is written once.
type gymFile struct {
	Implements map[string]struct {
		Label      string    `json:"label"`
		Basis      string    `json:"basis"`
		Rungs      []float64 `json:"rungs"`
		BeyondStep float64   `json:"beyondStep"`
		Inverted   bool      `json:"inverted"`
	} `json:"implements"`
	Movements []struct {
		ID           string   `json:"id"`
		Muscle       string   `json:"muscle"`
		Name         string   `json:"name"`
		Implements   []string `json:"implements"`
		LoadPatterns []string `json:"loadPatterns"`
	} `json:"movements"`
}

func decode(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func loadGym() (gymFile, error) {
	var g gymFile
	raw, err := files.ReadFile("testdata/gym.json")
	if err != nil {
		return g, err
	}
	if err := decode(raw, &g); err != nil {
		return g, fmt.Errorf("gym.json: %w", err)
	}
	return g, nil
}

// All is every scenario, in file order, each checked to be well formed. A
// fixture that is not is an error naming it, never a skipped scenario.
func All() ([]Scenario, error) {
	g, err := loadGym()
	if err != nil {
		return nil, err
	}
	// The golden cases, then the bad ones.
	var names []string
	for _, pat := range []string{"testdata/s*.json", "testdata/b*.json"} {
		found, err := fs.Glob(files, pat)
		if err != nil {
			return nil, err
		}
		sort.Strings(found)
		names = append(names, found...)
	}
	var out []Scenario
	for _, name := range names {
		raw, err := files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var sc Scenario
		if err := decode(raw, &sc); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := sc.validate(g); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out = append(out, sc)
	}
	return out, nil
}

// validate catches a fixture that cannot mean what it says: a movement the
// library lacks, a row for a week outside the history, an expectation that
// names nothing. Better a loud error here than a scenario that passes for the
// wrong reason.
func (sc Scenario) validate(g gymFile) error {
	if sc.ID == "" || sc.Rule == "" || len(sc.Tags) == 0 {
		return fmt.Errorf("a scenario needs an id, tags and the rule it tests")
	}
	if sc.Week < 1 || sc.Budget < 1 {
		return fmt.Errorf("%s: week %d budget %d: needs a week and room for an exercise", sc.ID, sc.Week, sc.Budget)
	}
	if len(sc.Split) > 0 && sc.Type != "" {
		return fmt.Errorf("%s: a split and a type both given; the split names every day's type", sc.ID)
	}
	for _, t := range sc.split() {
		if _, ok := daycontext.DayMuscles[t]; !ok {
			return fmt.Errorf("%s: day type %q is not one daycontext knows", sc.ID, t)
		}
	}
	if sc.day() > len(sc.split()) || sc.Day < 0 {
		return fmt.Errorf("%s: day %d is not in a %d-day split", sc.ID, sc.Day, len(sc.split()))
	}
	if !slices.Contains([]string{"", "build", "ease"}, sc.Phase) {
		return fmt.Errorf("%s: phase %q is not build or ease", sc.ID, sc.Phase)
	}
	known := map[string]bool{}
	for _, m := range g.Movements {
		known[m.ID] = true
	}
	for _, id := range sc.Movements {
		if !known[id] {
			return fmt.Errorf("%s: movement %q is not in gym.json", sc.ID, id)
		}
	}
	inLibrary := func(id string) error {
		if !slices.Contains(sc.Movements, id) {
			return fmt.Errorf("%s: %q is used but not in this scenario's movements", sc.ID, id)
		}
		return nil
	}
	seen := map[string]bool{}
	for _, r := range sc.Digests {
		if err := inLibrary(r.Movement); err != nil {
			return err
		}
		if !r.Skipped && len(r.Reps) == 0 {
			return fmt.Errorf("%s: %s has a logged row with no reps", sc.ID, r.Movement)
		}
		if r.Week == 0 && len(r.Weeks) == 0 {
			return fmt.Errorf("%s: %s has a row for no week", sc.ID, r.Movement)
		}
		if r.Day < 0 || r.Day > len(sc.split()) {
			return fmt.Errorf("%s: %s is on day %d of a %d-day split", sc.ID, r.Movement, r.Day, len(sc.split()))
		}
		for _, w := range r.weeks() {
			key := fmt.Sprint(w.Movement, w.Week, max(w.Day, 1))
			if w.Week < 1 || w.Week >= sc.Week || seen[key] {
				return fmt.Errorf("%s: %s week %d is outside weeks 1-%d or given twice", sc.ID, w.Movement, w.Week, sc.Week-1)
			}
			seen[key] = true
		}
	}
	days := map[string][]Slot{"golden": sc.Golden}
	for _, v := range append(slices.Clone(sc.AlsoRight), sc.Wrong...) {
		if v.Name == "" || v.Why == "" || days[v.Name] != nil {
			return fmt.Errorf("%s: a day beside the golden one needs its own name and a reason", sc.ID)
		}
		days[v.Name] = v.Day
	}
	if len(sc.Golden) == 0 || len(sc.Wrong) == 0 || len(sc.Expect) == 0 {
		return fmt.Errorf("%s: needs a golden day, a wrong day and an expectation", sc.ID)
	}
	seenDecided := map[int]bool{}
	for _, d := range sc.Decided {
		if d.Day < 1 || d.Day > len(sc.split()) || d.Day == sc.day() || seenDecided[d.Day] {
			return fmt.Errorf("%s: decided day %d is outside the split, the day planned, or given twice", sc.ID, d.Day)
		}
		seenDecided[d.Day] = true
		days[fmt.Sprint("decided ", d.Day)] = d.Slots
	}
	for name, d := range days {
		for _, s := range d {
			if err := inLibrary(s.Movement); err != nil {
				return fmt.Errorf("day %s: %w", name, err)
			}
		}
	}
	for _, e := range sc.Expect {
		if err := e.validate(inLibrary); err != nil {
			return fmt.Errorf("%s: %w", sc.ID, err)
		}
	}
	return nil
}
