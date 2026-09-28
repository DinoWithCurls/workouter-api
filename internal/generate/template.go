package generate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"workouter-api/internal/eval"
	"workouter-api/internal/prompt"
)

// TemplateNotes writes a note for every slot from its facts alone, with no
// model. It is the zero-token alternative agent 2 is measured against: it
// cannot contradict a number because every number in it is read off the facts,
// and it says the same thing every time. What it cannot do is coach.
func TemplateNotes(slots []prompt.SlotFacts, holdsAll bool) Notes {
	n := Notes{BySlot: map[string]string{}}
	newCount := 0
	for _, sf := range slots {
		var parts []string
		if !sf.KnowsImplement {
			switch sf.Implement {
			case "dumbbell":
				parts = append(parts, "One dumbbell in each hand.")
			case "plate_loaded", "smith_bar":
				parts = append(parts, "Both sides added together.")
			case "assist_stack":
				parts = append(parts, "Assist: a bigger number is easier.")
			}
		}
		last := ""
		if len(sf.Last) > 0 {
			last = repsOf(sf.Last[0].Reps)
		}
		top := topRep(sf.Reps)
		switch sf.Move {
		case eval.New:
			newCount++
			parts = append(parts, "New: this week finds your working load. Start light and stop with reps in reserve.")
		case prompt.MoveBack:
			parts = append(parts, "Back after time out for pain. Stop the set if it hurts.")
		case eval.Up:
			verb := "Up from"
			if sf.Inverted {
				verb = "Less assist than"
			}
			parts = append(parts, fmt.Sprintf("%s %s: %s last time.", verb, kgOf(sf.From), last))
		case eval.Hold:
			parts = append(parts, fmt.Sprintf("Held at %s: %s last time.", kgOf(sf.From), last))
			// A limited load does not move up whatever the reps, so it is not
			// promised a step.
			if !holdsAll && len(sf.Limits) == 0 && top != "" {
				parts = append(parts, fmt.Sprintf("Hit %s on every set and it moves up.", top))
			}
		case eval.Down:
			parts = append(parts, fmt.Sprintf("Down from %s.", kgOf(sf.From)))
		case prompt.MoveOther:
			parts = append(parts, "Last done on another machine, so find the load again.")
		case prompt.MoveBodyweight:
			if last != "" {
				parts = append(parts, fmt.Sprintf("%s last time.", last))
			}
			if top != "" {
				parts = append(parts, fmt.Sprintf("Hit %s on every set.", top))
			}
		}
		if len(sf.Last) > 0 && dropsAcrossSets(sf.Last[0].Reps) {
			parts = append(parts, "The drop across sets is pacing: rest the full time and don't empty the first set.")
		}
		for _, l := range sf.Limits {
			parts = append(parts, limitSentence(l))
		}
		n.BySlot[sf.Key] = strings.Join(parts, " ")
	}
	n.Coach = "Order as listed: big presses and pulls first, arms and core last."
	switch {
	case holdsAll:
		n.Coach += " All loads hold this week, as you asked."
	case newCount > 0:
		n.Coach += fmt.Sprintf(" %d new movements this week: start them light.", newCount)
	}
	return n
}

func repsOf(r []int) string {
	s := make([]string, len(r))
	for i, v := range r {
		s[i] = strconv.Itoa(v)
	}
	return strings.Join(s, "/")
}

var number = regexp.MustCompile(`\d+`)

// topRep is the top of a rep target: "10" for "8-10".
func topRep(reps string) string {
	all := number.FindAllString(reps, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

// dropsAcrossSets is a first set at least three reps above the last.
func dropsAcrossSets(r []int) bool {
	return len(r) >= 2 && r[0]-r[len(r)-1] >= 3
}

func kgOf(w *float64) string {
	if w == nil {
		return "the last load"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", *w), "0"), ".") + "kg"
}

var dated = regexp.MustCompile(`-\d{4}(-\d{2}){0,2}$`)

// limitSentence turns "front-shoulder-pain-recurrence (hold)" into a sentence;
// a limit already written as one passes through.
func limitSentence(l string) string {
	if !strings.HasSuffix(l, ")") {
		return strings.ToUpper(l[:1]) + l[1:] + "."
	}
	id := l[:strings.LastIndex(l, " (")]
	name := strings.ReplaceAll(dated.ReplaceAllString(id, ""), "-", " ")
	return fmt.Sprintf("Watch the %s: stop the set if it speaks up.", name)
}
