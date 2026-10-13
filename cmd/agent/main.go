// Command agent runs the planning agent on days of one week: one conversation
// per day, tools over the store, the validator as the gate on submit.
//
//	go run ./cmd/agent -week 5 -days 1 -dry   # what would be sent, and its tokens; spends nothing
//	go run ./cmd/agent -week 5 -days 1        # spends Groq tokens
//	go run ./cmd/agent -week 5 -days 1,4      # day 4 sees day 1 once it is accepted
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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/agent"
	"workouter-api/internal/config"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/tokens"
)

const personID = "default"

func main() {
	var (
		week   = flag.Int("week", 0, "week to plan")
		days   = flag.String("days", "1", "days to plan, in order, comma-separated")
		rules  = flag.String("rules", "RULES_OF_CREATION.md", "the rules document, sent whole as the system prompt")
		effort = flag.String("effort", "low", "reasoning_effort")
		maxOut = flag.Int("max-out", 2500, "max_completion_tokens per turn; reasoning spends from it first")
		turns  = flag.Int("turns", 6, "turns per day before giving up")
		budget = flag.Int("cap", 12000, "most this run may spend, in tokens; a turn that could pass it is not sent")
		prior  = flag.String("decided", "", "a runs/*-agent-*.json whose accepted days count as already decided")
		sofar  = flag.Bool("sofar", false, "the week's other days as the server reads them: the stored plan, or the log where a day was trained")
		phase  = flag.String("phase", "", "the kind of week: build, or ease for a lighter one; empty is the week's own, else build")
		dry    = flag.Bool("dry", false, "print the system prompt and day context with token counts; call nothing")
	)
	flag.Parse()
	if *phase != "" && *phase != "build" && *phase != "ease" {
		fmt.Fprintf(os.Stderr, "agent: -phase %q: build or ease\n", *phase)
		os.Exit(2)
	}
	if err := run(*week, *days, *rules, *effort, *maxOut, *turns, *budget, *prior, *phase, *sofar, *dry); err != nil {
		fmt.Fprintln(os.Stderr, "agent:", err)
		os.Exit(1)
	}
}

func run(week int, dayList, rulesPath, effort string, maxOut, turns, budget int, prior, phase string, sofar, dry bool) error {
	if sofar && prior != "" {
		return fmt.Errorf("-sofar and -decided both say what is decided: use one")
	}
	if week <= 0 {
		return fmt.Errorf("-week is required")
	}
	var days []int
	for _, s := range strings.Split(dayList, ",") {
		d, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("-days: %w", err)
		}
		days = append(days, d)
	}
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
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}
	c, err := dayctx.Source{Rules: rules, DB: store.New(conn)}.Load(ctx, personID, week)
	if err != nil {
		return err
	}
	c.SetPhase(phase)

	a := &agent.Agent{
		Week: c, Facts: c.Facts(), Effort: effort, MaxOut: maxOut, MaxTurns: turns, Cap: budget,
		Log: func(s string) { fmt.Println(s) },
	}
	if !dry {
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
		a.LLM = groq.Retrying{C: groq.New(key), Log: func(s string) { fmt.Println(s) }}
	}
	stamp := time.Now().Format("20060102-150405")
	var decided []model.PlanDay
	if prior != "" {
		raw, err := os.ReadFile(prior)
		if err != nil {
			return err
		}
		var earlier []agent.Day
		if err := json.Unmarshal(raw, &earlier); err != nil {
			return fmt.Errorf("%s: %w", prior, err)
		}
		for _, d := range earlier {
			if d.Accepted {
				decided = append(decided, d.Day)
			}
		}
		fmt.Printf("%d days already decided, from %s\n", len(decided), prior)
	}
	if sofar {
		db := store.New(conn)
		plan, log, err := weekDocs(ctx, db, week)
		if err != nil {
			return err
		}
		mine := map[int]bool{}
		for _, d := range days {
			mine[d] = true
		}
		var planDays []model.PlanDay
		for _, d := range plan.Days {
			if !mine[d.DayNumber] {
				planDays = append(planDays, d)
			}
		}
		// A replay: the days being planned are not yet trained.
		if log != nil {
			kept := *log
			kept.Days = nil
			for _, d := range log.Days {
				if !mine[d.DayNumber] {
					kept.Days = append(kept.Days, d)
				}
			}
			log = &kept
		}
		decided = c.WeekSoFar(planDays, log)
		trained := 0
		for _, d := range decided {
			if c.Trained(d.DayNumber) {
				trained++
			}
		}
		fmt.Printf("%d days so far (%d trained)\n", len(decided), trained)
	}
	if dry {
		fmt.Printf("system prompt (rules): %d tokens\n", tokens.Count(c.Rules()))
		for _, d := range days {
			mv, im := c.Candidates(d)
			s, err := c.DayContext(d, decided)
			if err != nil {
				return err
			}
			fmt.Printf("\n=== day %d (%s): %d candidate movements, %d implements; first message = %d tokens\n%s\n",
				d, c.Label(d), len(mv), len(im), tokens.Count(s), s)
		}
		return nil
	}

	var out []agent.Day
	spent, accepted := 0, 0
	for _, d := range days {
		got, err := a.Plan(ctx, d, decided)
		out = append(out, got)
		spent += got.Tokens()
		if err != nil {
			fmt.Println("  ", err)
			continue
		}
		decided = append(decided, got.Day)
		accepted++
		js, _ := json.Marshal(got.Day)
		fmt.Printf("day %d accepted in %d turns, %d tokens: %s\n", d, len(got.Turns), got.Tokens(), js)
	}
	name := filepath.Join("runs", fmt.Sprintf("%s-agent-w%d-d%s.json", stamp, week, strings.ReplaceAll(dayList, ",", "-")))
	raw, _ := json.MarshalIndent(out, "", "  ")
	if err := os.WriteFile(name, raw, 0o644); err != nil {
		return err
	}
	fmt.Printf("\n%d of %d days accepted, %d tokens against the daily budget; %s\n", accepted, len(days), spent, name)
	return nil
}

// weekDocs is the week's stored plan (any source) and log; a missing one is
// empty, and the log is nil.
func weekDocs(ctx context.Context, db *store.DB, week int) (model.Plan, *model.Log, error) {
	var plan model.Plan
	raw, _, err := db.WeekDoc(ctx, week, "plan")
	if err == nil {
		err = json.Unmarshal(raw, &plan)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return plan, nil, fmt.Errorf("week %d plan: %w", week, err)
	}
	var log model.Log
	raw, _, err = db.WeekDoc(ctx, week, "log")
	if errors.Is(err, store.ErrNotFound) {
		return plan, nil, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &log)
	}
	if err != nil {
		return plan, nil, fmt.Errorf("week %d log: %w", week, err)
	}
	return plan, &log, nil
}
