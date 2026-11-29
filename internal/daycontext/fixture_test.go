package daycontext

import (
	"fmt"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// This file builds a week with one of everything the day message has to carry,
// out of the Week's own fields.
//
// Week 6, push/pull/legs/push. Day 1 of the push days:
//
//	seated_chest_press   pin: hold issue "shoulder-flare" (press), and its pin
//	incline_chest_press  pin: same; dumbbell first, one row on the barbell
//	rear_delt_fly        a step earned (every set at the top of 12-15)
//	triceps_pushdown     a hold the person asked for, lifted under its plan: held
//	lateral_raise        a light-level issue; two implements
//	hammer_curl          pain last session (away 0): stays in KEEP, tagged
//	dumbbell_fly         excluded now, in last week's day 1
//	cable_crossover      blocked by a hold the person asked for, in last week's day 1
//	lying_triceps_extension  out for pain, away 2, a pain-free load
//	preacher_curl        out for pain, away 2, never without pain
//	overhead_triceps_extension  out for pain, away 1
//	concentration_curl   a pin of an issue that has no level
//	face_pull            a session with every flag
//	bicep_curl           last lifted on the barbell: shows barbell first
//	push_up              unloaded: no load to step from
//	assisted_dip         an assist stack with history
//	dip                  an assist stack, never trained: a first assist
//	upright_row          blocked by an issue, never trained
//	front_raise, shrug   never trained, two implements
//	pec_deck_fly         plain
func testProfile() []byte {
	return []byte(`{
  "body": {"heightCm": 189, "weightKg": 91, "trainingAge": "back after a year off"},
  "goals": ["build strength", "build muscle"],
  "schedule": {"split": ["push", "pull", "legs", "push"], "daysPerWeek": 4,
    "sessionBudget": {"weekday": {"sets": 3, "minutes": 60, "exercises": 4}, "saturday": {"sets": 3, "minutes": 120, "exercises": 8}}},
  "availability": {"awayUntil": ""},
  "holds": [
    {"id": "ask-pushdown", "said": "2026-10-02", "level": "hold", "scope": "patterns", "text": "No more weight on the pushdown", "week": 6, "movements": ["triceps_pushdown"]},
    {"id": "no-crossover", "said": "2026-10-02", "level": "block", "scope": "patterns", "text": "No crossovers", "week": 6, "movements": ["cable_crossover"]}
  ],
  "openIssues": [
    {"id": "shoulder-flare", "reported": "2026-09-20", "week": 4, "observedOn": ["incline_chest_press"], "text": "Front of the shoulder flared", "handling": "Do not increase pressing", "clearsWhen": "two clean sessions"},
    {"id": "elbow-light", "reported": "2026-09-27", "week": 5, "text": "Elbow sore on raises", "handling": "Go lighter on raises", "clearsWhen": "it settles"},
    {"id": "wrist-note", "reported": "2026-09-20", "week": 4, "observedOn": ["concentration_curl"], "text": "Wrist twinge", "handling": "Hold the curl", "clearsWhen": "it settles"},
    {"id": "neck-block", "reported": "2026-09-27", "week": 5, "text": "Neck strain", "handling": "No upright rows", "clearsWhen": "it settles"}
  ],
  "retiredIssues": [{"id": "old-knee", "retired": "2026-08-27", "text": "knee"}],
  "deferredInPractice": {"patternIds": ["leg_press"]}
}`)
}

type rowOpt func(*store.Digest)

func str(s string) *string   { return &s }
func flt(f float64) *float64 { return &f }

func hard() rowOpt       { return func(d *store.Digest) { d.Difficulty = str("hard") } }
func easy() rowOpt       { return func(d *store.Digest) { d.Difficulty = str("easy") } }
func moderate() rowOpt   { return func(d *store.Digest) { d.Difficulty = str("moderate") } }
func pain() rowOpt       { return func(d *store.Digest) { d.PainFlag = true } }
func incomplete() rowOpt { return func(d *store.Digest) { d.Incomplete = true } }
func offPlan() rowOpt    { return func(d *store.Digest) { d.OffPlan = true } }
func dropped() rowOpt    { return func(d *store.Digest) { d.Dropped = true } }
func later() rowOpt      { return func(d *store.Digest) { d.Later = true } }
func exposures(n int) rowOpt {
	return func(d *store.Digest) { d.Exposures = n }
}
func noteOf(s string) rowOpt  { return func(d *store.Digest) { d.Note = str(s) } }
func asked(kg float64) rowOpt { return func(d *store.Digest) { d.PrescribedWeightKg = flt(kg) } }
func onImpl(s string) rowOpt  { return func(d *store.Digest) { d.Implement = str(s) } }
func noLoad() rowOpt          { return func(d *store.Digest) { d.CarriedLoadKg = nil } }
func noDay() rowOpt           { return func(d *store.Digest) { d.Day = nil } }

func row(id string, week, day int, load float64, reps []int, prescribed string, opts ...rowOpt) store.Digest {
	d := store.Digest{Week: week, MovementID: id, Day: &day, CarriedLoadKg: flt(load), Reps: reps, Exposures: 1}
	if prescribed != "" {
		d.PrescribedReps = str(prescribed)
	}
	for _, o := range opts {
		o(&d)
	}
	return d
}

func exercises(sets int, ids ...string) []workout.PlanExercise {
	var out []workout.PlanExercise
	for _, id := range ids {
		out = append(out, workout.PlanExercise{PatternID: id, TargetSets: sets, TargetReps: "10-12"})
	}
	return out
}

func rungs(from, step float64, n int) []float64 {
	var out []float64
	for i := 0; i < n; i++ {
		out = append(out, from+float64(i)*step)
	}
	return out
}

// fullWeek is the base fixture: week 6, build.
func fullWeek() *Week {
	pat := func(id, muscle string, lp ...string) workout.Pattern {
		return workout.Pattern{ID: id, Muscle: muscle, Name: id, LoadPatterns: lp}
	}
	three := []int{12, 12, 12}
	top := []int{15, 15, 15}
	c := &Week{
		target:     6,
		rules:      "THE RULES",
		bodyweight: 91,
		lib: workout.Library{Patterns: []workout.Pattern{
			pat("seated_chest_press", "chest", "press"), pat("incline_chest_press", "chest", "press"),
			pat("cable_crossover", "chest"), pat("pec_deck_fly", "chest"), pat("dumbbell_fly", "chest"), pat("push_up", "chest"),
			pat("rear_delt_fly", "shoulders"), pat("lateral_raise", "shoulders", "lateral"), pat("face_pull", "shoulders"),
			pat("front_raise", "shoulders"), pat("shrug", "shoulders"), pat("upright_row", "shoulders", "neck"),
			pat("triceps_pushdown", "arms"), pat("hammer_curl", "arms"), pat("lying_triceps_extension", "arms"),
			pat("preacher_curl", "arms"), pat("overhead_triceps_extension", "arms"), pat("concentration_curl", "arms"),
			pat("bicep_curl", "arms"), pat("assisted_dip", "arms"), pat("dip", "arms"),
			pat("lat_pulldown", "back"), pat("leg_press", "legs"),
		}},
		gym: workout.GymProfile{
			Implements: map[string]workout.Implement{
				"pin_stack":    {Rungs: []float64{5}, BeyondStep: 5, Basis: "The number the pin is set to. Not the stack."},
				"plate_loaded": {Rungs: []float64{5}, BeyondStep: 5, Basis: "Every plate, both sides added together."},
				"dumbbell":     {Rungs: []float64{2.5, 5, 7.5, 10, 12.5, 15}, BeyondStep: 2.5, Basis: "One dumbbell, not the pair."},
				"barbell":      {Rungs: []float64{0, 5}, BeyondStep: 5, Basis: "The plates only."},
				"ez_bar":       {Rungs: []float64{10, 15}, BeyondStep: 5, Basis: "Total weight including the bar."},
				"bodyweight":   {Rungs: []float64{0, 2.5}, BeyondStep: 2.5, Basis: "Weight added to bodyweight."},
				"assist_stack": {Rungs: rungs(7.5, 7.5, 13), Inverted: true, Basis: "Counterweight that makes it easier. It goes DOWN as you get stronger."},
			},
			Movements: map[string][]string{
				"seated_chest_press": {"pin_stack", "plate_loaded"}, "incline_chest_press": {"dumbbell", "barbell", "pin_stack"},
				"cable_crossover": {"pin_stack"}, "pec_deck_fly": {"pin_stack"}, "dumbbell_fly": {"dumbbell"}, "push_up": {"bodyweight"},
				"rear_delt_fly": {"pin_stack"}, "lateral_raise": {"dumbbell", "pin_stack"}, "face_pull": {"pin_stack"},
				"front_raise": {"dumbbell", "pin_stack"}, "shrug": {"dumbbell", "barbell"}, "upright_row": {"pin_stack", "barbell"},
				"triceps_pushdown": {"pin_stack"}, "hammer_curl": {"dumbbell"}, "lying_triceps_extension": {"dumbbell", "barbell", "ez_bar"},
				"preacher_curl": {"ez_bar", "dumbbell"}, "overhead_triceps_extension": {"pin_stack", "dumbbell"}, "concentration_curl": {"dumbbell"},
				"bicep_curl": {"dumbbell", "barbell", "ez_bar"}, "assisted_dip": {"assist_stack"}, "dip": {"assist_stack"},
				"lat_pulldown": {"pin_stack"}, "leg_press": {"plate_loaded"},
			},
		},
		excluded:   map[string]bool{"dumbbell_fly": true},
		neverFirst: map[string]bool{"leg_press": true},
		split:      []string{"", "push", "pull", "legs", "push"},
		budget:     map[int]int{1: 4, 2: 5, 3: 5, 4: 5},
		issues: []openIssue{
			{ID: "shoulder-flare", Week: 4, ObservedOn: []string{"incline_chest_press"}, LoadPatterns: []string{"press"}, Level: "hold"},
			{ID: "elbow-light", Week: 5, LoadPatterns: []string{"lateral"}, Level: "light"},
			{ID: "wrist-note", Week: 4, ObservedOn: []string{"concentration_curl"}},
			{ID: "neck-block", Week: 5, LoadPatterns: []string{"neck"}, Level: "block"},
		},
		holds: []hold{
			{ID: "ask-pushdown", Week: 6, Scope: "patterns", Level: "hold", Movements: []string{"triceps_pushdown"}},
			{ID: "no-crossover", Week: 6, Scope: "patterns", Level: "block", Movements: []string{"cable_crossover"}},
		},
		hist: map[string][]store.Digest{
			"seated_chest_press": {
				row("seated_chest_press", 3, 1, 20, three, "12-15", moderate(), exposures(2), noteOf("Was slightly difficult | on the last set")),
				row("seated_chest_press", 4, 1, 20, top, "12-15", moderate()),
				row("seated_chest_press", 5, 1, 20, []int{15, 12, 12}, "12-15", moderate(), dropped(), later()),
			},
			"incline_chest_press": {
				row("incline_chest_press", 4, 1, 7.5, []int{10, 9, 8}, "8-10", moderate(), noteOf("Shoulder started flaring up")),
				row("incline_chest_press", 5, 1, 5, []int{12, 12, 8}, "8-10", hard(), onImpl("barbell")),
			},
			"rear_delt_fly": {
				row("rear_delt_fly", 4, 1, 15, top, "12-15", easy(), asked(10)),
				row("rear_delt_fly", 5, 1, 20, top, "12-15", easy()),
			},
			"triceps_pushdown": {
				row("triceps_pushdown", 4, 1, 35, []int{10, 10, 10}, "10-12", moderate()),
				row("triceps_pushdown", 5, 1, 30, []int{10, 10, 10}, "10-12", moderate(), asked(35)),
			},
			"lateral_raise": {
				row("lateral_raise", 4, 1, 5, []int{10, 10, 10}, "8-12", hard()),
				row("lateral_raise", 5, 1, 5, []int{8, 8, 8}, "8-12", hard(), onImpl("pin_stack")),
			},
			"hammer_curl": {
				row("hammer_curl", 4, 1, 7.5, []int{10, 10, 10}, "10-12", moderate()),
				row("hammer_curl", 5, 1, 7.5, []int{10, 6}, "10-12", pain(), incomplete(), noteOf("elbow hurt")),
			},
			"cable_crossover": {row("cable_crossover", 4, 1, 15, []int{12, 12, 12}, "12-15", moderate())},
			"lying_triceps_extension": {
				row("lying_triceps_extension", 2, 4, 7.5, []int{10, 10}, "10-12", moderate()),
				row("lying_triceps_extension", 3, 4, 10, []int{10, 8}, "10-12", pain(), noteOf("wrist hurt")),
			},
			"preacher_curl": {row("preacher_curl", 3, 4, 10, []int{12, 10, 8}, "10-12", pain(), noteOf("pressure in the final reps"))},
			"overhead_triceps_extension": {
				row("overhead_triceps_extension", 3, 4, 10, top, "12-15", moderate()),
				row("overhead_triceps_extension", 4, 4, 12.5, []int{15, 10}, "12-15", pain(), noteOf("shoulder lock")),
			},
			"concentration_curl": {row("concentration_curl", 4, 2, 5, []int{10, 10, 8}, "10-12", moderate(), later())},
			"face_pull": {
				row("face_pull", 3, 4, 15, top, "12-15", hard(), exposures(2), incomplete(), offPlan(), dropped(), later(), asked(20), noteOf(`Needed "help" on the last one`)),
				row("face_pull", 5, 4, 20, top, "12-15", moderate(), noDay()),
			},
			"bicep_curl": {
				row("bicep_curl", 4, 5, 5, []int{12, 12, 12}, "10-12", moderate()),
				row("bicep_curl", 5, 5, 10, []int{10, 10, 10}, "10-12", moderate(), onImpl("barbell")),
			},
			"push_up": {row("push_up", 4, 1, 0, []int{15, 12, 10}, "12-15", moderate(), noLoad())},
			"assisted_dip": {
				row("assisted_dip", 4, 4, 45, []int{8, 8, 6}, "8-10", moderate()),
				row("assisted_dip", 5, 4, 37.5, []int{8, 8, 8}, "8-10", moderate()),
			},
			"pec_deck_fly": {
				row("pec_deck_fly", 3, 1, 20, top, "12-15", moderate()),
				row("pec_deck_fly", 5, 4, 25, []int{12, 12, 10}, "12-15", hard(), later()),
			},
			"lat_pulldown": {row("lat_pulldown", 5, 2, 40, three, "10-12", moderate())},
			"leg_press":    {row("leg_press", 5, 3, 80, three, "10-12", moderate())},
		},
		plans: map[int]workout.Plan{
			3: {Days: []workout.PlanDay{
				{DayNumber: 1, Exercises: exercises(3, "lateral_raise", "seated_chest_press", "incline_chest_press", "hammer_curl", "rear_delt_fly", "triceps_pushdown", "dumbbell_fly", "cable_crossover")},
				{DayNumber: 4, Exercises: exercises(3, "lateral_raise", "seated_chest_press", "pec_deck_fly")},
			}},
			4: {Days: []workout.PlanDay{
				{DayNumber: 1, Exercises: exercises(3, "seated_chest_press", "incline_chest_press", "hammer_curl", "rear_delt_fly", "triceps_pushdown", "dumbbell_fly", "cable_crossover")},
				{DayNumber: 4, Exercises: exercises(3, "seated_chest_press", "assisted_dip", "pec_deck_fly")},
			}},
			5: {Days: []workout.PlanDay{
				{DayNumber: 1, Exercises: exercises(3, "seated_chest_press", "incline_chest_press", "hammer_curl", "rear_delt_fly", "lateral_raise", "triceps_pushdown", "dumbbell_fly", "cable_crossover")},
				{DayNumber: 2, Exercises: exercises(3, "lat_pulldown")},
				{DayNumber: 4, Exercises: exercises(3, "seated_chest_press", "assisted_dip", "face_pull", "pec_deck_fly")},
			}},
		},
	}
	c.sections, _ = personSections(testProfile(), c.target)
	return c
}

// dayCase is a case the day message must carry: a name and a context with the
// day and the decided days to ask it for.
type dayCase struct {
	Name    string
	C       *Week
	Day     int
	Decided []workout.PlanDay
}

func decidedDay(n int, ex ...workout.PlanExercise) workout.PlanDay {
	return workout.PlanDay{DayNumber: n, Label: "Push", Exercises: ex}
}

func slot(id string, sets int, reps string, kg float64, impl string) workout.PlanExercise {
	return workout.PlanExercise{PatternID: id, TargetSets: sets, TargetReps: reps, TargetWeightKg: flt(kg), Implement: impl}
}

func dayCases() []dayCase {
	var out []dayCase
	add := func(name string, day int, decided []workout.PlanDay, edit func(c *Week)) {
		c := fullWeek()
		if edit != nil {
			edit(c)
		}
		out = append(out, dayCase{name, c, day, decided})
	}
	add("build week, day 1", 1, nil, nil)
	add("a pull day: no pain, no pin", 2, nil, nil)
	add("a leg day: nothing carried", 3, nil, nil)
	add("an opener that has stayed two weeks", 4, nil, func(c *Week) {
		c.plans[5] = workout.Plan{Days: []workout.PlanDay{
			{DayNumber: 1, Exercises: exercises(3, "seated_chest_press", "incline_chest_press")},
			{DayNumber: 4, Exercises: exercises(3, "seated_chest_press", "assisted_dip", "face_pull", "pec_deck_fly")},
		}}
		c.plans[4] = workout.Plan{Days: []workout.PlanDay{
			{DayNumber: 1, Exercises: exercises(3, "seated_chest_press", "incline_chest_press")},
			{DayNumber: 4, Exercises: exercises(3, "seated_chest_press", "assisted_dip", "pec_deck_fly")},
		}}
		c.plans[3] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 1, Exercises: exercises(3, "lateral_raise")}}}
	})
	add("a lighter week", 1, nil, func(c *Week) { c.SetPhase("ease") })
	add("a first week", 1, nil, func(c *Week) {
		c.target, c.hist, c.plans, c.phase = 1, map[string][]store.Digest{}, nil, ""
		c.issues, c.holds = nil, nil
		c.sections, _ = personSections(testProfile(), 1)
	})
	add("a decided day of the same type, loads fixed", 4,
		[]workout.PlanDay{decidedDay(1,
			slot("seated_chest_press", 3, "12-15", 20, "pin_stack"), slot("incline_chest_press", 3, "8-10", 5, "dumbbell"),
			slot("assisted_dip", 3, "8-10", 37.5, "assist_stack"), slot("dip", 3, "8-10", 60, "assist_stack"),
			slot("pec_deck_fly", 3, "12-15", 25, "pin_stack"))}, nil)
	add("a trained day, other days, swaps used", 4,
		[]workout.PlanDay{
			decidedDay(1, slot("seated_chest_press", 3, "12-15", 20, "pin_stack"), slot("dip", 3, "8-10", 60, "assist_stack"),
				slot("front_raise", 3, "12-15", 5, "dumbbell"), slot("shrug", 3, "10-12", 10, "dumbbell")),
			{DayNumber: 2, Label: "Pull", Exercises: exercises(3, "lat_pulldown", "bicep_curl")},
		}, func(c *Week) { c.trained = map[int]bool{1: true} })
	add("a later day of another type decided", 1,
		[]workout.PlanDay{{DayNumber: 2, Label: "Pull", Exercises: exercises(3, "lat_pulldown")}}, nil)
	add("every new movement used", 4,
		[]workout.PlanDay{decidedDay(1, slot("dip", 3, "8-10", 60, "assist_stack"), slot("front_raise", 3, "12-15", 5, "dumbbell"),
			slot("shrug", 3, "10-12", 10, "dumbbell"), slot("seated_chest_press", 3, "12-15", 20, "pin_stack"))}, nil)
	add("a smaller day than last week's", 1, nil, func(c *Week) { c.budget[1] = 3 })
	add("a person's hold on everything, one issue level hold only", 1, nil, func(c *Week) {
		c.holds = append(c.holds, hold{ID: "ask-all", Week: 6, Scope: "everything", Level: "hold"})
		c.issues = c.issues[:1]
		c.sections, _ = personSections(testProfile(), 6)
	})
	add("a hold asked light", 1, nil, func(c *Week) {
		c.holds = append(c.holds, hold{ID: "ask-light", Week: 6, Scope: "patterns", Level: "light", Movements: []string{"rear_delt_fly"}})
	})
	return out
}

func (c dayCase) String() string { return fmt.Sprintf("%s (day %d)", c.Name, c.Day) }

// agentFixture is a small week 5: a push/pull/legs/push split, three weeks of
// plans, an excluded movement and a few rows of history.
func agentFixture() *Week {
	pat := func(id, muscle string) workout.Pattern { return workout.Pattern{ID: id, Muscle: muscle, Name: id} }
	d := func(w int, id string, sets int) store.Digest {
		return store.Digest{Week: w, MovementID: id, Reps: make([]int, sets), Exposures: 1}
	}
	day := func(n int, ids ...string) workout.PlanDay {
		pd := workout.PlanDay{DayNumber: n}
		for _, id := range ids {
			pd.Exercises = append(pd.Exercises, workout.PlanExercise{PatternID: id, TargetSets: 3})
		}
		return pd
	}
	return &Week{
		target: 5,
		lib: workout.Library{Patterns: []workout.Pattern{
			pat("seated_chest_press", "chest"), pat("dumbbell_fly", "chest"), pat("cable_crossover", "chest"),
			pat("lateral_raise", "shoulders"), pat("lat_pulldown", "back"), pat("leg_press", "legs"),
		}},
		gym: workout.GymProfile{
			Implements: map[string]workout.Implement{"pin_stack": {Rungs: []float64{5}, BeyondStep: 5}, "dumbbell": {Rungs: []float64{2.5}, BeyondStep: 2.5}},
			Movements: map[string][]string{
				"seated_chest_press": {"pin_stack"}, "dumbbell_fly": {"dumbbell"}, "cable_crossover": {"pin_stack"},
				"lateral_raise": {"dumbbell", "pin_stack"}, "lat_pulldown": {"pin_stack"}, "leg_press": {"pin_stack"},
			},
		},
		excluded: map[string]bool{"cable_crossover": true},
		split:    []string{"", "push", "pull", "legs", "push"},
		budget:   map[int]int{1: 5, 4: 5},
		hist: map[string][]store.Digest{
			"seated_chest_press": {d(2, "seated_chest_press", 3), d(3, "seated_chest_press", 3), d(4, "seated_chest_press", 3)},
			"lateral_raise":      {d(4, "lateral_raise", 3)},
			"lat_pulldown":       {d(3, "lat_pulldown", 4)},
			"leg_press":          {d(1, "leg_press", 9)},
		},
		plans: map[int]workout.Plan{
			2: {Days: []workout.PlanDay{day(1, "lateral_raise"), day(2, "lat_pulldown")}},
			3: {Days: []workout.PlanDay{day(1, "seated_chest_press"), day(4, "seated_chest_press")}},
			4: {Days: []workout.PlanDay{day(1, "seated_chest_press"), day(2, "lat_pulldown"), day(4, "lateral_raise")}},
			5: {Days: []workout.PlanDay{day(1, "dumbbell_fly")}}, // the target week itself: never shown
		},
	}
}
