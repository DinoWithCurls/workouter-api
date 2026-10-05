// Command eval measures generation: how alike repeated runs of one week are, and
// how close each comes to the plan that was actually trained when the store has
// one for that week.
//
//	go run ./cmd/eval -week 7 runs/*-agent-*.json      score runs already on disk; spends nothing
//	go run ./cmd/eval -week 7 -n 3 -dry                what a real eval would cost; spends nothing
//	go run ./cmd/eval -week 7 -n 3                     generate 3 weeks, then score them
//	go run ./cmd/eval -week 5 -n 3                     a backtest: week 5 from weeks 1-4, beside the real week 5
//
// Generating runs the agent (internal/agent) on every day of the week, one
// conversation a day: roughly 33-66k tokens a week, against a 200k daily
// budget. Every run's turns, with the prompts as sent, and the report are
// written to runs/.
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
	"time"

	"github.com/jackc/pgx/v5"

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

type settings struct {
	Week   int      `json:"week"`
	N      int      `json:"n"`
	Effort string   `json:"effort"`
	Cap    int      `json:"cap"`
	Rules  string   `json:"rules"`
	Files  []string `json:"files,omitempty"`
}

type report struct {
	Settings      settings           `json:"settings"`
	Samples       []eval.Sample      `json:"samples"`
	Repeatability eval.Repeatability `json:"repeatability"`
	Backtests     []eval.Backtest    `json:"backtests,omitempty"`
	// Baseline is last week's plan repeated unchanged, scored the same way. A
	// generator that cannot beat it is not deciding anything.
	Baseline *eval.Backtest       `json:"baseline,omitempty"`
	Findings [][]validate.Finding `json:"findings"`
}

func main() {
	var (
		s   settings
		dry = flag.Bool("dry", false, "print what generating would cost and stop")
	)
	flag.IntVar(&s.Week, "week", 0, "the week to evaluate (required)")
	flag.IntVar(&s.N, "n", 0, "weeks to generate; 0 scores the files given as arguments instead")
	flag.StringVar(&s.Effort, "effort", "low", "reasoning_effort")
	flag.IntVar(&s.Cap, "cap", 70000, "most one run may spend, in tokens")
	flag.StringVar(&s.Rules, "rules", "RULES_OF_CREATION.md", "the rules document")
	flag.Parse()
	s.Files = flag.Args()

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
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`", config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	db := store.New(conn)

	rules, err := os.ReadFile(s.Rules)
	if err != nil {
		return err
	}
	c, err := dayctx.Source{Rules: rules, DB: db}.Load(ctx, personID, s.Week)
	if err != nil {
		return err
	}
	facts := c.Facts()
	plans, _, err := db.Weeks(ctx)
	if err != nil {
		return err
	}
	real, haveReal := plans[s.Week]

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
		if haveReal {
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
			a := &agent.Agent{Week: c, Facts: facts, LLM: llm, Effort: s.Effort, MaxOut: 2500, MaxTurns: 6, Cap: s.Cap,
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
			if err := save(name(fmt.Sprintf("run%d-agent", i)), out); err != nil {
				return err
			}
			sm := eval.Sample{Label: fmt.Sprintf("run %d", i), Days: days, Complete: complete, Tokens: a.Spent,
				Errors: validate.Errors(validate.Days(days, s.Week, facts))}
			samples = append(samples, sm)
		}
	} else {
		for _, f := range s.Files {
			days, err := loadDays(f)
			if err != nil {
				return err
			}
			fs := validate.Days(days, s.Week, facts)
			samples = append(samples, eval.Sample{Label: f, Days: days, Complete: len(days) == len(c.Days()), Errors: validate.Errors(fs)})
		}
	}

	rep := report{Settings: s, Samples: samples, Repeatability: eval.Repeat(samples)}
	for _, sm := range samples {
		rep.Findings = append(rep.Findings, validate.Days(sm.Days, s.Week, facts))
		if haveReal {
			rep.Backtests = append(rep.Backtests, eval.Compare(s.Week, sm.Days, real.Days, facts))
		}
	}
	if prev, ok := plans[s.Week-1]; ok && haveReal {
		b := eval.Compare(s.Week, prev.Days, real.Days, facts)
		rep.Baseline = &b
	}
	printReport(rep)
	if err := save(name("report"), rep); err != nil {
		return err
	}
	fmt.Printf("\nreport: %s\n", name("report"))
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
