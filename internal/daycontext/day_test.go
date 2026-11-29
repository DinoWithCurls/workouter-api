package daycontext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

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

// keepList is a day message's KEEP list as "id xN", or "id" where no sets
// carry, comma-separated; "" when there is none.
func keepList(text string) string {
	_, rest, ok := strings.Cut(text, "\nKEEP: ")
	if !ok {
		return ""
	}
	var out []string
	for _, l := range strings.Split(rest, "\n")[2:] {
		cols := strings.Split(l, " | ")
		if len(cols) < 4 {
			break
		}
		if cols[3] == "-" {
			out = append(out, cols[0])
		} else {
			out = append(out, cols[0]+" "+cols[3])
		}
	}
	return strings.Join(out, ", ")
}

// swapsLine is a day message's "Swaps left today" line, "" when there is none.
func swapsLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "Swaps left today: ") {
			return l
		}
	}
	return ""
}

// swapsLeft is the swaps line when the week's other days have used n.
func swapsLeft(n int) string {
	if n >= MaxSwapsPerWeek {
		return "Swaps left today: none (the week has used both)."
	}
	return fmt.Sprintf("Swaps left today: %d (the week has used %d of 2).", MaxSwapsPerWeek-n, n)
}

func TestDayContextStatesFactsNotVerdicts(t *testing.T) {
	c := agentFixture()
	decided := []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: "dumbbell_fly"}, {PatternID: "seated_chest_press"}}}}
	s, err := c.DayContext(4, decided)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Plan day 4 of week 5: Push, 1 exercises, as last week.",
		// Never-trained is a list of its own, with what each is loaded with.
		"NEW, never trained (M5): dumbbell_fly (chest; dumbbell)\n",
		"New movements: at most 2 today (the week has used 1 of 3).\n",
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
	decided[0].Exercises = append(decided[0].Exercises, workout.PlanExercise{PatternID: "new_a"}, workout.PlanExercise{PatternID: "new_b"})
	if s, _ = c.DayContext(4, decided); !strings.Contains(s, "New movements: none today; every movement must have history.\n") {
		t.Errorf("spent novelty budget not stated: want %q in:\n%s", "New movements: none today; every movement must have history.", s)
	}
}

func TestAFirstWeekListsEveryCandidateAsNew(t *testing.T) {
	c := agentFixture()
	c.target, c.plans, c.hist = 1, nil, map[string][]store.Digest{}
	s, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "Open with") || strings.Contains(s, "KEEP") || strings.Contains(s, "New movements:") {
		t.Errorf("week 1 claims a past: want no opener, KEEP or new-movement count in:\n%s", s)
	}
	const want = "MOVEMENTS (first week: all new): dumbbell_fly (chest; dumbbell), lateral_raise (shoulders; dumbbell, pin_stack), seated_chest_press (chest; pin_stack)\n"
	if !strings.Contains(s, want) {
		t.Errorf("week 1 should list every candidate: want %q in:\n%s", want, s)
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
	if !strings.Contains(push, "\nseated_chest_press | ") {
		t.Errorf("a push day lost its own history: want a seated_chest_press line in:\n%s", push)
	}
	legs, err := c.DayContext(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(legs, "\nleg_press | ") || !strings.Contains(legs, note) {
		t.Errorf("a legs day lost the leg press history: want a leg_press line and %q in:\n%s", note, legs)
	}
	// Out-for-pain and the validator read the store, not the filtered history.
	if f := c.Facts(); !f.Trained["leg_press"] {
		t.Errorf("Facts().Trained[leg_press] = false, want true: the validator's facts keep it")
	}
}

// The decided days go as lines, and the loads they fix for this day are on
// their lines: at most the earlier load, or for an assist at least it. Another day type's
// movement is named but fixes nothing here.
func TestDecidedDaysStateTheLimitsTheyFix(t *testing.T) {
	c := agentFixture()
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "assisted_dip", Muscle: "chest"})
	c.gym.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_dip"] = []string{"assist_stack"}
	kg := func(f float64) *float64 { return &f }
	decided := []workout.PlanDay{
		{DayNumber: 2, Exercises: []workout.PlanExercise{{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "10", TargetWeightKg: kg(30)}}},
		{DayNumber: 1, Exercises: []workout.PlanExercise{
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
		"assisted_dip (chest; assist_stack; assist at least 40, set by day 1)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if col := lineOf(t, got, "seated_chest_press"); !strings.HasPrefix(col, "at most 20 (set by day 1") {
		t.Errorf("seated_chest_press's load %q, want at most 20 set by day 1", col)
	}
	if strings.Contains(got, "not sent") || strings.Contains(got, "at most 30") {
		t.Errorf("notes or another day type's limit leaked: want no %q or %q in:\n%s", "not sent", "at most 30", got)
	}
}

// The anchor and a first assist are stated before the model submits, from the
// same facts the anchor warning and the first-load refusal read.
func TestDayLimitsStateTheAnchorAndTheFirstAssist(t *testing.T) {
	c := agentFixture()
	c.plans[3] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: "seated_chest_press"}}}, {DayNumber: 4, Exercises: []workout.PlanExercise{{PatternID: "seated_chest_press"}}}}}
	c.plans[4] = c.plans[3]
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "assisted_dip", Muscle: "chest"})
	c.gym.Implements["assist_stack"] = workout.Implement{Rungs: []float64{5}, BeyondStep: 5, Inverted: true}
	c.gym.Movements["assisted_dip"] = []string{"assist_stack"}
	c.bodyweight = 90
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Open with seated_chest_press (M2: it has opened every push day for 2 weeks).\n",
		"assisted_dip (chest; assist_stack; a first session starts at 60 assist or more, below bodyweight 90)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	// Held three weeks, the anchor may move: no line.
	c.plans[2] = c.plans[3]
	if got, _ := c.DayContext(1, nil); strings.Contains(got, "Open with") {
		t.Errorf("an anchor held three weeks is still stated: want no %q in:\n%s", "Open with", got)
	}
}

func TestOffPlanIsTheDayTypePlusCardioLessExcludedAndBlocked(t *testing.T) {
	c := agentFixture()
	c.lib.Patterns = append(c.lib.Patterns,
		workout.Pattern{ID: "elliptical", Muscle: "cardio"},
		workout.Pattern{ID: "shoulder_press", Muscle: "shoulders", LoadPatterns: []string{"overhead"}},
		workout.Pattern{ID: "incline_press", Muscle: "chest", LoadPatterns: []string{"incline"}},
	)
	// Excluded, but a back movement: not a push day's to leave out.
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "bent_over_row", Muscle: "back"})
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
	c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "shoulder_press", Muscle: "shoulders", LoadPatterns: []string{"overhead"}})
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
			c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: "elliptical", Muscle: "cardio"})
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

func TestKeptMovementsIsThePreviousWeeksIdsForThisDayInPlanOrder(t *testing.T) {
	c := agentFixture()
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{
		{DayNumber: 2, Exercises: []workout.PlanExercise{{PatternID: "lat_pulldown"}}},
		{DayNumber: 1, Exercises: []workout.PlanExercise{
			{PatternID: "seated_chest_press", TargetSets: 3, TargetReps: "8-12"}, {PatternID: "dumbbell_fly", TargetSets: 2}, {PatternID: "lateral_raise", TargetSets: 4},
		}},
	}}
	s, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Plan order, not alphabetical and not the candidates' order, with the sets.
	if got, want := keepList(s), "seated_chest_press x3, dumbbell_fly x2, lateral_raise x4"; got != want {
		t.Errorf("KEEP %q, want %q in:\n%s", got, want, s)
	}
	if !strings.Contains(s, "KEEP: last week's day 1, in its order; sets carry over\n") || swapsLine(s) != swapsLeft(0) {
		t.Errorf("want the KEEP heading for day 1 and %q in:\n%s", swapsLeft(0), s)
	}
	// Only this day number's own movements; the plan's reps are not a fact of the day.
	if strings.Contains(s, "lat_pulldown") || strings.Contains(s, "8-12") {
		t.Errorf("another day or the plan's reps leaked in: want no %q or %q in:\n%s", "lat_pulldown", "8-12", s)
	}
}

func TestNoKeepWithoutAPreviousDay(t *testing.T) {
	s, err := agentFixture().DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if keepList(s) != "lateral_raise x3" || swapsLine(s) != swapsLeft(0) {
		t.Fatalf("fixture day 4: KEEP %q, swaps %q, want lateral_raise x3 and %q", keepList(s), swapsLine(s), swapsLeft(0))
	}
	for _, tc := range []struct {
		name  string
		setup func(c *Week)
		day   int
	}{
		{"week 1", func(c *Week) {
			c.target = 1
			c.plans[1] = c.plans[3] // the target week's own plan is not last week
		}, 1},
		{"last week has no plan", func(c *Week) { c.target = 7 }, 1}, // week 6 has no plan
		{"an empty day", func(c *Week) { c.plans[4] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 2}}} }, 2},
		{"a day last week lacked", func(c *Week) {}, 3}, // week 4 has no day 3
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := agentFixture()
			tc.setup(c)
			s, err := c.DayContext(tc.day, nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(s, "KEEP") || swapsLine(s) != "" {
				t.Errorf("day %d: KEEP or swaps written with nothing to say:\n%s", tc.day, s)
			}
		})
	}
}

// swapFixture is week 5 with a week-4 plan of two push days and a pull day, and
// day 4 the one being planned.
func swapFixture() *Week {
	c := agentFixture()
	ex := func(n int, ids ...string) workout.PlanDay {
		d := workout.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id, TargetSets: 3})
		}
		return d
	}
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{
		ex(1, "seated_chest_press", "dumbbell_fly", "lateral_raise"),
		ex(2, "lat_pulldown", "cable_crossover"),
		ex(4, "seated_chest_press", "lateral_raise"),
	}}
	return c
}

func TestSwapsLeftCountsTheSwapsTheDecidedDaysMade(t *testing.T) {
	day := func(n int, ids ...string) workout.PlanDay {
		d := workout.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id})
		}
		return d
	}
	c := swapFixture()
	for _, tc := range []struct {
		name    string
		decided []workout.PlanDay
		want    int
	}{
		{"nothing decided", nil, 0},
		{"a day that kept every movement and added one", []workout.PlanDay{day(1, "seated_chest_press", "dumbbell_fly", "lateral_raise", "leg_press")}, 0},
		{"one dropped", []workout.PlanDay{day(1, "seated_chest_press", "lateral_raise")}, 1},
		{"two dropped on one day", []workout.PlanDay{day(1, "seated_chest_press")}, 2},
		{"one dropped on each of two days", []workout.PlanDay{day(1, "seated_chest_press", "lateral_raise"), day(2, "cable_crossover")}, 2},
		{"a decided day with no plan last week", []workout.PlanDay{day(3, "leg_press")}, 0},
		{"the day being planned is not counted", []workout.PlanDay{day(4, "leg_press")}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := c.DayContext(4, tc.decided)
			if err != nil {
				t.Fatal(err)
			}
			if keepList(s) != "seated_chest_press x3, lateral_raise x3" || swapsLine(s) != swapsLeft(tc.want) {
				t.Errorf("KEEP %q, swaps %q; want seated_chest_press x3, lateral_raise x3 and %q", keepList(s), swapsLine(s), swapsLeft(tc.want))
			}
		})
	}
	// No last week for the day, no swap text at all.
	if s, _ := c.DayContext(3, []workout.PlanDay{day(1, "seated_chest_press")}); swapsLine(s) != "" {
		t.Errorf("swap text without a KEEP list: want none in:\n%s", s)
	}
}

// What a hold, pain or the exclusion list takes out is not a swap the week has
// to ration.
func TestSwapsLeftDoesNotCountWhatWasForcedOut(t *testing.T) {
	day1 := func(ids ...string) []workout.PlanDay {
		d := workout.PlanDay{DayNumber: 1}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id})
		}
		return []workout.PlanDay{d}
	}
	for _, tc := range []struct {
		name    string
		force   func(c *Week)
		dropped string // the id the decided day dropped; it keeps the rest
		want    int
	}{
		{"unforced control", func(c *Week) {}, "dumbbell_fly", 1},
		{"excluded", func(c *Week) {}, "cable_crossover", 0},
		{"out for pain", func(c *Week) {
			c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
		}, "lateral_raise", 0},
		{"blocked by a hold", func(c *Week) {
			c.holds = []hold{{ID: "shoulder", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 0},
		{"blocked from a later week", func(c *Week) {
			c.holds = []hold{{ID: "shoulder", Week: 6, Level: "block", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 1},
		{"blocked by an issue", func(c *Week) {
			c.lib.Patterns[1].LoadPatterns = []string{"fly"}
			c.issues = []openIssue{{ID: "shoulder", Week: 4, Level: "block", LoadPatterns: []string{"fly"}}}
		}, "dumbbell_fly", 0},
		{"blocked by an issue from a later week", func(c *Week) {
			c.lib.Patterns[1].LoadPatterns = []string{"fly"}
			c.issues = []openIssue{{ID: "shoulder", Week: 5, Level: "block", LoadPatterns: []string{"fly"}}}
		}, "dumbbell_fly", 1},
		{"blocked by an everything hold", func(c *Week) {
			c.holds = []hold{{ID: "rest", Week: 5, Level: "block", Scope: "everything"}}
		}, "dumbbell_fly", 0},
		{"an everything hold from a later week", func(c *Week) {
			c.holds = []hold{{ID: "rest", Week: 6, Level: "block", Scope: "everything"}}
		}, "dumbbell_fly", 1},
		{"held, not blocked", func(c *Week) {
			c.holds = []hold{{ID: "shoulder", Week: 5, Level: "hold", Scope: "patterns", Movements: []string{"dumbbell_fly"}}}
		}, "dumbbell_fly", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := swapFixture()
			c.plans[4] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
				{PatternID: "seated_chest_press"}, {PatternID: tc.dropped},
			}}, {DayNumber: 4, Exercises: []workout.PlanExercise{{PatternID: "seated_chest_press", TargetSets: 3}}}}}
			tc.force(c)
			s, err := c.DayContext(4, day1("seated_chest_press"))
			if err != nil {
				t.Fatal(err)
			}
			// An everything block takes the kept movement too: it is BLOCKED, not kept.
			kept := keepList(s) == "seated_chest_press x3" || strings.Contains(s, "BLOCKED (do not prescribe; not a swap): seated_chest_press (rest)")
			if !kept || swapsLine(s) != swapsLeft(tc.want) {
				t.Errorf("KEEP %q, swaps %q; want seated_chest_press x3 and %q", keepList(s), swapsLine(s), swapsLeft(tc.want))
			}
		})
	}
}

// Swaps is the one counting rule: the total over every day handed in, the
// submitted one included, and the ids dropped by the day asked about only.
func TestSwapsCountsTheWeekAndNamesThisDaysDrops(t *testing.T) {
	day := func(n int, ids ...string) workout.PlanDay {
		d := workout.PlanDay{DayNumber: n}
		for _, id := range ids {
			d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id})
		}
		return d
	}
	c := swapFixture()
	earlier := day(1, "seated_chest_press") // drops dumbbell_fly and lateral_raise
	for _, tc := range []struct {
		name  string
		days  []workout.PlanDay
		total int
		drops []string
	}{
		{"nothing submitted", nil, 0, nil},
		{"this day keeps everything", []workout.PlanDay{day(4, "seated_chest_press", "lateral_raise")}, 0, nil},
		{"this day drops one", []workout.PlanDay{day(4, "seated_chest_press")}, 1, []string{"lateral_raise"}},
		{"earlier days count in the total but not the drops", []workout.PlanDay{earlier, day(4, "seated_chest_press")}, 3, []string{"lateral_raise"}},
		{"earlier days alone", []workout.PlanDay{earlier, day(4, "seated_chest_press", "lateral_raise")}, 2, nil},
		{"a day with no plan last week", []workout.PlanDay{day(3, "leg_press")}, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total, drops := c.Swaps(4, tc.days)
			if total != tc.total || !reflect.DeepEqual(drops, tc.drops) {
				t.Errorf("Swaps = %d, %v; want %d, %v", total, drops, tc.total, tc.drops)
			}
		})
	}
	// Plan order, whatever order the day lists its movements in.
	if total, drops := c.Swaps(1, []workout.PlanDay{day(1, "dumbbell_fly")}); total != 2 || !reflect.DeepEqual(drops, []string{"seated_chest_press", "lateral_raise"}) {
		t.Errorf("plan order: Swaps = %d, %v; want 2, [seated_chest_press lateral_raise]", total, drops)
	}
	// Forced ids are in neither number.
	c.holds = []hold{{ID: "shoulder", Week: 5, Level: "block", Scope: "patterns", Movements: []string{"lateral_raise"}}}
	if total, drops := c.Swaps(4, []workout.PlanDay{day(4, "seated_chest_press")}); total != 0 || len(drops) != 0 {
		t.Errorf("a blocked movement counted: Swaps = %d, %v; want 0, none", total, drops)
	}
	c = swapFixture()
	c.excluded = map[string]bool{"lateral_raise": true}
	if total, drops := c.Swaps(4, []workout.PlanDay{day(4, "seated_chest_press")}); total != 0 || len(drops) != 0 {
		t.Errorf("an excluded movement counted: Swaps = %d, %v; want 0, none", total, drops)
	}
}

// shrunkFixture is week 5 whose day 4 holds 5 exercises after a week-4 day 4 of
// six, so one of last week's has to go.
func shrunkFixture() (*Week, []string) {
	c := agentFixture()
	ids := []string{"seated_chest_press", "dumbbell_fly", "lateral_raise", "lat_pulldown", "leg_press", "chin_up"}
	d := workout.PlanDay{DayNumber: 4}
	for _, id := range ids {
		d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id, TargetSets: 3})
	}
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{d}}
	return c, ids
}

func keep(day int, ids ...string) workout.PlanDay {
	d := workout.PlanDay{DayNumber: day}
	for _, id := range ids {
		d.Exercises = append(d.Exercises, workout.PlanExercise{PatternID: id})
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
			total, drops := c.Swaps(4, []workout.PlanDay{keep(4, tc.kept...)})
			if total != tc.total || !reflect.DeepEqual(drops, tc.drops) {
				t.Errorf("Swaps = %d, %v; want %d, %v", total, drops, tc.total, tc.drops)
			}
		})
	}
	// The week's count sees only the swaps beyond the free ones.
	if n := c.swapsMade(1, []workout.PlanDay{keep(4, ids[:4]...)}); n != 1 {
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
	if total, drops := c.Swaps(4, []workout.PlanDay{keep(4, without("lateral_raise")...)}); total != 0 || len(drops) != 0 {
		t.Errorf("only the pain drop: Swaps = %d, %v; want 0, none", total, drops)
	}
	// One more gone is an unforced swap, because nothing forced the size.
	if total, drops := c.Swaps(4, []workout.PlanDay{keep(4, without("lateral_raise")[:4]...)}); total != 1 || !reflect.DeepEqual(drops, []string{"chin_up"}) {
		t.Errorf("pain drop and one more: Swaps = %d, %v; want 1, [chin_up]", total, drops)
	}
}

func TestSwapsLineSaysHowManyDropsAreFree(t *testing.T) {
	c, ids := shrunkFixture()
	line := func() string {
		t.Helper()
		s, err := c.DayContext(4, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.Join(ids, " x3, ") + " x3"; keepList(s) != want {
			t.Errorf("KEEP %q, want %q", keepList(s), want)
		}
		return swapsLine(s)
	}
	if got, want := line(), swapsLeft(0)+" 1 of KEEP may go without counting if the day goes down to its budget of 5."; got != want {
		t.Errorf("shrunk day:\n got %q\nwant %q", got, want)
	}
	// Nothing free, nothing said: a day as large as last week's, or the fixture's.
	c.budget[4] = 6
	if got, want := line(), swapsLeft(0); got != want {
		t.Errorf("same size:\n got %q\nwant %q", got, want)
	}
	// Pain takes the free one: the line does not promise it twice.
	c.budget[4] = 5
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
	if got, want := line(), swapsLeft(0); got != want {
		t.Errorf("shrunk by pain:\n got %q\nwant %q", got, want)
	}
}

// KeptMovements is last week's day without what is forced out, in plan order, and the
// drops a smaller day gets free.
func TestKeptMovementsIsLastWeeksDayLessWhatIsForcedOut(t *testing.T) {
	c, ids := shrunkFixture()
	if got, free := c.KeptMovements(4); !reflect.DeepEqual(got, ids) || free != 1 {
		t.Errorf("Keep = %v, %d; want %v, 1", got, free, ids)
	}
	c.hist["lateral_raise"] = []store.Digest{{Week: 4, PainFlag: true}}
	want := []string{"seated_chest_press", "dumbbell_fly", "lat_pulldown", "leg_press", "chin_up"}
	if got, free := c.KeptMovements(4); !reflect.DeepEqual(got, want) || free != 0 {
		t.Errorf("Keep with one out for pain = %v, %d; want %v, 0", got, free, want)
	}
	if got, free := c.KeptMovements(2); got != nil || free != 0 {
		t.Errorf("Keep for a day last week did not have = %v, %d; want nil, 0", got, free)
	}
}

// An excluded movement last week's day held is named once, as a drop that is
// not a swap, and nowhere else: not on a line of its own or OUT FOR PAIN.
func TestAnExcludedMovementIsNamedOnlyWhereItIsToBeDropped(t *testing.T) {
	c := agentFixture()
	note := "Elbow flared up"
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{PatternID: "seated_chest_press", TargetSets: 3}, {PatternID: "cable_crossover", TargetSets: 3}, {PatternID: "lateral_raise", TargetSets: 2},
	}}}}
	c.hist["cable_crossover"] = []store.Digest{{Week: 4, MovementID: "cable_crossover", Reps: []int{10, 10, 10}, Exposures: 1, PainFlag: true, Note: &note}}
	kept := []workout.PlanDay{keep(1, "seated_chest_press", "lateral_raise")}
	// A day type with no muscle filter is handed the shared history itself.
	c.split[1] = "full"

	s, err := c.DayContext(1, kept)
	if err != nil {
		t.Fatal(err)
	}
	const want = "\nEXCLUDED now (drop; not a swap): cable_crossover\n"
	if keepList(s) != "seated_chest_press x3, lateral_raise x2" || swapsLine(s) != swapsLeft(0) || !strings.Contains(s, want) {
		t.Errorf("want KEEP seated_chest_press x3, lateral_raise x2, %q and %q in:\n%s", swapsLeft(0), want, s)
	}
	// The list above is the only mention, and dropping it spent no swap.
	if n := strings.Count(s, "cable_crossover"); n != 1 {
		t.Errorf("cable_crossover appears %d times, want 1 (the EXCLUDED list) in:\n%s", n, s)
	}
	if len(c.hist["cable_crossover"]) != 1 {
		t.Errorf("the shared history lost the excluded movement: %v", c.hist["cable_crossover"])
	}

	// A lighter week sets its own sets, but still names what to drop.
	c.SetPhase("ease")
	if s, err = c.DayContext(1, kept); err != nil {
		t.Fatal(err)
	}
	if keepList(s) != "seated_chest_press, lateral_raise" || !strings.Contains(s, want) {
		t.Errorf("lighter week: KEEP %q, want seated_chest_press, lateral_raise and %q in:\n%s", keepList(s), want, s)
	}
}

func TestFactsCarryLastWeeksSetsByDayAndMovement(t *testing.T) {
	c := agentFixture()
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: "seated_chest_press", TargetSets: 3}, {PatternID: "lateral_raise", TargetSets: 2}}},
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
	ex := func(id string, sets int) workout.PlanExercise {
		return workout.PlanExercise{PatternID: id, TargetSets: sets}
	}
	c.plans[3] = workout.Plan{Phase: "build", Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{ex("seated_chest_press", 4), ex("lateral_raise", 3)}}}}
	c.plans[4] = workout.Plan{Phase: "ease", Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		ex("seated_chest_press", 2), ex("lateral_raise", 2), ex("dumbbell_fly", 2),
	}}}}

	keepOf := func() (string, string) {
		t.Helper()
		s, err := c.DayContext(1, nil)
		if err != nil {
			t.Fatal(err)
		}
		return keepList(s), s
	}
	if got, s := keepOf(); got != "seated_chest_press x4, lateral_raise x3, dumbbell_fly" || !strings.Contains(s, "sets carry over") {
		t.Errorf("KEEP %q, want seated_chest_press x4, lateral_raise x3, dumbbell_fly, with sets carrying over", got)
	}
	wantSets := map[int]map[string]int{1: {"seated_chest_press": 4, "lateral_raise": 3}}
	if sets := c.Facts().LastSets; !reflect.DeepEqual(sets, wantSets) {
		t.Errorf("LastSets = %v, want %v (dumbbell_fly was new in the lighter week)", sets, wantSets)
	}

	// Nothing from a build week to carry: no sets, and no clause saying so.
	c.plans[3] = workout.Plan{Phase: "build", Days: []workout.PlanDay{{DayNumber: 2, Exercises: []workout.PlanExercise{ex("lat_pulldown", 3)}}}}
	c.plans[2] = workout.Plan{}
	if got, s := keepOf(); got != "seated_chest_press, lateral_raise, dumbbell_fly" || strings.Contains(s, "sets carry over") {
		t.Errorf("KEEP %q, want seated_chest_press, lateral_raise, dumbbell_fly with no sets clause", got)
	}
	if sets := c.Facts().LastSets[1]; len(sets) != 0 {
		t.Errorf("LastSets day 1 = %v, want none", sets)
	}

	// A lighter week planning itself still carries none.
	c.plans[5] = workout.Plan{Phase: "ease"}
	if got, s := keepOf(); strings.Contains(got, " x") || strings.Contains(s, "sets carry over") {
		t.Errorf("lighter target week: KEEP %q, want no sets", got)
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
	c.plans[4] = workout.Plan{Days: []workout.PlanDay{{DayNumber: 4, Exercises: []workout.PlanExercise{{PatternID: "lateral_raise"}}}}}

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
func sizedFixture(last, budget int) *Week {
	c := agentFixture()
	ids := []string{"seated_chest_press", "dumbbell_fly", "lateral_raise", "lat_pulldown", "leg_press", "chin_up", "pec_deck_fly", "dip"}
	if last > 0 {
		c.plans[4] = workout.Plan{Days: []workout.PlanDay{keep(4, ids[:last]...)}}
	} else {
		c.plans[4] = workout.Plan{}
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
			if got := c.ExerciseCount(4); got != tc.size {
				t.Errorf("Size = %d, want %d", got, tc.size)
			}
			if lo, hi := c.ExerciseCountRange(4); lo != tc.lo || hi != tc.hi {
				t.Errorf("SizeRange = %d, %d; want %d, %d", lo, hi, tc.lo, tc.hi)
			}
			if got := c.ProfileExerciseCount(4); got != tc.budget {
				t.Errorf("Budget = %d, want the profile's %d", got, tc.budget)
			}
		})
	}
}

// The task line asks for the day's size and says why it is not the budget;
// where the two agree the line is the plain one.
func TestTheTaskLineAsksForTheSize(t *testing.T) {
	for _, tc := range []struct {
		name         string
		last, budget int
		note         string
	}{
		{"last week over the budget", 6, 5, ", as last week"},
		{"last week under the budget", 7, 8, ", as last week"},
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
			s, err := c.DayContext(4, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("Plan day 4 of week 5: Push, %d exercises%s. Then call submit_day.\n", size, tc.note); !strings.HasSuffix(s, want) {
				t.Errorf("the message ends %q, want %q", s[strings.LastIndex(s[:len(s)-1], "\n")+1:], want)
			}
		})
	}
}
