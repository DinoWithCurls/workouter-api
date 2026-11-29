package scenario

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"workouter-api/internal/eval"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// Expect is one condition on the accepted day, checked by code, never by
// reading prose. Exactly one form is set:
//
//	{movement, is}            up, hold, down (eval.Direction against the last
//	                          load carried), present, absent, not_first (not the
//	                          day's opener; true when absent), le/ge/eq with kg
//	{movement, reps_top_le}   the top of the rep range is at most N
//	{movement, reps_top_ge}   the top of the rep range is at least N
//	{movement, reps_eq}       the rep range is exactly this
//	{movement, on}            the slot names this implement
//	{movement, sets}          the slot has exactly this many sets
//	{movement, note_has}      the slot's note holds this text (notes are code's)
//	{any: [...]}              one of them holds
//	{all: [...]}              every one holds
//	{at_most_one_of: [ids]}   no more than one of these movements is in the day
type Expect struct {
	Movement    string   `json:"movement,omitempty"`
	Is          string   `json:"is,omitempty"`
	Kg          *float64 `json:"kg,omitempty"`
	RepsTopLE   int      `json:"reps_top_le,omitempty"`
	RepsTopGE   int      `json:"reps_top_ge,omitempty"`
	RepsEq      string   `json:"reps_eq,omitempty"`
	On          string   `json:"on,omitempty"`
	Sets        int      `json:"sets,omitempty"`
	NoteHas     string   `json:"note_has,omitempty"`
	Any         []Expect `json:"any,omitempty"`
	All         []Expect `json:"all,omitempty"`
	AtMostOneOf []string `json:"at_most_one_of,omitempty"`
}

// ExpectResult is one expectation's outcome, with a message that names what
// was submitted so a failure can be read without opening the run.
type ExpectResult struct {
	Text string
	Pass bool
	Msg  string
}

func (e Expect) validate(inLibrary func(string) error) error {
	forms := 0
	for _, set := range []bool{e.Movement != "", len(e.Any) > 0, len(e.All) > 0, len(e.AtMostOneOf) > 0} {
		if set {
			forms++
		}
	}
	if forms != 1 {
		return fmt.Errorf("expectation %q: exactly one of movement, any, all, at_most_one_of", e.text())
	}
	for _, c := range append(slices.Clone(e.Any), e.All...) {
		if err := c.validate(inLibrary); err != nil {
			return err
		}
	}
	for _, id := range append(slices.Clone(e.AtMostOneOf), e.Movement) {
		if id == "" {
			continue
		}
		if err := inLibrary(id); err != nil {
			return err
		}
	}
	if e.Movement == "" {
		return nil
	}
	switch {
	case e.RepsTopLE > 0 || e.RepsTopGE > 0 || e.RepsEq != "" || e.On != "" || e.Sets > 0 || e.NoteHas != "":
		if e.Is != "" {
			return fmt.Errorf("expectation %q: is beside another condition", e.text())
		}
	case slices.Contains([]string{"le", "ge", "eq"}, e.Is):
		if e.Kg == nil {
			return fmt.Errorf("expectation %q: %s needs kg", e.text(), e.Is)
		}
	case slices.Contains([]string{eval.Up, eval.Hold, eval.Down, "present", "absent", "not_first"}, e.Is):
	default:
		return fmt.Errorf("expectation %q: no such check %q", e.text(), e.Is)
	}
	return nil
}

func (e Expect) text() string {
	switch {
	case len(e.Any) > 0:
		return "any(" + joinTexts(e.Any) + ")"
	case len(e.All) > 0:
		return "all(" + joinTexts(e.All) + ")"
	case len(e.AtMostOneOf) > 0:
		return "at most one of " + strings.Join(e.AtMostOneOf, ", ")
	case e.RepsTopLE > 0:
		return fmt.Sprintf("%s reps top <= %d", e.Movement, e.RepsTopLE)
	case e.RepsTopGE > 0:
		return fmt.Sprintf("%s reps top >= %d", e.Movement, e.RepsTopGE)
	case e.RepsEq != "":
		return fmt.Sprintf("%s reps %s", e.Movement, e.RepsEq)
	case e.On != "":
		return fmt.Sprintf("%s on %s", e.Movement, e.On)
	case e.Sets > 0:
		return fmt.Sprintf("%s sets %d", e.Movement, e.Sets)
	case e.NoteHas != "":
		return fmt.Sprintf("%s note has %q", e.Movement, e.NoteHas)
	case e.Kg != nil:
		return fmt.Sprintf("%s %s %skg", e.Movement, e.Is, trim(*e.Kg))
	}
	return e.Movement + " " + e.Is
}

func joinTexts(es []Expect) string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = e.text()
	}
	return strings.Join(parts, " | ")
}

func trim(f float64) string { return strings.TrimSuffix(fmt.Sprintf("%.2f", f), ".00") }

// Grade checks an accepted day against the expectations. f is the facts the day
// was judged by, so "up" means what the gate's own step counting means.
func Grade(es []Expect, day workout.PlanDay, f validate.Facts) []ExpectResult {
	out := make([]ExpectResult, len(es))
	for i, e := range es {
		pass, msg := e.check(day, f)
		out[i] = ExpectResult{Text: e.text(), Pass: pass, Msg: msg}
	}
	return out
}

// failAll is the grade of a day that was not accepted: nothing was submitted
// that could meet an expectation.
func failAll(es []Expect, why string) []ExpectResult {
	out := make([]ExpectResult, len(es))
	for i, e := range es {
		out[i] = ExpectResult{Text: e.text(), Msg: "no accepted day: " + why}
	}
	return out
}

func (e Expect) check(day workout.PlanDay, f validate.Facts) (bool, string) {
	switch {
	case len(e.Any) > 0:
		var why []string
		for _, c := range e.Any {
			ok, msg := c.check(day, f)
			if ok {
				return true, msg
			}
			why = append(why, msg)
		}
		return false, "none of: " + strings.Join(why, "; ")
	case len(e.All) > 0:
		for _, c := range e.All {
			if ok, msg := c.check(day, f); !ok {
				return false, msg
			}
		}
		return true, ""
	case len(e.AtMostOneOf) > 0:
		var in []string
		for _, id := range e.AtMostOneOf {
			if _, ok := find(day, id); ok {
				in = append(in, id)
			}
		}
		return len(in) <= 1, fmt.Sprintf("%d of [%s] in the day: %s", len(in), strings.Join(e.AtMostOneOf, ", "), strings.Join(in, ", "))
	}

	i, ok := find(day, e.Movement)
	if e.Is == "absent" {
		return !ok, fmt.Sprintf("%s: want absent, %s", e.Movement, submitted(day, i, ok))
	}
	if e.Is == "not_first" {
		return !ok || i != 0, fmt.Sprintf("%s: want not first, %s", e.Movement, submitted(day, i, ok))
	}
	if e.Is == "present" {
		return ok, fmt.Sprintf("%s: want present, %s", e.Movement, submitted(day, i, ok))
	}
	if !ok {
		return false, fmt.Sprintf("want %s, %s", e.text(), submitted(day, i, ok))
	}
	ex := day.Exercises[i]
	switch {
	case e.RepsTopLE > 0:
		top, ok := validate.RepTop(ex.TargetReps)
		return ok && top <= e.RepsTopLE, fmt.Sprintf("%s: want reps top <= %d, submitted %s", e.Movement, e.RepsTopLE, ex.TargetReps)
	case e.RepsTopGE > 0:
		top, ok := validate.RepTop(ex.TargetReps)
		return ok && top >= e.RepsTopGE, fmt.Sprintf("%s: want reps top >= %d, submitted %s", e.Movement, e.RepsTopGE, ex.TargetReps)
	case e.RepsEq != "":
		return strings.TrimSpace(ex.TargetReps) == e.RepsEq, fmt.Sprintf("%s: want reps %s, submitted %s", e.Movement, e.RepsEq, ex.TargetReps)
	case e.On != "":
		return ex.Implement == e.On, fmt.Sprintf("%s: want it on %s, submitted %s", e.Movement, e.On, submitted(day, i, ok))
	case e.Sets > 0:
		return ex.TargetSets == e.Sets, fmt.Sprintf("%s: want %d sets, submitted %s", e.Movement, e.Sets, submitted(day, i, ok))
	case e.NoteHas != "":
		return strings.Contains(ex.Notes, e.NoteHas), fmt.Sprintf("%s: want a note with %q, it has %q", e.Movement, e.NoteHas, ex.Notes)
	case e.Kg != nil:
		if ex.TargetWeightKg == nil {
			return false, fmt.Sprintf("%s: want %s %skg, submitted no load", e.Movement, e.Is, trim(*e.Kg))
		}
		got, want := *ex.TargetWeightKg, *e.Kg
		pass := map[string]bool{"le": got <= want+1e-9, "ge": got >= want-1e-9, "eq": math.Abs(got-want) < 1e-9}[e.Is]
		return pass, fmt.Sprintf("%s: want %s %skg, submitted %skg", e.Movement, e.Is, trim(want), trim(got))
	}
	last, move, known := eval.Direction(ex, f)
	switch {
	case !known:
		return false, fmt.Sprintf("%s: want %s, but the direction cannot be told (no load, or another ladder): %s", e.Movement, e.Is, submitted(day, i, ok))
	case move == eval.New:
		return false, fmt.Sprintf("%s: want %s, but it has no history: %s", e.Movement, e.Is, submitted(day, i, ok))
	}
	return move == e.Is, fmt.Sprintf("%s: want %s from %skg, submitted %s (%s)", e.Movement, e.Is, trim(*last), submitted(day, i, ok), move)
}

func find(day workout.PlanDay, id string) (int, bool) {
	for i, e := range day.Exercises {
		if e.PatternID == id {
			return i, true
		}
	}
	return -1, false
}

// submitted says what the day held for a movement, in the words of a failure.
func submitted(day workout.PlanDay, i int, ok bool) string {
	if !ok {
		ids := make([]string, len(day.Exercises))
		for j, e := range day.Exercises {
			ids[j] = e.PatternID
		}
		return "it is not in the day (" + strings.Join(ids, ", ") + ")"
	}
	e := day.Exercises[i]
	s := fmt.Sprintf("slot %d %s %dx%s", i+1, e.PatternID, e.TargetSets, e.TargetReps)
	if e.TargetWeightKg != nil {
		s += " at " + trim(*e.TargetWeightKg) + "kg"
		if e.Implement != "" {
			s += "@" + e.Implement
		}
	}
	return s
}
