// Command eval measures generation: how alike repeated runs of one week are, and
// how close each comes to the plan that was actually trained when the store has
// one for that week.
//
//	go run ./cmd/eval -week 7 runs/*-agent-*.json      score runs already on disk; spends nothing
//	go run ./cmd/eval -week 7 -n 3 -dry                what a real eval would cost; spends nothing
//	go run ./cmd/eval -week 7 -n 3                     generate 3 weeks, then score them
//	go run ./cmd/eval -week 5 -n 3                     a backtest: week 5 from weeks 1-4, beside the real week 5
//	go run ./cmd/eval -week 5 -gate floors.txt runs/x  exit 1 when a sample falls below the yardstick by more than a floor allows
//	go run ./cmd/eval -scenarios -dry                  which golden scenarios would run, and what that would cost; spends nothing
//	go run ./cmd/eval -scenarios -tag pain -n 3        the real model on each scenario with the tag, 3 trials each
//
// Scenarios (internal/eval/scenario) are one-day cases with a reference answer.
// Each trial plans the day in a scratch database made for it and dropped after,
// is graded by code, and is kept in runs/ with its conversation. A scenario
// whose reference day the gate refuses is skipped: the model cannot pass it.
// Exit 1 means an error (database, key, the API); a model that fails a scenario
// is a measurement.
//
// Generating runs the agent (internal/agent) on every day of the week, one
// conversation a day: roughly 33-66k tokens a week, against a 200k daily
// budget. Every run's turns, with the prompts as sent, and the report are
// written to runs/.
//
// A backtest is scored beside two weeks with no model in them: last week
// repeated, and the yardstick, last week with each load the LOADS line gives
// taken to the letter. What a sample adds is what it does differently from the
// yardstick. Where the week is in the store's log, loads are also graded
// against what was lifted, not only against what was planned.
//
// A backtest is only partly blind. History is cut at the week before, and an
// issue or hold that began later does not constrain it -- but the person block
// is the profile as it is today, so it describes issues that the week being
// backtested had not reported yet.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"workouter-api/internal/agent"
	"workouter-api/internal/config"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/eval"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

// dailyBudget is the free tier's daily token allowance.
const dailyBudget = 200000

// What a generated day is given: reply room per turn, and turns before giving up.
const (
	maxOut   = 2500
	maxTurns = 6
)

type settings struct {
	Week   int      `json:"week"`
	N      int      `json:"n"`
	Effort string   `json:"effort"`
	Cap    int      `json:"cap"`
	Rules  string   `json:"rules"`
	Prompt string   `json:"prompt,omitempty"`
	Gate   string   `json:"gate,omitempty"`
	Files  []string `json:"files,omitempty"`
}

type report struct {
	Settings      settings           `json:"settings"`
	Samples       []eval.Sample      `json:"samples"`
	Repeatability eval.Repeatability `json:"repeatability"`
	Backtests     []eval.Backtest    `json:"backtests,omitempty"`
	// Baseline is last week's plan repeated unchanged, scored the same way. A
	// generator that cannot beat it is not deciding anything.
	Baseline *eval.Backtest `json:"baseline,omitempty"`
	// Yardstick is last week's plan with each load the LOADS line gives taken
	// to the letter. A sample that does no better than this left its judgement
	// to the code.
	Yardstick *eval.Backtest `json:"yardstick,omitempty"`
	// SameDays is the yardstick cut to the days each sample reached, so a run
	// that stopped early is held to the yardstick's same days.
	SameDays []eval.Backtest `json:"sameDays,omitempty"`
	// Margins is the mean over samples of sample minus SameDays, per metric.
	Margins map[string]eval.Ratio `json:"margins,omitempty"`
	// Departures is, per sample, the slots where it left the yardstick's load.
	Departures []eval.Departures `json:"departures,omitempty"`
	// Lifted is what he did in the week, per movement; empty when the week has
	// no log in the store.
	Lifted map[string]eval.Lifted `json:"lifted,omitempty"`
	// Classes grades each sample's loads against Lifted, then the baseline's,
	// then the yardstick's.
	Classes  []classed            `json:"classes,omitempty"`
	Findings [][]validate.Finding `json:"findings"`
}

// classed is one week's loads graded against what he lifted.
type classed struct {
	Label  string
	Counts map[string]int
}

func main() {
	var (
		s         settings
		dry       = flag.Bool("dry", false, "print what generating would cost and stop")
		scenarios = flag.Bool("scenarios", false, "play the golden scenarios with the real model, instead of generating a week")
		tag       = flag.String("tag", "", "with -scenarios: only the scenarios with this tag")
		only      = flag.String("only", "", "with -scenarios: only these ids, comma-separated (S1,S9)")
	)
	flag.IntVar(&s.Week, "week", 0, "the week to evaluate (required)")
	flag.IntVar(&s.N, "n", 0, "weeks to generate; 0 scores the files given as arguments instead. With -scenarios, trials a scenario (default 1)")
	flag.StringVar(&s.Effort, "effort", "low", "reasoning_effort")
	flag.IntVar(&s.Cap, "cap", 70000, "most one run may spend, in tokens. With -scenarios, a trial (default 12000)")
	flag.StringVar(&s.Rules, "rules", "RULES_OF_CREATION.md", "the rules document (under -prompt v2 the default is RULES_V2.md)")
	flag.StringVar(&s.Prompt, "prompt", "v1", "how the day is shown: v1, or v2 (numbered rules, a static block, one line per movement)")
	flag.StringVar(&s.Gate, "gate", "", "a floors file: exit 1 when a margin over the yardstick is below its floor")
	flag.Parse()
	s.Files = flag.Args()
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	prompt, err := dayctx.PromptVersion(s.Prompt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(2)
	}
	s.Prompt = prompt
	if prompt == dayctx.PromptV2 && !given["rules"] {
		s.Rules = "RULES_V2.md"
	}

	if *scenarios {
		if s.Week != 0 || s.Gate != "" || len(s.Files) > 0 || given["effort"] {
			fmt.Fprintln(os.Stderr, "eval: -scenarios plays scenarios at production's effort; it takes no -week, -effort, -gate or files")
			os.Exit(2)
		}
		sc := scenarioSettings{Tag: *tag, N: s.N, Cap: s.Cap, Prompt: s.Prompt}
		for id := range strings.SplitSeq(*only, ",") {
			if id = strings.TrimSpace(id); id != "" {
				sc.Only = append(sc.Only, id)
			}
		}
		if sc.N == 0 {
			sc.N = 1
		}
		if !given["cap"] {
			sc.Cap = 12000
		}
		if sc.N < 0 || sc.Cap < 0 {
			fmt.Fprintln(os.Stderr, "eval: -n and -cap must not be negative")
			os.Exit(2)
		}
		if err := scenariosCommand(sc, s.Rules, *dry); err != nil {
			fmt.Fprintln(os.Stderr, "eval:", err)
			os.Exit(1)
		}
		return
	}
	if *tag != "" || *only != "" {
		fmt.Fprintln(os.Stderr, "eval: -tag and -only choose scenarios; they need -scenarios")
		os.Exit(2)
	}

	if s.Week <= 0 || (s.N == 0) == (len(s.Files) == 0) {
		fmt.Fprintln(os.Stderr, "eval: give -week, and either -n or plan files to score (not both)")
		flag.Usage()
		os.Exit(2)
	}
	if err := run(s, *dry); err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}

func run(s settings, dry bool) error {
	ctx := context.Background()
	conn, err := config.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	database := config.DatabaseName(url)
	db := store.New(conn)

	rules, err := os.ReadFile(s.Rules)
	if err != nil {
		return err
	}
	c, err := dayctx.Source{Rules: rules, DB: db, Prompt: s.Prompt}.Load(ctx, personID, s.Week)
	if err != nil {
		return err
	}
	facts := c.Facts()
	plans, _, err := db.Weeks(ctx)
	if err != nil {
		return err
	}

	stamp := time.Now().Format("20060102-150405")
	name := func(what string) string {
		return filepath.Join("runs", fmt.Sprintf("%s-eval-w%d-%s.json", stamp, s.Week, what))
	}

	var samples []eval.Sample
	if s.N > 0 {
		lo, hi := estimate(c)
		fmt.Printf("week %d, %d runs of the agent, effort=%s, cap %s a run\n", s.Week, s.N, s.Effort, thousands(s.Cap))
		fmt.Printf("about %s-%s tokens a run, %s-%s for all %d, against %s a day\n",
			thousands(lo), thousands(hi), thousands(lo*s.N), thousands(hi*s.N), s.N, thousands(dailyBudget))
		if _, ok := plans[s.Week]; ok {
			fmt.Printf("the store has the real week %d: this is a backtest against it\n", s.Week)
		}
		if dry {
			return nil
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
		for i := 1; i <= s.N; i++ {
			fmt.Printf("\nrun %d of %d\n", i, s.N)
			a := &agent.Agent{Week: c, Facts: facts, LLM: llm, Effort: s.Effort, MaxOut: maxOut, MaxTurns: maxTurns, Cap: s.Cap,
				Log: func(s string) { fmt.Println("  " + s) }}
			var days []model.PlanDay
			var out []agent.Day
			complete := true
			for _, d := range c.Days() {
				got, err := a.Plan(ctx, d, days)
				out = append(out, got)
				if err != nil {
					fmt.Println("  day", d, "not planned:", err)
					complete = false
					if errors.Is(err, agent.ErrCap) {
						break
					}
					continue
				}
				days = append(days, got.Day)
			}
			meta := agent.NewMeta("eval", rules, database)
			meta.Week, meta.Days, meta.Phase, meta.Effort, meta.Prompt = s.Week, c.Days(), c.Phase(), s.Effort, s.Prompt
			meta.Cap, meta.MaxOut, meta.MaxTurns = s.Cap, maxOut, maxTurns
			run := agent.Run{Meta: meta, Days: out}
			file := name(fmt.Sprintf("run%d-agent", i))
			if err := agent.WriteRun(file, run); err != nil {
				return err
			}
			sm := runSample(fmt.Sprintf("run %d", i), run)
			sm.Complete = complete
			sm.Errors = validate.Errors(validate.Days(days, s.Week, facts))
			samples = append(samples, sm)
		}
	} else {
		for _, f := range s.Files {
			sm, err := loadSample(f, s.Week, database)
			if err != nil {
				return err
			}
			sm.Complete = len(sm.Days) == len(c.Days())
			sm.Errors = validate.Errors(validate.Days(sm.Days, s.Week, facts))
			samples = append(samples, sm)
		}
	}

	rep, err := score(ctx, db, s, c, samples, plans)
	if err != nil {
		return err
	}
	printReport(rep)
	if err := save(name("report"), rep); err != nil {
		return err
	}
	fmt.Printf("\nreport: %s\n", name("report"))
	if s.Gate != "" {
		return gate(s, rep)
	}
	return nil
}

// score puts the samples beside the real week, the two weeks with no model in
// them, and the log.
func score(ctx context.Context, db *store.DB, s settings, c *dayctx.Context, samples []eval.Sample, plans map[int]model.Plan) (report, error) {
	facts := c.Facts()
	rep := report{Settings: s, Samples: samples, Repeatability: eval.Repeat(samples)}
	real, haveReal := plans[s.Week]
	prev, havePrev := plans[s.Week-1]
	var err error
	if rep.Lifted, err = lifted(ctx, db, s.Week); err != nil {
		return rep, err
	}
	var yard []model.PlanDay
	if havePrev {
		yard = eval.Yardstick(prev.Days, literal(c))
	}
	for _, sm := range samples {
		rep.Findings = append(rep.Findings, validate.Days(sm.Days, s.Week, facts))
		if haveReal {
			rep.Backtests = append(rep.Backtests, eval.Compare(s.Week, sm.Days, real.Days, facts))
		}
		if haveReal && havePrev {
			rep.SameDays = append(rep.SameDays, eval.Compare(s.Week, eval.OnDaysOf(yard, sm.Days), real.Days, facts))
		}
		if havePrev {
			rep.Departures = append(rep.Departures, eval.Depart(sm.Days, yard, real.Days, facts, rep.Lifted))
		}
		rep.addClasses(sm.Label, sm.Days, facts)
	}
	if havePrev {
		rep.addClasses(fmt.Sprintf("baseline: week %d repeated", s.Week-1), prev.Days, facts)
		rep.addClasses("yardstick", yard, facts)
	}
	if haveReal && havePrev {
		b, y := eval.Compare(s.Week, prev.Days, real.Days, facts), eval.Compare(s.Week, yard, real.Days, facts)
		rep.Baseline, rep.Yardstick = &b, &y
		rep.Margins = map[string]eval.Ratio{}
		for metric, v := range eval.Margins(rep.Backtests, rep.SameDays) {
			rep.Margins[metric] = eval.Ratio(v)
		}
	}
	return rep, nil
}

// addClasses grades a week's loads against the log; nothing is added where the
// week has none.
func (r *report) addClasses(label string, days []model.PlanDay, f validate.Facts) {
	if len(r.Lifted) > 0 {
		r.Classes = append(r.Classes, classed{label, eval.LoadClassCounts(days, r.Lifted, f)})
	}
}

// literal is the LOADS line read to the letter, as the yardstick takes it.
func literal(c *dayctx.Context) func(id string) (eval.Take, bool) {
	return func(id string) (eval.Take, bool) {
		h, ok := c.Hint(id)
		return eval.Take{Kg: h.Literal(), Implement: h.Implement}, ok
	}
}

// gate checks the report's margins over the yardstick against the floors file.
func gate(s settings, r report) error {
	f, err := os.Open(s.Gate)
	if err != nil {
		return err
	}
	defer f.Close()
	floors, err := eval.ParseFloors(f)
	if err != nil {
		return fmt.Errorf("%s: %w", s.Gate, err)
	}
	if r.Yardstick == nil {
		return fmt.Errorf("gate: week %d needs its real plan and week %d's plan in the store, for the yardstick", s.Week, s.Week-1)
	}
	lines, failed := eval.Gate(s.Week, floors, eval.Margins(r.Backtests, r.SameDays))
	fmt.Println("\nGATE — mean margin over the yardstick against the floors in", s.Gate)
	for _, l := range lines {
		fmt.Println("  " + l)
	}
	if failed {
		return errors.New("gate: below the floor")
	}
	return nil
}

// estimate is the token range for one generated week, measured rather than
// modelled: a clean day is one turn of ~5.5k, and a day with one repair or
// returned warning ~11k.
func estimate(c *dayctx.Context) (lo, hi int) {
	n := len(c.Days())
	return n * 5500, n * 11000
}

func save(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
