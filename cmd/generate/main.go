// Command generate writes a week: agent 1's decisions, one pair of days at a
// time, each validated before the next is asked for and sent back with its
// findings when a check fails. It spends real Groq calls.
//
//	go run ./cmd/generate                week N+1
//	go run ./cmd/generate -week 7        a specific week
//	go run ./cmd/generate -repairs 1     fewer chances before a pair is given up on
//	go run ./cmd/generate -week 5 -decisions runs/<file>.json
//	                                     agent 2 only, on days already decided and checked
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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/generate"
	"workouter-api/internal/groq"
	"workouter-api/internal/load"
	"workouter-api/internal/model"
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
		decided = flag.String("decisions", "", "skip agent 1: a plan or decisions file whose days pass every check")
	)
	flag.Parse()

	if err := run(*week, *rules, *effort, *repairs, *decided); err != nil {
		fmt.Fprintln(os.Stderr, "generate:", err)
		os.Exit(1)
	}
}

func run(week int, rulesPath, effort string, repairs int, decided string) error {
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
	notesRules, err := os.ReadFile(prompt.NotesRulesPath)
	if err != nil {
		return err
	}
	c, err := prompt.Source{Rules: rules, NotesRules: notesRules, DB: db}.Load(ctx, personID, week)
	if err != nil {
		return err
	}

	llm := groq.Retrying{C: groq.New(key), Log: func(s string) { fmt.Println(s) }}
	// Each request asks for everything the TPM gate leaves, so two cannot share
	// a minute. One pace for both agents: they share the gate.
	wait := generate.Pace(62 * time.Second)
	g := &generate.Generator{
		Week: c, Facts: c.Facts(), LLM: llm, Effort: effort, Repairs: repairs,
		Wait: wait, Log: func(s string) { fmt.Println(s) },
	}
	stamp := time.Now().Format("20060102-150405")
	name := func(what string) string {
		return filepath.Join("runs", fmt.Sprintf("%s-generate-w%d-%s.json", stamp, week, what))
	}
	spent := 0
	var res generate.Result
	if decided != "" {
		// Agent 2 on its own, for iterating on the notes without paying for
		// the decisions again. The days are judged exactly as a generated
		// week would be, and refused if they would not have passed.
		days, err := load.Days(decided)
		if err != nil {
			return err
		}
		res.Days = days
		res.Findings = validate.Plan(model.Plan{Week: week, Days: days}, week, c.Facts())
		fmt.Printf("week %d, decisions from %s\n", week, decided)
	} else {
		fmt.Printf("week %d, %d pairs, reasoning_effort=%s, up to %d repairs a pair\n", week, len(c.Pairs()), effort, repairs)
		// Refuse a week that cannot finish before paying for any of it.
		if err := c.Preflight(); err != nil {
			return fmt.Errorf("preflight, nothing spent: %w", err)
		}
		var runErr error
		res, runErr = g.Run(ctx)
		if err := save(name("calls"), res.Calls); err != nil {
			return err
		}
		asked, again := 0, 0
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
	// Agent 2. The week has passed; notes that fail their checks leave it
	// without prose rather than without a week.
	fmt.Println("\nagent 2: notes")
	w := &generate.Writer{Week: c, LLM: llm, Effort: effort, Repairs: repairs, Wait: wait, Log: func(s string) { fmt.Println(s) }}
	notes, notesErr := w.Run(ctx, res.Days)
	if err := save(name("notes-calls"), notes.Calls); err != nil {
		return err
	}
	for _, call := range notes.Calls {
		spent += call.Usage.TotalTokens
	}
	if notesErr != nil {
		fmt.Println("notes failed, the plan is written without them:", notesErr)
	}
	plan := generate.Render(week, res.Days, c, time.Now().Format("2006-01-02"), notes.Notes)
	if err := save(name("plan"), plan); err != nil {
		return err
	}
	fmt.Printf("plan for the app: %s\n%d tokens in all, both agents\n", name("plan"), spent)
	// Zero errors means legal, not safe: the checks cover loads and which
	// movements are allowed, not whether the week is any good.
	fmt.Println("checked, not judged: loads and movement choice are enforced, but nothing here")
	fmt.Println("says whether the week is GOOD. cmd/eval measures that against his own weeks.")
	return nil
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
