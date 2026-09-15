// Package digest compacts training history into what the generator needs.
//
// Raw logs are the growth term in a request: ~1.7-2.2k tokens per logged week,
// so a naive prompt passes the rules in weight around week 8 and keeps going.
// The generator does not need every set. It needs, per movement: what load was
// last carried, how the reps went, how hard it felt, and anything the person
// said. That is a per-movement history, not a per-week one — the same lookup
// the app's unplanned-exercise picker will need.
package digest

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/load"
	"workouter-api/internal/model"
)

// Exposure is one movement on one training day.
type Exposure struct {
	Week       int
	Day        int
	WeightKg   *float64
	Reps       []int
	Difficulty string
	Notes      string
	// Prescribed is the load the plan asked for, kept only when it differs
	// from what was carried: a target that was not met is a signal, and a
	// target that was met exactly is noise.
	Prescribed *float64
	// Implement is what WeightKg was lifted on, as recorded: the log's
	// implement, else the plan's, because the app shows the plan's until a
	// different one is tapped. Empty when neither said.
	Implement string
	Skipped   bool
}

// Movement is every exposure to one movement, oldest first.
type Movement struct {
	PatternID string
	Exposures []Exposure
}

// Build walks plans and logs together. The plan supplies the target, the log
// supplies what happened; an exercise that was planned and never logged is
// carried as skipped rather than dropped, because a movement that keeps being
// skipped is information the generator should act on.
func Build(plans map[int]model.Plan, logs map[int]model.Log, upToWeek int) []Movement {
	byID := map[string]*Movement{}
	get := func(id string) *Movement {
		if m, ok := byID[id]; ok {
			return m
		}
		m := &Movement{PatternID: id}
		byID[id] = m
		return m
	}

	for _, w := range load.SortedWeeks(plans) {
		if upToWeek > 0 && w > upToWeek {
			continue
		}
		plan := plans[w]
		lg, hasLog := logs[w]
		for _, pd := range plan.Days {
			logged := map[string]model.LogExercise{}
			if hasLog {
				for _, ld := range lg.Days {
					if ld.DayNumber != pd.DayNumber {
						continue
					}
					for _, le := range ld.Exercises {
						logged[le.PatternID] = le
					}
				}
			}
			for _, pe := range pd.Exercises {
				le, ok := logged[pe.PatternID]
				if !ok || len(le.SetsLogged) == 0 {
					// A week with no log at all is not a week of skipped
					// sessions — it simply has not happened yet.
					if hasLog {
						get(pe.PatternID).Exposures = append(get(pe.PatternID).Exposures, Exposure{
							Week: w, Day: pd.DayNumber, Prescribed: pe.TargetWeightKg, Skipped: true,
						})
					}
					continue
				}
				ex := Exposure{
					Week: w, Day: pd.DayNumber,
					WeightKg:   carried(le.SetsLogged),
					Reps:       reps(le.SetsLogged),
					Difficulty: le.Difficulty,
					Notes:      le.Notes,
					Implement:  le.Implement,
				}
				if ex.Implement == "" {
					ex.Implement = pe.Implement
				}
				if !sameLoad(ex.WeightKg, pe.TargetWeightKg) {
					ex.Prescribed = pe.TargetWeightKg
				}
				get(pe.PatternID).Exposures = append(get(pe.PatternID).Exposures, ex)
			}
			// Anything logged that the plan did not prescribe. The app cannot
			// record this yet (it is an open item in the review queue), but the
			// digest should not silently drop it the day it can.
			for id, le := range logged {
				if !plannedIn(pd, id) && len(le.SetsLogged) > 0 {
					get(id).Exposures = append(get(id).Exposures, Exposure{
						Week: w, Day: pd.DayNumber,
						WeightKg: carried(le.SetsLogged), Reps: reps(le.SetsLogged),
						Difficulty: le.Difficulty, Notes: le.Notes, Implement: le.Implement,
					})
				}
			}
		}
	}

	out := make([]Movement, 0, len(byID))
	for _, m := range byID {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PatternID < out[j].PatternID })
	return out
}

func plannedIn(d model.PlanDay, id string) bool {
	for _, e := range d.Exercises {
		if e.PatternID == id {
			return true
		}
	}
	return false
}

// carried is the load the working sets were done at: the modal weight, not the
// first or the heaviest. A warmup set logged at a lighter weight should not
// redefine what the movement is being trained at.
func carried(sets []model.LoggedSet) *float64 {
	counts := map[float64]int{}
	var best float64
	var bestN int
	var seen bool
	for _, s := range sets {
		if s.WeightKg == nil {
			continue
		}
		seen = true
		counts[*s.WeightKg]++
		if counts[*s.WeightKg] > bestN || (counts[*s.WeightKg] == bestN && *s.WeightKg > best) {
			best, bestN = *s.WeightKg, counts[*s.WeightKg]
		}
	}
	if !seen {
		return nil
	}
	return &best
}

func reps(sets []model.LoggedSet) []int {
	out := make([]int, 0, len(sets))
	for _, s := range sets {
		out = append(out, s.Reps)
	}
	return out
}

func sameLoad(a, b *float64) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	default:
		return *a == *b
	}
}

// Text renders the digest as the lines that go into the prompt. One line per
// movement, oldest exposure first. Compact on purpose: this is the part of the
// request that grows every week, and prose here is paid for forever.
func Text(ms []Movement, names map[string]model.Pattern) string {
	var b strings.Builder
	for _, m := range ms {
		name := m.PatternID
		if p, ok := names[m.PatternID]; ok {
			name = p.Name
		}
		fmt.Fprintf(&b, "%s (%s):", m.PatternID, name)
		for _, e := range m.Exposures {
			b.WriteString(" | ")
			if e.Skipped {
				fmt.Fprintf(&b, "w%dd%d not done", e.Week, e.Day)
				if e.Prescribed != nil {
					fmt.Fprintf(&b, " (asked %s)", kg(e.Prescribed))
				}
				continue
			}
			fmt.Fprintf(&b, "w%dd%d %s %s", e.Week, e.Day, kg(e.WeightKg), repList(e.Reps))
			if e.Difficulty != "" {
				fmt.Fprintf(&b, " %s", e.Difficulty)
			}
			if e.Prescribed != nil {
				fmt.Fprintf(&b, " (asked %s)", kg(e.Prescribed))
			}
			if e.Notes != "" {
				fmt.Fprintf(&b, " note: %s", strings.TrimSpace(e.Notes))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

func kg(w *float64) string {
	if w == nil {
		return "bw"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", *w), "0"), ".") + "kg"
}

func repList(r []int) string {
	parts := make([]string, len(r))
	for i, n := range r {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, "/")
}
