package dayctx

import (
	"fmt"
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func agentFixture() *Context {
	pat := func(id, muscle string) model.Pattern { return model.Pattern{ID: id, Muscle: muscle, Name: id} }
	d := func(w int, id string, sets int) store.Digest {
		return store.Digest{Week: w, MovementID: id, Reps: make([]int, sets), Exposures: 1}
	}
	day := func(n int, ids ...string) model.PlanDay {
		pd := model.PlanDay{DayNumber: n}
		for _, id := range ids {
			pd.Exercises = append(pd.Exercises, model.PlanExercise{PatternID: id})
		}
		return pd
	}
	return &Context{
		target: 5,
		lib: model.Library{Patterns: []model.Pattern{
			pat("seated_chest_press", "chest"), pat("dumbbell_fly", "chest"), pat("cable_crossover", "chest"),
			pat("lateral_raise", "shoulders"), pat("lat_pulldown", "back"), pat("leg_press", "legs"),
		}},
		gym: model.GymProfile{
			Implements: map[string]model.Implement{"pin_stack": {Rungs: []float64{5}, BeyondStep: 5}, "dumbbell": {Rungs: []float64{2.5}, BeyondStep: 2.5}},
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
		plans: map[int]model.Plan{
			2: {Days: []model.PlanDay{day(1, "lateral_raise"), day(2, "lat_pulldown")}},
			3: {Days: []model.PlanDay{day(1, "seated_chest_press"), day(4, "seated_chest_press")}},
			4: {Days: []model.PlanDay{day(1, "seated_chest_press"), day(2, "lat_pulldown"), day(4, "lateral_raise")}},
			5: {Days: []model.PlanDay{day(1, "dumbbell_fly")}}, // the target week itself: never shown
		},
	}
}

func TestCandidatesAreTheDayTypesMovementsLessExcluded(t *testing.T) {
	c := agentFixture()
	mv, im := c.Candidates(1)
	if got := strings.Join(mv, ","); got != "dumbbell_fly,lateral_raise,seated_chest_press" {
		t.Errorf("push candidates %s", got)
	}
	if got := strings.Join(im, ","); got != "dumbbell,pin_stack" {
		t.Errorf("implements %s", got)
	}
	if mv, _ := c.Candidates(0); mv != nil {
		t.Error("day 0 has candidates")
	}
	if mv, _ := c.Candidates(9); mv != nil {
		t.Error("a day past the schedule has candidates")
	}
}

func TestDayContextStatesFactsNotVerdicts(t *testing.T) {
	c := agentFixture()
	decided := []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: "dumbbell_fly"}, {PatternID: "seated_chest_press"}}}}
	s, err := c.DayContext(4, decided)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"DAY 4 of week 5: Push, 5 exercises.",
		// The anchor, by week and day, from the plans before the target only.
		"OPENED PUSH DAYS: w2 d1 lateral_raise; w3 d1 seated_chest_press, d4 seated_chest_press; w4 d1 seated_chest_press, d4 lateral_raise\n",
		// Never-trained is a marker in the table, not a list of its own.
		"dumbbell_fly | chest | dumbbell | NEW\n",
		"NEW movements: this day may use at most 2 (the week has used 1 of 3)\n",
		// Weeks 3-4 only: week 2's chest sets and week 1's leg press are out.
		"SETS PER MUSCLE, weeks 3-4: chest 6, shoulders 3, back 4, arms 0, forearms 0, legs 0, core 0, cardio 0\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	// Encouraging variety here makes a day of new movements.
	for _, bad := range []string{"welcome", "variety", "cable_crossover", "NEVER TRAINED"} {
		if strings.Contains(s, bad) {
			t.Errorf("day context says %q", bad)
		}
	}
	if _, err := c.DayContext(0, nil); err == nil {
		t.Error("day 0 gave a context")
	}

	// A spent budget is said as a limit, not left as a count to compare.
	decided[0].Exercises = append(decided[0].Exercises, model.PlanExercise{PatternID: "new_a"}, model.PlanExercise{PatternID: "new_b"})
	if s, _ = c.DayContext(4, decided); !strings.Contains(s, "NEW movements: none on this day; the week has used all 3") {
		t.Errorf("spent novelty budget not stated:\n%s", s)
	}
}

func TestNoHistoryNoOpenedOrSetsLines(t *testing.T) {
	c := agentFixture()
	c.target, c.plans, c.hist = 1, nil, map[string][]store.Digest{}
	s, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "OPENED") || strings.Contains(s, "SETS PER MUSCLE") {
		t.Errorf("week 1 claims a past:\n%s", s)
	}
	for _, want := range []string{"seated_chest_press | chest | pin_stack | NEW\n", "dumbbell_fly | chest | dumbbell | NEW\n", "lateral_raise | shoulders | dumbbell,pin_stack | NEW\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("week 1 should mark every candidate NEW, missing %q:\n%s", want, s)
		}
	}
}

func TestAnchorsAreWhatOpenedEveryDayOfTheTypeInTheWeeksBefore(t *testing.T) {
	c := agentFixture()
	// w4's push days opened differently (d1 seated, d4 lateral): no anchor.
	if a, ok := c.anchors()[1]; ok {
		t.Errorf("push anchor %v from a week whose push days disagree", a)
	}
	c.plans[4].Days[2].Exercises[0].PatternID = "seated_chest_press"
	a := c.anchors()
	if a[1].ID != "seated_chest_press" || a[1].Weeks != 2 || a[4] != a[1] {
		t.Errorf("push anchors %v, want seated_chest_press for 2 weeks on days 1 and 4", a)
	}
	if a[2].ID != "lat_pulldown" || a[2].Weeks != 1 {
		t.Errorf("pull anchor %v: week 3 has no pull day, so it holds 1 week", a[2])
	}
	if _, ok := a[3]; ok {
		t.Error("legs never opened with anything and has an anchor")
	}
	if f := c.Facts(); f.Anchors[1].ID != "seated_chest_press" {
		t.Error("the validator's facts do not carry the anchors")
	}
}

// A pain note on a movement the day type cannot prescribe is not sent: leg press
// on a push day was 200-350 tokens of history for a day that cannot use it. The
// same note reaches the day that can.
func TestPainHistoryOfAnotherDayTypeIsNotSent(t *testing.T) {
	c := agentFixture()
	note := "Knees started flaring up"
	c.hist["leg_press"] = []store.Digest{{Week: 4, MovementID: "leg_press", Reps: []int{10}, Exposures: 1, PainFlag: true, Note: &note}}
	push, err := c.DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(push, "leg_press") || strings.Contains(push, note) {
		t.Errorf("a push day carries the leg press history:\n%s", push)
	}
	if !strings.Contains(push, "seated_chest_press:") {
		t.Errorf("a push day lost its own history:\n%s", push)
	}
	legs, err := c.DayContext(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(legs, "leg_press:") || !strings.Contains(legs, note) {
		t.Errorf("a legs day lost the leg press history:\n%s", legs)
	}
	// Out-for-pain and the validator read the store, not the filtered history.
	if f := c.Facts(); !f.Trained["leg_press"] {
		t.Error("the validator's facts lost leg_press")
	}
}

// The decided days go as lines, and the loads they fix for this day are stated:
// at most the earlier load, or for an assist at least it. Another day type's
// movement is named but fixes nothing here.
func TestDecidedDaysStateTheLimitsTheyFix(t *testing.T) {
	c := agentFixture()
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "assisted_dip", Muscle: "chest"})
	c.gym.Implements["assist_stack"] = model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_dip"] = []string{"assist_stack"}
	kg := func(f float64) *float64 { return &f }
	decided := []model.PlanDay{
		{DayNumber: 2, Exercises: []model.PlanExercise{{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10", TargetWeightKg: kg(30)}}},
		{DayNumber: 1, Exercises: []model.PlanExercise{
			{PatternID: "seated_chest_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(20), Implement: "pin_stack", Notes: "not sent"},
			{PatternID: "assisted_dip", TargetSets: 3, TargetReps: "6", TargetWeightKg: kg(40)},
		}},
	}
	got, err := c.DayContext(4, decided)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Already decided, same day type, day 1: seated_chest_press 3x8-10 20@pin_stack | assisted_dip 3x6 40\n",
		"Other days this week use: lat_pulldown\n",
		"Loads fixed by earlier days (a load does not rise inside a week): seated_chest_press at most 20, assisted_dip assist at least 40\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "not sent") || strings.Contains(got, "lat_pulldown at most") {
		t.Errorf("notes or another day type's limit leaked:\n%s", got)
	}
}

// The anchor and a first assist are stated before the model submits, from the
// same facts the anchor warning and the first-load refusal read.
func TestDayLimitsStateTheAnchorAndTheFirstAssist(t *testing.T) {
	c := agentFixture()
	c.plans[3] = model.Plan{Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: "seated_chest_press"}}}, {DayNumber: 4, Exercises: []model.PlanExercise{{PatternID: "seated_chest_press"}}}}}
	c.plans[4] = c.plans[3]
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "assisted_dip", Muscle: "chest"})
	c.gym.Implements["assist_stack"] = model.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_dip"] = []string{"assist_stack"}
	c.bodyweight = 90
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Open the day with seated_chest_press: it has opened every push day for 2 week(s), and an anchor holds three or four.\n",
		"assisted_dip is NEW: a first session starts at 60 assist or more, below 90.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// Held three weeks, the anchor may move: no line.
	c.plans[2] = c.plans[3]
	if got, _ := c.DayContext(1, nil); strings.Contains(got, "Open the day with") {
		t.Errorf("an anchor held three weeks is still stated:\n%s", got)
	}
}

func TestOffPlanIsTheDayTypePlusCardioLessExcludedAndBlocked(t *testing.T) {
	c := agentFixture()
	c.lib.Patterns = append(c.lib.Patterns,
		model.Pattern{ID: "elliptical", Muscle: "cardio"},
		model.Pattern{ID: "shoulder_press", Muscle: "shoulders", LoadPatterns: []string{"overhead"}},
		model.Pattern{ID: "incline_press", Muscle: "chest", LoadPatterns: []string{"incline"}},
	)
	// Excluded, but a back movement: not a push day's to leave out.
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "bent_over_row", Muscle: "back"})
	c.excluded["bent_over_row"] = true
	c.issues = []openIssue{
		{ID: "shoulder", Week: 4, Level: "block", LoadPatterns: []string{"overhead"}}, // judges week 5
		{ID: "later", Week: 5, Level: "block", LoadPatterns: []string{"incline"}},     // judges week 6 on
	}
	c.holds = []hold{{ID: "easy", Week: 5, Level: "light", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
	ids, left := c.OffPlan("push")
	// cable_crossover is excluded, shoulder_press blocked; incline_press's
	// block starts next week, and a light hold does not remove a movement.
	if got := strings.Join(ids, ","); got != "dumbbell_fly,elliptical,incline_press,lateral_raise,seated_chest_press" {
		t.Errorf("push: %s", got)
	}
	// What was removed says why, and only movements of the day's type are listed.
	if got := fmt.Sprintf("%+v", left); got != "[{PatternID:cable_crossover Excluded:true BlockedBy:[]} {PatternID:shoulder_press Excluded:false BlockedBy:[shoulder]}]" {
		t.Errorf("push left out: %s", got)
	}
	if ids, left := c.OffPlan("rest"); strings.Join(ids, ",") != "elliptical" || len(left) != 0 {
		t.Errorf("rest: %v, left out %+v", ids, left)
	}
	if l := c.Limits("dumbbell_fly"); len(l) != 1 || l[0].ID != "easy" {
		t.Errorf("limits on dumbbell_fly: %+v", l)
	}
	if l := c.Limits("shoulder_press"); len(l) != 0 {
		t.Errorf("a block is a removal, not a limit: %+v", l)
	}
}
