package prompt

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"workouter-api/internal/eval"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// Agent 2 writes the notes: a line for every slot and a coachNotes for the top
// of the week, about a week that agent 1 decided and the validator passed.
//
// # What it is given, and what it is not
//
// Design §4 gives agent 2 "the decided week, note discipline, why each load
// moved" and nothing else: no progression rules, no ladders, no library, no
// raw history. The judgment has already been made. What a note needs is the
// FACTS behind each decision -- how the load moved, what the last sessions
// looked like, what limit applies -- and code computes those, so the writer is
// never asked to re-derive a decision it did not make and might disagree with.
//
// The facts line is also what a note is checked against: a weight a note names
// must be one its slot's facts contain (validate.Notes).

// NotesRulesPath is agent 2's rules document, the counterpart of
// RULES_OF_CREATION.md.
const NotesRulesPath = "RULES_FOR_NOTES.md"

// SlotFacts is what code knows about one slot of a decided week: the facts
// behind its note. Agent 2's facts lines are rendered from it, and so are the
// template notes (generate.TemplateNotes), so the two are judged on the same
// facts.
type SlotFacts struct {
	Key       string
	Day       int
	DayLabel  string
	PatternID string
	Name      string
	Implement string
	Sets      int
	Reps      string
	Kg        *float64
	Inverted  bool
	// Move is how the load moved from the last one carried: eval's Up, Hold,
	// Down and New, or MoveBack, MoveOther, MoveBodyweight.
	Move string
	// From is the load Move is measured from.
	From *float64
	// Last is the most recent history rows, newest first, at most two.
	Last []store.Digest
	// KnowsImplement says the history already shows this implement, so how
	// to read its number needs no saying.
	KnowsImplement bool
	// Limits names what binds this movement this week, beyond a hold on
	// everything, which is said once for the week.
	Limits []string
	// Allowed is every weight a note on this slot may name.
	Allowed []float64
}

// The moves eval.Direction does not have.
const (
	MoveBack       = "back"       // returning after time out for pain
	MoveOther      = "other"      // last done on another implement
	MoveBodyweight = "bodyweight" // no load to move
)

// SlotFacts computes the facts for every slot of days.
func (c *Context) SlotFacts(days []model.PlanDay) []SlotFacts {
	f := c.Facts()
	returning := c.Returning()
	names := c.lib.ByID()
	var out []SlotFacts
	for _, d := range days {
		for i, e := range d.Exercises {
			sf := SlotFacts{
				Key: model.SlotKey(d.DayNumber, i+1), Day: d.DayNumber, DayLabel: d.Label,
				PatternID: e.PatternID, Name: e.PatternID, Implement: c.implementOf(e),
				Sets: e.TargetSets, Reps: e.TargetReps, Kg: e.TargetWeightKg,
				Allowed: c.allowedKg(e), Limits: c.limitsOn(e.PatternID, f),
			}
			if p, ok := names[e.PatternID]; ok {
				sf.Name = p.Name
			}
			sf.Inverted = c.gym.Implements[sf.Implement].Inverted
			rows := c.hist[e.PatternID]
			for j := len(rows) - 1; j >= 0 && len(sf.Last) < 2; j-- {
				sf.Last = append(sf.Last, rows[j])
			}
			for _, g := range rows {
				if g.Implement != nil && *g.Implement == sf.Implement {
					sf.KnowsImplement = true
				}
			}
			switch last, move, ok := eval.Direction(e, f); {
			case returning[e.PatternID]:
				sf.Move = MoveBack
			case !ok && e.TargetWeightKg == nil:
				sf.Move = MoveBodyweight
			case !ok:
				sf.Move = MoveOther
			default:
				sf.Move, sf.From = move, last
			}
			out = append(out, sf)
		}
	}
	return out
}

// Notes is agent 2's request for a decided week, and the facts its reply is
// checked against.
func (c *Context) Notes(days []model.PlanDay) (Request, validate.NoteFacts, error) {
	facts := validate.NoteFacts{Kg: map[string][]float64{}}
	slots := c.SlotFacts(days)

	var week strings.Builder
	fmt.Fprintf(&week, "WEEK %d — decided and checked. Every number below is final.\n", c.target)

	used := map[string]bool{}
	for _, sf := range slots {
		used[sf.Implement] = true
	}
	week.WriteString("\nIMPLEMENTS — how to read the number\n")
	for _, name := range sortedKeys(used) {
		if im, ok := c.gym.Implements[name]; ok && name != "" {
			fmt.Fprintf(&week, "%s: %s\n", name, firstSentence(im.Basis))
		}
	}

	if limits := c.Limits(); len(limits) > 0 {
		week.WriteString("\nLIMITS this week\n")
		for _, l := range limits {
			week.WriteString("- " + l + "\n")
		}
	}

	day := 0
	for _, sf := range slots {
		if sf.Day != day {
			day = sf.Day
			fmt.Fprintf(&week, "\nDAY %d %s\n", sf.Day, sf.DayLabel)
		}
		facts.Slots = append(facts.Slots, sf.Key)
		facts.Kg[sf.Key] = sf.Allowed
		parts := []string{
			fmt.Sprintf("%s %s (%s)", sf.Key, sf.PatternID, sf.Name),
			sf.prescription(),
			sf.moveText(),
		}
		if last := lastExposures(sf.Last); last != "" {
			parts = append(parts, "last: "+last)
		}
		if len(sf.Limits) > 0 {
			parts = append(parts, "limited: "+strings.Join(sf.Limits, ", "))
		}
		week.WriteString(strings.Join(parts, " | ") + "\n")
	}

	var task strings.Builder
	task.WriteString("TASK\n")
	fmt.Fprintf(&task, "Write the notes for week %d. Reply with one JSON object and nothing else:\n", c.target)
	task.WriteString(`{"coachNotes":"<two or three short sentences>","notes":{"<slot>":"<note>", ...}}` + "\n")
	fmt.Fprintf(&task, "One note for every slot, keyed exactly: %s\n", strings.Join(facts.Slots, " "))

	req := Request{Agent: 2, Blocks: []Block{
		{Name: "notes-rules", Text: c.notesRules},
		{Name: "week", Text: strings.TrimSpace(week.String())},
		{Name: "notes-task", Text: strings.TrimSpace(task.String())},
	}}
	if c.notesRules == "" {
		return req, facts, fmt.Errorf("notes: no rules; Source.NotesRules is empty (%s)", NotesRulesPath)
	}
	return req, facts, req.Check()
}

// implementOf is the implement a slot's number is on: the one it names, else
// the movement's first, which is what the app falls back to.
func (c *Context) implementOf(e model.PlanExercise) string {
	if e.Implement != "" {
		return e.Implement
	}
	if impls := c.gym.Movements[e.PatternID]; len(impls) > 0 {
		return impls[0]
	}
	return ""
}

func (sf SlotFacts) prescription() string {
	s := fmt.Sprintf("%d x %s", sf.Sets, sf.Reps)
	if sf.Kg == nil {
		return s + " bodyweight"
	}
	return fmt.Sprintf("%s @ %skg %s", s, trimFloat(*sf.Kg), sf.Implement)
}

// moveText says how the load moved, in eval's terms, so a note and the
// backtest cannot disagree about "up".
func (sf SlotFacts) moveText() string {
	from := ""
	if sf.From != nil {
		from = trimFloat(*sf.From) + "kg"
	}
	switch {
	case sf.Move == MoveBack:
		return "back after time out for pain"
	case sf.Move == MoveBodyweight:
		return "bodyweight"
	case sf.Move == MoveOther:
		return "last done on another implement, so no comparison"
	case sf.Move == eval.New:
		return "new: never logged; this week finds the working load"
	case sf.Move == eval.Hold:
		return "held at " + from
	case sf.Inverted && sf.Move == eval.Up:
		return "less assist than " + from + ", so harder"
	case sf.Inverted && sf.Move == eval.Down:
		return "more assist than " + from + ", so easier"
	case sf.Move == eval.Up:
		return "up from " + from
	default:
		return "down from " + from
	}
}

// lastExposures renders history rows as a facts line does.
func lastExposures(rows []store.Digest) string {
	var out []string
	for _, g := range rows {
		s := fmt.Sprintf("w%d", g.Week)
		if g.Day != nil {
			s += fmt.Sprintf("d%d", *g.Day)
		}
		s += " " + kg(g.CarriedLoadKg) + " " + repList(g.Reps)
		if g.Difficulty != nil && *g.Difficulty != "" {
			s += " " + *g.Difficulty
		}
		if g.Note != nil && strings.TrimSpace(*g.Note) != "" {
			s += fmt.Sprintf(" note %q", oneLine(*g.Note))
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// Limits is every hold and open issue in force for the target week, in words,
// for the LIMITS block. Dated the same way as Constraints.
func (c *Context) Limits() []string {
	var out []string
	for _, h := range c.holds {
		if c.target > 0 && h.Week > c.target {
			continue
		}
		out = append(out, fmt.Sprintf("%s (asked for, %s): %s", h.ID, h.Level, oneLine(h.Text)))
	}
	for _, is := range c.issues {
		if c.target > 0 && is.Week+1 > c.target {
			continue
		}
		// Two sentences of each: what it is and what to do. The rest of an
		// entry argues its case to whoever plans the week, which is agent 1.
		out = append(out, fmt.Sprintf("%s (issue): %s Do: %s", is.ID, shortBasis(oneLine(is.Text)), shortBasis(oneLine(is.Handling))))
	}
	return out
}

// HoldsAll says a hold on every movement is in force for the target week.
func (c *Context) HoldsAll() bool {
	for _, h := range c.holds {
		if strings.EqualFold(h.Scope, "everything") && (c.target <= 0 || h.Week <= c.target) {
			return true
		}
	}
	return false
}

// limitsOn names the limits that bind this movement this week.
func (c *Context) limitsOn(id string, f validate.Facts) []string {
	var out []string
	for _, cs := range f.Constraints {
		if c.target > 0 && cs.FromWeek > c.target {
			continue
		}
		// A limit on everything is said once, in LIMITS, not on every line.
		if !cs.All && cs.Movements[id] {
			out = append(out, fmt.Sprintf("%s (%s)", cs.ID, cs.Level))
		}
	}
	if h, ok := f.HeldAt[id]; ok && (c.target <= 0 || h.SinceWeek < c.target) {
		out = append(out, fmt.Sprintf("an open issue was reported on it; do not go above %skg", trimFloat(h.LoadKg)))
	}
	return out
}

// allowedKg is every weight a note on this slot may name: the prescription,
// what its history shows, a rung either side, and on an assist stack the load
// actually lifted (bodyweight minus the assist).
func (c *Context) allowedKg(e model.PlanExercise) []float64 {
	set := map[float64]bool{}
	for _, g := range c.hist[e.PatternID] {
		for _, w := range []*float64{g.CarriedLoadKg, g.TopLoadKg, g.PrescribedWeightKg} {
			if w != nil {
				set[*w] = true
			}
		}
	}
	if e.TargetWeightKg != nil {
		w := *e.TargetWeightKg
		set[w] = true
		im := c.gym.Implements[c.implementOf(e)]
		for _, n := range neighbours(w, im) {
			set[n] = true
		}
		if im.Inverted && c.bodyweight > 0 {
			set[c.bodyweight] = true
			set[c.bodyweight-w] = true
		}
	}
	out := make([]float64, 0, len(set))
	for w := range set {
		out = append(out, w)
	}
	sort.Float64s(out)
	return out
}

// neighbours is the rung below and the rung above w on an implement's ladder.
func neighbours(w float64, im model.Implement) []float64 {
	ladder := append([]float64(nil), im.Rungs...)
	if im.BeyondStep > 0 && len(ladder) > 0 {
		for top := ladder[len(ladder)-1]; top <= w+im.BeyondStep; {
			top += im.BeyondStep
			ladder = append(ladder, top)
		}
	}
	var out []float64
	for i, r := range ladder {
		if math.Abs(r-w) < 1e-9 {
			if i > 0 {
				out = append(out, ladder[i-1])
			}
			if i+1 < len(ladder) {
				out = append(out, ladder[i+1])
			}
		}
	}
	return out
}

func firstSentence(s string) string {
	for i, r := range s {
		if (r == '.' || r == '!') && (i+1 == len(s) || s[i+1] == ' ') {
			return s[:i+1]
		}
	}
	return s
}
