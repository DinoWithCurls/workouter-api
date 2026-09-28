package generate

import "workouter-api/internal/model"

// Plan is a generated week in the app's Plan schema (workouter/src/schema/index.ts),
// so it imports through the same path a pasted week does. Every field the schema
// requires is present; coachNotes and notes are prose, and prose is agent 2's,
// which does not exist yet.
type Plan struct {
	Week        int    `json:"week"`
	Phase       string `json:"phase"`
	GeneratedAt string `json:"generatedAt"`
	CoachNotes  string `json:"coachNotes"`
	Days        []Day  `json:"days"`
}

type Day struct {
	DayNumber int        `json:"dayNumber"`
	Label     string     `json:"label"`
	Exercises []Exercise `json:"exercises"`
}

type Exercise struct {
	PatternID      string   `json:"patternId"`
	TargetSets     int      `json:"targetSets"`
	TargetReps     string   `json:"targetReps"`
	TargetWeightKg *float64 `json:"targetWeightKg"`
	RestSeconds    int      `json:"restSeconds"`
	Notes          string   `json:"notes"`
	Implement      string   `json:"implement,omitempty"`
}

// Details is what rendering needs beyond the decisions. *prompt.Context is the
// real one.
type Details interface {
	Phase() string
	Rest(patternID string) int
	Returning() map[string]bool
}

// ReturnNote is on an exercise that is back after time out for pain. The return
// rule (2026-09-15) asks for one; until agent 2 writes the notes, this is the
// sentence code writes.
const ReturnNote = "Back after time out for pain. Stop if it hurts."

// Render turns decided days into the app's plan, with agent 2's notes merged in
// by slot key. Notes are text only: nothing in n can reach a number. A zero
// Notes renders a plan with no prose, which is what a week gets when agent 2
// failed -- the decisions passed their checks, and prose is not a safety check.
func Render(week int, days []model.PlanDay, d Details, generatedAt string, n Notes) Plan {
	returning := d.Returning()
	p := Plan{Week: week, Phase: d.Phase(), GeneratedAt: generatedAt, CoachNotes: n.Coach}
	for _, day := range days {
		out := Day{DayNumber: day.DayNumber, Label: day.Label}
		for i, e := range day.Exercises {
			ex := Exercise{
				PatternID:      e.PatternID,
				TargetSets:     e.TargetSets,
				TargetReps:     e.TargetReps,
				TargetWeightKg: e.TargetWeightKg,
				RestSeconds:    d.Rest(e.PatternID),
				Implement:      e.Implement,
			}
			ex.Notes = n.BySlot[model.SlotKey(day.DayNumber, i+1)]
			if ex.Notes == "" && returning[e.PatternID] {
				ex.Notes = ReturnNote
			}
			out.Exercises = append(out.Exercises, ex)
		}
		p.Days = append(p.Days, out)
	}
	return p
}
