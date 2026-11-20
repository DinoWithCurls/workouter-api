package dayctx

import (
	"fmt"
	"reflect"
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
			pd.Exercises = append(pd.Exercises, model.PlanExercise{PatternID: id, TargetSets: 3})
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
		t.Errorf("push candidates %s, want dumbbell_fly,lateral_raise,seated_chest_press", got)
	}
	if got := strings.Join(im, ","); got != "dumbbell,pin_stack" {
		t.Errorf("implements %s, want dumbbell,pin_stack", got)
	}
	if mv, _ := c.Candidates(0); mv != nil {
		t.Errorf("Candidates(0) = %v, want nil: day 0 has none", mv)
	}
	if mv, _ := c.Candidates(9); mv != nil {
		t.Errorf("Candidates(9) = %v, want nil: a day past the schedule has none", mv)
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
		"DAY 4 of week 5: Push, 1 exercises (last week's size; the budget is 5).",
		// The anchor, by week and day, from the plans before the target only.
		"OPENED PUSH DAYS: w2 d1 lateral_raise; w3 d1 seated_chest_press, d4 seated_chest_press; w4 d1 seated_chest_press, d4 lateral_raise\n",
		// Never-trained is a marker in the table, not a list of its own.
		"dumbbell_fly | chest | dumbbell | NEW\n",
		"NEW movements: this day may use at most 2 (the week has used 1 of 3)\n",
		// Weeks 3-4 only: week 2's chest sets and week 1's leg press are out.
		"SETS PER MUSCLE, weeks 3-4 (a record, not a quota to divide): chest 6, shoulders 3, back 4, arms 0, forearms 0, legs 0, core 0, cardio 0\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("want %q in:\n%s", want, s)
		}
	}
	// Encouraging variety here makes a day of new movements.
	for _, bad := range []string{"welcome", "variety", "cable_crossover", "NEVER TRAINED"} {
		if strings.Contains(s, bad) {
			t.Errorf("day context: want no %q in:\n%s", bad, s)
		}
	}
	if _, err := c.DayContext(0, nil); err == nil {
		t.Errorf("DayContext(0) gave a context, want an error")
	}

	// A spent budget is said as a limit, not left as a count to compare.
	decided[0].Exercises = append(decided[0].Exercises, model.PlanExercise{PatternID: "new_a"}, model.PlanExercise{PatternID: "new_b"})
	if s, _ = c.DayContext(4, decided); !strings.Contains(s, "NEW movements: none on this day; the week has used all 3") {
		t.Errorf("spent novelty budget not stated: want %q in:\n%s", "NEW movements: none on this day; the week has used all 3", s)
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
		t.Errorf("week 1 claims a past: want no \"OPENED\" or \"SETS PER MUSCLE\" in:\n%s", s)
	}
	// Every candidate is new, so none is marked.
	for _, want := range []string{"seated_chest_press | chest | pin_stack\n", "dumbbell_fly | chest | dumbbell\n", "lateral_raise | shoulders | dumbbell,pin_stack\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("week 1 should list every candidate unmarked: want %q in:\n%s", want, s)
		}
	}
}

func TestAnchorsAreWhatOpenedEveryDayOfTheTypeInTheWeeksBefore(t *testing.T) {
	c := agentFixture()
	// w4's push days opened differently (d1 seated, d4 lateral): no anchor.
	if a, ok := c.anchors()[1]; ok {
		t.Errorf("push anchor = %v from a week whose push days disagree, want none", a)
	}
	c.plans[4].Days[2].Exercises[0].PatternID = "seated_chest_press"
	a := c.anchors()
	if a[1].ID != "seated_chest_press" || a[1].Weeks != 2 || a[4] != a[1] {
		t.Errorf("push anchors %v, want seated_chest_press for 2 weeks on days 1 and 4", a)
	}
	if a[2].ID != "lat_pulldown" || a[2].Weeks != 1 {
		t.Errorf("pull anchor = %v, want lat_pulldown for 1 week: week 3 has no pull day", a[2])
	}
	if _, ok := a[3]; ok {
		t.Errorf("legs anchor = %v, want none: legs never opened with anything", a[3])
	}
	if f := c.Facts(); f.Anchors[1].ID != "seated_chest_press" {
		t.Errorf("Facts().Anchors[1].ID = %q, want seated_chest_press: the validator's facts carry the anchors", f.Anchors[1].ID)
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
		t.Errorf("a push day carries the leg press history: want no %q or %q in:\n%s", "leg_press", note, push)
	}
	if !strings.Contains(push, "seated_chest_press:") {
		t.Errorf("a push day lost its own history: want %q in:\n%s", "seated_chest_press:", push)
	}
	legs, err := c.DayContext(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(legs, "leg_press:") || !strings.Contains(legs, note) {
		t.Errorf("a legs day lost the leg press history: want %q and %q in:\n%s", "leg_press:", note, legs)
	}
	// Out-for-pain and the validator read the store, not the filtered history.
	if f := c.Facts(); !f.Trained["leg_press"] {
		t.Errorf("Facts().Trained[leg_press] = false, want true: the validator's facts keep it")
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
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "not sent") || strings.Contains(got, "lat_pulldown at most") {
		t.Errorf("notes or another day type's limit leaked: want no %q or %q in:\n%s", "not sent", "lat_pulldown at most", got)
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
		"Open the day with seated_chest_press: it has opened every push day for 2 week(s), and an anchor stays three or four weeks.\n",
		"assisted_dip is NEW: a first session starts at 60 assist or more, below 90.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	// Held three weeks, the anchor may move: no line.
	c.plans[2] = c.plans[3]
	if got, _ := c.DayContext(1, nil); strings.Contains(got, "Open the day with") {
		t.Errorf("an anchor held three weeks is still stated: want no %q in:\n%s", "Open the day with", got)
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
		t.Errorf("push: got %s, want dumbbell_fly,elliptical,incline_press,lateral_raise,seated_chest_press", got)
	}
	// What was removed says why, and only movements of the day's type are listed.
	const wantLeft = "[{PatternID:cable_crossover Excluded:true BlockedBy:[]} {PatternID:shoulder_press Excluded:false BlockedBy:[shoulder]}]"
	if got := fmt.Sprintf("%+v", left); got != wantLeft {
		t.Errorf("push left out: got %s, want %s", got, wantLeft)
	}
	if ids, left := c.OffPlan("rest"); strings.Join(ids, ",") != "elliptical" || len(left) != 0 {
		t.Errorf("rest: got %v, left out %+v; want elliptical, none left out", ids, left)
	}
	if l := c.Limits("dumbbell_fly"); len(l) != 1 || l[0].ID != "easy" {
		t.Errorf("limits on dumbbell_fly: got %+v, want one, easy", l)
	}
	if l := c.Limits("shoulder_press"); len(l) != 0 {
		t.Errorf("a block is a removal, not a limit: got %+v, want no limits", l)
	}
}

// Every block that names a movement is quoted, in the order Constraints gives
// them: the holds, then the issues.
func TestOffPlanNamesEveryBlockOnAMovementInConstraintOrder(t *testing.T) {
	c := agentFixture()
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "shoulder_press", Muscle: "shoulders", LoadPatterns: []string{"overhead"}})
	c.issues = []openIssue{{ID: "alpha", Week: 4, Level: "block", LoadPatterns: []string{"overhead"}}}
	c.holds = []hold{
		{ID: "zeta", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"shoulder_press"}},
		{ID: "beta", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"shoulder_press", "lateral_raise"}},
	}
	_, left := c.OffPlan("push")
	got := map[string][]string{}
	for _, l := range left {
		got[l.PatternID] = l.BlockedBy
	}
	if want := []string{"zeta", "beta", "alpha"}; !reflect.DeepEqual(got["shoulder_press"], want) {
		t.Errorf("%s blocked by %v, want %v", "shoulder_press", got["shoulder_press"], want)
	}
	if want := []string{"beta"}; !reflect.DeepEqual(got["lateral_raise"], want) {
		t.Errorf("%s blocked by %v, want %v", "lateral_raise", got["lateral_raise"], want)
	}
}

// A hold on everything takes out the whole day type and cardio from the week it
// is set, and nothing before that.
func TestOffPlanAnEverythingBlockLeavesOutTheDayTypeAndCardio(t *testing.T) {
	for _, tc := range []struct {
		name      string
		week      int
		leftOut   []string
		available []string
	}{
		{"from the target week", 5, []string{"cable_crossover", "dumbbell_fly", "elliptical", "lateral_raise", "seated_chest_press"}, nil},
		{"from the next week", 6, []string{"cable_crossover"}, []string{"dumbbell_fly", "elliptical", "lateral_raise", "seated_chest_press"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := agentFixture()
			c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "elliptical", Muscle: "cardio"})
			c.holds = []hold{{ID: "rest", Week: tc.week, Level: "block", Scope: "everything"}}
			ids, left := c.OffPlan("push")
			var out []string
			for _, l := range left {
				out = append(out, l.PatternID)
				if l.Excluded {
					continue
				}
				if !reflect.DeepEqual(l.BlockedBy, []string{"rest"}) {
					t.Errorf("%s blocked by %v, want [rest]", l.PatternID, l.BlockedBy)
				}
			}
			if !reflect.DeepEqual(out, tc.leftOut) {
				t.Errorf("left out %v, want %v", out, tc.leftOut)
			}
			if !reflect.DeepEqual(ids, tc.available) {
				t.Errorf("offered %v, want %v", ids, tc.available)
			}
		})
	}
}

func TestLastWeekIsThePreviousWeeksIdsForThisDayInPlanOrder(t *testing.T) {
	c := agentFixture()
	c.plans[4] = model.Plan{Days: []model.PlanDay{
		{DayNumber: 2, Exercises: []model.PlanExercise{{PatternID: "lat_pulldown"}}},
		{DayNumber: 1, Exercises: []model.PlanExercise{
			{PatternID: "seated_chest_press", TargetSets: 3, TargetReps: "8-12"}, {PatternID: "dumbbell_fly", TargetSets: 2}, {PatternID: "lateral_raise", TargetSets: 4},
		}},
	}}
	s, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Plan order, not alphabetical and not the candidates' order; sets, no loads or reps.
	if want := "LAST WEEK, day 1: seated_chest_press x3, dumbbell_fly x2, lateral_raise x4" + setsCarry + swapsSoFar(0); !strings.Contains(s, want) {
		t.Errorf("want %q in:\n%s", want, s)
	}
	// Only this day number's own movements, from the previous week only.
	if strings.Contains(s, "LAST WEEK, day 2") || strings.Contains(s, "lat_pulldown, ") {
		t.Errorf("other days leaked in: want no %q or %q in:\n%s", "LAST WEEK, day 2", "lat_pulldown, ", s)
	}
	if strings.Contains(s, "8-12, ") || strings.Contains(s, "press 3x") {
		t.Errorf("loads or reps in the line: want no %q or %q in:\n%s", "8-12, ", "press 3x", s)
	}
}

func TestNoLastWeekLineWithoutAPreviousDay(t *testing.T) {
	c := agentFixture()
	if got, want := c.lastWeek(4, nil), "LAST WEEK, day 4: lateral_raise x3"+setsCarry+swapsSoFar(0); got != want {
		t.Fatalf("fixture day 4: got %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name  string
		setup func(c *Context)
		day   int
	}{
		{"week 1", func(c *Context) {
			c.target = 1
			c.plans[1] = c.plans[3] // the target week's own plan is not last week
		}, 1},
		{"last week has no plan", func(c *Context) { c.target = 7 }, 1}, // week 6 has no plan
		{"an empty day", func(c *Context) { c.plans[4] = model.Plan{Days: []model.PlanDay{{DayNumber: 2}}} }, 2},
		{"a day last week lacked", func(c *Context) {}, 3}, // week 4 has no day 3
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := agentFixture()
			tc.setup(c)
			if got := c.lastWeek(tc.day, nil); got != "" {
				t.Errorf("lastWeek(%d) = %q, want none", tc.day, got)
			}
		})
	}
	s, err := agentFixture().DayContext(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "LAST WEEK") {
		t.Errorf("line written with nothing to say: want no %q in:\n%s", "LAST WEEK", s)
	}
}

const setsCarry = "; sets carry over with the movement"

func swapsSoFar(n int) string {
	if n >= MaxSwapsPerWeek {
		return "; this day may swap none of them (the week has used both; pain or a hold does not count)\n"
	}
	return fmt.Sprintf("; this day may swap at most %d of them (the week has used %d of 2; pain or a hold does not count)\n", MaxSwapsPerWeek-n, n)
}

// swapFixture is week 5 with a week-4 plan of two push days and a pull day, and
// day 4 the one being planned.
func swapFixture() *Context {
	c := agentFixture()
	ex := func(n int, ids ...string) model.PlanDay {
		d := model.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id, TargetSets: 3})
		}
		return d
	}
	c.plans[4] = model.Plan{Days: []model.PlanDay{
		ex(1, "seated_chest_press", "dumbbell_fly", "lateral_raise"),
		ex(2, "lat_pulldown", "cable_crossover"),
		ex(4, "seated_chest_press", "lateral_raise"),
	}}
	return c
}

func TestLastWeekCountsTheSwapsTheDecidedDaysMade(t *testing.T) {
	day := func(n int, ids ...string) model.PlanDay {
		d := model.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id})
		}
		return d
	}
	c := swapFixture()
	const head = "LAST WEEK, day 4: seated_chest_press x3, lateral_raise x3" + setsCarry
	for _, tc := range []struct {
		name    string
		decided []model.PlanDay
		want    int
	}{
		{"nothing decided", nil, 0},
		{"a day that kept every movement and added one", []model.PlanDay{day(1, "seated_chest_press", "dumbbell_fly", "lateral_raise", "leg_press")}, 0},
		{"one dropped", []model.PlanDay{day(1, "seated_chest_press", "lateral_raise")}, 1},
		{"two dropped on one day", []model.PlanDay{day(1, "seated_chest_press")}, 2},
		{"one dropped on each of two days", []model.PlanDay{day(1, "seated_chest_press", "lateral_raise"), day(2, "cable_crossover")}, 2},
		{"a decided day with no plan last week", []model.PlanDay{day(3, "leg_press")}, 0},
		{"the day being planned is not counted", []model.PlanDay{day(4, "leg_press")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.lastWeek(4, tc.decided); got != head+swapsSoFar(tc.want) {
				t.Errorf("got %q, want %q (%d swaps)", got, head+swapsSoFar(tc.want), tc.want)
			}
		})
	}
	// The wording is the same through the whole context.
	s, err := c.DayContext(4, []model.PlanDay{day(1, "seated_chest_press")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, head+swapsSoFar(2)) {
		t.Errorf("both swaps not stated: want %q in:\n%s", head+swapsSoFar(2), s)
	}
	// No last week for the day, no swap text at all.
	if s, _ = c.DayContext(3, []model.PlanDay{day(1, "seated_chest_press")}); strings.Contains(s, "swapped") || strings.Contains(s, "swaps") {
		t.Errorf("swap text without a LAST WEEK line: want no %q or %q in:\n%s", "swapped", "swaps", s)
	}
}

// What a hold, pain or the exclusion list takes out is not a swap the week has
// to ration.
func TestLastWeekDoesNotCountWhatWasForcedOut(t *testing.T) {
	day1 := func(ids ...string) []model.PlanDay {
		d := model.PlanDay{DayNumber: 1}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id})
		}
		return []model.PlanDay{d}
	}
	for _, tc := range []struct {
		name    string
		force   func(c *Context)
		dropped string // the id the decided day dropped; it keeps the rest
		want    int
	}{
		{"unforced control", func(c *Context) {}, "dumbbell_fly", 1},
		{"excluded", func(c *Context) {}, "cable_crossover", 0},
		{"out for pain", func(c *Context) {
			c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
		}, "lateral_raise", 0},
		{"blocked by a hold", func(c *Context) {
			c.holds = []hold{{ID: "shoulder", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 0},
		{"blocked from a later week", func(c *Context) {
			c.holds = []hold{{ID: "shoulder", Week: 6, Level: "block", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 1},
		{"blocked by an issue", func(c *Context) {
			c.lib.Patterns[1].LoadPatterns = []string{"fly"}
			c.issues = []openIssue{{ID: "shoulder", Week: 4, Level: "block", LoadPatterns: []string{"fly"}}}
		}, "dumbbell_fly", 0},
		{"blocked by an issue from a later week", func(c *Context) {
			c.lib.Patterns[1].LoadPatterns = []string{"fly"}
			c.issues = []openIssue{{ID: "shoulder", Week: 5, Level: "block", LoadPatterns: []string{"fly"}}}
		}, "dumbbell_fly", 1},
		{"blocked by an everything hold", func(c *Context) {
			c.holds = []hold{{ID: "rest", Week: 5, Level: "block", Scope: "everything"}}
		}, "dumbbell_fly", 0},
		{"an everything hold from a later week", func(c *Context) {
			c.holds = []hold{{ID: "rest", Week: 6, Level: "block", Scope: "everything"}}
		}, "dumbbell_fly", 1},
		{"held, not blocked", func(c *Context) {
			c.holds = []hold{{ID: "shoulder", Week: 5, Level: "hold", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := swapFixture()
			c.plans[4] = model.Plan{Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{
				{PatternID: "seated_chest_press"}, {PatternID: tc.dropped},
			}}, {DayNumber: 4, Exercises: []model.PlanExercise{{PatternID: "seated_chest_press", TargetSets: 3}}}}}
			tc.force(c)
			got := c.lastWeek(4, day1("seated_chest_press"))
			if want := "LAST WEEK, day 4: seated_chest_press x3" + setsCarry + swapsSoFar(tc.want); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// Swaps is the one counting rule: the total over every day handed in, the
// submitted one included, and the ids dropped by the day asked about only.
func TestSwapsCountsTheWeekAndNamesThisDaysDrops(t *testing.T) {
	day := func(n int, ids ...string) model.PlanDay {
		d := model.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id})
		}
		return d
	}
	c := swapFixture()
	earlier := day(1, "seated_chest_press") // drops dumbbell_fly and lateral_raise
	for _, tc := range []struct {
		name  string
		days  []model.PlanDay
		total int
		drops []string
	}{
		{"nothing submitted", nil, 0, nil},
		{"this day keeps everything", []model.PlanDay{day(4, "seated_chest_press", "lateral_raise")}, 0, nil},
		{"this day drops one", []model.PlanDay{day(4, "seated_chest_press")}, 1, []string{"lateral_raise"}},
		{"earlier days count in the total but not the drops", []model.PlanDay{earlier, day(4, "seated_chest_press")}, 3, []string{"lateral_raise"}},
		{"earlier days alone", []model.PlanDay{earlier, day(4, "seated_chest_press", "lateral_raise")}, 2, nil},
		{"a day with no plan last week", []model.PlanDay{day(3, "leg_press")}, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total, drops := c.Swaps(4, tc.days)
			if total != tc.total || !reflect.DeepEqual(drops, tc.drops) {
				t.Errorf("Swaps = %d, %v; want %d, %v", total, drops, tc.total, tc.drops)
			}
		})
	}
	// Plan order, whatever order the day lists its movements in.
	if total, drops := c.Swaps(1, []model.PlanDay{day(1, "dumbbell_fly")}); total != 2 || !reflect.DeepEqual(drops, []string{"seated_chest_press", "lateral_raise"}) {
		t.Errorf("plan order: Swaps = %d, %v; want 2, [seated_chest_press lateral_raise]", total, drops)
	}
	// Forced ids are in neither number.
	c.holds = []hold{{ID: "shoulder", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"lateral_raise"}}}
	if total, drops := c.Swaps(4, []model.PlanDay{day(4, "seated_chest_press")}); total != 0 || len(drops) != 0 {
		t.Errorf("a blocked movement counted: Swaps = %d, %v; want 0, none", total, drops)
	}
	c = swapFixture()
	c.excluded = map[string]bool{"lateral_raise": true}
	if total, drops := c.Swaps(4, []model.PlanDay{day(4, "seated_chest_press")}); total != 0 || len(drops) != 0 {
		t.Errorf("an excluded movement counted: Swaps = %d, %v; want 0, none", total, drops)
	}
}

// shrunkFixture is week 5 whose day 4 holds 5 exercises after a week-4 day 4 of
// six, so one of last week's has to go.
func shrunkFixture() (*Context, []string) {
	c := agentFixture()
	ids := []string{"seated_chest_press", "dumbbell_fly", "lateral_raise", "lat_pulldown", "leg_press", "chin_up"}
	d := model.PlanDay{DayNumber: 4}
	for _, id := range ids {
		d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id, TargetSets: 3})
	}
	c.plans[4] = model.Plan{Days: []model.PlanDay{d}}
	return c, ids
}

func keep(day int, ids ...string) model.PlanDay {
	d := model.PlanDay{DayNumber: day}
	for _, id := range ids {
		d.Exercises = append(d.Exercises, model.PlanExercise{PatternID: id})
	}
	return d
}

// A day that holds fewer exercises than last week's did cannot keep them all:
// the drops that the smaller size forces are not swaps.
func TestADropForcedByASmallerDayIsNotASwap(t *testing.T) {
	c, ids := shrunkFixture()
	for _, tc := range []struct {
		name  string
		kept  []string
		total int
		drops []string
	}{
		{"one dropped, one was forced by the size", ids[:5], 0, nil},
		{"two dropped, one beyond the size", ids[:4], 1, []string{"leg_press", "chin_up"}},
		{"none dropped", ids, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total, drops := c.Swaps(4, []model.PlanDay{keep(4, tc.kept...)})
			if total != tc.total || !reflect.DeepEqual(drops, tc.drops) {
				t.Errorf("Swaps = %d, %v; want %d, %v", total, drops, tc.total, tc.drops)
			}
		})
	}
	// The week's count sees only the swaps beyond the free ones.
	if n := c.swapsMade(1, []model.PlanDay{keep(4, ids[:4]...)}); n != 1 {
		t.Errorf("swapsMade = %d, want 1", n)
	}
}

// A day that shrank by pain and by size is credited once for each, not twice:
// the pain-forced drop is taken off before the size is compared.
func TestAForcedDropAndASmallerDayAreNotCreditedTwice(t *testing.T) {
	c, ids := shrunkFixture()
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
	without := func(id string) []string {
		var out []string
		for _, x := range ids {
			if x != id {
				out = append(out, x)
			}
		}
		return out
	}
	// Six last week, one out for pain: five left for five places, no free drop.
	if total, drops := c.Swaps(4, []model.PlanDay{keep(4, without("lateral_raise")...)}); total != 0 || len(drops) != 0 {
		t.Errorf("only the pain drop: Swaps = %d, %v; want 0, none", total, drops)
	}
	// One more gone is an unforced swap, because nothing forced the size.
	if total, drops := c.Swaps(4, []model.PlanDay{keep(4, without("lateral_raise")[:4]...)}); total != 1 || !reflect.DeepEqual(drops, []string{"chin_up"}) {
		t.Errorf("pain drop and one more: Swaps = %d, %v; want 1, [chin_up]", total, drops)
	}
}

func TestLastWeekSaysHowManyDropsAreFree(t *testing.T) {
	c, ids := shrunkFixture()
	head := "LAST WEEK, day 4: " + strings.Join(ids, " x3, ") + " x3" + setsCarry
	free := "; if this day goes down to its budget of 5, 1 of them may go without counting"
	if got, want := c.lastWeek(4, nil), head+free+swapsSoFar(0); got != want {
		t.Errorf("shrunk day:\n got %q\nwant %q", got, want)
	}
	// Nothing free, nothing said: a day as large as last week's, or the fixture's.
	c.budget[4] = 6
	if got, want := c.lastWeek(4, nil), head+swapsSoFar(0); got != want {
		t.Errorf("same size:\n got %q\nwant %q", got, want)
	}
	// Pain takes the free one: the line does not promise it twice.
	c.budget[4] = 5
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
	if got, want := c.lastWeek(4, nil), head+swapsSoFar(0); got != want {
		t.Errorf("shrunk by pain:\n got %q\nwant %q", got, want)
	}
}

// Keep is last week's day without what is forced out, in plan order, and the
// drops a smaller day gets free.
func TestKeepIsLastWeeksDayLessWhatIsForcedOut(t *testing.T) {
	c, ids := shrunkFixture()
	if got, free := c.Keep(4); !reflect.DeepEqual(got, ids) || free != 1 {
		t.Errorf("Keep = %v, %d; want %v, 1", got, free, ids)
	}
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
	want := []string{"seated_chest_press", "dumbbell_fly", "lat_pulldown", "leg_press", "chin_up"}
	if got, free := c.Keep(4); !reflect.DeepEqual(got, want) || free != 0 {
		t.Errorf("Keep with one out for pain = %v, %d; want %v, 0", got, free, want)
	}
	if got, free := c.Keep(2); got != nil || free != 0 {
		t.Errorf("Keep for a day last week did not have = %v, %d; want nil, 0", got, free)
	}
}

// An excluded movement last week's day held is named once, as a drop that is
// not a swap, and nowhere else: not in its history, OUT FOR PAIN or the table.
func TestAnExcludedMovementIsNamedOnlyWhereItIsToBeDropped(t *testing.T) {
	c := agentFixture()
	note := "Elbow flared up"
	c.plans[4] = model.Plan{Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{
		{PatternID: "seated_chest_press", TargetSets: 3}, {PatternID: "cable_crossover", TargetSets: 3}, {PatternID: "lateral_raise", TargetSets: 2},
	}}}}
	c.hist["cable_crossover"] = []store.Digest{{Week: 4, MovementID: "cable_crossover", Reps: []int{10, 10, 10}, Exposures: 1, PainFlag: true, Note: &note}}
	kept := []model.PlanDay{keep(1, "seated_chest_press", "lateral_raise")}
	// A day type with no muscle filter is handed the shared history itself.
	c.split[1] = "full"

	s, err := c.DayContext(1, kept)
	if err != nil {
		t.Fatal(err)
	}
	const want = "LAST WEEK, day 1: seated_chest_press x3, lateral_raise x2" + setsCarry +
		"; excluded now, drop them (not a swap): cable_crossover" +
		"; this day may swap at most 2 of them (the week has used 0 of 2; pain or a hold does not count)\n"
	if !strings.Contains(s, want) {
		t.Errorf("want %q in:\n%s", want, s)
	}
	// The line above is the only mention, and dropping it spent no swap.
	if n := strings.Count(s, "cable_crossover"); n != 1 {
		t.Errorf("cable_crossover appears %d times, want 1 (the drop clause) in:\n%s", n, s)
	}
	if len(c.hist["cable_crossover"]) != 1 {
		t.Errorf("the shared history lost the excluded movement: %v", c.hist["cable_crossover"])
	}

	// A lighter week sets its own sets, but still names what to drop.
	c.SetPhase("ease")
	if got, want := c.lastWeek(1, kept), "LAST WEEK, day 1: seated_chest_press, lateral_raise; excluded now, drop them (not a swap): cable_crossover"; !strings.HasPrefix(got, want) {
		t.Errorf("lighter week: got %q, want it to start %q", got, want)
	}
}

func TestFactsCarryLastWeeksSetsByDayAndMovement(t *testing.T) {
	c := agentFixture()
	c.plans[4] = model.Plan{Days: []model.PlanDay{
		{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: "seated_chest_press", TargetSets: 3}, {PatternID: "lateral_raise", TargetSets: 2}}},
		{DayNumber: 2},
	}}
	want := map[int]map[string]int{1: {"seated_chest_press": 3, "lateral_raise": 2}}
	if got := c.Facts().LastSets; !reflect.DeepEqual(got, want) {
		t.Errorf("LastSets = %v, want %v (an empty day is no day)", got, want)
	}
	c.target = 1
	if got := c.Facts().LastSets; len(got) != 0 {
		t.Errorf("week 1 LastSets = %v, want none", got)
	}
}

// A lighter week sets its own sets on purpose, so the week after it carries the
// sets of the build week before, and a movement only the lighter week held has
// none to carry.
func TestSetsCarryOverFromTheLatestBuildWeekAfterALighterWeek(t *testing.T) {
	c := agentFixture()
	ex := func(id string, sets int) model.PlanExercise {
		return model.PlanExercise{PatternID: id, TargetSets: sets}
	}
	c.plans[3] = model.Plan{Phase: "build", Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{ex("seated_chest_press", 4), ex("lateral_raise", 3)}}}}
	c.plans[4] = model.Plan{Phase: "ease", Days: []model.PlanDay{{DayNumber: 1, Exercises: []model.PlanExercise{
		ex("seated_chest_press", 2), ex("lateral_raise", 2), ex("dumbbell_fly", 2),
	}}}}

	got := c.lastWeek(1, nil)
	const want = "LAST WEEK, day 1: seated_chest_press x4, lateral_raise x3, dumbbell_fly" + setsCarry
	if !strings.HasPrefix(got, want) {
		t.Errorf("got %q, want it to start %q", got, want)
	}
	wantSets := map[int]map[string]int{1: {"seated_chest_press": 4, "lateral_raise": 3}}
	if sets := c.Facts().LastSets; !reflect.DeepEqual(sets, wantSets) {
		t.Errorf("LastSets = %v, want %v (dumbbell_fly was new in the lighter week)", sets, wantSets)
	}

	// Nothing from a build week to carry: no sets, and no clause saying so.
	c.plans[3] = model.Plan{Phase: "build", Days: []model.PlanDay{{DayNumber: 2, Exercises: []model.PlanExercise{ex("lat_pulldown", 3)}}}}
	c.plans[2] = model.Plan{}
	got = c.lastWeek(1, nil)
	if want := "LAST WEEK, day 1: seated_chest_press, lateral_raise, dumbbell_fly; "; !strings.HasPrefix(got, want) || strings.Contains(got, "sets carry over") {
		t.Errorf("got %q, want it to start %q with no sets clause", got, want)
	}
	if sets := c.Facts().LastSets[1]; len(sets) != 0 {
		t.Errorf("LastSets day 1 = %v, want none", sets)
	}

	// A lighter week planning itself still carries none.
	c.plans[5] = model.Plan{Phase: "ease"}
	if got := c.lastWeek(1, nil); strings.Contains(got, " x") || strings.Contains(got, "sets carry over") {
		t.Errorf("lighter target week: got %q, want no sets", got)
	}
}

// A movement out for pain a week or more may come back at its last load without
// pain, below the heavier one that hurt; one still being done keeps holding.
func TestAMovementBackFromPainMayReturnAtItsLastLoadWithoutPain(t *testing.T) {
	c := agentFixture()
	load := func(w int, id string, kg float64, pain bool) store.Digest {
		return store.Digest{Week: w, MovementID: id, Reps: []int{10, 10, 10}, Exposures: 1, CarriedLoadKg: &kg, PainFlag: pain}
	}
	// lat_pulldown: fine at 20, hurt at 30 in week 3, not done in week 4.
	c.hist["lat_pulldown"] = []store.Digest{load(2, "lat_pulldown", 20, false), load(3, "lat_pulldown", 30, true)}
	// lateral_raise: fine at 5, hurt at 7.5 last week; still in the plan.
	c.hist["lateral_raise"] = []store.Digest{load(3, "lateral_raise", 5, false), load(4, "lateral_raise", 7.5, true)}
	c.plans[4] = model.Plan{Days: []model.PlanDay{{DayNumber: 4, Exercises: []model.PlanExercise{{PatternID: "lateral_raise"}}}}}

	f := c.Facts()
	if got := f.LastCarried["lat_pulldown"].ReturnKg; got != 20 {
		t.Errorf("lat_pulldown back from pain: ReturnKg %v, want 20 (its last load without pain)", got)
	}
	if got := f.LastCarried["lateral_raise"].ReturnKg; got != 0 {
		t.Errorf("lateral_raise hurt last week and is still done: ReturnKg %v, want 0 (pain holds)", got)
	}
}

// sizedFixture is week 5 whose day 4 had `last` exercises in week 4 and whose
// profile gives it `budget`; either may be 0 for none.
func sizedFixture(last, budget int) *Context {
	c := agentFixture()
	ids := []string{"seated_chest_press", "dumbbell_fly", "lateral_raise", "lat_pulldown", "leg_press", "chin_up", "pec_deck_fly", "dip"}
	if last > 0 {
		c.plans[4] = model.Plan{Days: []model.PlanDay{keep(4, ids[:last]...)}}
	} else {
		c.plans[4] = model.Plan{}
	}
	c.budget = map[int]int{4: budget}
	return c
}

// A day is asked for last week's size, and may be submitted at that size or at
// the budget; a size that is not known leaves the other.
func TestADaySizeFollowsLastWeekWithinTheBudget(t *testing.T) {
	for _, tc := range []struct {
		name         string
		last, budget int
		size, lo, hi int
	}{
		{"last week over the budget", 6, 5, 6, 5, 6},
		{"last week under the budget", 7, 8, 7, 7, 8},
		{"the same size", 5, 5, 5, 5, 5},
		{"no last week", 0, 5, 5, 5, 5},
		{"no budget", 6, 0, 6, 6, 6},
		{"neither", 0, 0, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sizedFixture(tc.last, tc.budget)
			if got := c.Size(4); got != tc.size {
				t.Errorf("Size = %d, want %d", got, tc.size)
			}
			if lo, hi := c.SizeRange(4); lo != tc.lo || hi != tc.hi {
				t.Errorf("SizeRange = %d, %d; want %d, %d", lo, hi, tc.lo, tc.hi)
			}
			if got := c.Budget(4); got != tc.budget {
				t.Errorf("Budget = %d, want the profile's %d", got, tc.budget)
			}
		})
	}
}

// Both layouts ask for the day's size and say why it is not the budget; where
// the two agree the line is the plain one.
func TestTheTaskLineAsksForTheSize(t *testing.T) {
	for _, tc := range []struct {
		name         string
		last, budget int
		note         string
	}{
		{"last week over the budget", 6, 5, " (last week's size; the budget is 5)"},
		{"last week under the budget", 7, 8, " (last week's size; the budget is 8)"},
		{"the same size", 5, 5, ""},
		{"no last week", 0, 5, ""},
		{"no budget", 6, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := sizedFixture(tc.last, tc.budget)
			size := tc.budget
			if tc.last > 0 {
				size = tc.last
			}
			v1, err := c.DayContext(4, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("DAY 4 of week 5: Push, %d exercises%s.\n", size, tc.note); !strings.HasPrefix(v1, want) {
				t.Errorf("v1 starts %q, want %q", strings.SplitN(v1, "\n", 2)[0], want)
			}
			c.prompt = PromptV2
			v2, err := c.DayContext(4, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("Plan day 4 of week 5: Push, %d exercises%s. Then call submit_day.\n", size, tc.note); !strings.HasSuffix(v2, want) {
				t.Errorf("v2 ends %q, want %q", v2[strings.LastIndex(v2[:len(v2)-1], "\n")+1:], want)
			}
		})
	}
}
