// Package digest compacts training history into what the agent needs.
//
// A digest is one movement's summary for one week, stored in the week_digests
// table: a materialized view of the logs that the agent reads instead of them.
//
// Raw logs are the growth term in a request: ~1.7-2.2k tokens per logged week.
// The agent does not need every set. It needs, per movement: what load was last
// carried, how the reps went, how hard it felt, and anything the person said.
// That is a per-movement history, not a per-week one.
package digest

import (
	"maps"
	"slices"
	"sort"

	"workouter-api/internal/workout"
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
	// Swapped is a planned exercise replaced by off-plan work (a machine was
	// busy): not done, and not skipped either.
	Swapped bool
	// Incomplete is an entry logged with the outcome "incomplete".
	Incomplete bool
	// OffPlan is work no plan slot asked for.
	OffPlan bool
	// Order is where it was done in the day, 1 first; 0 when not recorded.
	Order int
}

// Movement is every exposure to one movement, oldest first.
type Movement struct {
	PatternID string
	Exposures []Exposure
}

// Build walks plans and logs together. The plan supplies the target, the log
// supplies what happened; an exercise that was planned and not logged, in a
// week that has a log, is carried as skipped rather than dropped, because a
// movement that keeps being skipped is information the agent should act on.
// Whatever was logged is history, planned or not, on a day with a plan or
// without one.
func Build(plans map[int]workout.Plan, logs map[int]workout.Log, upToWeek int) []Movement {
	byID := map[string]*Movement{}
	add := func(id string, e Exposure) {
		m, ok := byID[id]
		if !ok {
			m = &Movement{PatternID: id}
			byID[id] = m
		}
		m.Exposures = append(m.Exposures, e)
	}

	weeks := map[int]bool{}
	for w := range plans {
		weeks[w] = true
	}
	for w := range logs {
		weeks[w] = true
	}
	for _, w := range slices.Sorted(maps.Keys(weeks)) {
		if upToWeek > 0 && w > upToWeek {
			continue
		}
		lg, hasLog := logs[w]
		planDays := map[int]workout.PlanDay{}
		for _, pd := range plans[w].Days {
			planDays[pd.DayNumber] = pd
		}
		logDays := map[int][]workout.LogExercise{}
		for _, ld := range lg.Days {
			logDays[ld.DayNumber] = append(logDays[ld.DayNumber], ld.Exercises...)
		}
		days := map[int]bool{}
		for d := range planDays {
			days[d] = true
		}
		for d := range logDays {
			days[d] = true
		}
		for _, d := range slices.Sorted(maps.Keys(days)) {
			pd, entries := planDays[d], logDays[d]
			used := make([]bool, len(entries))
			swapped := map[string]bool{}
			for _, le := range entries {
				if le.InsteadOf != "" {
					swapped[le.InsteadOf] = true
				}
			}
			for _, pe := range pd.Exercises {
				i := match(pe, entries, used)
				if i < 0 || entries[i].Outcome == "skipped" || len(entries[i].SetsLogged) == 0 {
					// A week with no log at all is not a week of skipped
					// sessions — it simply has not happened yet.
					if hasLog {
						sw := pe.SlotID != "" && swapped[pe.SlotID]
						add(pe.PatternID, Exposure{Week: w, Day: d, Prescribed: pe.TargetWeightKg, Skipped: !sw, Swapped: sw})
					}
					continue
				}
				used[i] = true
				ex := exposure(w, d, entries[i])
				if ex.Implement == "" {
					ex.Implement = pe.Implement
				}
				if !sameLoad(ex.WeightKg, pe.TargetWeightKg) {
					ex.Prescribed = pe.TargetWeightKg
				}
				add(pe.PatternID, ex)
			}
			for i, le := range entries {
				if !used[i] && le.Outcome != "skipped" && len(le.SetsLogged) > 0 {
					ex := exposure(w, d, le)
					ex.OffPlan = true
					add(le.PatternID, ex)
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

// match is the entry that filled a plan slot, or -1: the entry carrying the
// slot's id, else, for logs that carry no slot id, the last unclaimed entry of
// the same movement without one.
func match(pe workout.PlanExercise, entries []workout.LogExercise, used []bool) int {
	if pe.SlotID != "" {
		for i, le := range entries {
			if !used[i] && le.SlotID == pe.SlotID {
				return i
			}
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if !used[i] && entries[i].SlotID == "" && entries[i].PatternID == pe.PatternID {
			return i
		}
	}
	return -1
}

func exposure(week, day int, le workout.LogExercise) Exposure {
	return Exposure{
		Week: week, Day: day,
		WeightKg:   carried(le.SetsLogged),
		Reps:       reps(le.SetsLogged),
		Difficulty: le.Difficulty,
		Notes:      le.Notes,
		Implement:  le.Implement,
		Incomplete: le.Outcome == "incomplete",
		Order:      le.PerformedOrder,
	}
}

// carried is the load the working sets were done at: the modal weight, not the
// first or the heaviest. A warmup set logged at a lighter weight should not
// redefine what the movement is being trained at.
func carried(sets []workout.LoggedSet) *float64 {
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

func reps(sets []workout.LoggedSet) []int {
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
