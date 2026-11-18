package agent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
)

func turn(total int) Turn { return Turn{Usage: groq.Usage{TotalTokens: total}} }

func sampleRun() Run {
	return Run{
		Meta: Meta{Tool: "agent", Commit: "abc123", Dirty: true, Database: "workouter", Week: 5, Days: []int{1, 2}, Phase: "build",
			Effort: "low", Cap: 12000, MaxOut: 2500, MaxTurns: 6, Model: "m", Started: time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)},
		Days: []Day{
			{Day: model.PlanDay{DayNumber: 1}, Accepted: true, Turns: []Turn{turn(5000), turn(600)}},
			{Day: model.PlanDay{DayNumber: 2}, Turns: []Turn{turn(5200)}},
		},
	}
}

func TestARunFileRoundTripsWithItsProvenance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs", "r.json")
	want := sampleRun()
	if err := WriteRun(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Meta, want.Meta) || len(got.Days) != 2 || got.Days[0].Day.DayNumber != 1 || !got.Days[0].Accepted {
		t.Errorf("read back %+v, want %+v", got, want)
	}
}

func TestReadRunKnowsTheOldBareListAndRefusesWhatIsNotARun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Run("the bare list of days", func(t *testing.T) {
		got, err := ReadRun(write("old.json", `[{"Day":{"dayNumber":3},"Accepted":true,"Turns":[{"N":1,"Usage":{"total_tokens":42}}]}]`))
		if err != nil {
			t.Fatal(err)
		}
		if got.Meta.Tool != "" || len(got.Days) != 1 || got.Days[0].Day.DayNumber != 3 || got.Tokens() != 42 {
			t.Errorf("got meta %+v, %d days, %d tokens, want no provenance, 1 day, 42 tokens", got.Meta, len(got.Days), got.Tokens())
		}
	})
	for _, c := range []struct{ name, body string }{
		{"a plan", `{"week":5,"days":[{"dayNumber":1,"exercises":[]}]}`},
		{"a list of plan days", `[{"dayNumber":1,"exercises":[]}]`},
		{"an empty list", `[]`},
		{"text", `not json`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ReadRun(write("x.json", c.body)); !IsNotARun(err) {
				t.Errorf("ReadRun = %v, want not a run file", err)
			}
		})
	}
	if _, err := ReadRun(filepath.Join(dir, "missing.json")); err == nil || IsNotARun(err) {
		t.Errorf("a missing file: got %v, want a read error that is not 'not a run file'", err)
	}
}

func TestARunSpendsEveryTurnOfEveryDayAcceptedOrNot(t *testing.T) {
	r := sampleRun()
	if r.Tokens() != 10800 || r.Turns() != 3 || len(r.Accepted()) != 1 {
		t.Errorf("got %d tokens, %d turns, %d accepted, want 10800, 3, 1", r.Tokens(), r.Turns(), len(r.Accepted()))
	}
}

func TestNewMetaHashesTheRulesAndFailsSoftOutsideACheckout(t *testing.T) {
	t.Chdir(t.TempDir())
	m := NewMeta("eval", []byte("rules"), "RULES.md", "v2", "workouter")
	const sum = "6c621d1a05138a7888d37d9269a9da8e2e11e4aced2f6cfd24b05ab1b9e61bb0" // shasum -a 256 of "rules"
	if m.RulesSHA256 != sum || m.Tool != "eval" || m.Database != "workouter" || m.Model != groq.DefaultModel || m.Started.IsZero() {
		t.Errorf("got %+v, want tool, database, model, start time and the rules' sha256 %s", m, sum)
	}
	if m.Commit != "" || m.Dirty || m.RulesDirty {
		t.Errorf("outside a checkout: commit %q dirty %v rules dirty %v, want none", m.Commit, m.Dirty, m.RulesDirty)
	}
	if m.RulesFile != "RULES.md" || m.Prompt != "v2" || m.PromptID() != m.PromptSHA256[:8] {
		t.Errorf("got rules file %q, prompt %q, id %q, want RULES.md, v2 and the hash's first eight digits", m.RulesFile, m.Prompt, m.PromptID())
	}
	if other := NewMeta("eval", []byte("other rules"), "RULES.md", "v2", "workouter"); other.RulesSHA256 == m.RulesSHA256 {
		t.Errorf("different rules gave the same hash %s", m.RulesSHA256)
	}
}

func TestAMetaWithoutAPromptReadsAsV1(t *testing.T) {
	if got := (Meta{}).PromptVersion(); got != "v1" {
		t.Errorf("an old run's prompt is %q, want v1", got)
	}
	if got := (Meta{Prompt: "v2"}).PromptVersion(); got != "v2" {
		t.Errorf("a v2 run's prompt is %q, want v2", got)
	}
}

func TestThePromptHashChangesWithTheVersionTheRulesAndAToolDescription(t *testing.T) {
	rules := []byte("rules")
	base := PromptSHA256("v1", rules)
	if base != PromptSHA256("v1", []byte("rules")) {
		t.Error("the same inputs gave two hashes")
	}
	if len(base) != 64 {
		t.Errorf("hash %q is not a sha256 in hex", base)
	}
	for name, other := range map[string]string{
		"the version": PromptSHA256("v2", rules),
		"the rules":   PromptSHA256("v1", []byte("rules.")),
	} {
		if other == base {
			t.Errorf("changing %s kept the hash", name)
		}
	}
	defs := toolDefs(nil, nil, "v1")
	if promptSHA256("v", []byte("1rules"), defs) == promptSHA256("v1", rules, defs) {
		t.Error("moving a byte from the rules to the version kept the hash")
	}
	if promptSHA256("v1", rules, defs) != base {
		t.Fatal("PromptSHA256 does not hash the tools with no enums")
	}
	for name, edit := range map[string]func([]groq.Tool){
		"a tool's description": func(d []groq.Tool) { d[0].Function.Description += "." },
		"a tool's schema":      func(d []groq.Tool) { d[1].Function.Parameters = json.RawMessage(`{"type":"object"}`) },
	} {
		edited := toolDefs(nil, nil, "v1")
		edit(edited)
		if promptSHA256("v1", rules, edited) == base {
			t.Errorf("changing %s kept the hash", name)
		}
	}
}

// The day's enum lists are the only part of the tool definitions that vary by
// day, and the hash is taken with them empty.
func TestTheDaysEnumListsAreTheOnlyPartOfTheToolsThatVaries(t *testing.T) {
	full, _ := json.Marshal(toolDefs([]string{"a", "b"}, []string{"pin_stack"}, "v2"))
	empty, _ := json.Marshal(toolDefs(nil, nil, "v2"))
	got := strings.NewReplacer(`"enum":["a","b"]`, `"enum":null`, `"enum":["pin_stack"]`, `"enum":null`).Replace(string(full))
	if got != string(empty) {
		t.Errorf("the day's tools differ from the enum-free ones by more than the enums:\n%s\n%s", got, empty)
	}
}

// gitIn runs git in dir with a fixed identity and fails the test on error.
func gitIn(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRulesDirtyIsAnUntrackedOrModifiedRulesFile(t *testing.T) {
	t.Chdir(t.TempDir())
	gitIn(t, "init", "-q")
	gitIn(t, "commit", "-q", "--allow-empty", "-m", "start")
	if err := os.WriteFile("RULES.md", []byte("rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rules := func() Meta { return NewMeta("eval", []byte("rules"), "RULES.md", "v1", "workouter") }
	if m := rules(); !m.RulesDirty {
		t.Error("an untracked rules file is not dirty")
	}
	gitIn(t, "add", "RULES.md")
	gitIn(t, "commit", "-q", "-m", "rules")
	if m := rules(); m.RulesDirty || m.Dirty {
		t.Errorf("a clean tracked file: rules dirty %v, checkout dirty %v, want neither", m.RulesDirty, m.Dirty)
	}
	if err := os.WriteFile("other.txt", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if m := rules(); m.RulesDirty || !m.Dirty {
		t.Errorf("another file untracked: rules dirty %v, checkout dirty %v, want false and true", m.RulesDirty, m.Dirty)
	}
	if err := os.WriteFile("RULES.md", []byte("rules changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := rules(); !m.RulesDirty {
		t.Error("a modified tracked rules file is not dirty")
	}
	if err := os.WriteFile(".gitignore", []byte("IGNORED.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("IGNORED.md", []byte("rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := NewMeta("eval", []byte("rules"), "IGNORED.md", "v1", "workouter"); !m.RulesDirty {
		t.Error("an ignored, untracked rules file is not dirty")
	}
}

func TestAnUnnamedPromptIsHashedAsV1(t *testing.T) {
	if got, want := NewMeta("eval", []byte("r"), "R.md", "", "db").PromptSHA256, PromptSHA256("v1", []byte("r")); got != want {
		t.Errorf("an unnamed prompt hashed %s, want v1's %s", got, want)
	}
}

func TestAnOldRunFileReadsWithNoPromptID(t *testing.T) {
	if id := (Meta{Tool: "agent", RulesSHA256: "ffeeddccbbaa"}).PromptID(); id != "" {
		t.Errorf("a file without the hash has prompt id %q, want none", id)
	}
	if id := (Meta{PromptSHA256: "3fa2c1d0"}).PromptID(); id != "3fa2c1d0" {
		t.Errorf("a hash of eight digits has prompt id %q, want it whole", id)
	}
}
