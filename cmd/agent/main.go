// Command agent runs the planning agent on days of one week: one conversation
// per day, tools over the store, the validator as the gate on submit.
//
//	go run ./cmd/agent -week 5 -days 1 -dry   # what would be sent, and its tokens; spends nothing
//	go run ./cmd/agent -week 5 -days 1        # spends Groq tokens
//	go run ./cmd/agent -week 5 -days 1,4      # day 4 sees day 1 once it is accepted
//	go run ./cmd/agent -week 5 -days 1 -gate day.json  # a day planned elsewhere, through the gate; spends nothing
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
		rules  = flag.String("rules", "RULES_OF_CREATION.md", "the rules document, sent whole as the system prompt (under -prompt v2 the default is RULES_V2.md)")
		prompt = flag.String("prompt", "v1", "how the day is shown: v1, or v2 (numbered rules, a static block, one line per movement)")
		check  = flag.Bool("check", false, "with -dry -prompt v2: assert that nothing the facts hold is missing from each day, and print nothing dropped or each miss")
		effort = flag.String("effort", "low", "reasoning_effort")
		maxOut = flag.Int("max-out", 2500, "max_completion_tokens per turn; reasoning spends from it first")
		turns  = flag.Int("turns", 6, "turns per day before giving up")
		budget = flag.Int("cap", 12000, "most this run may spend, in tokens; a turn that could pass it is not sent")
		prior  = flag.String("decided", "", "a runs/*-agent-*.json whose accepted days count as already decided")
		sofar  = flag.Bool("sofar", false, "the week's other days as the server reads them: the stored plan, or the log where a day was trained")
		phase  = flag.String("phase", "", "the kind of week: build, or ease for a lighter one; empty is the week's own, else build")
		dry    = flag.Bool("dry", false, "print the system prompt and day context with token counts; call nothing")
		gate   = flag.String("gate", "", "a file of submit_day arguments, {\"exercises\":[...]}, for the one day in -days: print the text the model would be told, then GATE accepted, GATE refused or GATE warned, then each finding; no model, no key, nothing written. Exit 0 only when accepted; 1 when refused or when the loop would send its warning round back (GATE warned)")
		pfile  = flag.String("profile", "", "a profile file read in place of the stored one, to try a change to it before it is stored; nothing is written")
		warned = flag.Bool("warned", false, "with -gate: the day's warning round was already used, so warnings pass silently as the loop does after it")
	)
	flag.Parse()
	if *phase != "" && *phase != "build" && *phase != "ease" {
		fmt.Fprintf(os.Stderr, "agent: -phase %q: build or ease\n", *phase)
		os.Exit(2)
	}
	pv, err := dayctx.PromptVersion(*prompt)
	if err != nil {
		fmt.Fprintln(os.Stderr, "agent:", err)
		os.Exit(2)
	}
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if pv == dayctx.PromptV2 && !given["rules"] {
		*rules = "RULES_V2.md"
	}
	if *check && (!*dry || pv != dayctx.PromptV2) {
		fmt.Fprintln(os.Stderr, "agent: -check needs -dry and -prompt v2")
		os.Exit(2)
	}
	if *warned && *gate == "" {
		fmt.Fprintln(os.Stderr, "agent: -warned needs -gate")
		os.Exit(2)
	}
	if err := run(*week, *days, *rules, pv, *effort, *maxOut, *turns, *budget, *prior, *phase, *gate, *pfile, *sofar, *dry, *check, *warned); err != nil {
		// A day held at the gate has said so in its output.
		if !errors.Is(err, errHeld) {
			fmt.Fprintln(os.Stderr, "agent:", err)
		}
		os.Exit(1)
	}
}

// errHeld is a day the gate did not pass as it is: refused, or sent back for
// its warnings.
var errHeld = errors.New("day held at the gate")

func parseDays(list string) ([]int, error) {
	var days []int
	for _, s := range strings.Split(list, ",") {
		d, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("-days: %w", err)
		}
		days = append(days, d)
	}
	return days, nil
}

// readProfile is the file -profile names, or nil where none is given and the
// stored profile is used.
func readProfile(path string) ([]byte, error) {
	if path == "" {
		return nil, nil
	}
	return os.ReadFile(path)
}

// checkGate is what -gate cannot be combined with: it is one day, and it
// calls nothing.
func checkGate(gate string, days []int, dry bool) error {
	if gate == "" {
		return nil
	}
	if dry {
		return fmt.Errorf("-gate and -dry cannot be used together: -gate calls no model already")
	}
	if len(days) != 1 {
		return fmt.Errorf("-gate takes exactly one day in -days, got %d", len(days))
	}
	return nil
}

func run(week int, dayList, rulesPath, prompt, effort string, maxOut, turns, budget int, prior, phase, gate, profile string, sofar, dry, check, warned bool) error {
	if sofar && prior != "" {
		return fmt.Errorf("-sofar and -decided both say what is decided: use one")
	}
	if week <= 0 {
		return fmt.Errorf("-week is required")
	}
	days, err := parseDays(dayList)
	if err != nil {
		return err
	}
	if err := checkGate(gate, days, dry); err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := config.Connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	rules, err := os.ReadFile(rulesPath)
	if err != nil {
		return err
	}
	given, err := readProfile(profile)
	if err != nil {
		return err
	}
	c, err := dayctx.Source{Rules: rules, DB: store.New(conn), Profile: given, Prompt: prompt}.Load(ctx, personID, week)
	if err != nil {
		return err
	}
	c.SetPhase(phase)

	a := &agent.Agent{
		Week: c, Facts: c.Facts(), Effort: effort, MaxOut: maxOut, MaxTurns: turns, Cap: budget,
		Log: func(s string) { fmt.Println(s) },
	}
	// In gate mode stdout opens with the gate's text, so the notes go to stderr.
	notes := os.Stdout
	if gate != "" {
		notes = os.Stderr
	}
	if !dry && gate == "" {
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
		earlier, err := agent.ReadRun(prior)
		if err != nil {
			return err
		}
		for _, d := range earlier.Accepted() {
			decided = append(decided, d.Day)
		}
		fmt.Fprintf(notes, "%d days already decided, from %s\n", len(decided), prior)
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
		fmt.Fprintf(notes, "%d days so far (%d trained)\n", len(decided), trained)
	}
	if gate != "" {
		raw, err := os.ReadFile(gate)
		if err != nil {
			return err
		}
		return gateDay(a, days[0], decided, string(raw), !warned)
	}
	if dry {
		id := agent.PromptSHA256(prompt, rules)[:8]
		if prompt == dayctx.PromptV2 {
			r := tokens.Count(c.Rules())
			s := tokens.Count(c.StaticBlock())
			fmt.Printf("system prompt: %d tokens (rules %d, static %d), prompt %s %s\n", tokens.Count(c.System()), r, s, prompt, id)
			if check {
				return checkWeek(c, days, decided)
			}
		} else {
			fmt.Printf("system prompt (rules): %d tokens, prompt %s %s\n", tokens.Count(c.Rules()), prompt, id)
		}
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
	meta := agent.NewMeta("agent", rules, rulesPath, prompt, config.DatabaseName(url))
	meta.Week, meta.Days, meta.Phase, meta.Effort = week, days, c.Phase(), effort
	meta.Cap, meta.MaxOut, meta.MaxTurns = budget, maxOut, turns
	name := filepath.Join("runs", fmt.Sprintf("%s-agent-w%d-d%s.json", stamp, week, strings.ReplaceAll(dayList, ",", "-")))
	if err := agent.WriteRun(name, agent.Run{Meta: meta, Days: out}); err != nil {
		return err
	}
	fmt.Printf("\n%d of %d days accepted, %d tokens against the daily budget; %s\n", accepted, len(days), spent, name)
	return nil
}

// gateDay puts one day through the gate and prints what the model would be
// told, then the verdict and the findings.
func gateDay(a *agent.Agent, day int, decided []model.PlanDay, raw string, warn bool) error {
	result, accepted, _, findings := a.Gate(day, decided, raw, warn)
	fmt.Print(result)
	if !strings.HasSuffix(result, "\n") {
		fmt.Println()
	}
	verdict := "warned"
	switch {
	case accepted:
		verdict = "accepted"
	case agent.Refused(result):
		verdict = "refused"
	}
	fmt.Println("GATE", verdict)
	for _, f := range findings {
		fmt.Printf("%s %s %s: %s\n", f.Severity, f.Check, f.Where, f.Message)
	}
	if !accepted {
		return errHeld
	}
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

// checkWeek is -check: for each day, the nothing-dropped assertions on the
// store's own data, and a warning for any "rule N" in the person block, which
// is his data and is not edited here.
func checkWeek(c *dayctx.Context, days []int, decided []model.PlanDay) error {
	misses := 0
	for _, d := range days {
		for _, m := range c.CheckV2(d, decided) {
			fmt.Printf("day %d: %s\n", d, m)
			misses++
		}
	}
	for _, w := range c.RuleTextWarnings() {
		fmt.Println("warning:", w)
	}
	if misses > 0 {
		return fmt.Errorf("week %d: %d facts dropped", c.Target(), misses)
	}
	fmt.Printf("week %d: nothing dropped (%d days)\n", c.Target(), len(days))
	return nil
}
