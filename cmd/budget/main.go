// Command budget assembles agent 1's request from the store and asserts the
// token ledger against it, block by block.
//
//	go run ./cmd/budget                 assemble week N+1's pair requests, print, assert
//	go run ./cmd/budget -unit week      the whole-week request pairs replaced on 2026-09-15
//	go run ./cmd/budget -week 7         a specific week
//	go run ./cmd/budget -out p.txt      write the assembled prompt out
//	go run ./cmd/budget -meter          confirm the local count against Groq
//	go run ./cmd/budget -reserve        measure what agent 1 actually spends thinking
//
// This is the Phase 3 deliverable and it is deliberately a command rather than
// a test. The number it prints has to be reproducible by running one thing:
// four documents carried "62 of 74 logged rows" for a month because it was a
// sentence somebody remembered rather than a command anybody ran.
//
// Exit code 1 when a block is over its ceiling. That is the point — this is
// meant to be runnable from a hook or a pre-commit the day the prompt starts
// growing without anyone watching.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/groq"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/tokens"
)

const personID = "default"

// tpmLimit is the free tier's per-minute token budget. Admission is checked
// on prompt + max_completion_tokens against this, before the model runs.
const tpmLimit = 8000

func main() {
	var (
		rules   = flag.String("rules", "RULES_OF_CREATION.md", "the rules document sent as the `rules` block")
		week    = flag.Int("week", 0, "week to assemble; default is one past the last stored plan")
		out     = flag.String("out", "", "write the assembled prompt to this file")
		meter   = flag.Bool("meter", false, "send calibration probes to Groq and confirm the local token count")
		cap     = flag.Int("cap", prompt.HistoryCap, "weeks of each movement in the history block")
		effort  = flag.String("effort", "low,medium", "reasoning efforts to measure, comma separated")
		reserve = flag.Bool("reserve", false, "send the real agent 1 prompt and measure what reasoning costs")
		compl   = flag.Int("completion", 0, "max_completion_tokens for -reserve; 0 means everything the TPM gate leaves")
		unit    = flag.String("unit", "pair", "pair: one request per day type, the unit since 2026-09-15; week: all six days in one")
	)
	flag.Parse()

	prompt.HistoryCap = *cap
	if err := run(*rules, *week, *out, *unit, *meter, *reserve, *effort, *compl); err != nil {
		fmt.Fprintln(os.Stderr, "budget:", err)
		os.Exit(1)
	}
}

func run(rulesPath string, week int, out, unit string, meter, reserve bool, effort string, compl int) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`",
			config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	db := store.New(conn)

	// The one input that is still a file, and it is named here rather than
	// hidden in the builder. Phase 4 changed WHICH file: RULES_OF_CREATION.md
	// is written for this reader, and SKILL.md keeps running unedited as the
	// skill Claude uses with a filesystem. It stops being a file when the
	// `rules` table is filled. -rules still points anywhere, which is how the
	// two are measured against each other.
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
		if week == 0 {
			return fmt.Errorf("no plans in the store — run `go run ./cmd/dbseed`")
		}
	}

	notesRules, err := os.ReadFile(prompt.NotesRulesPath)
	if err != nil {
		return err
	}
	src := prompt.Source{Rules: rules, NotesRules: notesRules, DB: db}
	c, err := src.Load(ctx, personID, week)
	if err != nil {
		return err
	}

	// A week is generated as one request per day type since 2026-09-15. The
	// whole week in one request finished 0 of 3 real calls: reasoning took what
	// the gate left and no answer came back. -unit week shows that request.
	type named struct {
		label string
		req   prompt.Request
		err   error
	}
	var reqs []named
	switch unit {
	case "pair":
		for _, days := range c.Pairs() {
			// Measured with the other days decided, which is how the last
			// pair of a real week is asked. See prompt.Context.WorstCase.
			r, e := c.Pair(days, c.WorstCase(days))
			reqs = append(reqs, named{fmt.Sprintf("days %v (others decided)", days), r, e})
		}
	case "week":
		r, e := c.Whole()
		reqs = append(reqs, named{"whole week", r, e})
	default:
		return fmt.Errorf("-unit is pair or week, not %q", unit)
	}
	if len(reqs) == 0 {
		return fmt.Errorf("the schedule has no training days")
	}

	fmt.Printf("agent 1, week %d, %s requests, history capped at %d weeks per movement\n", week, unit, prompt.HistoryCap)
	fmt.Printf("rules from %s\n", rulesPath)
	var budgetErr error
	var text strings.Builder
	for _, n := range reqs {
		fmt.Printf("\n%s\n", n.label)
		fmt.Print(n.req.Report())
		left := tpmLimit - n.req.Tokens() - tokens.AdmissionOverhead
		fmt.Printf("admission = %d content + %d overhead + %d reserve = %d, against %d TPM; the gate leaves %d for the whole completion\n",
			n.req.Tokens(), tokens.AdmissionOverhead, prompt.Agent1Reserve, n.req.Admission(prompt.Agent1Reserve), tpmLimit, left)
		if n.err != nil && budgetErr == nil {
			budgetErr = fmt.Errorf("%s: %w", n.label, n.err)
		}
		fmt.Fprintf(&text, "===== %s =====\n%s\n", n.label, n.req.Text())
	}
	req := reqs[0].req

	// Agent 2 is measured on the latest real week as its decided week: every
	// slot of it, with its own facts. A generated week has the same shape.
	notesReq, _, notesErr := c.Notes(c.WorstCase(nil))
	fmt.Printf("\nagent 2, notes for a whole decided week (the latest real plan stands in for it)\n")
	fmt.Print(notesReq.Report())
	fmt.Printf("admission = %d content + %d overhead; the gate leaves %d for reasoning and the notes\n",
		notesReq.Tokens(), tokens.AdmissionOverhead, tpmLimit-notesReq.Tokens()-tokens.AdmissionOverhead)
	if notesErr != nil && budgetErr == nil {
		budgetErr = fmt.Errorf("agent 2: %w", notesErr)
	}
	fmt.Fprintf(&text, "===== agent 2 =====\n%s\n", notesReq.Text())

	if out != "" {
		if err := os.WriteFile(out, []byte(text.String()), 0o644); err != nil {
			return err
		}
		fmt.Printf("prompts written to %s\n", out)
	}

	if meter {
		if err := runMeter(ctx, req); err != nil {
			return err
		}
	}
	if reserve {
		if err := runReserve(ctx, req, strings.Split(effort, ","), compl); err != nil {
			return err
		}
	}

	return budgetErr
}

// runMeter is the calibration that retires bytes/4. It sends three payloads of
// wildly different size and prints local count against Groq's prompt_tokens.
// If the delta is not constant, internal/tokens is wrong and every number in
// the ledger is an estimate again.
func runMeter(ctx context.Context, req prompt.Request) error {
	c, err := client()
	if err != nil {
		return err
	}
	fmt.Println("\n--- meter: local o200k_base against groq prompt_tokens ---")
	fmt.Printf("%-12s %10s %14s %8s\n", "payload", "local", "groq_prompt", "delta")

	cases := []struct{ name, text string }{
		{"empty", ""},
		{"one-word", "hi"},
		{"rules", req.Blocks[0].Text},
		{"whole", req.Text()},
	}
	var deltas []int
	spent := 0
	for _, cs := range cases {
		local := tokens.Count(cs.text)
		// Pace BEFORE sending, not after: admission is checked on what this
		// request asks for against what the minute has left, so the decision
		// has to be made with the next payload's size in hand.
		if cost := local + tokens.AdmissionOverhead + 1; spent+cost > tpmLimit {
			fmt.Printf("  (pausing 62s — %s needs %d and the minute has %d left)\n",
				cs.name, cost, tpmLimit-spent)
			time.Sleep(62 * time.Second)
			spent = 0
		}
		cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
		comp, _, err := c.Complete(cctx, groq.Chat{
			Messages:  []groq.Message{{Role: "user", Content: cs.text}},
			MaxTokens: 1,
		})
		cancel()
		if err != nil {
			return fmt.Errorf("meter %s: %w", cs.name, err)
		}
		d := comp.Usage.PromptTokens - local
		deltas = append(deltas, d)
		fmt.Printf("%-12s %10d %14d %+8d\n", cs.name, local, comp.Usage.PromptTokens, d)
		// TPM is per minute and these four payloads sum to more than one
		// minute's budget. Pace on size rather than sleeping a flat amount:
		// the two tiny probes cost nothing and should not wait.
		spent += local + tokens.AdmissionOverhead + 1
	}
	for _, d := range deltas {
		if d != tokens.ChatOverhead {
			return fmt.Errorf("meter: chat overhead is not constant at %d (saw %v). "+
				"internal/tokens.ChatOverhead is wrong and every admission number is off",
				tokens.ChatOverhead, deltas)
		}
	}
	fmt.Printf("delta constant at %d — the local count is exact\n", tokens.ChatOverhead)
	return nil
}

// runReserve answers the thing owed since 2026-09-06: Phase 0 measured ~100
// completion tokens at medium effort, but off a 140-token toy prompt, and §5
// budgets 2,000. Reasoning scales with task difficulty, so the only honest
// measurement is one taken at agent 1's real prompt size.
//
// It asks for the whole week and lets the model finish. finish_reason is the
// thing to read: `length` means max_completion_tokens was the ceiling and the
// number is a floor, not a measurement.
func runReserve(ctx context.Context, req prompt.Request, efforts []string, compl int) error {
	c, err := client()
	if err != nil {
		return err
	}
	fmt.Println("\n--- reserve: what agent 1 spends thinking, at its real prompt size ---")

	// Admission is prompt + max_completion_tokens, checked against 8,000 TPM
	// BEFORE the model runs, so the reserve we can ASK for is capped by what
	// the prompt already costs. Today the prompt is large enough that asking
	// for the full budgeted reserve is a guaranteed 413, and a 413 measures
	// nothing. Ask for everything that is left instead, and say so: if the
	// model finishes inside it the number is a measurement, and if it stops on
	// `length` the number is a floor.
	// The budgeted reserve is the DEFAULT, not the cap: measured 2026-09-07,
	// both low and medium spend the whole 2,000 and stop on `length`, so the
	// only way to turn a floor into a measurement is to ask for more than the
	// budget and see where it actually stops. -completion does that, and the
	// TPM gate is still the hard limit.
	headroom := tpmLimit - req.Tokens() - tokens.AdmissionOverhead
	maxCompletion := compl
	if maxCompletion == 0 {
		maxCompletion = prompt.Agent1Reserve
	}
	if maxCompletion > headroom {
		maxCompletion = headroom
	}
	if maxCompletion < 1 {
		return fmt.Errorf("the prompt alone is %d tokens, over the %d TPM gate: "+
			"no completion can be asked for, so the reserve cannot be measured at this prompt size",
			req.Tokens()+tokens.AdmissionOverhead, tpmLimit)
	}
	fmt.Printf("prompt %d + %d admission overhead, so max_completion_tokens = %d (budgeted reserve is %d)\n",
		req.Tokens(), tokens.AdmissionOverhead, maxCompletion, prompt.Agent1Reserve)

	for _, effort := range efforts {
		cctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		comp, limits, err := c.Complete(cctx, groq.Chat{
			Messages:        []groq.Message{{Role: "user", Content: req.Text()}},
			MaxTokens:       maxCompletion,
			ReasoningEffort: effort,
			// No response_format, deliberately. This call measures REASONING,
			// and a format directive is prompt tokens on top of it: measured
			// 2026-09-07, `json_object` costs exactly 27 prompt tokens (content
			// 6,437 + 71 overhead reported back as 6,535). Agent 1 will use
			// strict `json_schema`, which costs the schema itself and has to be
			// measured when the schema exists at Phase 5. Mixing the two into
			// one number is how the ledger got wrong the first time.
		})
		cancel()
		if err != nil {
			return fmt.Errorf("reserve %s: %w", effort, err)
		}
		reasoning := tokens.Count(comp.Reasoning)
		content := tokens.Count(comp.Content)
		fmt.Printf("effort=%-6s prompt=%d completion=%d (reasoning ~%d, content ~%d) finish=%s\n",
			effort, comp.Usage.PromptTokens, comp.Usage.CompletionTokens, reasoning, content, comp.FinishReason)
		if comp.FinishReason == "length" {
			fmt.Printf("  ** finish_reason=length: %d is a FLOOR, not a measurement **\n", comp.Usage.CompletionTokens)
		}
		fmt.Printf("  tokens remaining this minute: %s of %s\n", limits.RemainingTokens, limits.LimitTokens)

		// Whatever else this call is, it is the first time the model has been
		// handed the real context. Keep it.
		if err := save(effort, comp); err != nil {
			return err
		}
		time.Sleep(65 * time.Second) // 8,000 TPM; two of these cannot share a minute
	}
	return nil
}

func save(effort string, comp groq.Completion) error {
	if err := os.MkdirAll("runs", 0o755); err != nil {
		return err
	}
	name := fmt.Sprintf("runs/%s-agent1-reserve-%s.json", time.Now().Format("20060102-150405"), effort)
	b, err := json.MarshalIndent(comp, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(name, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("  saved %s\n", name)
	return nil
}

func client() (*groq.Client, error) {
	key, err := config.APIKey()
	if err != nil {
		return nil, err
	}
	return groq.New(key), nil
}
