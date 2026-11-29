package scenario

import (
	"context"
	"strings"
	"testing"

	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

func kgp(f float64) *float64 { return &f }

// gradeFacts has one movement, pulldown, last carried at 40kg on a pin stack.
func gradeFacts() validate.Facts {
	return validate.Facts{
		MovementImplements: map[string][]string{"pulldown": {"pin_stack"}, "curl": {"dumbbell"}},
		Implements:         map[string]workout.Implement{"pin_stack": {Rungs: []float64{35, 40, 45}}, "dumbbell": {Rungs: []float64{10}}},
		LastCarried:        map[string]validate.Carried{"pulldown": {LoadKg: 40}},
	}
}

func dayOf(slots ...workout.PlanExercise) workout.PlanDay {
	return workout.PlanDay{DayNumber: 1, Exercises: slots}
}

func slot(id, reps string, kg float64) workout.PlanExercise {
	return workout.PlanExercise{PatternID: id, TargetSets: 3, TargetReps: reps, TargetWeightKg: kgp(kg), Implement: "pin_stack"}
}

// Every form of expectation must be able to pass and to fail, or a green
// scenario proves nothing.
func TestEveryExpectationCanPassAndFail(t *testing.T) {
	day := dayOf(slot("pulldown", "10-12", 45), slot("curl", "12-15", 10))
	day.Exercises[0].Notes = "Finding your working load"
	cases := []struct {
		name string
		e    Expect
		want bool
	}{
		{"up", Expect{Movement: "pulldown", Is: "up"}, true},
		{"up fails on a hold", Expect{Movement: "curl", Is: "up"}, false},
		{"hold fails on an up", Expect{Movement: "pulldown", Is: "hold"}, false},
		{"down fails on an up", Expect{Movement: "pulldown", Is: "down"}, false},
		{"a movement with no history has no direction", Expect{Movement: "curl", Is: "hold"}, false},
		{"present", Expect{Movement: "curl", Is: "present"}, true},
		{"present fails when absent", Expect{Movement: "lunge", Is: "present"}, false},
		{"absent", Expect{Movement: "lunge", Is: "absent"}, true},
		{"absent fails when present", Expect{Movement: "curl", Is: "absent"}, false},
		{"not first", Expect{Movement: "curl", Is: "not_first"}, true},
		{"not first fails on the opener", Expect{Movement: "pulldown", Is: "not_first"}, false},
		{"le", Expect{Movement: "pulldown", Is: "le", Kg: kgp(45)}, true},
		{"le fails above", Expect{Movement: "pulldown", Is: "le", Kg: kgp(40)}, false},
		{"ge", Expect{Movement: "pulldown", Is: "ge", Kg: kgp(45)}, true},
		{"ge fails below", Expect{Movement: "pulldown", Is: "ge", Kg: kgp(50)}, false},
		{"eq", Expect{Movement: "pulldown", Is: "eq", Kg: kgp(45)}, true},
		{"eq fails off", Expect{Movement: "pulldown", Is: "eq", Kg: kgp(40)}, false},
		{"reps top", Expect{Movement: "curl", RepsTopLE: 15}, true},
		{"reps top fails above", Expect{Movement: "curl", RepsTopLE: 12}, false},
		{"reps top ge", Expect{Movement: "pulldown", RepsTopGE: 12}, true},
		{"reps top ge fails below", Expect{Movement: "pulldown", RepsTopGE: 13}, false},
		{"on", Expect{Movement: "pulldown", On: "pin_stack"}, true},
		{"on fails on another implement", Expect{Movement: "pulldown", On: "dumbbell"}, false},
		{"note has", Expect{Movement: "pulldown", NoteHas: "working load"}, true},
		{"note has fails on no note", Expect{Movement: "curl", NoteHas: "working load"}, false},
		{"sets", Expect{Movement: "pulldown", Sets: 3}, true},
		{"sets fails off", Expect{Movement: "pulldown", Sets: 2}, false},
		{"reps eq", Expect{Movement: "pulldown", RepsEq: "10-12"}, true},
		{"reps eq fails off", Expect{Movement: "pulldown", RepsEq: "8-10"}, false},
		{"any", Expect{Any: []Expect{{Movement: "pulldown", Is: "down"}, {Movement: "curl", Is: "present"}}}, true},
		{"any fails when none", Expect{Any: []Expect{{Movement: "pulldown", Is: "down"}, {Movement: "lunge", Is: "present"}}}, false},
		{"all", Expect{All: []Expect{{Movement: "pulldown", Is: "up"}, {Movement: "curl", Is: "present"}}}, true},
		{"all fails on one", Expect{All: []Expect{{Movement: "pulldown", Is: "up"}, {Movement: "lunge", Is: "present"}}}, false},
		{"at most one", Expect{AtMostOneOf: []string{"pulldown", "lunge"}}, true},
		{"at most one fails on two", Expect{AtMostOneOf: []string{"pulldown", "curl"}}, false},
	}
	for _, c := range cases {
		got := Grade([]Expect{c.e}, day, gradeFacts())[0]
		if got.Pass != c.want {
			t.Errorf("%s: pass = %v, want %v (%s)", c.name, got.Pass, c.want, got.Msg)
		}
	}
}

// A failure says what was submitted, so it can be read without the run.
func TestAFailureNamesWhatWasSubmitted(t *testing.T) {
	day := dayOf(slot("pulldown", "10-12", 45))
	got := Grade([]Expect{{Movement: "pulldown", Is: "hold"}}, day, gradeFacts())[0]
	for _, want := range []string{"pulldown", "hold", "45kg", "up"} {
		if !strings.Contains(got.Msg, want) {
			t.Errorf("message %q does not mention %q", got.Msg, want)
		}
	}
}

// The proof that a green golden day means something: the same day, run through
// the production path, fails when its expectation is deliberately wrong, and a
// day the gate refuses fails every expectation.
func TestAGoldenFailsWhenItsExpectationIsBroken(t *testing.T) {
	sc := byID(t, "S1")
	db := seeded(t, sc)
	rules := readRules(t)

	if res := try(t, sc, db, rules, sc.Golden); !res.Passed() {
		t.Fatalf("the unbroken golden day does not pass: %v", res.Expect)
	}
	for _, broken := range []Expect{
		{Movement: "seated_chest_press", Is: "hold"},
		{Movement: "seated_chest_press", Is: "down"},
		{Movement: "seated_chest_press", Is: "absent"},
		{Movement: "seated_chest_press", Is: "eq", Kg: kgp(40)},
	} {
		sc.Expect = []Expect{broken}
		res := try(t, sc, db, rules, sc.Golden)
		if !res.Accepted || res.Passed() || res.Failure() != "expect" {
			t.Errorf("%s: accepted %v, passed %v, failure %q; want an accepted day that fails", broken.text(), res.Accepted, res.Passed(), res.Failure())
		}
		if len(res.Expect) != 1 || !strings.Contains(res.Expect[0].Msg, "45kg") {
			t.Errorf("%s: message %v does not say what was submitted", broken.text(), res.Expect)
		}
	}

	// A refused day is no accepted day, whatever it would have scored.
	sc = byID(t, "S1")
	res := try(t, sc, db, rules, sc.Wrong[1].Day)
	if res.Accepted || res.Refused["step-size"] == 0 || res.Failure() != "refused:step-size" {
		t.Fatalf("two steps: accepted %v, refused %v, failure %q; want a step-size refusal", res.Accepted, res.Refused, res.Failure())
	}
	for _, e := range res.Expect {
		if e.Pass || !strings.Contains(e.Msg, "no accepted day") {
			t.Errorf("a refused day passed or lost its reason: %+v", e)
		}
	}
}

// A day that needs the warning round is accepted on the second look, and the
// run says it was warned.
func TestAWarnedDayIsAcceptedAndCounted(t *testing.T) {
	sc := byID(t, "S1")
	// Without the press in week 1 it has opened the day for two weeks, short of
	// the three an anchor needs to be let go, so opening with another warns.
	sc.Digests = sc.Digests[1:]
	db := seeded(t, sc)
	day := []Slot{sc.Golden[1], sc.Golden[0], sc.Golden[2]}
	res := try(t, sc, db, readRules(t), day)
	if !res.Accepted || res.Warned["anchor"] == 0 || res.Turns != 2 {
		t.Fatalf("accepted %v, warned %v, turns %d; want accepted on the second turn after an anchor warning", res.Accepted, res.Warned, res.Turns)
	}
}

// A fixture that cannot mean what it says is an error, not a scenario that
// passes for the wrong reason.
func TestABrokenFixtureIsRefused(t *testing.T) {
	g, err := loadGym()
	if err != nil {
		t.Fatal(err)
	}
	good := byID(t, "S1")
	if err := good.validate(g); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Scenario){
		"a movement the library lacks": func(s *Scenario) { s.Golden[0].Movement = "bench_press" },
		"an unknown check":             func(s *Scenario) { s.Expect = []Expect{{Movement: "seated_chest_press", Is: "sideways"}} },
		"two forms in one expectation": func(s *Scenario) {
			s.Expect = []Expect{{Movement: "seated_chest_press", Is: "up", AtMostOneOf: []string{"a"}}}
		},
		"le without a load":                   func(s *Scenario) { s.Expect = []Expect{{Movement: "seated_chest_press", Is: "le"}} },
		"a row outside the history":           func(s *Scenario) { s.Digests[0].Week = 4 },
		"a row given to a week twice":         func(s *Scenario) { s.Digests = append(s.Digests, s.Digests[0]) },
		"no wrong day":                        func(s *Scenario) { s.Wrong = nil },
		"a day with no reason":                func(s *Scenario) { s.Wrong[0].Why = "" },
		"a logged row with no reps":           func(s *Scenario) { s.Digests[0].Reps = nil },
		"a day type daycontext does not know": func(s *Scenario) { s.Type = "arms" },
		"a movement the scenario omitted":     func(s *Scenario) { s.Movements = s.Movements[:1] },
		"an expectation naming nothing":       func(s *Scenario) { s.Expect = []Expect{{}} },
		"reps and is in one expectation":      func(s *Scenario) { s.Expect = []Expect{{Movement: "seated_chest_press", Is: "up", RepsEq: "8"}} },
		"a scenario that tests no rule":       func(s *Scenario) { s.Rule = "" },
		"a first week with no history yet":    func(s *Scenario) { s.Week = 1 },
	} {
		sc := byID(t, "S1") // a fresh copy each time; the slices are not shared with good
		mutate(&sc)
		if err := sc.validate(g); err == nil {
			t.Errorf("%s: validate accepted it", name)
		}
	}
}

// The history is what ingest makes of the weeks the seed writes: a note, a
// drop, an outcome and an order mean what they mean in production.
func TestSeededHistoryIsDerivedLikeIngest(t *testing.T) {
	sc := Scenario{
		ID: "T", Week: 5, Type: "arms", Budget: 3,
		Movements: []string{"hammer_curl", "biceps_curl"},
		Digests: []Row{
			{Movement: "hammer_curl", Week: 1, Kg: 12.5, Reps: []int{10, 10, 10}, Target: "10-12"},
			{Movement: "hammer_curl", Week: 2, Kg: 10, Reps: []int{10, 9, 8}, Target: "10-12", Note: "elbow twinged"},
			{Movement: "hammer_curl", Week: 3, Kg: 10, Asked: 12.5, Reps: []int{10, 9, 9}, Target: "10-12", Note: "knee felt off on the last two"},
			{Movement: "hammer_curl", Week: 4, Kg: 10, Target: "10-12", Skipped: true},
			{Movement: "biceps_curl", Week: 1, Kg: 10, Reps: []int{12, 12, 12}, Target: "12-15", On: "dumbbell"},
			{Movement: "biceps_curl", Week: 2, Kg: 10, Reps: []int{12, 9}, Target: "12-15", On: "dumbbell", Difficulty: "hard", Incomplete: true, Later: true},
		},
	}
	db := seeded(t, sc)
	h, err := db.History(context.Background(), 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := h["hammer_curl"]
	if len(got) != 3 {
		t.Fatalf("%d digests, want 3: a skipped row is a plan and no digest", len(got))
	}
	if got[0].PainFlag || got[0].Dropped {
		t.Errorf("week 1 is flagged: %+v", got[0])
	}
	if !got[1].PainFlag || !got[1].Dropped {
		t.Errorf("week 2: pain %v dropped %v, want both (a twinge, and 12.5 to 10)", got[1].PainFlag, got[1].Dropped)
	}
	// The keyword list does not read "felt off" as pain, and the scenarios rely
	// on that being the production behaviour.
	if got[2].PainFlag || got[2].Dropped || got[2].PrescribedWeightKg == nil || *got[2].PrescribedWeightKg != 12.5 {
		t.Errorf("week 3: %+v", got[2])
	}
	if got[1].RepSlope == nil || *got[1].RepSlope >= 0 {
		t.Errorf("week 2 rep slope %v, want negative", got[1].RepSlope)
	}

	curl := h["biceps_curl"]
	if len(curl) != 2 || curl[0].Incomplete || curl[0].Later {
		t.Fatalf("biceps curl week 1: %+v", curl)
	}
	if !curl[1].Incomplete || !curl[1].Later || curl[1].Implement == nil || *curl[1].Implement != "dumbbell" || curl[1].Difficulty == nil || *curl[1].Difficulty != "hard" {
		t.Errorf("biceps curl week 2: incomplete %v later %v implement %v difficulty %v", curl[1].Incomplete, curl[1].Later, curl[1].Implement, curl[1].Difficulty)
	}
	if rs := (Row{Movement: "x", Week: 2, Weeks: []int{1, 3}}).weeks(); len(rs) != 3 || rs[0].Week != 2 || rs[2].Week != 3 {
		t.Errorf("weeks() = %+v", rs)
	}
}

// A later row with no exposure before it cannot be written as a log.
func TestALaterRowNeedsAnEarlierOne(t *testing.T) {
	sc := Scenario{ID: "T", Week: 3, Type: "arms", Budget: 3, Movements: []string{"hammer_curl"},
		Digests: []Row{{Movement: "hammer_curl", Week: 1, Kg: 10, Reps: []int{10}, Target: "10-12", Later: true}}}
	if _, _, err := sc.weeks(); err == nil {
		t.Error("a later first exposure was accepted")
	}
}
