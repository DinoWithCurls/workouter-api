package agent

import (
	"os"
	"path/filepath"
	"reflect"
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
	m := NewMeta("eval", []byte("rules"), "workouter")
	const sum = "6c621d1a05138a7888d37d9269a9da8e2e11e4aced2f6cfd24b05ab1b9e61bb0" // shasum -a 256 of "rules"
	if m.RulesSHA256 != sum || m.Tool != "eval" || m.Database != "workouter" || m.Model != groq.DefaultModel || m.Started.IsZero() {
		t.Errorf("got %+v, want tool, database, model, start time and the rules' sha256 %s", m, sum)
	}
	if m.Commit != "" || m.Dirty {
		t.Errorf("outside a checkout: commit %q dirty %v, want neither", m.Commit, m.Dirty)
	}
	if other := NewMeta("eval", []byte("other rules"), "workouter"); other.RulesSHA256 == m.RulesSHA256 {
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
