package main

import (
	"encoding/json"
	"fmt"
	"os"

	"workouter-api/internal/agent"
	"workouter-api/internal/eval"
	"workouter-api/internal/workout"
)

// loadSample reads an agent run, a plan file, or a bare array of days as the
// sample to score for a week. A run that says it was made for another week, or
// against another database, is refused: scored here it would be judged by facts
// it never saw.
func loadSample(path string, week int, database string) (eval.Sample, error) {
	run, err := agent.ReadRun(path)
	if err == nil {
		if err := belongs(run.Meta, week, database); err != nil {
			return eval.Sample{}, fmt.Errorf("%s: %w", path, err)
		}
		return runSample(path, run), nil
	}
	if !agent.IsNotARun(err) {
		return eval.Sample{}, err
	}
	days, err := planDays(path)
	if err != nil {
		return eval.Sample{}, err
	}
	return eval.Sample{Label: path, Days: days, Provenance: "a plan, not a run"}, nil
}

// runSample is a run as a sample: the days the gate accepted, and what it cost
// to get them, refused days included.
func runSample(label string, run agent.Run) eval.Sample {
	var days []workout.PlanDay
	for _, d := range run.Accepted() {
		days = append(days, d.Day)
	}
	return eval.Sample{Label: label, Days: days, Tokens: run.Tokens(), Turns: run.Turns(), Attempted: len(run.Days),
		Provenance: provenance(run.Meta)}
}

// belongs says whether a run's recorded week and database are the ones being
// scored. A field an old file never recorded is not held against it.
func belongs(m agent.Meta, week int, database string) error {
	switch {
	case m.Week != 0 && m.Week != week:
		return fmt.Errorf("planned week %d, and this scores week %d", m.Week, week)
	case m.Database != "" && m.Database != database:
		return fmt.Errorf("ran against database %q, and this scores against %q", m.Database, database)
	}
	return nil
}

// provenance is a run's origin in a few words.
func provenance(m agent.Meta) string {
	if m.Tool == "" {
		return "no provenance (an old file)"
	}
	commit := m.Commit
	switch {
	case commit == "":
		commit = "no commit"
	case len(commit) > 7:
		commit = commit[:7]
	}
	if m.Dirty {
		commit += "+uncommitted"
	}
	prompt := fmt.Sprintf("rules %.8s", m.RulesSHA256)
	if id := m.PromptID(); id != "" {
		prompt = fmt.Sprintf("prompt %s %s", m.PromptVersion(), id)
		if m.RulesDirty {
			prompt += "+rules-uncommitted"
		}
	}
	return fmt.Sprintf("%s, %s, %s, %s", m.Tool, commit, prompt, m.Database)
}

func planDays(path string) ([]workout.PlanDay, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p workout.Plan
	if err := json.Unmarshal(b, &p); err == nil && len(p.Days) > 0 {
		return p.Days, nil
	}
	var days []workout.PlanDay
	if err := json.Unmarshal(b, &days); err == nil && len(days) > 0 {
		return days, nil
	}
	return nil, fmt.Errorf("%s: neither a run, a plan nor a list of days", path)
}
