package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func TestPhaseIsTheWeeksOwnThenTheCallersThenBuild(t *testing.T) {
	for _, c := range []struct {
		name   string
		stored string // the phase the week's own plan recorded
		caller string // the phase the caller asked for
		want   string
	}{
		// A lighter week before this one does not make this one lighter.
		{"a lighter week before is not carried in", "", "", "build"},
		{"the caller chose ease", "", "ease", "ease"},
		// The week's stored plan recorded what the week is, and outranks the caller.
		{"stored build outranks the caller's ease", "build", "ease", "build"},
		{"stored ease outranks the caller's build", "ease", "build", "ease"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := agentFixture() // target 5; its plan has no phase
			ctx.plans[4] = model.Plan{Phase: "ease", Days: ctx.plans[4].Days}
			ctx.plans[5] = model.Plan{Phase: c.stored, Days: ctx.plans[5].Days}
			ctx.SetPhase(c.caller)
			wantEase := c.want == "ease"
			if got := ctx.Phase(); got != c.want {
				t.Errorf("Phase() = %q, want %q", got, c.want)
			}
			if got := ctx.Ease(); got != wantEase {
				t.Errorf("Ease() = %v, want %v", got, wantEase)
			}
			if got := ctx.Facts().Ease; got != wantEase {
				t.Errorf("Facts().Ease = %v, want %v", got, wantEase)
			}
		})
	}
}

func TestALighterWeekIsSaidOnceUnderTheHeader(t *testing.T) {
	c := agentFixture()
	build, err := c.DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(build, "LIGHTER WEEK") {
		t.Errorf("a normal week says it is a lighter one: want no %q in:\n%s", "LIGHTER WEEK", build)
	}
	c.SetPhase("ease")
	ease, err := c.DayContext(4, nil)
	if err != nil {
		t.Fatal(err)
	}
	header, rest, _ := strings.Cut(withoutLoads(build), "\n")
	// A lighter week sets its own sets, so LAST WEEK does not carry last week's.
	rest = strings.Replace(rest, " x3"+setsCarry, "", 1)
	want := header + "\n" + "LIGHTER WEEK (his choice): each load a rung below its last where there is one, 2-3 sets, 12-15+ reps, effort about 5-6 of 10.\n" + rest
	if withoutLoads(ease) != want {
		t.Errorf("a lighter week differs from a normal one by more than the line, LOADS and the sets on LAST WEEK: got\n%s\nwant\n%s", withoutLoads(ease), want)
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
		// Hard two weeks in a row: a normal week may lower it.
		"pec_deck_fly": {{Week: 3, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}, {Week: 4, Day: &day, CarriedLoadKg: kg(25), Reps: []int{8, 8, 8}, PrescribedReps: target("8-10"), Difficulty: target("hard"), Exposures: 1}},
	}
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "pec_deck_fly", Muscle: "chest"})
	c.gym.Movements["pec_deck_fly"] = []string{"pin_stack"}
	build, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(loadsLine(build), "seated_chest_press 20 or 25 earned") || !strings.Contains(loadsLine(build), "(may go lower)") {
		t.Fatalf("the fixture's normal week offers no earned step or no lower load: want %q and %q in:\n%s", "seated_chest_press 20 or 25 earned", "(may go lower)", loadsLine(build))
	}
	c.SetPhase("ease")
	ease, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := loadsLine(ease) + ","
	const prefix = "LOADS: last→the rung below. This week take the rung below; where none is shown, hold"
	if !strings.HasPrefix(line, prefix) {
		t.Errorf("a lighter week's LOADS line does not say loads hold or come down: want prefix %q in:\n%s", prefix, line)
	}
	for _, bad := range []string{" or 25", "earned", "may go lower", "take the one step"} {
		if strings.Contains(line, bad) {
			t.Errorf("a lighter week's LOADS line: want no %q in:\n%s", bad, line)
		}
	}
	if !strings.Contains(line, "seated_chest_press 20→15,") || !strings.Contains(line, "pec_deck_fly 25→20") {
		t.Errorf("a lighter week's LOADS line does not give each load and the rung below: want %q and %q in:\n%s", "seated_chest_press 20→15,", "pec_deck_fly 25→20", line)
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
		t.Fatalf("FirstWeek() = false with no history, want true")
	}
	if got := c.Phase(); got != "ease" || !c.Ease() {
		t.Errorf("a first week with no phase asked: Phase() = %q, Ease() = %v, want ease, true", got, c.Ease())
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "FIRST WEEK:") {
		t.Errorf("a first week does not say so: want %q in:\n%s", "FIRST WEEK:", got)
	}
	for _, bad := range []string{"LIGHTER WEEK", "NEW movements:", "| NEW", "NEW =", "HISTORY"} {
		if strings.Contains(got, bad) {
			t.Errorf("a first week's context: want no %q in:\n%s", bad, got)
		}
	}
}

// A first week is eased unless the week's own plan or the caller says otherwise.
func TestAFirstWeeksPhaseIsEaseUnlessTheWeekOrTheCallerSaysOtherwise(t *testing.T) {
	for _, c := range []struct {
		name   string
		stored string // the phase the week's own plan recorded
		caller string // the phase the caller asked for
		want   string
	}{
		{"the caller asked for build", "", "build", "build"},
		{"stored ease outranks the caller's build", "ease", "build", "ease"},
		{"stored build, no phase asked", "build", "", "build"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := agentFixture()
			ctx.hist = map[string][]store.Digest{}
			ctx.plans[5] = model.Plan{Phase: c.stored, Days: ctx.plans[5].Days}
			ctx.SetPhase(c.caller)
			if got := ctx.Phase(); got != c.want {
				t.Errorf("Phase() = %q, want %q", got, c.want)
			}
		})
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
		t.Errorf("legs day: want %q in %q", "hinge (romanian_deadlift)", legs)
	}
	if !strings.Contains(push, "shoulder press or lateral raise") {
		t.Errorf("push day: want %q in %q", "shoulder press or lateral raise", push)
	}
	if !strings.Contains(pull, "Triceps and dip are push work") {
		t.Errorf("pull day: want %q in %q", "Triceps and dip are push work", pull)
	}
	if strings.Contains(legs, "lateral raise") || strings.Contains(push, "romanian_deadlift") || strings.Contains(pull, "romanian_deadlift") {
		t.Errorf("day types crossed: want no \"lateral raise\" in legs and no \"romanian_deadlift\" in push or pull:\n%s\n%s\n%s", legs, push, pull)
	}
	const legsEnd = "A job gets a second movement only once every job has one."
	if !strings.HasSuffix(legs, legsEnd) {
		t.Errorf("legs line ends wrong: want suffix %q, got %q", legsEnd, legs)
	}
	if got := line(4); got != "" {
		t.Errorf("a day type with no slots got %q, want none", got)
	}
}

func TestAWeekWithHistoryIsNotAFirstWeek(t *testing.T) {
	c := agentFixture()
	if c.FirstWeek() {
		t.Errorf("FirstWeek() = true with history, want false")
	}
	if got := c.Phase(); got != "build" {
		t.Errorf("phase %q, want build", got)
	}
	got, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "SLOTS:") {
		t.Errorf("a week with history lists first-week slots: want no %q in:\n%s", "SLOTS:", got)
	}
	if strings.Contains(got, "FIRST WEEK:") || !strings.Contains(got, "NEW movements:") || !strings.Contains(got, "HISTORY") {
		t.Errorf("a week with history reads like a first one: want no %q, and %q and %q, in:\n%s", "FIRST WEEK:", "NEW movements:", "HISTORY", got)
	}
	// A movement present with no rows is no history either.
	c.hist = map[string][]store.Digest{"leg_press": nil}
	if !c.FirstWeek() {
		t.Errorf("FirstWeek() = false with rows-less history, want true")
	}
}
