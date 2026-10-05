// Command budget asserts that every day's first request fits Groq's gate.
//
//	go run ./cmd/budget              the week after the last stored plan
//	go run ./cmd/budget -week 5
//
// It prints what internal/budget measures for every day and exits 1 if any
// day leaves less than -reserve for the reply. It spends nothing. The image
// carries it as /app/budget, so a deploy runs it against the database it is
// about to serve before it rolls.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/budget"
	"workouter-api/internal/config"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/store"
)

func main() {
	week := flag.Int("week", 0, "week to measure; 0 is one past the last stored plan")
	rulesPath := flag.String("rules", "RULES_OF_CREATION.md", "the rules document")
	reserve := flag.Int("reserve", budget.Reserve, "tokens the reply needs, reasoning included")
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
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return false, err
	}
	r, err := budget.Check(ctx, dayctx.Source{Rules: rules, DB: store.New(conn)}, "default", week, reserve)
	if err != nil {
		return false, err
	}
	fmt.Print(r)
	return r.OK(), nil
}
