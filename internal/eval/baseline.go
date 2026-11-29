package eval

import (
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// The yardstick is the week with no model in it: last week's plan, each load
// the allowed-load column gives taken to the letter. A generated week that cannot beat
// it has decided nothing the code had not already said, so what it adds is
// measured as a margin over the yardstick, not as a score.

// LiteralLoad is the load a literal reading of the allowed-load column gives for a movement.
type LiteralLoad struct {
	Kg        float64
	Implement string
}

// RulesBaseline is prev with every loaded exercise the line has an entry for
// (take) moved to that entry's load and implement. An exercise the line does
// not list keeps last week's load, which is what the line's silence means.
func RulesBaseline(prev []workout.PlanDay, take func(id string) (LiteralLoad, bool)) []workout.PlanDay {
	out := make([]workout.PlanDay, len(prev))
	for i, d := range prev {
		out[i] = d
		out[i].Exercises = make([]workout.PlanExercise, len(d.Exercises))
		for j, e := range d.Exercises {
			if t, ok := take(e.PatternID); ok && e.TargetWeightKg != nil {
				kg := t.Kg
				e.TargetWeightKg, e.Implement = &kg, t.Implement
			}
			out[i].Exercises[j] = e
		}
	}
	return out
}

// OnDaysOf is days cut to the day numbers like has. A run that stopped after
// Push is held to the yardstick's Push, not its whole week.
func OnDaysOf(days, like []workout.PlanDay) []workout.PlanDay {
	var out []workout.PlanDay
	for _, d := range days {
		if _, ok := findDay(like, d.DayNumber); ok {
			out = append(out, d)
		}
	}
	return out
}

// Departure is a slot the sample and the yardstick both hold, at different
// loads: the only place the sample's own judgement shows.
type Departure struct {
	Day      int
	Movement string
	// Last is the load it was last carried at, nil when there is no comparable
	// history; Hint is the yardstick's load, Real his, Gen the sample's.
	Last, Hint, Real, Gen *float64
	// Lifted is what the log says he did on the movement, "" without a log.
	Lifted string
}

// Departures is how a sample's loads stand against the yardstick's, slot by slot.
type Departures struct {
	// Shared is the (day, movement) slots both hold; SameAsHint and Departed
	// split them by load.
	Shared, SameAsHint, Departed int
	// DepartureMatched and HintMatched count the departed slots where the
	// sample's load, or the yardstick's, is the load he planned. A departure
	// that matched him is judgement that paid; one the hint matched is judgement
	// that cost.
	DepartureMatched, HintMatched int
	Rows                          []Departure
}

// Depart lines a sample's days up with the yardstick's. real is his plan for
// the week, nil when there is none (nothing then matches him); lifted is what
// he did per movement, nil without a log.
func Depart(gen, rulesWeek, real []workout.PlanDay, f validate.Facts, lifted map[string]LoggedLoad) Departures {
	var d Departures
	for _, gd := range gen {
		yd, ok := findDay(rulesWeek, gd.DayNumber)
		if !ok {
			continue
		}
		rd, _ := findDay(real, gd.DayNumber)
		for _, ge := range gd.Exercises {
			ye, ok := findExercise(yd, ge.PatternID)
			if !ok {
				continue
			}
			d.Shared++
			if sameLoad(ge.TargetWeightKg, ye.TargetWeightKg) {
				d.SameAsHint++
				continue
			}
			d.Departed++
			re, _ := findExercise(rd, ge.PatternID)
			if re.TargetWeightKg != nil && sameLoad(ge.TargetWeightKg, re.TargetWeightKg) {
				d.DepartureMatched++
			}
			if re.TargetWeightKg != nil && sameLoad(ye.TargetWeightKg, re.TargetWeightKg) {
				d.HintMatched++
			}
			last, _, _ := Direction(ye, f)
			d.Rows = append(d.Rows, Departure{Day: gd.DayNumber, Movement: ge.PatternID, Last: last,
				Hint: ye.TargetWeightKg, Real: re.TargetWeightKg, Gen: ge.TargetWeightKg, Lifted: lifted[ge.PatternID].String()})
		}
	}
	return d
}
