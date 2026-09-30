// Command budget asserts that every day's first request fits Groq's gate.
//
//	go run ./cmd/budget              the week after the last stored plan
//	go run ./cmd/budget -week 5
//
// The free tier admits a request when its prompt plus max_completion_tokens is
// under 8,000 tokens a minute, and refuses it before the model runs. A clean
// day is one turn: the rules, the tool definitions and the day's facts, plus
// room for the reply. This prints that for every day, measured with every
// other day of the week already decided (the latest stored plan's days stand
// in for them), which is the largest a day's facts get. Exit 1 if any day
// leaves less than -reserve for the reply. It spends nothing.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/agent"
	"workouter-api/internal/config"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/tokens"
)

// rulesCeiling is what RULES_OF_CREATION.md may cost: it is re-sent on every
// turn of every day, so it grows only with a ruling that earns it. 1600 -> 1720
// on 2026-09-30 for rep ranges by role (his ruling), the same day the day facts
// shrank by ~800.
const rulesCeiling = 1720

func main() {
	week := flag.Int("week", 0, "week to measure; 0 is one past the last stored plan")
	rulesPath := flag.String("rules", "RULES_OF_CREATION.md", "the rules document")
	// The largest reply measured on 2026-09-29, over twenty-odd turns, was
	// 1,152 tokens, reasoning included; 1,800 is that and a margin. Below the
	// agent's own floor of 800 a turn is not sent at all.
	reserve := flag.Int("reserve", 1800, "tokens the reply needs, reasoning included")
	flag.Parse()
	ok, err := run(*week, *rulesPath, *reserve)
	if err != nil {
		fmt.Fprintln(os.Stderr, "budget:", err)
		os.Exit(1)
	}
	if !ok {
		os.Exit(1)
	}
}

func run(week int, rulesPath string, reserve int) (bool, error) {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return false, err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return false, fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`", config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	db := store.New(conn)
	plans, _, err := db.Weeks(ctx)
	if err != nil {
		return false, err
	}
	latest := 0
	for w := range plans {
		if w > latest && (week == 0 || w < week) {
			latest = w
		}
	}
	if week == 0 {
		week = latest + 1
	}
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return false, err
	}
	c, err := prompt.Source{Rules: rules, DB: db}.Load(ctx, "default", week)
	if err != nil {
		return false, err
	}

	ok := true
	rt := tokens.Count(c.Rules())
	fmt.Printf("week %d; rules %d tokens (ceiling %d); reply reserve %d; gate 8000\n", week, rt, rulesCeiling, reserve)
	if rt > rulesCeiling {
		fmt.Printf("  RULES OVER by %d\n", rt-rulesCeiling)
		ok = false
	}
	fmt.Printf("%-5s %-6s %6s %6s  %s\n", "day", "type", "sent", "left", "")
	for _, d := range c.Days() {
		var others []model.PlanDay
		for _, pd := range plans[latest].Days {
			if pd.DayNumber != d {
				others = append(others, pd)
			}
		}
		sent, left, err := agent.FirstTurn(c, d, others)
		if err != nil {
			return false, err
		}
		verdict := "ok"
		if left < reserve {
			verdict, ok = fmt.Sprintf("** OVER: %d short of the reserve **", reserve-left), false
		}
		fmt.Printf("%-5d %-6s %6d %6d  %s\n", d, c.Label(d), sent, left, verdict)
	}
	return ok, nil
}
