// Command generate writes a week: agent 1's decisions, one pair of days at a
// time, each validated before the next is asked for and sent back with its
// findings when a check fails. It spends real Groq calls.
//
//	go run ./cmd/generate                week N+1
//	go run ./cmd/generate -week 7        a specific week
//	go run ./cmd/generate -repairs 1     fewer chances before a pair is given up on
//
// It stores nothing. It writes to runs/: every call as sent and answered, the
// decisions, and -- when the week has zero validator errors -- the week in the
// app's Plan schema, which imports into the app like a pasted plan.
//
// Exit code 1 unless the week comes back with zero validator errors.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/generate"
	"workouter-api/internal/groq"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

func main() {
	var (
		week    = flag.Int("week", 0, "week to write; default is one past the last stored plan")
		rules   = flag.String("rules", "RULES_OF_CREATION.md", "the rules document")
		effort  = flag.String("effort", "low", "reasoning_effort")
		repairs = flag.Int("repairs", 2, "times a failing pair is sent back before the week is given up on")
	)
	flag.Parse()

	if err := run(*week, *rules, *effort, *repairs); err != nil {
		fmt.Fprintln(os.Stderr, "generate:", err)
		os.Exit(1)
	}
}

func run(week int, rulesPath, effort string, repairs int) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	key, err := config.APIKey()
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

	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}
	if week == 0 {
		plans, _, err := db.Weeks(ctx)
		if err != nil {
			return err
		}
		for w := range plans {
			if w >= week {
				week = w + 1
			}
		}
	}
	c, err := prompt.Source{Rules: rules, DB: db}.Load(ctx, personID, week)
	if err != nil {
		return err
	}

	g := &generate.Generator{
		Week:    c,
		Facts:   c.Facts(),
		LLM:     retrying{groq.New(key)},
		Effort:  effort,
		Repairs: repairs,
		// Each request asks for everything the TPM gate leaves, so two cannot
		// share a minute.
		Wait: pace(62 * time.Second),
		Log:  func(s string) { fmt.Println(s) },
	}
	fmt.Printf("week %d, %d pairs, reasoning_effort=%s, up to %d repairs a pair\n", week, len(c.Pairs()), effort, repairs)
	// Refuse a week that cannot finish before paying for any of it.
	if err := c.Preflight(); err != nil {
		return fmt.Errorf("preflight, nothing spent: %w", err)
	}

	stamp := time.Now().Format("20060102-150405")
	res, runErr := g.Run(ctx)
	name := func(what string) string {
		return filepath.Join("runs", fmt.Sprintf("%s-generate-w%d-%s.json", stamp, week, what))
	}
	if err := save(name("calls"), res.Calls); err != nil {
		return err
	}

	spent, asked, again := 0, 0, 0
	for _, call := range res.Calls {
		spent += call.Usage.TotalTokens
		if call.Attempt == 0 {
			asked++
		} else {
			again++
		}
	}
	fmt.Printf("\n%d calls (%d asks, %d repairs or retries), %d tokens against the daily budget\n", len(res.Calls), asked, again, spent)
	if runErr != nil {
		return runErr
	}

	errs := validate.Errors(res.Findings)
	fmt.Printf("assembled week: %d days, %d errors, %d warnings\n", len(res.Days), errs, len(res.Findings)-errs)
	for _, f := range res.Findings {
		fmt.Println("   ", f)
	}
	if err := save(name("decisions"), res.Days); err != nil {
		return err
	}
	if errs > 0 {
		return fmt.Errorf("the week has %d validator errors; no plan written", errs)
	}
	plan := generate.Render(week, res.Days, c, time.Now().Format("2006-01-02"))
	if err := save(name("plan"), plan); err != nil {
		return err
	}
	fmt.Printf("plan for the app: %s\n", name("plan"))
	// Zero errors means legal, not safe. Every week generated on 2026-09-15 put
	// work the open knee-and-achilles issue names as aggravating into leg day, and
	// the validator cannot see that without joint-load facts it does not have.
	// This line said "nothing checks this week against what the open issues'
	// handling names" until 2026-09-16, when something started to. What is left
	// is narrower and still true: the checks cover loads and which movements are
	// allowed, not whether the week is any good, and there is no agent 2 yet so
	// nothing explains itself.
	fmt.Println("checked, not judged: loads and movement choice are enforced, but nothing here")
	fmt.Println("says whether the week is GOOD, and coachNotes is empty until agent 2 exists.")
	return nil
}

// pace spaces requests so each starts at least gap after the one before.
func pace(gap time.Duration) func(context.Context) error {
	var last time.Time
	return func(ctx context.Context) error {
		if !last.IsZero() {
			if wait := gap - time.Since(last); wait > 0 {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		last = time.Now()
		return nil
	}
}

// retrying waits out a 429 instead of losing the week to it. Anything else,
// including a 413, is returned: a request the gate refuses on size will be
// refused again.
type retrying struct{ c *groq.Client }

func (r retrying) Complete(ctx context.Context, chat groq.Chat) (groq.Completion, groq.RateLimits, error) {
	for attempt := 0; ; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		comp, limits, err := r.c.Complete(cctx, chat)
		cancel()
		var api *groq.APIError
		if !errors.As(err, &api) || api.Status != 429 || attempt == 3 {
			return comp, limits, err
		}
		wait := 20 * time.Second
		if s, perr := strconv.ParseFloat(limits.RetryAfter, 64); perr == nil && s > 0 {
			wait = time.Duration(s*float64(time.Second)) + time.Second
		}
		fmt.Printf("  429, waiting %s\n", wait.Round(time.Second))
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return comp, limits, ctx.Err()
		}
	}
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
