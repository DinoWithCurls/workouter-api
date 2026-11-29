package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// PersonID is the person the scenario's profile is stored under; daycontext reads
// the same one in production.
const PersonID = "default"

// Seed loads a scenario into a migrated, empty database: the implements and
// movements it names, a profile for its split, and the weeks before the
// target week as the plan and the log of each. The digests are not written
// here: ingest.Rebuild reads the weeks as it does in production, so a note or a
// load means to the scenario what it means to the store. Run reads them back
// through the production path.
//
// Each earlier week's plan and log are derived from that week's rows, a row on
// its Day (the first listed for a day is its opener), at the load the
// plan asked and the sets and range it gave. A skipped row is in the plan and
// not in the log, which is how a planned movement that was never logged looks
// to the store. A later row is given a performed order one past the movement's
// last exposure, which is how ingest reads "done later in the session".
func Seed(ctx context.Context, db *store.DB, sc Scenario) error {
	g, err := loadGym()
	if err != nil {
		return err
	}
	exec := func(q string, args ...any) error {
		_, err := db.Conn.Exec(ctx, q, args...)
		return err
	}

	used := map[string]bool{}
	for _, m := range g.Movements {
		if slices.Contains(sc.Movements, m.ID) {
			for _, im := range m.Implements {
				used[im] = true
			}
		}
	}
	names := make([]string, 0, len(used))
	for n := range used {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		im := g.Implements[n]
		rungs := make([]string, len(im.Rungs))
		for i, r := range im.Rungs {
			rungs[i] = strconv.FormatFloat(r, 'f', -1, 64)
		}
		// The ladder is written as an array literal: it is ours, and a float
		// slice would need a cast the driver cannot infer.
		var beyond *float64
		if im.BeyondStep > 0 {
			beyond = &im.BeyondStep
		}
		if err := exec(`INSERT INTO implements (id, label, basis, rungs, beyond_step, inverted) VALUES ($1, $2, $3, '{`+strings.Join(rungs, ",")+`}', $4, $5)`,
			n, im.Label, im.Basis, beyond, im.Inverted); err != nil {
			return fmt.Errorf("implement %s: %w", n, err)
		}
	}
	for _, m := range g.Movements {
		if !slices.Contains(sc.Movements, m.ID) {
			continue
		}
		if err := exec(`INSERT INTO movements (id, muscle, name, implements) VALUES ($1, $2, $3, $4)`, m.ID, m.Muscle, m.Name, m.Implements); err != nil {
			return fmt.Errorf("movement %s: %w", m.ID, err)
		}
		for _, lp := range m.LoadPatterns {
			if err := exec(`INSERT INTO movement_load_patterns (movement_id, pattern) VALUES ($1, $2)`, m.ID, lp); err != nil {
				return fmt.Errorf("movement %s: %w", m.ID, err)
			}
		}
	}

	profile, err := sc.profile()
	if err != nil {
		return err
	}
	if err := exec(`INSERT INTO person (id, profile) VALUES ($1, $2::jsonb)`, PersonID, string(profile)); err != nil {
		return err
	}

	plans, logs, err := sc.weeks()
	if err != nil {
		return err
	}
	put := func(w int, kind string, v any) error {
		doc, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if err := exec(`INSERT INTO weeks (week, kind, source, doc) VALUES ($1, $2, 'migrated', $3::jsonb)`, w, kind, string(doc)); err != nil {
			return fmt.Errorf("week %d %s: %w", w, kind, err)
		}
		return nil
	}
	for w, p := range plans {
		if err := put(w, "plan", p); err != nil {
			return err
		}
		if err := put(w, "log", logs[w]); err != nil {
			return err
		}
	}
	if len(plans) == 0 {
		return nil
	}
	_, err = ingest.Rebuild(ctx, db, 0, false)
	return err
}

// weeks is the plan and the log of each earlier week, keyed by week. A row is
// on its Day, and a week's plan and log hold only the days that have rows.
func (sc Scenario) weeks() (map[int]workout.Plan, map[int]workout.Log, error) {
	plans, logs := map[int]workout.Plan{}, map[int]workout.Log{}
	logged := map[int]map[int][]*workout.LogExercise{}
	last := map[string]*workout.LogExercise{}
	planDay := func(w, d int) *workout.PlanDay {
		p := plans[w]
		p.Week = w
		for i := range p.Days {
			if p.Days[i].DayNumber == d {
				return &p.Days[i]
			}
		}
		p.Days = append(p.Days, workout.PlanDay{DayNumber: d, Label: sc.label(d)})
		plans[w] = p
		return &p.Days[len(p.Days)-1]
	}
	for _, r := range sc.rows() {
		day := max(r.Day, 1)
		pd := planDay(r.Week, day)
		sets, kg := len(r.Reps), r.Kg
		if r.Sets > 0 {
			sets = r.Sets
		}
		if sets == 0 {
			sets = DefaultSets
		}
		asked := kg
		if r.Asked != 0 {
			asked = r.Asked
		}
		pd.Exercises = append(pd.Exercises, workout.PlanExercise{PatternID: r.Movement, TargetSets: sets, TargetReps: r.Target, TargetWeightKg: &asked, Implement: r.On})
		if r.Skipped {
			continue
		}

		le := &workout.LogExercise{
			PatternID: r.Movement, TargetSets: sets, TargetReps: r.Target, TargetWeightKg: &asked,
			Completed: !r.Incomplete, Outcome: "completed", Difficulty: r.Difficulty, Notes: r.Note, Implement: r.On,
		}
		if r.Incomplete {
			le.Outcome = "incomplete"
		}
		for _, n := range r.Reps {
			le.SetsLogged = append(le.SetsLogged, workout.LoggedSet{WeightKg: &kg, Reps: n})
		}
		if r.Later {
			prev := last[r.Movement]
			if prev == nil {
				return nil, nil, fmt.Errorf("%s: %s week %d is later than an exposure there is not", sc.ID, r.Movement, r.Week)
			}
			prev.PerformedOrder = max(prev.PerformedOrder, 1)
			le.PerformedOrder = prev.PerformedOrder + 1
		}
		last[r.Movement] = le
		if logged[r.Week] == nil {
			logged[r.Week] = map[int][]*workout.LogExercise{}
		}
		logged[r.Week][day] = append(logged[r.Week][day], le)
	}
	for w, p := range plans {
		sort.Slice(p.Days, func(i, j int) bool { return p.Days[i].DayNumber < p.Days[j].DayNumber })
		plans[w] = p
		lg := workout.Log{Week: w}
		for _, pd := range p.Days {
			ld := workout.LogDay{DayNumber: pd.DayNumber}
			for _, le := range logged[w][pd.DayNumber] {
				ld.Exercises = append(ld.Exercises, *le)
			}
			lg.Days = append(lg.Days, ld)
		}
		logs[w] = lg
	}
	return plans, logs, nil
}

// rows is every row once per week, oldest week first, the listed order kept
// within a week.
func (sc Scenario) rows() []Row {
	var out []Row
	for _, r := range sc.Digests {
		out = append(out, r.weeks()...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Week < out[j].Week })
	return out
}

func (sc Scenario) profile() ([]byte, error) {
	p := map[string]any{
		"body":  map[string]any{"heightCm": 178, "weightKg": 80, "trainingAge": "3 years"},
		"goals": []string{"strength"},
		"schedule": map[string]any{
			"daysPerWeek": len(sc.split()), "split": sc.split(),
			"sessionBudget": map[string]any{
				"weekday":  map[string]int{"exercises": sc.Budget},
				"saturday": map[string]int{"exercises": sc.Budget},
			},
		},
	}
	for k, v := range sc.Profile {
		p[k] = v
	}
	return json.Marshal(p)
}
