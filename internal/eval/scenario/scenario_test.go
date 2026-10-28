package scenario

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
)

// rulesPath is the rules document the agent is given, as the server reads it.
const rulesPath = "../../../RULES_OF_CREATION.md"

func readRules(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func loadAll(t *testing.T) []Scenario {
	t.Helper()
	scs, err := All()
	if err != nil {
		t.Fatal(err)
	}
	return scs
}

func byID(t *testing.T, id string) Scenario {
	t.Helper()
	for _, sc := range loadAll(t) {
		if sc.ID == id {
			return sc
		}
	}
	t.Fatalf("no scenario %s", id)
	return Scenario{}
}

// seeded is a scratch database holding the scenario.
func seeded(t *testing.T, sc Scenario) *store.DB {
	t.Helper()
	db := store.New(testdb.New(t))
	if err := Seed(context.Background(), db, sc); err != nil {
		t.Fatalf("%s: %v", sc.ID, err)
	}
	return db
}

// try sends a day through the production path with a model that submits it.
// A conversation that stops with no refusal to show for it is a fault in the
// run and not a verdict on the day.
func try(t *testing.T, sc Scenario, db *store.DB, rules []byte, day []Slot) Result {
	t.Helper()
	res := Run(context.Background(), sc, db, rules, Scripted(day), 0)
	if !res.Accepted && len(res.Refused) == 0 {
		t.Fatalf("%s: stopped with no refusal: %v", sc.ID, res.Err)
	}
	return res
}

// failure is one day that did not do what its place in the fixture says.
type failure struct {
	key, sig, detail string
}

// TestScenarios sends every scenario's days through the gate and the grader.
// The golden day must be accepted and meet every expectation, each wrong day
// must be refused or miss one, and the days that do not are listed in
// testdata/pins.txt with what they wait on. The test fails on a failure that
// is not pinned, and on a pin that no longer fails.
func TestScenarios(t *testing.T) {
	rules := readRules(t)
	var failing []failure
	var report []string
	ran := 0
	for _, sc := range loadAll(t) {
		t.Run(sc.ID, func(t *testing.T) {
			db := seeded(t, sc)
			ran++
			add := func(kind, sig, detail string) {
				failing = append(failing, failure{sc.ID + " " + kind, sig, detail})
			}

			golden := try(t, sc, db, rules, sc.Golden)
			if golden.Failure() != "" {
				add("golden", golden.Failure(), failureDetail(golden))
			} else if len(golden.Warned) > 0 || golden.Turns != 1 {
				// A reference day that needs a second look from the gate is not
				// the day the rules plainly want.
				t.Errorf("%s: the golden day raised warnings %v over %d turns; make it clean", sc.ID, golden.Warned, golden.Turns)
			}
			line := fmt.Sprintf("%-4s %-22s golden: %s", sc.ID, strings.Join(sc.Tags, ","), status(golden))
			for _, v := range sc.AlsoRight {
				res := try(t, sc, db, rules, v.Day)
				if res.Failure() != "" {
					add("alsoRight:"+v.Name, res.Failure(), failureDetail(res))
				}
				line += fmt.Sprintf(" | also %s: %s", v.Name, status(res))
			}
			for _, v := range sc.Wrong {
				res := try(t, sc, db, rules, v.Day)
				caught := "grader only"
				flagged := res.Refused[v.Flag]+res.Warned[v.Flag] > 0
				switch {
				case !res.Accepted:
					caught = "gate (" + strings.Join(res.checks(), ",") + ")"
				case res.Passed():
					caught = "NOT CAUGHT"
					add("wrong:"+v.Name, "accepted", failureDetail(res))
				case flagged:
					caught = "gate warns (" + v.Flag + ")"
				}
				if v.Flag != "" && !flagged && res.Accepted && !res.Passed() {
					// The grader has it, but the rule is one the gate could state.
					add("wrong:"+v.Name, "gate-silent", "accepted with no "+v.Flag+" finding; "+failureDetail(res))
				}
				line += fmt.Sprintf(" | %s: %s", v.Name, caught)
			}
			report = append(report, line)
		})
	}
	if ran == 0 {
		t.Skip("no scenario ran")
	}
	t.Logf("scenarios (golden: accepted/refused; each wrong day: caught by gate / grader only / NOT CAUGHT)\n%s", strings.Join(report, "\n"))

	pins := readPins(t)
	pinned, newFails := 0, []string{}
	got := map[string]bool{}
	for _, f := range failing {
		got[f.key] = true
		if sig, ok := pins[f.key]; ok && sig.sig == f.sig {
			pinned++
			continue
		}
		newFails = append(newFails, fmt.Sprintf("%s: %s\n\t%s", f.key, f.sig, f.detail))
	}
	var gone []string
	for key, p := range pins {
		matched := false
		for _, f := range failing {
			matched = matched || (f.key == key && f.sig == p.sig)
		}
		if !matched {
			gone = append(gone, fmt.Sprintf("%s: pinned as %s, which waits on %s", key, p.sig, p.waits))
		}
	}
	sort.Strings(newFails)
	sort.Strings(gone)
	t.Logf("%d failing, %d pinned, %d new, %d gone", len(failing), pinned, len(newFails), len(gone))
	for _, n := range newFails {
		t.Errorf("new failure, not in pins.txt: %s", n)
	}
	for _, g := range gone {
		t.Errorf("pin that no longer fails; delete its line: %s", g)
	}
}

func status(res Result) string {
	switch f := res.Failure(); {
	case f == "":
		return "accepted, expect passes"
	case res.Accepted:
		return "accepted, EXPECT FAILS"
	default:
		return "REFUSED (" + strings.Join(res.checks(), ",") + ")"
	}
}

// failureDetail is what a failing day did, for the message of a new failure.
func failureDetail(res Result) string {
	var parts []string
	for c, n := range res.Refused {
		parts = append(parts, fmt.Sprintf("refused by %s x%d", c, n))
	}
	sort.Strings(parts)
	for _, e := range res.Expect {
		if !e.Pass {
			parts = append(parts, e.Msg)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "accepted and every expectation passed")
	}
	return strings.Join(parts, "; ")
}

type pin struct{ sig, waits string }

// readPins reads testdata/pins.txt: "S8 golden refused:reduction -- what it waits on".
// Every pin names the ruling or fix it waits on.
func readPins(t *testing.T) map[string]pin {
	t.Helper()
	raw, err := os.ReadFile("testdata/pins.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]pin{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		left, waits, ok := strings.Cut(line, " -- ")
		f := strings.Fields(left)
		if !ok || len(f) != 3 || strings.TrimSpace(waits) == "" {
			t.Fatalf("pins.txt: %q is not \"<id> <day> <failure> -- <what it waits on>\"", line)
		}
		key := f[0] + " " + f[1]
		if _, dup := out[key]; dup {
			t.Fatalf("pins.txt: %s twice", key)
		}
		out[key] = pin{sig: f[2], waits: strings.TrimSpace(waits)}
	}
	return out
}
