package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func TestPhaseIsTheWeeksOwnThenTheCallersThenBuild(t *testing.T) {
	c := agentFixture() // target 5; its plan has no phase
	c.plans[4] = model.Plan{Phase: "ease", Days: c.plans[4].Days}

	// A lighter week before this one does not make this one lighter.
	if got := c.Phase(); got != "build" {
		t.Errorf("week 4 was ease, week 5 has no kind: %q, want build", got)
	}
	if c.Ease() || c.Facts().Ease {
		t.Error("an earlier lighter week carried into this one")
	}

	c.SetPhase("ease")
	if got := c.Phase(); got != "ease" || !c.Ease() || !c.Facts().Ease {
		t.Errorf("the caller chose ease: %q", got)
	}

	// The week's stored plan recorded what the week is, and outranks the caller.
	c.plans[5] = model.Plan{Phase: "build", Days: c.plans[5].Days}
	if got := c.Phase(); got != "build" || c.Ease() {
		t.Errorf("week 5 stored as build, caller said ease: %q", got)
	}
	c.plans[5] = model.Plan{Phase: "ease", Days: c.plans[5].Days}
	c.SetPhase("build")
	if got := c.Phase(); got != "ease" || !c.Facts().Ease {
		t.Errorf("week 5 stored as ease, caller said build: %q", got)
	}
}

func TestALighterWeekIsSaidOnceUnderTheHeader(t *testing.T) {
	c := agentFixture()
	build, err := c.DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(build, "LIGHTER WEEK") {
		t.Errorf("a normal week says it is a lighter one:\n%s", build)
	}
	c.SetPhase("ease")
	ease, err := c.DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	header, rest, _ := strings.Cut(withoutLoads(build), "\n")
	want := header + "\n" + "LIGHTER WEEK (his choice): each load a rung below its last where there is one, 2-3 sets, 12-15+ reps, effort about 5-6 of 10.\n" + rest
	if withoutLoads(ease) != want {
		t.Errorf("a lighter week differs from a normal one by more than the line and LOADS:\n%s", ease)
	}
}

// A lighter week's LOADS line offers no step up, marks nothing earned and keeps
// no floor: each load holds or comes down.
func TestALighterWeeksLoadsOfferNoStep(t *testing.T) {
	c := agentFixture()
	kg := func(x float64) *float64 { return &x }
	target := func(s string) *string { return &s }
	day := 1
	c.hist = map[string][]store.Digest{
		"seated_chest_press": {{Week: 4, Day: &day, CarriedLoadKg: kg(20), Reps: []int{10, 10, 10}, PrescribedReps: target("8-10"), Exposures: 1}},
		// Hard last time: a normal week may lower it.
		"pec_deck_fly": {{Week: 4, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}},
	}
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "pec_deck_fly", Muscle: "chest"})
	c.gym.Movements["pec_deck_fly"] = []string{"pin_stack"}
	build, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(loadsLine(build), "seated_chest_press 20 or 25 earned") || !strings.Contains(loadsLine(build), "(may go lower)") {
		t.Fatalf("the fixture's normal week offers no earned step or no lower load:\n%s", loadsLine(build))
	}
	c.SetPhase("ease")
	ease, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := loadsLine(ease) + ","
	if !strings.HasPrefix(line, "LOADS: last→the rung below. This week take the rung below; where none is shown, hold") {
		t.Errorf("a lighter week's LOADS line does not say loads hold or come down:\n%s", line)
	}
	for _, bad := range []string{" or 25", "earned", "may go lower", "take the one step"} {
		if strings.Contains(line, bad) {
			t.Errorf("a lighter week's LOADS line has %q:\n%s", bad, line)
		}
	}
	if !strings.Contains(line, "seated_chest_press 20→15,") || !strings.Contains(line, "pec_deck_fly 25→20") {
		t.Errorf("a lighter week's LOADS line does not give each load and the rung below:\n%s", line)
	}
}

func loadsLine(ctx string) string {
	i := strings.Index(ctx, "LOADS:")
	if i < 0 {
		return ""
	}
	line, _, _ := strings.Cut(ctx[i:], "\n")
	return line
}

func withoutLoads(ctx string) string {
	if l := loadsLine(ctx); l != "" {
		return strings.Replace(ctx, l+"\n", "", 1)
	}
	return ctx
}

// With no history anywhere the week is the skill's Week 1: an easing week, said
// in its own line, with nothing about new movements, since all of them are.
func TestAFirstWeekIsEasedAndSaysSoInsteadOfTheNoveltyLimit(t *testing.T) {
	c := agentFixture()
	c.hist = map[string][]store.Digest{}
	if !c.FirstWeek() {
		t.Fatal("no history, not a first week")
	}
	if got := c.Phase(); got != "ease" || !c.Ease() {
		t.Errorf("a first week with no phase asked: %q, want ease", got)
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "FIRST WEEK:") {
		t.Errorf("a first week does not say so:\n%s", got)
	}
	for _, bad := range []string{"LIGHTER WEEK", "NEW movements:", "| NEW", "NEW =", "HISTORY"} {
		if strings.Contains(got, bad) {
			t.Errorf("a first week's context has %q:\n%s", bad, got)
		}
	}

	c.SetPhase("build")
	if got := c.Phase(); got != "build" {
		t.Errorf("the caller asked for build: %q", got)
	}
	c.plans[5] = model.Plan{Phase: "ease", Days: c.plans[5].Days}
	if got := c.Phase(); got != "ease" {
		t.Errorf("week 5 stored as ease, caller said build: %q", got)
	}
	c.plans[5] = model.Plan{Phase: "build", Days: c.plans[5].Days}
	c.SetPhase("")
	if got := c.Phase(); got != "build" {
		t.Errorf("week 5 stored as build, a first week: %q", got)
	}
}

// A first week has no last week to take the day's slots from, so the context
// lists what the day type covers; each type gets its own line.
func TestAFirstWeekNamesWhatTheDayTypeCovers(t *testing.T) {
	c := agentFixture()
	c.hist = map[string][]store.Digest{}
	c.split = []string{"", "legs", "push", "pull", "upper"}
	line := func(day int) string {
		t.Helper()
		got, err := c.DayContext(day, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, "SLOTS:") {
				return l
			}
		}
		return ""
	}
	legs, push, pull := line(1), line(2), line(3)
	if !strings.Contains(legs, "hinge (romanian_deadlift)") {
		t.Errorf("legs day: %q", legs)
	}
	if !strings.Contains(push, "shoulder press or lateral raise") {
		t.Errorf("push day: %q", push)
	}
	if !strings.Contains(pull, "Triceps and dip are push work") {
		t.Errorf("pull day: %q", pull)
	}
	if strings.Contains(legs, "lateral raise") || strings.Contains(push, "romanian_deadlift") || strings.Contains(pull, "romanian_deadlift") {
		t.Errorf("day types crossed:\n%s\n%s\n%s", legs, push, pull)
	}
	if !strings.HasSuffix(legs, "A job gets a second movement only once every job has one.") {
		t.Errorf("legs line ends wrong: %q", legs)
	}
	if got := line(4); got != "" {
		t.Errorf("a day type with no slots got %q", got)
	}
}

func TestAWeekWithHistoryIsNotAFirstWeek(t *testing.T) {
	c := agentFixture()
	if c.FirstWeek() {
		t.Error("history exists, still a first week")
	}
	if got := c.Phase(); got != "build" {
		t.Errorf("phase %q, want build", got)
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "SLOTS:") {
		t.Errorf("a week with history lists first-week slots:\n%s", got)
	}
	if strings.Contains(got, "FIRST WEEK:") || !strings.Contains(got, "NEW movements:") || !strings.Contains(got, "HISTORY") {
		t.Errorf("a week with history reads like a first one:\n%s", got)
	}
	// A movement present with no rows is no history either.
	c.hist = map[string][]store.Digest{"leg_press": nil}
	if !c.FirstWeek() {
		t.Error("rows-less history is a first week")
	}
}
