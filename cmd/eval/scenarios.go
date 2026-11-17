package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"workouter-api/internal/agent"
	"workouter-api/internal/config"
	"workouter-api/internal/eval/scenario"
	"workouter-api/internal/groq"
	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
)

// A scenario trial costs about 5.5k tokens when the first submit is accepted and
// 11k with a repair, as a generated day does.
const (
	trialLow  = 5500
	trialHigh = 11000
)

type scenarioSettings struct {
	Tag  string
	Only []string
	N    int
	Cap  int
	// Prompt is the prompt version, "v1" or "v2".
	Prompt string
}

// scratch makes a migrated, empty database and the function that drops it.
type scratch func(ctx context.Context) (*pgxpool.Pool, func(), error)

// trial is one conversation of the real model on one scenario.
type trial struct {
	Scenario string
	Trial    int
	Passed   bool
	// Failure is the pins' word for how it failed ("refused:reduction",
	// "expect", "not-accepted"); Detail says it in full.
	Failure      string
	Detail       string
	Expect       []scenario.ExpectResult
	Tokens       int
	Turns        int
	Conversation agent.Day
}

type skipped struct {
	Scenario string
	Why      string
}

// scenarioRun is the file in runs/: where it came from, what was skipped and
// why, and every trial.
type scenarioRun struct {
	Meta     agent.Meta
	Settings scenarioSettings
	Skipped  []skipped
	Trials   []trial
}

// tally is one scenario's trials.
type tally struct {
	ID       string
	Trials   int
	Passed   int
	Tokens   int
	Turns    int
	Failures []trial
}

// AllPassed is pass^N: every trial passed.
func (t tally) AllPassed() bool { return t.Trials > 0 && t.Passed == t.Trials }

func tallies(trials []trial) map[string]tally {
	out := map[string]tally{}
	for _, tr := range trials {
		t := out[tr.Scenario]
		t.ID = tr.Scenario
		t.Trials++
		t.Tokens += tr.Tokens
		t.Turns += tr.Turns
		if tr.Passed {
			t.Passed++
		} else {
			t.Failures = append(t.Failures, tr)
		}
		out[tr.Scenario] = t
	}
	return out
}

// selectScenarios is the scenarios with the tag, and with an id in only; a
// filter left empty keeps everything. An id nothing has is an error.
func selectScenarios(all []scenario.Scenario, tag string, only []string) ([]scenario.Scenario, error) {
	for _, id := range only {
		if !slices.ContainsFunc(all, func(sc scenario.Scenario) bool { return strings.EqualFold(sc.ID, id) }) {
			return nil, fmt.Errorf("no scenario %q", id)
		}
	}
	var out []scenario.Scenario
	for _, sc := range all {
		if tag != "" && !slices.ContainsFunc(sc.Tags, func(t string) bool { return strings.EqualFold(t, tag) }) {
			continue
		}
		if len(only) > 0 && !slices.ContainsFunc(only, func(id string) bool { return strings.EqualFold(sc.ID, id) }) {
			continue
		}
		out = append(out, sc)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no scenario has tag %q among %v", tag, only)
	}
	return out, nil
}

// goldenFailure runs the scenario's right answer through the gate with a
// scripted model, in a database of its own, and says why it was not accepted
// ("" when it was). A model cannot pass a case whose right answer is refused,
// so live trials of it would only spend.
func goldenFailure(ctx context.Context, mk scratch, rules []byte, prompt string, sc scenario.Scenario) (string, error) {
	res, err := inScratch(ctx, mk, sc, func(db *store.DB) scenario.Result {
		return scenario.Run(ctx, sc, db, rules, prompt, scenario.Scripted(sc.Golden), 0)
	})
	if err != nil {
		return "", err
	}
	if res.Infrastructure() {
		return "", fmt.Errorf("%s: its golden day: %w", sc.ID, res.Err)
	}
	if f := res.Failure(); f != "" {
		return f + ": " + res.Detail(), nil
	}
	return "", nil
}

// inScratch seeds a fresh database with the scenario, hands it to f, and drops
// it. Nothing is shared between two calls.
func inScratch(ctx context.Context, mk scratch, sc scenario.Scenario, f func(*store.DB) scenario.Result) (scenario.Result, error) {
	pool, drop, err := mk(ctx)
	if err != nil {
		return scenario.Result{}, err
	}
	defer drop()
	db := store.New(pool)
	if err := scenario.Seed(ctx, db, sc); err != nil {
		return scenario.Result{}, fmt.Errorf("%s: %w", sc.ID, err)
	}
	return f(db), nil
}

// playScenarios runs each scenario's trials in order, one at a time, and tells
// w as it goes. A scenario whose golden day fails is skipped. The returned run
// holds everything done so far when an error stops it: the database, or the
// API, failing.
func playScenarios(ctx context.Context, w io.Writer, mk scratch, rules []byte, scs []scenario.Scenario, llm agent.Completer, s scenarioSettings) (scenarioRun, error) {
	run := scenarioRun{Settings: s}
	for _, sc := range scs {
		if err := ctx.Err(); err != nil {
			return run, err
		}
		why, err := goldenFailure(ctx, mk, rules, s.Prompt, sc)
		if err != nil {
			return run, err
		}
		if why != "" {
			fmt.Fprintf(w, "%s skipped, its golden day fails: %s\n", sc.ID, why)
			run.Skipped = append(run.Skipped, skipped{sc.ID, why})
			continue
		}
		for i := 1; i <= s.N; i++ {
			res, err := inScratch(ctx, mk, sc, func(db *store.DB) scenario.Result {
				return scenario.Run(ctx, sc, db, rules, s.Prompt, llm, s.Cap)
			})
			if err != nil {
				return run, err
			}
			tr := trial{Scenario: sc.ID, Trial: i, Passed: res.Passed(), Failure: res.Failure(), Expect: res.Expect,
				Tokens: res.Tokens, Turns: res.Turns, Conversation: res.Conversation}
			if !tr.Passed {
				tr.Detail = res.Detail()
			}
			run.Trials = append(run.Trials, tr)
			verdict := "passed"
			if !tr.Passed {
				verdict = "failed: " + tr.Detail
			}
			fmt.Fprintf(w, "%s trial %d of %d, %s tokens, %d turns, %s\n", sc.ID, i, s.N, thousands(tr.Tokens), tr.Turns, verdict)
			if res.Infrastructure() {
				return run, fmt.Errorf("%s trial %d stopped on an error, not a verdict: %w", sc.ID, i, res.Err)
			}
		}
	}
	return run, nil
}

// printScenarios is the summary: per scenario, then the totals.
func printScenarios(w io.Writer, run scenarioRun, scs []scenario.Scenario) {
	got := tallies(run.Trials)
	passed, ran, spent := 0, 0, 0
	fmt.Fprintf(w, "\nSCENARIOS — %d trial(s) each, cap %s a trial\n", run.Settings.N, thousands(run.Settings.Cap))
	for _, sc := range scs {
		if i := slices.IndexFunc(run.Skipped, func(k skipped) bool { return k.Scenario == sc.ID }); i >= 0 {
			fmt.Fprintf(w, "  %-4s skipped (golden day fails): %s\n", sc.ID, run.Skipped[i].Why)
			continue
		}
		t, ok := got[sc.ID]
		if !ok {
			fmt.Fprintf(w, "  %-4s not run\n", sc.ID)
			continue
		}
		ran++
		spent += t.Tokens
		all := "no"
		if t.AllPassed() {
			all = "yes"
			passed++
		}
		fmt.Fprintf(w, "  %-4s %d/%d passed, pass^%d %s, %s tokens, %d turns   [%s]\n", sc.ID, t.Passed, t.Trials, t.Trials, all, thousands(t.Tokens), t.Turns, strings.Join(sc.Tags, ","))
		for _, f := range t.Failures {
			fmt.Fprintf(w, "         trial %d: %s\n", f.Trial, f.Detail)
		}
	}
	fmt.Fprintf(w, "\n%s tokens spent; %d scenarios run, %d skipped, %d passed every trial\n", thousands(spent), ran, len(run.Skipped), passed)
}

// dryScenarios says what a real run would do and cost. The golden check is
// free, so it runs.
func dryScenarios(ctx context.Context, w io.Writer, mk scratch, rules []byte, scs []scenario.Scenario, s scenarioSettings) error {
	fmt.Fprintf(w, "%d scenario(s), %d trial(s) each, cap %s a trial\n", len(scs), s.N, thousands(s.Cap))
	live := 0
	for _, sc := range scs {
		why, err := goldenFailure(ctx, mk, rules, s.Prompt, sc)
		if err != nil {
			return err
		}
		if why != "" {
			fmt.Fprintf(w, "  %-4s would be skipped, its golden day fails: %s\n", sc.ID, why)
			continue
		}
		live++
		fmt.Fprintf(w, "  %-4s would run   [%s]\n", sc.ID, strings.Join(sc.Tags, ","))
	}
	lo, hi := live*s.N*trialLow, live*s.N*trialHigh
	fmt.Fprintf(w, "\n%d would run, %d skipped; about %s-%s tokens, %d-%d%% of the %s daily budget\n",
		live, len(scs)-live, thousands(lo), thousands(hi), lo*100/dailyBudget, hi*100/dailyBudget, thousands(dailyBudget))
	return nil
}

// scenariosCommand is `cmd/eval -scenarios`.
func scenariosCommand(s scenarioSettings, rulesPath string, dry bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	conn, err := config.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}
	all, err := scenario.All()
	if err != nil {
		return err
	}
	scs, err := selectScenarios(all, s.Tag, s.Only)
	if err != nil {
		return err
	}
	// The scratch databases are made on the server DATABASE_URL names; that
	// database itself is only connected to.
	mk := func(ctx context.Context) (*pgxpool.Pool, func(), error) { return testdb.Create(ctx, url) }
	if dry {
		return dryScenarios(ctx, os.Stdout, mk, rules, scs, s)
	}

	key, err := config.APIKey()
	if err != nil {
		return err
	}
	if ok, err := store.ClaimModel(ctx, conn, key); err != nil || !ok {
		if err != nil {
			return err
		}
		return errors.New(store.ErrModelOwned)
	}
	llm := groq.Retrying{C: groq.New(key), Log: func(s string) { fmt.Println(s) }}
	meta := agent.NewMeta("cmd/eval -scenarios", rules, "scenario")
	meta.Effort, meta.Cap, meta.MaxOut, meta.MaxTurns = scenario.Effort, s.Cap, scenario.MaxOut, scenario.MaxTurns
	meta.Prompt = s.Prompt
	run, playErr := playScenarios(ctx, os.Stdout, mk, rules, scs, llm, s)
	run.Meta = meta
	printScenarios(os.Stdout, run, scs)
	file := filepath.Join("runs", time.Now().Format("20060102-150405")+"-scenarios.json")
	if err := save(file, run); err != nil {
		return errors.Join(playErr, err)
	}
	fmt.Println("\nrun:", file)
	return playErr
}
