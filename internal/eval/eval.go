// Package eval measures generated weeks against each other and against a week
// that was actually trained.
//
// The validator answers "can this week be trained as written". It cannot answer
// two other questions: does the same input give the same week (repeatability),
// and does the week agree with the decisions a person made for themselves (a
// backtest). Two runs with identical prompts can share few exercises and both
// pass every check. This package puts a number on that.
//
// Everything here is arithmetic over decided days. No database, no model, no
// filesystem: cmd/eval gathers the samples and the facts and prints the result.
package eval

import (
	"encoding/json"
	"math"
	"sort"

	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// Ratio is a fraction from 0 to 1, or NaN when there was nothing to divide.
// NaN is written as null, which JSON can carry and NaN it cannot.
type Ratio float64

func (r Ratio) MarshalJSON() ([]byte, error) {
	if math.IsNaN(float64(r)) {
		return []byte("null"), nil
	}
	return json.Marshal(float64(r))
}

// Sample is one generated week, or as much of it as came back.
type Sample struct {
	Label string
	Days  []workout.PlanDay
	// Complete is false when a pair was given up on, so some days are missing.
	Complete bool
	// Errors is validator errors on the days that did come back.
	Errors int
	// Tokens is what the run spent against the daily budget, on every turn of
	// every day it tried; 0 for a sample that is not a run (a plan file).
	Tokens int
	// Turns is the requests the run sent; Attempted is the days it tried, of
	// which Days were accepted.
	Turns     int
	Attempted int
	// Provenance says where the run came from, or that it carries none.
	Provenance string
}

// Clean is a complete sample with no error findings.
func (s Sample) Clean() bool { return s.Complete && s.Errors == 0 }

// DaySpread is how alike one day is across samples.
type DaySpread struct {
	Day int
	// Samples is how many samples have this day.
	Samples int
	// Overlap is the mean pairwise Jaccard of the day's movement sets: 1 is the
	// same movements every time, 0 is nothing in common.
	Overlap Ratio
	// Distinct is how many different movements the day was given across all
	// samples. A five-slot day that is perfectly repeatable has 5.
	Distinct int
}

// Repeatability is how alike N samples of the same week are.
type Repeatability struct {
	Samples  int
	Complete int
	Clean    int
	Days     []DaySpread
	// WeekOverlap is the mean pairwise Jaccard of the two weeks' movement sets,
	// ignoring which day a movement is on but counting only the days both
	// samples reached: a run that gave up after Push is not less repeatable
	// for lacking Legs.
	WeekOverlap Ratio
	// SharedSlots counts (day, movement) pairs found in both samples of a
	// pairing, summed over pairings; SameLoad is how many of those carried the
	// same load. A movement both runs chose should at least get one answer.
	SharedSlots int
	SameLoad    int
}

// LoadAgreement is SameLoad over SharedSlots, or NaN when nothing was shared.
func (r Repeatability) LoadAgreement() float64 { return ratio(r.SameLoad, r.SharedSlots) }

// Repeat measures how alike the samples of one week are, day by day.
func Repeat(samples []Sample) Repeatability {
	r := Repeatability{Samples: len(samples)}
	for _, s := range samples {
		if s.Complete {
			r.Complete++
		}
		if s.Clean() {
			r.Clean++
		}
	}

	days := map[int]bool{}
	for _, s := range samples {
		for _, d := range s.Days {
			days[d.DayNumber] = true
		}
	}
	order := make([]int, 0, len(days))
	for d := range days {
		order = append(order, d)
	}
	sort.Ints(order)
	for _, day := range order {
		var sets []map[string]bool
		all := map[string]bool{}
		for _, s := range samples {
			if d, ok := findDay(s.Days, day); ok {
				set := movements(d)
				sets = append(sets, set)
				for id := range set {
					all[id] = true
				}
			}
		}
		r.Days = append(r.Days, DaySpread{Day: day, Samples: len(sets), Overlap: Ratio(meanPairwise(sets)), Distinct: len(all)})
	}

	sum, pairs := 0.0, 0
	for i := range samples {
		for j := i + 1; j < len(samples); j++ {
			a, b := map[string]bool{}, map[string]bool{}
			common := false
			for _, da := range samples[i].Days {
				db, ok := findDay(samples[j].Days, da.DayNumber)
				if !ok {
					continue
				}
				common = true
				for id := range movements(da) {
					a[id] = true
				}
				for id := range movements(db) {
					b[id] = true
				}
			}
			if common {
				sum += jaccard(a, b)
				pairs++
			}
		}
	}
	r.WeekOverlap = Ratio(ratioF(sum, pairs))

	for i := range samples {
		for j := i + 1; j < len(samples); j++ {
			for _, a := range samples[i].Days {
				b, ok := findDay(samples[j].Days, a.DayNumber)
				if !ok {
					continue
				}
				for _, ea := range a.Exercises {
					if eb, ok := findExercise(b, ea.PatternID); ok {
						r.SharedSlots++
						if sameLoad(ea.TargetWeightKg, eb.TargetWeightKg) {
							r.SameLoad++
						}
					}
				}
			}
		}
	}
	return r
}

// Movement directions, relative to the last load carried before the week.
const (
	Up   = "up"
	Hold = "hold"
	Down = "down"
	// New is a movement with no comparable load before this week.
	New = "new"
)

// Row is one movement both weeks put on the same day.
type Row struct {
	Day      int
	Movement string
	// Last is the load it was last carried at, on the ladder both sides use;
	// nil when there is no comparable history.
	Last     *float64
	Real     *float64
	Gen      *float64
	RealMove string
	GenMove  string
}

// DayMatch is one day of the real week beside the generated one.
type DayMatch struct {
	Day     int
	Real    []string
	Gen     []string
	Overlap Ratio
}

// Backtest is a generated week beside the plan that was actually trained from.
type Backtest struct {
	Week        int
	Days        []DayMatch
	WeekOverlap Ratio
	// NotReached is the real week's days the generated week has no day for. A
	// run that stopped after Push is not scored on Legs: they count in none of
	// RealSlots, Recalled and WeekOverlap.
	NotReached []int
	// RealSlots is the real week's (day, movement) pairs on the days reached;
	// Recalled is how many of them the generated week also put on that day.
	RealSlots int
	Recalled  int
	Rows      []Row
	// SameLoad counts rows with the same load, out of Rows.
	SameLoad int
	// SameMove counts rows where the generated load moved the same way the real one did
	// (up, hold, down, or both new), out of MoveCompared: rows where both sides
	// have a direction.
	SameMove     int
	MoveCompared int
}

// Recall is Recalled over RealSlots.
func (b Backtest) Recall() float64 { return ratio(b.Recalled, b.RealSlots) }

// LoadMatch is SameLoad over Rows.
func (b Backtest) LoadMatch() float64 { return ratio(b.SameLoad, len(b.Rows)) }

// SameLoadOfReal is SameLoad over RealSlots: a movement of the real plan that
// the generated day did not keep counts as a miss, so keeping fewer of them cannot score
// higher than keeping them at the wrong load.
func (b Backtest) SameLoadOfReal() float64 { return ratio(b.SameLoad, b.RealSlots) }

// MoveMatch is SameMove over MoveCompared.
func (b Backtest) MoveMatch() float64 { return ratio(b.SameMove, b.MoveCompared) }

// Compare puts a generated week beside the real one. f must be the facts as of
// that week, so LastCarried is what had been lifted before it, not after.
func Compare(week int, gen, real []workout.PlanDay, f validate.Facts) Backtest {
	b := Backtest{Week: week}
	realSet, genSet := map[string]bool{}, map[string]bool{}
	for _, rd := range real {
		gd, reached := findDay(gen, rd.DayNumber)
		if !reached {
			b.NotReached = append(b.NotReached, rd.DayNumber)
			continue
		}
		rm, gm := movements(rd), movements(gd)
		b.Days = append(b.Days, DayMatch{Day: rd.DayNumber, Real: sortedKeys(rm), Gen: sortedKeys(gm), Overlap: Ratio(jaccard(rm, gm))})
		for id := range rm {
			realSet[id] = true
			b.RealSlots++
			if gm[id] {
				b.Recalled++
			}
		}
		for id := range gm {
			genSet[id] = true
		}
		for _, re := range rd.Exercises {
			ge, ok := findExercise(gd, re.PatternID)
			if !ok {
				continue
			}
			row := Row{Day: rd.DayNumber, Movement: re.PatternID, Real: re.TargetWeightKg, Gen: ge.TargetWeightKg}
			var realOK, genOK bool
			row.Last, row.RealMove, realOK = Direction(re, f)
			var genLast *float64
			genLast, row.GenMove, genOK = Direction(ge, f)
			if row.Last == nil {
				row.Last = genLast
			}
			if sameLoad(re.TargetWeightKg, ge.TargetWeightKg) {
				b.SameLoad++
			}
			if realOK && genOK {
				b.MoveCompared++
				if row.RealMove == row.GenMove {
					b.SameMove++
				}
			}
			b.Rows = append(b.Rows, row)
		}
	}
	for _, gd := range gen {
		if _, ok := findDay(real, gd.DayNumber); !ok {
			b.Days = append(b.Days, DayMatch{Day: gd.DayNumber, Gen: sortedKeys(movements(gd))})
			for id := range movements(gd) {
				genSet[id] = true
			}
		}
	}
	sort.Slice(b.Days, func(i, j int) bool { return b.Days[i].Day < b.Days[j].Day })
	b.WeekOverlap = Ratio(jaccard(realSet, genSet))
	return b
}

// Direction is which way a prescribed load moved from the last one carried:
// Up, Hold, Down, or New for a movement with no history. last is the load it is
// measured from. ok is false when there is no telling: no load prescribed, or
// history on a different ladder, or history whose ladder nobody can vouch for.
func Direction(e workout.PlanExercise, f validate.Facts) (last *float64, move string, ok bool) {
	c, seen := f.LastCarried[e.PatternID]
	if !seen {
		return nil, New, true
	}
	if e.TargetWeightKg == nil || c.Outgrown {
		return nil, "", false
	}
	first := ""
	if impls := f.MovementImplements[e.PatternID]; len(impls) > 0 {
		first = impls[0]
	}
	have, was := e.Implement, c.Implement
	if have == "" {
		have = first
	}
	if was == "" {
		was = first
	}
	if have != was {
		return nil, "", false
	}
	base := c.TopKg
	if base == 0 {
		base = c.LoadKg
	}
	diff := *e.TargetWeightKg - base
	// On an assist stack a bigger number is more help from the machine, which
	// is an easier set, so the direction is reversed.
	if f.Implements[have].Inverted {
		diff = -diff
	}
	switch {
	case math.Abs(diff) < 0.01:
		move = Hold
	case diff > 0:
		move = Up
	default:
		move = Down
	}
	return &base, move, true
}

func movements(d workout.PlanDay) map[string]bool {
	out := map[string]bool{}
	for _, e := range d.Exercises {
		out[e.PatternID] = true
	}
	return out
}

func findDay(days []workout.PlanDay, n int) (workout.PlanDay, bool) {
	for _, d := range days {
		if d.DayNumber == n {
			return d, true
		}
	}
	return workout.PlanDay{}, false
}

func findExercise(d workout.PlanDay, id string) (workout.PlanExercise, bool) {
	for _, e := range d.Exercises {
		if e.PatternID == id {
			return e, true
		}
	}
	return workout.PlanExercise{}, false
}

// jaccard is |a∩b| / |a∪b|. Two empty sets are identical.
func jaccard(a, b map[string]bool) float64 {
	union := len(a)
	inter := 0
	for id := range b {
		if a[id] {
			inter++
		} else {
			union++
		}
	}
	if union == 0 {
		return 1
	}
	return float64(inter) / float64(union)
}

// meanPairwise is the mean Jaccard over every pair of sets; NaN under two.
func meanPairwise(sets []map[string]bool) float64 {
	sum, n := 0.0, 0
	for i := range sets {
		for j := i + 1; j < len(sets); j++ {
			sum += jaccard(sets[i], sets[j])
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

func sameLoad(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Abs(*a-*b) < 0.01
}

func ratioF(sum float64, n int) float64 {
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

func ratio(n, d int) float64 {
	if d == 0 {
		return math.NaN()
	}
	return float64(n) / float64(d)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
