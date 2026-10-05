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
		dry    = flag.Bool("dry", false, "print the system prompt and day context with token counts; call nothing")
	)
	flag.Parse()
	if err := run(*week, *days, *rules, *effort, *maxOut, *turns, *budget, *prior, *dry); err != nil {
		fmt.Fprintln(os.Stderr, "agent:", err)
		os.Exit(1)
	}
}

func run(week int, dayList, rulesPath, effort string, maxOut, turns, budget int, prior string, dry bool) error {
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
