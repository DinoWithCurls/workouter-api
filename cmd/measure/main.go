// Command measure assembles a generation request from the real weeks on disk
// and reports what it would cost, block by block.
//
// It sends nothing. There is no key, no network and no server here on purpose:
// the question this answers — can a request carrying the rules, the person, the
// library and every logged week fit inside a free-tier request at all — is the
// one that can sink the whole design, and it is answerable offline.
//
//	go run ./cmd/measure                  # trimmed request for the next week
//	go run ./cmd/measure -raw             # what it costs untrimmed, for comparison
//	go run ./cmd/measure -week 4 -out p.txt
package main

import (
	"flag"
	"fmt"
	"os"

	"workouter-api/internal/digest"
	"workouter-api/internal/load"
	"workouter-api/internal/prompt"
	"workouter-api/internal/tokens"
)

func main() {
	root := flag.String("root", "..", "the workout folder holding skill-v2 and 'plans and logs'")
	week := flag.Int("week", 0, "week to generate; default is one past the last plan on disk")
	raw := flag.Bool("raw", false, "send the full movement library instead of the projection")
	out := flag.String("out", "", "write the assembled prompt to this file")
	flag.Parse()

	if err := run(*root, *week, *raw, *out); err != nil {
		fmt.Fprintln(os.Stderr, "measure:", err)
		os.Exit(1)
	}
}

func run(root string, week int, raw bool, out string) error {
	p := load.Paths{Root: root}

	lib, err := load.Library(p)
	if err != nil {
		return err
	}
	gym, err := load.GymProfile(p)
	if err != nil {
		return err
	}
	rules, err := load.SkillRules(p)
	if err != nil {
		return err
	}
	person, err := load.UserProfile(p)
	if err != nil {
		return err
	}
	plans, logs, err := load.Weeks(p)
	if err != nil {
		return err
	}

	weeks := load.SortedWeeks(plans)
	if len(weeks) == 0 {
		return fmt.Errorf("no plans found under %s", p.Root)
	}
	last := weeks[len(weeks)-1]
	if week == 0 {
		week = last + 1
	}

	ms := digest.Build(plans, logs, week-1)
	req := prompt.Build(rules, person, lib, gym, ms, week, !raw)

	mode := "trimmed"
	if raw {
		mode = "raw"
	}
	fmt.Printf("week %d, %s, history through week %d (%d weeks planned, %d logged)\n\n",
		week, mode, week-1, len(plans), len(logs))

	fmt.Printf("%-10s %10s %10s\n", "block", "bytes", "tokens")
	for _, b := range req.Blocks {
		fmt.Printf("%-10s %10d %10d\n", b.Name, b.Bytes(), b.Tokens())
	}
	fmt.Printf("%-10s %10d %10d\n", "TOTAL", len(req.Text()), req.Tokens())

	fmt.Printf("\n%d movements in the history, %d in the library\n", len(ms), len(lib.Patterns))
	fmt.Println("Tokens are exact (o200k_base, calibrated against Groq 2026-09-07).")
	fmt.Printf("A request admits at tokens + %d overhead + max_completion_tokens (the\n", tokens.AdmissionOverhead)
	fmt.Printf("gate counts %d; %d is what comes back as prompt_tokens).\n", tokens.AdmissionOverhead, tokens.ChatOverhead)
	fmt.Println("This command reads FILES. `go run ./cmd/budget` reads the store and")
	fmt.Println("asserts the budget; that is the one that decides whether a week can run.")

	if out != "" {
		if err := os.WriteFile(out, []byte(req.Text()), 0o644); err != nil {
			return err
		}
		fmt.Printf("\nprompt written to %s\n", out)
	}
	return nil
}
