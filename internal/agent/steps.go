package agent

import (
	"fmt"
	"strings"

	"workouter-api/internal/daycontext"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// The agent reports what it does as steps, in words a lifter reads. They are
// made here, by code, from the tool calls and the checks' ids; the model writes
// none of them and is sent none of them. A finding's own message is written
// for the model and is never shown.

// step reports one line for a day, when someone is listening.
func (a *Agent) step(day int, format string, args ...any) {
	if a.Step != nil {
		a.Step(day, fmt.Sprintf(format, args...))
	}
}

// startStep is "Planning Day 3 · Legs"; a day with no type is "Planning Day 3".
func (a *Agent) startStep(day int) {
	if label := a.Week.DayLabel(day); label != "" && label != fmt.Sprintf("Day %d", day) {
		a.step(day, "Planning Day %d · %s", day, label)
		return
	}
	a.step(day, "Planning Day %d", day)
}

// historyStep is the line after get_history. A movement the library does not
// know has no history to show either.
func (a *Agent) historyStep(day int, id string, weeks int, answer string) {
	name := a.Week.MovementName(id)
	switch {
	case name == "":
		a.step(day, "No history yet for that movement")
	case daycontext.NoHistory(answer):
		a.step(day, "No history yet for %s", name)
	case weeks == 1:
		a.step(day, "Looked up 1 week of %s", name)
	default:
		a.step(day, "Looked up %d weeks of %s", weeks, name)
	}
}

// acceptedStep is "Day 3 accepted: 6 exercises".
func (a *Agent) acceptedStep(day int, pd workout.PlanDay) {
	if n := len(pd.Exercises); n == 1 {
		a.step(day, "Day %d accepted: 1 exercise", day)
	} else {
		a.step(day, "Day %d accepted: %d exercises", day, n)
	}
}

// refusedStep is "Checked the plan: <what broke>. Fixing it." It names at most
// two things, each by its check, and counts the rest.
func (a *Agent) refusedStep(day int, pd workout.PlanDay, findings []validate.Finding) {
	var phrases []string
	seen, unknown, unknownAt := map[string]bool{}, 0, -1
	for _, f := range findings {
		if f.Severity != validate.Error {
			continue
		}
		tmpl, ok := checkPhrase[f.Check]
		if !ok {
			if unknown == 0 {
				unknownAt = len(phrases)
				phrases = append(phrases, "")
			}
			unknown++
			continue
		}
		p := strings.ReplaceAll(tmpl, "%s", a.exerciseName(pd, f.Where))
		if !seen[p] {
			seen[p] = true
			phrases = append(phrases, p)
		}
	}
	if unknown > 0 {
		phrases[unknownAt] = "1 thing to fix"
		if unknown > 1 {
			phrases[unknownAt] = fmt.Sprintf("%d things to fix", unknown)
		}
	}
	switch {
	case len(phrases) == 0:
		a.step(day, "Checked the plan: it was not in the expected shape. Fixing it.")
	case len(phrases) == 1:
		a.step(day, "Checked the plan: %s. Fixing it.", phrases[0])
	case len(phrases) == 2:
		a.step(day, "Checked the plan: %s and %s. Fixing it.", phrases[0], phrases[1])
	default:
		a.step(day, "Checked the plan: %s, %s and %d more. Fixing it.", phrases[0], phrases[1], len(phrases)-2)
	}
}

// exerciseName is the display name of the exercise a finding's Where points at
// ("day 3 slot 2"), or "an exercise" where it points at the day or the id is
// not one the library knows.
func (a *Agent) exerciseName(pd workout.PlanDay, where string) string {
	var d, slot int
	if _, err := fmt.Sscanf(where, "day %d slot %d", &d, &slot); err == nil && slot >= 1 && slot <= len(pd.Exercises) {
		if name := a.Week.MovementName(pd.Exercises[slot-1].PatternID); name != "" {
			return name
		}
	}
	return "an exercise"
}

// checkPhrase is what each check that can refuse a day says to a lifter; %s is
// the exercise it was about. A check without a phrase is counted ("2 things to
// fix") rather than shown, and TestEveryRefusingCheckHasAPhrase fails until it
// has one.
var checkPhrase = map[string]string{
	"constraint":    "%s breaks an open issue or a hold",
	"duplicate":     "%s is in the day twice",
	"excluded":      "%s is an excluded movement",
	"first-load":    "the first load on %s is off",
	"frequency":     "%s is on too many days this week",
	"implement":     "%s is on the wrong equipment",
	"load":          "%s has no load",
	"mid-week-rise": "the load on %s rises inside the week",
	"movement":      "%s isn't allowed on this day",
	"no-load":       "%s has no load",
	"pain-override": "the load on %s is above what an open issue allows",
	"reduction":     "the load on %s drops for no reason",
	"reps":          "the reps on %s are not valid",
	"reps-lowered":  "the reps on %s come down at a load that did not",
	"rung":          "the load on %s is not a weight the gym has",
	"sets":          "the sets on %s are not valid",
	"shape":         "the day has the wrong number of exercises",
	"step-size":     "the load on %s climbs too far in a week",
	"swaps":         "the day swaps too many of last week's movements",
	"week-shape":    "the week's shape is off",
}
