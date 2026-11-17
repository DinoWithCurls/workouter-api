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

	"workouter-api/internal/budget"
	"workouter-api/internal/config"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/store"
)

func main() {
	week := flag.Int("week", 0, "week to measure; 0 is one past the last stored plan")
	rulesPath := flag.String("rules", "RULES_OF_CREATION.md", "the rules document (under -prompt v2 the default is RULES_V2.md)")
	promptFlag := flag.String("prompt", "v1", "how the day is shown: v1 or v2")
	reserve := flag.Int("reserve", budget.Reserve, "tokens the reply needs, reasoning included")
	flag.Parse()
	prompt, err := dayctx.PromptVersion(*promptFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "budget:", err)
		os.Exit(2)
	}
	if prompt == dayctx.PromptV2 {
		given := false
		flag.Visit(func(f *flag.Flag) { given = given || f.Name == "rules" })
		if !given {
			*rulesPath = "RULES_V2.md"
		}
	}
	ok, err := run(*week, *rulesPath, prompt, *reserve)
	if err != nil {
		fmt.Fprintln(os.Stderr, "budget:", err)
		os.Exit(1)
	}
	if !ok {
		os.Exit(1)
	}
}

func run(week int, rulesPath, prompt string, reserve int) (bool, error) {
	ctx := context.Background()
	conn, err := config.Connect(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close(ctx)
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return false, err
	}
	r, err := budget.Check(ctx, dayctx.Source{Rules: rules, DB: store.New(conn), Prompt: prompt}, "default", week, reserve)
	if err != nil {
		return false, err
	}
	fmt.Print(r)
	return r.OK(), nil
}
