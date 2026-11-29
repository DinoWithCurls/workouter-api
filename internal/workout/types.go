// Package workout holds the shapes shared by every stage of plan generation.
//
// These are deliberately the backend's view of the data, not the app's. The
// app's schema is the authority on what a Plan is; this package only needs
// enough of it to read the weeks that are stored.
package workout

// Pattern is one movement in the library. Cues, SpotIt and Youtube are read
// because the file has them, and dropped by the projection: the app renders
// those, and sending them to the model would be tokens it never uses.
type Pattern struct {
	ID      string   `json:"id"`
	Muscle  string   `json:"muscle"`
	Name    string   `json:"name"`
	SpotIt  string   `json:"spotIt,omitempty"`
	Youtube string   `json:"youtube,omitempty"`
	Cues    []string `json:"cues,omitempty"`
	// ROMVariants are the ways a movement is done that read differently (a dip
	// upright for triceps or leaning for chest), by variant id, and
	// DefaultRomVariant is the one shown first. Display text only.
	ROMVariants       map[string]ROMVariant `json:"romVariants,omitempty"`
	DefaultROMVariant string                `json:"defaultRomVariant,omitempty"`
	// LoadPatterns is what this movement asks of a joint -- deep_knee_flexion,
	// loaded_ankle, horizontal_press and so on. It is what lets an open issue
	// whose handling says "avoid deep loaded knee flexion" become a check
	// instead of a sentence the model resolves by judgement.
	//
	// Not sent to the model. A constraint is resolved server-side into the
	// movements it names, and the resolved list is what reaches the prompt: a
	// label the model has to apply itself is a hope, not a guarantee.
	LoadPatterns []string `json:"loadPatterns,omitempty"`
}

// ROMVariant is one way of doing a movement: its label and its own cues.
type ROMVariant struct {
	Label string   `json:"label"`
	Cues  []string `json:"cues"`
}

// Library is the movement library: every movement a plan may name.
type Library struct {
	Version  int       `json:"version"`
	Patterns []Pattern `json:"patterns"`
}

// ByID is the library's movements by id.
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
	// Progression logic must read it, or it moves the assist the wrong way.
	Inverted bool `json:"inverted,omitempty"`
}

// GymProfile is one gym: its implements and what each movement can be loaded
// with.
type GymProfile struct {
	ID         string               `json:"id"`
	Name       string               `json:"name"`
	Implements map[string]Implement `json:"implements"`
	// Movements maps a patternId to the implements it can be loaded with.
	Movements map[string][]string `json:"movements"`
}

// Plan is what is prescribed for one week.
type Plan struct {
	Week        int       `json:"week"`
	Phase       string    `json:"phase,omitempty"`
	GeneratedAt string    `json:"generatedAt,omitempty"`
	CoachNotes  string    `json:"coachNotes,omitempty"`
	Days        []PlanDay `json:"days"`
}

// PlanDay is one training day of a plan.
type PlanDay struct {
	DayNumber int            `json:"dayNumber"`
	Label     string         `json:"label,omitempty"`
	Exercises []PlanExercise `json:"exercises"`
}

// PlanExercise is one prescribed movement: sets, reps, load and rest.
type PlanExercise struct {
	// SlotID names this slot for the logs that fill it. The store assigns it
	// when the day is stored; a day planned again gets new slots.
	SlotID         string   `json:"slotId,omitempty"`
	PatternID      string   `json:"patternId"`
	TargetSets     int      `json:"targetSets"`
	TargetReps     string   `json:"targetReps"`
	TargetWeightKg *float64 `json:"targetWeightKg"`
	RestSeconds    int      `json:"restSeconds,omitempty"`
	Notes          string   `json:"notes,omitempty"`
	// Implement says what the number means; without it a rung check cannot be
	// run on the row.
	Implement string `json:"implement,omitempty"`
	// KneeCaution is set by no code here; it is kept so a stored week that
	// carries it round-trips without loss.
	KneeCaution bool `json:"kneeCaution,omitempty"`
}

// Log is what actually happened, exported by the app.
type Log struct {
	Week     int      `json:"week"`
	LoggedAt string   `json:"loggedAt,omitempty"`
	Days     []LogDay `json:"days"`
}

// LogDay is one day as it was trained.
type LogDay struct {
	DayNumber int    `json:"dayNumber"`
	LoggedAt  string `json:"loggedAt,omitempty"`
	// BodyweightKg is the person's weight that day, when the app asked.
	BodyweightKg *float64      `json:"bodyweightKg,omitempty"`
	Exercises    []LogExercise `json:"exercises"`
	// Notes is day-level free text. The load-drop classifier keys on the note,
	// so this is infrastructure, not a nicety: without it every drop
	// classifies as "nothing said".
	Notes string `json:"notes,omitempty"`
}

// Trained is a day with sets on it, or a cardio block done without sets.
func (d LogDay) Trained() bool {
	for _, e := range d.Exercises {
		if len(e.SetsLogged) > 0 || e.CompletedWithoutSets {
			return true
		}
	}
	return false
}

// LogExercise is one movement as it was done, planned or off-plan.
type LogExercise struct {
	// SlotID is the plan slot this entry filled. Empty on an off-plan entry,
	// and on logs written without slots, which are matched to the plan by movement.
	SlotID         string      `json:"slotId,omitempty"`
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
	// CompletedWithoutSets is an exercise that was finished but not counted --
	// a cardio block, mostly. It is not the same thing as completed:false, which
	// is "could not finish", and conflating them would feed the slope classifier
	// a collapse that never happened.
	CompletedWithoutSets bool `json:"completedWithoutSets,omitempty"`
	// Unplanned marks an exercise chosen in the gym rather than prescribed. A
	// guessed target in the same field as a prescribed one would make the
	// generator read a guess as a prescription.
	Unplanned bool `json:"unplanned,omitempty"`
	// InsteadOf is the plan slot an unplanned entry was done in place of, when
	// the planned exercise was swapped out (a machine was busy). That slot was
	// not skipped.
	InsteadOf string `json:"insteadOf,omitempty"`
	// Outcome is completed, incomplete or skipped. Logs written without it carry
	// "couldn't complete" in Difficulty instead.
	Outcome string `json:"outcome,omitempty"`
}

// LoggedSet is one set as it was done.
type LoggedSet struct {
	WeightKg *float64 `json:"weightKg"`
	Reps     int      `json:"reps"`
}
