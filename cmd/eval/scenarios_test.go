package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"workouter-api/internal/agent"
	"workouter-api/internal/eval/scenario"
	"workouter-api/internal/groq"
	"workouter-api/internal/testdb"
)

// scratchLog counts the databases a run makes and drops.
type scratchLog struct {
	admin    string
	creates  int
	drops    int
	names    []string
	current  *pgxpool.Pool
	failNext error
}

func newScratchLog(t *testing.T) *scratchLog {
	t.Helper()
	l := &scratchLog{admin: testdb.URL(t)}
	t.Cleanup(func() {
		if l.drops != l.creates {
			t.Errorf("%d scratch databases made, %d dropped", l.creates, l.drops)
		}
	})
	return l
}

func (l *scratchLog) make(ctx context.Context) (*pgxpool.Pool, func(), error) {
	if l.failNext != nil {
		return nil, nil, l.failNext
	}
	pool, drop, err := testdb.Create(ctx, l.admin)
	if err != nil {
		return nil, nil, err
	}
	l.creates++
	l.current = pool
	l.names = append(l.names, pool.Config().ConnConfig.Database)
	return pool, func() { l.drops++; drop() }, nil
}

// fakeModel stands in for Groq: it submits the day days(n) names, n counting
// the trials from 1. A trial is the run of calls made while one database is the
// current one. Each trial writes a marker into its database and fails if the
// marker is already there: a trial that inherited another's state.
type fakeModel struct {
	t        *testing.T
	db       *scratchLog
	days     func(trial int) []scenario.Slot
	failOn   int // the trial whose calls fail with an API error; 0 is none
	calls    int
	trial    int
	lastPool *pgxpool.Pool
}

func (m *fakeModel) Complete(ctx context.Context, chat groq.Chat) (groq.Completion, groq.RateLimits, error) {
	m.calls++
	if m.db.current != m.lastPool {
		m.lastPool, m.trial = m.db.current, m.trial+1
		var dirty bool
		if err := m.lastPool.QueryRow(ctx, `SELECT to_regclass('trial_marker') IS NOT NULL`).Scan(&dirty); err != nil {
			m.t.Fatal(err)
		}
		if dirty {
			m.t.Errorf("trial %d found the marker an earlier trial left", m.trial)
		}
		if _, err := m.lastPool.Exec(ctx, `CREATE TABLE trial_marker ()`); err != nil {
			m.t.Fatal(err)
		}
	}
	if m.trial == m.failOn {
		return groq.Completion{}, groq.RateLimits{}, errors.New("groq is down")
	}
	c, rl, err := scenario.Scripted(m.days(m.trial)).Complete(ctx, chat)
	c.Usage.TotalTokens, c.Reasoning = 1000, "thinking"
	return c, rl, err
}

func readRules(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../RULES_OF_CREATION.md")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func scenarioByID(t *testing.T, id string) scenario.Scenario {
	t.Helper()
	all, err := scenario.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range all {
		if sc.ID == id {
			return sc
		}
	}
	t.Fatalf("no scenario %s", id)
	return scenario.Scenario{}
}

// s1 is a scenario whose golden day passes and whose first wrong day fails.
func s1(t *testing.T) scenario.Scenario { return scenarioByID(t, "S1") }

func goldenOrWrong(sc scenario.Scenario, passes ...bool) func(int) []scenario.Slot {
	return func(trial int) []scenario.Slot {
		if passes[(trial-1)%len(passes)] {
			return sc.Golden
		}
		return sc.Wrong[0].Day
	}
}

func play(t *testing.T, scs []scenario.Scenario, m *fakeModel, s scenarioSettings) (scenarioRun, string, error) {
	t.Helper()
	var out bytes.Buffer
	run, err := playScenarios(context.Background(), &out, m.db.make, readRules(t), scs, m, s)
	return run, out.String(), err
}

func TestGoldenRefusedScenarioIsSkippedAndSpendsNothing(t *testing.T) {
	db := newScratchLog(t)
	bad := s1(t)
	bad.ID, bad.Golden = "S1-bad", bad.Wrong[0].Day
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(bad, true)}

	run, out, err := play(t, []scenario.Scenario{bad}, m, scenarioSettings{N: 3, Cap: 12000})
	if err != nil {
		t.Fatal(err)
	}
	if m.calls != 0 || len(run.Trials) != 0 {
		t.Errorf("the model was called %d times and %d trials ran; a skipped scenario spends nothing", m.calls, len(run.Trials))
	}
	if len(run.Skipped) != 1 || run.Skipped[0].Scenario != "S1-bad" || run.Skipped[0].Why == "" {
		t.Errorf("skipped = %+v, want S1-bad with a reason", run.Skipped)
	}
	if !strings.Contains(out, "skipped") {
		t.Errorf("progress did not say it skipped:\n%s", out)
	}
	if db.creates != 1 {
		t.Errorf("%d databases made; only the golden check needs one", db.creates)
	}
}

func TestEachTrialGetsAFreshDatabase(t *testing.T) {
	db := newScratchLog(t)
	sc := s1(t)
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(sc, true)}

	run, _, err := play(t, []scenario.Scenario{sc}, m, scenarioSettings{N: 3, Cap: 12000})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Trials) != 3 || m.trial != 3 {
		t.Fatalf("%d trials in the run, the model saw %d", len(run.Trials), m.trial)
	}
	// One for the golden check and one a trial, none reused.
	if db.creates != 4 {
		t.Errorf("%d databases made, want 1 golden + 3 trials", db.creates)
	}
	seen := map[string]bool{}
	for _, n := range db.names {
		if seen[n] {
			t.Errorf("database %s made twice", n)
		}
		seen[n] = true
	}
}

func TestTalliesAndPassN(t *testing.T) {
	sc := s1(t)
	for _, c := range []struct {
		name       string
		passes     []bool
		wantPassed int
		wantAll    bool
		wantFailed []int
	}{
		{"every trial passes", []bool{true, true, true}, 3, true, nil},
		{"every trial fails", []bool{false, false, false}, 0, false, []int{1, 2, 3}},
		{"a mix is not pass^N", []bool{true, false, true}, 2, false, []int{2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := newScratchLog(t)
			m := &fakeModel{t: t, db: db, days: goldenOrWrong(sc, c.passes...)}
			run, _, err := play(t, []scenario.Scenario{sc}, m, scenarioSettings{N: 3, Cap: 12000})
			if err != nil {
				t.Fatal(err)
			}
			got := tallies(run.Trials)[sc.ID]
			if got.Trials != 3 || got.Passed != c.wantPassed || got.AllPassed() != c.wantAll {
				t.Errorf("tally = %d/%d, all passed %v; want %d/3, %v", got.Passed, got.Trials, got.AllPassed(), c.wantPassed, c.wantAll)
			}
			var failed []int
			for _, f := range got.Failures {
				failed = append(failed, f.Trial)
				if f.Failure == "" || f.Detail == "" || f.Passed {
					t.Errorf("failed trial %d carries failure %q, detail %q, passed %v", f.Trial, f.Failure, f.Detail, f.Passed)
				}
			}
			if !slices.Equal(failed, c.wantFailed) {
				t.Errorf("failed trials %v, want %v", failed, c.wantFailed)
			}
			// The fake spends 1,000 a turn, accepted or refused.
			if got.Tokens != 1000*got.Turns || got.Turns < 3 {
				t.Errorf("%d tokens over %d turns", got.Tokens, got.Turns)
			}
			for _, tr := range run.Trials {
				if len(tr.Conversation.Turns) != tr.Turns || tr.Conversation.Turns[0].Thought != "thinking" {
					t.Errorf("trial %d did not keep its conversation: %d turns, thought %q", tr.Trial, len(tr.Conversation.Turns), tr.Conversation.Turns[0].Thought)
				}
			}
		})
	}
}

func TestTalliesOfHandMadeTrials(t *testing.T) {
	got := tallies([]trial{
		{Scenario: "A", Trial: 1, Passed: true, Tokens: 5, Turns: 1},
		{Scenario: "B", Trial: 1, Tokens: 7, Turns: 2},
		{Scenario: "A", Trial: 2, Passed: true, Tokens: 6, Turns: 1},
	})
	if a := got["A"]; a.Trials != 2 || a.Passed != 2 || a.Tokens != 11 || a.Turns != 2 || !a.AllPassed() {
		t.Errorf("A = %+v", a)
	}
	if b := got["B"]; b.Trials != 1 || b.Passed != 0 || b.AllPassed() || len(b.Failures) != 1 {
		t.Errorf("B = %+v", b)
	}
	if (tally{}).AllPassed() {
		t.Error("a scenario with no trials has not passed every trial")
	}
}

func TestAnAPIErrorStopsTheRunAndKeepsWhatRan(t *testing.T) {
	db := newScratchLog(t)
	sc := s1(t)
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(sc, true), failOn: 2}

	run, _, err := play(t, []scenario.Scenario{sc}, m, scenarioSettings{N: 3, Cap: 12000})
	if err == nil || !strings.Contains(err.Error(), "groq is down") {
		t.Fatalf("err = %v, want the API error", err)
	}
	if len(run.Trials) != 2 || !run.Trials[0].Passed {
		t.Errorf("%d trials kept, want the passed first and the stopped second", len(run.Trials))
	}
	if m.trial != 2 {
		t.Errorf("the model saw trial %d; trial 3 should not have started", m.trial)
	}
}

func TestADatabaseErrorStopsTheRun(t *testing.T) {
	db := newScratchLog(t)
	db.failNext = errors.New("no database")
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(s1(t), true)}
	if _, _, err := play(t, []scenario.Scenario{s1(t)}, m, scenarioSettings{N: 1, Cap: 12000}); err == nil || m.calls != 0 {
		t.Errorf("err = %v after %d model calls; want the database error and no calls", err, m.calls)
	}
}

// A cap that stops a conversation is the model spending, not the run failing.
func TestHittingTheCapIsAMeasurement(t *testing.T) {
	db := newScratchLog(t)
	sc := s1(t)
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(sc, true)}

	run, _, err := play(t, []scenario.Scenario{sc}, m, scenarioSettings{N: 1, Cap: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Trials) != 1 || run.Trials[0].Passed || run.Trials[0].Failure != "not-accepted" || m.calls != 0 {
		t.Errorf("trials %+v after %d calls; want one failed, unsent trial", run.Trials, m.calls)
	}
}

func TestDryNamesWhatWouldBeSkippedAndWhatItCosts(t *testing.T) {
	db := newScratchLog(t)
	good, bad := s1(t), s1(t)
	bad.ID, bad.Golden = "S1-bad", bad.Wrong[0].Day

	var out bytes.Buffer
	if err := dryScenarios(context.Background(), &out, db.make, readRules(t), []scenario.Scenario{good, bad}, scenarioSettings{N: 2, Cap: 12000}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"S1   would run", "S1-bad would be skipped", "1 would run, 1 skipped", "11,000-22,000 tokens", "5-11%"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("dry output lacks %q:\n%s", want, out.String())
		}
	}
	if db.creates != 2 {
		t.Errorf("%d databases made; one a golden check", db.creates)
	}
}

func TestPrintScenarios(t *testing.T) {
	all, _ := scenario.All()
	scs := all[:3]
	run := scenarioRun{
		Settings: scenarioSettings{N: 3, Cap: 12000},
		Skipped:  []skipped{{scs[1].ID, "refused:reduction: refused by reduction x2"}},
		Trials: []trial{
			{Scenario: scs[0].ID, Trial: 1, Passed: true, Tokens: 5500, Turns: 1},
			{Scenario: scs[0].ID, Trial: 2, Tokens: 11000, Turns: 2, Failure: "expect", Detail: "kept the load"},
			{Scenario: scs[0].ID, Trial: 3, Passed: true, Tokens: 5500, Turns: 1},
		},
	}
	var out bytes.Buffer
	printScenarios(&out, run, scs)
	for _, want := range []string{
		scs[0].ID + "   2/3 passed, pass^3 no, 22,000 tokens, 4 turns",
		"trial 2: kept the load",
		scs[1].ID + "   skipped (golden day fails): refused:reduction",
		scs[2].ID + "   not run",
		"22,000 tokens spent; 1 scenarios run, 1 skipped, 0 passed every trial",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunFileRoundTripsAndIsNotAWeek(t *testing.T) {
	db := newScratchLog(t)
	sc := s1(t)
	m := &fakeModel{t: t, db: db, days: goldenOrWrong(sc, true, false)}
	run, _, err := play(t, []scenario.Scenario{sc}, m, scenarioSettings{N: 2, Cap: 12000})
	if err != nil {
		t.Fatal(err)
	}
	run.Meta = agent.NewMeta("cmd/eval -scenarios", readRules(t), "../../RULES_OF_CREATION.md", "v1", "scenario")

	file := filepath.Join(t.TempDir(), "runs", "x-scenarios.json")
	if err := save(file, run); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var back scenarioRun
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	again, err := json.MarshalIndent(back, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, again) {
		t.Error("the run file does not survive reading and writing again")
	}
	if len(back.Trials) != 2 || back.Trials[1].Scenario != sc.ID || back.Trials[1].Passed || len(back.Trials[0].Conversation.Turns) == 0 ||
		back.Meta.Tool != "cmd/eval -scenarios" || back.Meta.Database != "scenario" || back.Settings.N != 2 {
		t.Errorf("read back %+v", back)
	}

	// Handed to the week scorer, it is refused by its database, not scored as a
	// run with no days.
	got, err := agent.ReadRun(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := belongs(got.Meta, 5, "workouter"); err == nil {
		t.Error("a scenarios file was accepted as a run of a week")
	}
}

func TestSelectScenarios(t *testing.T) {
	all, err := scenario.All()
	if err != nil {
		t.Fatal(err)
	}
	ids := func(scs []scenario.Scenario) []string {
		var out []string
		for _, sc := range scs {
			out = append(out, sc.ID)
		}
		return out
	}
	if got, err := selectScenarios(all, "", nil); err != nil || len(got) != len(all) {
		t.Errorf("no filter: %d of %d, %v", len(got), len(all), err)
	}
	if got, err := selectScenarios(all, "", []string{"s9", "S1"}); err != nil || !slices.Equal(ids(got), []string{"S1", "S9"}) {
		t.Errorf("-only S9,S1 = %v, %v; want S1 and S9 in file order", ids(got), err)
	}
	tagged, err := selectScenarios(all, "PAIN", nil)
	if err != nil || len(tagged) == 0 || len(tagged) == len(all) {
		t.Fatalf("-tag pain = %d of %d, %v", len(tagged), len(all), err)
	}
	for _, sc := range tagged {
		if !slices.Contains(sc.Tags, "pain") {
			t.Errorf("%s has tags %v", sc.ID, sc.Tags)
		}
	}
	// Both filters must hold.
	if got, err := selectScenarios(all, "pain", []string{"S1", "S8"}); err != nil || !slices.Equal(ids(got), []string{"S8"}) {
		t.Errorf("-tag pain -only S1,S8 = %v, %v; want S8", ids(got), err)
	}
	if _, err := selectScenarios(all, "", []string{"S99"}); err == nil {
		t.Error("an id nothing has was accepted")
	}
	if _, err := selectScenarios(all, "no-such-tag", nil); err == nil {
		t.Error("a tag nothing has selected nothing without an error")
	}
}
