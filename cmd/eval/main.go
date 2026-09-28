// Command eval measures generation: how alike repeated runs of one week are, and
// how close each comes to the plan he actually trained from when the store has
// one for that week.
//
//	go run ./cmd/eval -week 7 runs/*-w7-plan.json      score weeks already on disk; spends nothing
//	go run ./cmd/eval -week 7 -n 3 -dry                what a real eval would cost; spends nothing
//	go run ./cmd/eval -week 7 -n 3                     generate 3 weeks, then score them
//	go run ./cmd/eval -week 5 -n 3                     a backtest: week 5 from weeks 1-4, beside the real week 5
//	go run ./cmd/eval -week 7 -n 3 -temperature 0.3 -seed 7
//
// Generating spends real Groq calls, the same ones cmd/generate makes: roughly
// 18-24k tokens and five minutes a week, against 200k a day. Every run's calls,
// with the prompts as sent, and the report are written to runs/.
//
// A backtest is only partly blind. History is cut at the week before, and an
// issue or hold that began later does not constrain it -- but the person block
// is the profile as it is TODAY, so it describes issues that the week being
// backtested had not reported yet.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/eval"
	"workouter-api/internal/generate"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

// A pair's completion has never used more than ~1,650 tokens, so a first ask
// costs its prompt plus about that. A repair re-sends the ask with the reply and
// the findings on top.
const (
	completionEstimate = 1700
	repairExtra        = 900
	dailyBudget        = 200000
)

type settings struct {
	Week        int      `json:"week"`
	N           int      `json:"n"`
	Effort      string   `json:"effort"`
	Repairs     int      `json:"repairs"`
	Temperature *float64 `json:"temperature"`
	Seed        *int     `json:"seed"`
	Rules       string   `json:"rules"`
	Files       []string `json:"files,omitempty"`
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
		s    settings
		temp = flag.Float64("temperature", -1, "sampling temperature; unset leaves Groq's default of 1")
		seed = flag.Int("seed", -1, "sampling seed, the same for every run; unset sends none")
		dry  = flag.Bool("dry", false, "print what generating would cost and stop")
	)
	flag.IntVar(&s.Week, "week", 0, "the week to evaluate (required)")
	flag.IntVar(&s.N, "n", 0, "weeks to generate; 0 scores the files given as arguments instead")
	flag.StringVar(&s.Effort, "effort", "low", "reasoning_effort")
	flag.IntVar(&s.Repairs, "repairs", 2, "times a failing pair is sent back")
	flag.StringVar(&s.Rules, "rules", "RULES_OF_CREATION.md", "the rules document")
	flag.Parse()
	if *temp >= 0 {
		s.Temperature = temp
	}
	if *seed >= 0 {
		s.Seed = seed
	}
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
	c, err := prompt.Source{Rules: rules, DB: db}.Load(ctx, personID, s.Week)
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
		if err := c.Preflight(); err != nil {
			return fmt.Errorf("preflight, nothing spent: %w", err)
		}
		lo, hi := estimate(c)
		fmt.Printf("week %d, %d runs, effort=%s, temperature=%s, seed=%s\n", s.Week, s.N, s.Effort, optF(s.Temperature), optI(s.Seed))
		fmt.Printf("about %s-%s tokens a run, %s-%s for all %d, against %s a day; about %d minutes a run\n",
			thousands(lo), thousands(hi), thousands(lo*s.N), thousands(hi*s.N), s.N, thousands(dailyBudget), len(c.Pairs())*62/60+1)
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
		llm := groq.Retrying{C: groq.New(key), Log: func(s string) { fmt.Println(s) }}
		wait := generate.Pace(62 * time.Second)
		for i := 1; i <= s.N; i++ {
			fmt.Printf("\nrun %d of %d\n", i, s.N)
			g := &generate.Generator{
				Week: c, Facts: facts, LLM: llm, Effort: s.Effort, Repairs: s.Repairs,
				Temperature: s.Temperature, Seed: s.Seed, Wait: wait,
				Log: func(s string) { fmt.Println("  " + s) },
			}
			res, runErr := g.Run(ctx)
			if err := save(name(fmt.Sprintf("run%d-calls", i)), res.Calls); err != nil {
				return err
			}
			sm := eval.Sample{Label: fmt.Sprintf("run %d", i), Days: res.Days, Complete: runErr == nil}
			for _, call := range res.Calls {
				sm.Tokens += call.Usage.TotalTokens
			}
			if runErr != nil {
				fmt.Println("  gave up:", runErr)
				// Run only assembles the week when every pair came back; judge
				// what did.
				sm.Errors = validate.Errors(validate.Days(res.Days, s.Week, facts))
			} else {
				sm.Errors = validate.Errors(res.Findings)
			}
			samples = append(samples, sm)
		}
	} else {
		for _, f := range s.Files {
			days, err := loadDays(f)
			if err != nil {
				return err
			}
			fs := validate.Days(days, s.Week, facts)
			samples = append(samples, eval.Sample{Label: f, Days: days, Complete: len(days) == len(c.Pairs())*2, Errors: validate.Errors(fs)})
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

func printReport(r report) {
	fmt.Printf("\nSAMPLES\n")
	spent := 0
	for _, s := range r.Samples {
		state := "clean"
		switch {
		case !s.Complete:
			state = "incomplete"
		case s.Errors > 0:
			state = "errors"
		}
		fmt.Printf("  %-52s %-10s days=%d errors=%d tokens=%s\n", trim(s.Label, 52), state, len(s.Days), s.Errors, thousands(s.Tokens))
		spent += s.Tokens
	}
	if spent > 0 {
		fmt.Printf("  spent %s tokens\n", thousands(spent))
	}

	rp := r.Repeatability
	fmt.Printf("\nREPEATABILITY — %d samples, %d complete, %d clean\n", rp.Samples, rp.Complete, rp.Clean)
	if rp.Samples < 2 {
		fmt.Println("  one sample: nothing to compare")
	} else {
		fmt.Printf("  movements shared, days both reached   %s\n", pct(float64(rp.WeekOverlap)))
		fmt.Printf("  same load where both chose it         %s  (%d of %d)\n", pct(rp.LoadAgreement()), rp.SameLoad, rp.SharedSlots)
		fmt.Println("  day  samples  shared  distinct movements")
		for _, d := range rp.Days {
			fmt.Printf("  %3d  %7d  %6s  %d\n", d.Day, d.Samples, pct(float64(d.Overlap)), d.Distinct)
		}
	}

	if len(r.Backtests) == 0 {
		return
	}
	fmt.Printf("\nBACKTEST — beside the real plan for week %d\n", r.Backtests[0].Week)
	fmt.Println("  sample                                               real movements kept week overlap  same load  same direction")
	var recall, overlap, load, move []float64
	for i, b := range r.Backtests {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", trim(r.Samples[i].Label, 52),
			fmt.Sprintf("%s (%d/%d)", pct(b.Recall()), b.Recalled, b.RealSlots), pct(float64(b.WeekOverlap)),
			fmt.Sprintf("%s (%d/%d)", pct(b.LoadMatch()), b.SameLoad, len(b.Rows)),
			fmt.Sprintf("%s (%d/%d)", pct(b.MoveMatch()), b.SameMove, b.MoveCompared))
		recall, overlap = append(recall, b.Recall()), append(overlap, float64(b.WeekOverlap))
		load, move = append(load, b.LoadMatch()), append(move, b.MoveMatch())
	}
	if len(r.Backtests) > 1 {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", "mean", pct(mean(recall)), pct(mean(overlap)), pct(mean(load)), pct(mean(move)))
	}
	if bl := r.Baseline; bl != nil {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", fmt.Sprintf("baseline: week %d repeated unchanged", bl.Week-1),
			fmt.Sprintf("%s (%d/%d)", pct(bl.Recall()), bl.Recalled, bl.RealSlots), pct(float64(bl.WeekOverlap)),
			fmt.Sprintf("%s (%d/%d)", pct(bl.LoadMatch()), bl.SameLoad, len(bl.Rows)),
			fmt.Sprintf("%s (%d/%d)", pct(bl.MoveMatch()), bl.SameMove, bl.MoveCompared))
	}
	b := r.Backtests[0]
	fmt.Printf("\n  where the loads differ, %s:\n", r.Samples[0].Label)
	for _, row := range b.Rows {
		if row.RealMove == row.GenMove && sameKg(row.Real, row.Gen) {
			continue
		}
		fmt.Printf("    day %d %-28s last %-6s real %-6s %-5s  generated %-6s %s\n", row.Day, row.Movement,
			kg(row.Last), kg(row.Real), row.RealMove, kg(row.Gen), row.GenMove)
	}
}

// estimate is the token range for one generated week: every pair asked once,
// and every pair asked once and repaired once.
func estimate(c *prompt.Context) (lo, hi int) {
	for _, days := range c.Pairs() {
		req, _ := c.Pair(days, c.WorstCase(days))
		ask := req.Tokens() + completionEstimate
		lo += ask
		hi += 2*ask + repairExtra
	}
	return lo, hi
}

// loadDays reads a plan (runs/*-plan.json, or a week file), a bare array of
// days (runs/*-decisions.json), or a run's calls (runs/*-calls.json). From calls
// it keeps the days of every pair that passed, which is all a run that gave up
// part-way leaves behind.
func loadDays(path string) ([]model.PlanDay, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var calls []struct {
		Days     []int
		Findings []validate.Finding
		Reply    string
	}
	if err := json.Unmarshal(b, &calls); err == nil && len(calls) > 0 && len(calls[0].Days) > 0 {
		var out []model.PlanDay
		for _, c := range calls {
			if validate.Errors(c.Findings) > 0 {
				continue
			}
			var v struct {
				Days []model.PlanDay `json:"days"`
			}
			if i, j := strings.Index(c.Reply, "{"), strings.LastIndex(c.Reply, "}"); i >= 0 && j > i {
				if json.Unmarshal([]byte(c.Reply[i:j+1]), &v) == nil {
					out = append(out, v.Days...)
				}
			}
		}
		return out, nil
	}
	var p model.Plan
	if err := json.Unmarshal(b, &p); err == nil && len(p.Days) > 0 {
		return p.Days, nil
	}
	var days []model.PlanDay
	if err := json.Unmarshal(b, &days); err == nil && len(days) > 0 {
		return days, nil
	}
	return nil, fmt.Errorf("%s: neither a plan nor a list of days", path)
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

func pct(f float64) string {
	if math.IsNaN(f) {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

func mean(xs []float64) float64 {
	sum, n := 0.0, 0
	for _, x := range xs {
		if !math.IsNaN(x) {
			sum += x
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

func kg(w *float64) string {
	if w == nil {
		return "-"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", *w), "0"), ".")
}

func sameKg(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Abs(*a-*b) < 0.01
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func optF(f *float64) string {
	if f == nil {
		return "default"
	}
	return fmt.Sprint(*f)
}

func optI(i *int) string {
	if i == nil {
		return "none"
	}
	return fmt.Sprint(*i)
}

func trim(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n+1:]
}
