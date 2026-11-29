package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"workouter-api/internal/agent"
	"workouter-api/internal/groq"
	"workouter-api/internal/workout"
)

func writeRun(t *testing.T, meta agent.Meta) string {
	t.Helper()
	turn := func(n int) agent.Turn { return agent.Turn{Usage: groq.Usage{TotalTokens: n}} }
	run := agent.Run{Meta: meta, Days: []agent.Day{
		{Day: workout.PlanDay{DayNumber: 1}, Accepted: true, Turns: []agent.Turn{turn(5000), turn(700)}},
		{Day: workout.PlanDay{DayNumber: 2}, Turns: []agent.Turn{turn(6000)}},
	}}
	path := filepath.Join(t.TempDir(), "run.json")
	if err := agent.WriteRun(path, run); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestARunIsScoredWithTheTokensOfEveryTurnAndDayAcceptedAndAttempted(t *testing.T) {
	path := writeRun(t, agent.Meta{Tool: "agent", Commit: "0123456789abcdef", Week: 5, Database: "workouter", RulesSHA256: "ffeeddccbbaa"})
	sm, err := loadSample(path, 5, "workouter")
	if err != nil {
		t.Fatal(err)
	}
	if sm.Tokens != 11700 || sm.Turns != 3 || len(sm.Days) != 1 || sm.Attempted != 2 {
		t.Errorf("got %d tokens, %d turns, %d days accepted of %d, want 11700, 3, 1 of 2", sm.Tokens, sm.Turns, len(sm.Days), sm.Attempted)
	}
	if want := "agent, 0123456, rules ffeeddcc, workouter"; sm.Provenance != want {
		t.Errorf("provenance %q, want %q", sm.Provenance, want)
	}
}

func TestProvenanceNamesThePromptAndFlagsUncommittedRules(t *testing.T) {
	base := agent.Meta{Tool: "agent", Commit: "0123456789abcdef", Database: "workouter", Prompt: "v2", RulesSHA256: "ffeeddccbbaa",
		PromptSHA256: "3fa2c1d0aabbccdd"}
	dirty := base
	dirty.RulesDirty = true
	for name, c := range map[string]struct {
		meta agent.Meta
		want string
	}{
		"a new file":           {base, "agent, 0123456, prompt v2 3fa2c1d0, workouter"},
		"uncommitted rules":    {dirty, "agent, 0123456, prompt v2 3fa2c1d0+rules-uncommitted, workouter"},
		"a v1 file with no id": {agent.Meta{Tool: "agent", Commit: "0123456789abcdef", Database: "workouter", RulesSHA256: "ffeeddccbbaa", RulesDirty: true}, "agent, 0123456, rules ffeeddcc, workouter"},
	} {
		if got := provenance(c.meta); got != c.want {
			t.Errorf("%s: provenance %q, want %q", name, got, c.want)
		}
	}
}

func TestARunForAnotherWeekOrDatabaseIsRefusedNamingBoth(t *testing.T) {
	for _, c := range []struct {
		name string
		meta agent.Meta
		want []string
	}{
		{"another week", agent.Meta{Tool: "agent", Week: 7, Database: "workouter"}, []string{"week 7", "week 5"}},
		{"another database", agent.Meta{Tool: "agent", Week: 5, Database: "workouter_first"}, []string{`"workouter_first"`, `"workouter"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := loadSample(writeRun(t, c.meta), 5, "workouter")
			if err == nil {
				t.Fatal("scored a run that belongs elsewhere, want a refusal")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("refusal %q does not name %s", err, w)
				}
			}
		})
	}
}

func TestAnOldRunWithNoProvenanceIsScoredAndSaysSo(t *testing.T) {
	// An old file has no Meta, so its week and database cannot be checked.
	old := filepath.Join(t.TempDir(), "old.json")
	if err := os.WriteFile(old, []byte(`[{"Day":{"dayNumber":1},"Accepted":true,"Turns":[{"N":1,"Usage":{"total_tokens":123}}]}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	sm, err := loadSample(old, 5, "workouter")
	if err != nil {
		t.Fatal(err)
	}
	if sm.Tokens != 123 || !strings.Contains(sm.Provenance, "no provenance") {
		t.Errorf("got %d tokens and provenance %q, want 123 and 'no provenance'", sm.Tokens, sm.Provenance)
	}
}

func TestAPlanFileAndABareListOfDaysAreSamplesWithNoTokens(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"plan.json": `{"week":5,"days":[{"dayNumber":1,"exercises":[{"patternId":"a","targetSets":3,"targetReps":"10"}]}]}`,
		"days.json": `[{"dayNumber":1,"exercises":[{"patternId":"a","targetSets":3,"targetReps":"10"}]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			sm, err := loadSample(path, 5, "workouter")
			if err != nil {
				t.Fatal(err)
			}
			if len(sm.Days) != 1 || sm.Days[0].Exercises[0].PatternID != "a" || sm.Tokens != 0 {
				t.Errorf("got %+v, want one day with exercise a and no tokens", sm)
			}
		})
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"nothing":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSample(bad, 5, "workouter"); err == nil || !strings.Contains(err.Error(), "neither a run, a plan nor a list of days") {
		t.Errorf("got %v, want 'neither a run, a plan nor a list of days'", err)
	}
}
