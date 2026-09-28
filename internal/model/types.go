// Package model holds the shapes shared by every stage of plan generation.
//
// These are deliberately the *generator's* view of the data, not the app's.
// The app's Zod schema is the authority on what a Plan is; this package only
// needs enough of it to read the weeks that already exist on disk.
package model

import "fmt"

// Pattern is one movement in the library. Cues, SpotIt and Youtube are read
// because the file has them, and dropped by the projection: the app renders
// those, so sending them to the model is ~8.7k tokens of nothing.
type Pattern struct {
	ID      string   `json:"id"`
	Muscle  string   `json:"muscle"`
	Name    string   `json:"name"`
	SpotIt  string   `json:"spotIt,omitempty"`
	Youtube string   `json:"youtube,omitempty"`
	Cues    []string `json:"cues,omitempty"`
	// LoadPatterns is what this movement asks of a joint -- deep_knee_flexion,
	// loaded_ankle, horizontal_press and six others. It is what lets an open
	// issue whose handling says "avoid deep loaded knee flexion" become a check
	// instead of a sentence the model resolves by judgement, which it resolved
	// wrongly in every week generated before 2026-09-16. 40 of 72 movements
	// carry at least one.
	//
	// Not sent to the model. A constraint is resolved server-side into the
	// movements it names, and the resolved list is what reaches the prompt: a
	// label the model has to apply itself is the same hope in a new shape (§6).
	LoadPatterns []string `json:"loadPatterns,omitempty"`
}

type Library struct {
	Version  int       `json:"version"`
	Patterns []Pattern `json:"patterns"`
}

func (l Library) ByID() map[string]Pattern {
	m := make(map[string]Pattern, len(l.Patterns))
	for _, p := range l.Patterns {
		m[p.ID] = p
	}
	return m
}

// Implement is how a movement can be loaded here: the ladder of weights that
// actually exist. Every prescribed load must land on a rung.
type Implement struct {
	Label      string    `json:"label"`
	Basis      string    `json:"basis"`
	Note       string    `json:"note,omitempty"`
	Rungs      []float64 `json:"rungs,omitempty"`
	BeyondStep float64   `json:"beyondStep,omitempty"`
	// Inverted marks an assist stack, where a SMALLER number is a HARDER set.
	// Present in gym-profile.json since it was written and absent from this
	// struct until 2026-09-07, which means every load of the profile silently
	// dropped it and any progression logic reading it would have moved the
	// assist the wrong way.
	Inverted bool `json:"inverted,omitempty"`
}

type GymProfile struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Implements map[string]Implement `json:"implements"`
	// Movements maps a patternId to the implements it can be loaded with.
	Movements map[string][]string `json:"movements"`
}

// Plan is what the coach prescribes for one week.
type Plan struct {
	Week        int       `json:"week"`
	Phase       string    `json:"phase,omitempty"`
	GeneratedAt string    `json:"generatedAt,omitempty"`
	CoachNotes  string    `json:"coachNotes,omitempty"`
	Days        []PlanDay `json:"days"`
}

type PlanDay struct {
	DayNumber int            `json:"dayNumber"`
	Label     string         `json:"label,omitempty"`
	Exercises []PlanExercise `json:"exercises"`
}

// SlotKey names one slot of a week, "d3s2" for day 3's second exercise. Agent 2
// keys its notes by it, so a note can only attach to a slot that exists.
func SlotKey(day, slot int) string { return fmt.Sprintf("d%ds%d", day, slot) }

type PlanExercise struct {
	PatternID      string   `json:"patternId"`
	TargetSets     int      `json:"targetSets"`
	TargetReps     string   `json:"targetReps"`
	TargetWeightKg *float64 `json:"targetWeightKg"`
	RestSeconds    int      `json:"restSeconds,omitempty"`
	Notes          string   `json:"notes,omitempty"`
	// Implement says what the number means. Present on 48 of 315 rows across
	// weeks 1-6, which is the defect docs/generation-design.md §12 is about:
	// without it a rung check cannot be run on the other 267.
	Implement string `json:"implement,omitempty"`
	// KneeCaution is legacy. The kneeSensitive boolean was deleted on
	// 2026-08-06 for hardcoding one person's joint into shared data; the field
	// is read only so migrating a week that still carries it is lossless.
	KneeCaution bool `json:"kneeCaution,omitempty"`
}

// Log is what actually happened, exported by the app.
type Log struct {
	Week     int      `json:"week"`
	LoggedAt string   `json:"loggedAt,omitempty"`
	Days     []LogDay `json:"days"`
}

type LogDay struct {
	DayNumber int           `json:"dayNumber"`
	Exercises []LogExercise `json:"exercises"`
	// Notes is day-level free text. The load-drop classifier keys on the note,
	// so this is infrastructure, not a nicety: without it every drop
	// classifies as "nothing said". Absent from weeks 1-6; the app owes it.
	Notes string `json:"notes,omitempty"`
}

type LogExercise struct {
	PatternID      string      `json:"patternId"`
	SetsLogged     []LoggedSet `json:"setsLogged"`
	TargetSets     int         `json:"targetSets,omitempty"`
	TargetReps     string      `json:"targetReps,omitempty"`
	TargetWeightKg *float64    `json:"targetWeightKg,omitempty"`
	Completed      bool        `json:"completed"`
	PerformedOrder int         `json:"performedOrder,omitempty"`
	Difficulty     string      `json:"difficulty,omitempty"`
	Notes          string      `json:"notes,omitempty"`
	Implement      string      `json:"implement,omitempty"`
	// CompletedWithoutSets is a session he finished but did not count -- a
	// cardio block, mostly. Three rows across six weeks. It is not the same
	// thing as completed:false, which is "could not finish", and conflating
	// them would feed the slope classifier a collapse that never happened.
	CompletedWithoutSets bool `json:"completedWithoutSets,omitempty"`
	// Unplanned marks an exercise he chose in the gym rather than one that was
	// prescribed. A guessed target in the same field as a prescribed one means
	// the generator reads a guess as a prescription (§12).
	Unplanned bool `json:"unplanned,omitempty"`
}

type LoggedSet struct {
	WeightKg *float64 `json:"weightKg"`
	Reps     int      `json:"reps"`
}

// SlotIntent is what a slot is FOR, and the rep band that follows from it.
// Code assigns the intent from slot position and hands over the band it
// implies, so the model is never asked to make the pairing and cannot get it
// wrong (docs/generation-design.md §6).
//
// Three entries, held in Go rather than in a database table. It was a table
// until 2026-09-07; a three-row lookup that changes only when the generator
// changes is a constant, and a constant does not need a foreign key to be
// enforced -- the code that reads it is the only code that can violate it.
type SlotIntent struct {
	Intent  string
	RepLow  int
	RepHigh int
}

var SlotIntents = []SlotIntent{
	{Intent: "anchor", RepLow: 6, RepHigh: 10},
	{Intent: "accessory", RepLow: 10, RepHigh: 12},
	{Intent: "isolation", RepLow: 12, RepHigh: 15},
}
