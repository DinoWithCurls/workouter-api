package budget

import (
	"os"
	"strings"
	"testing"

	"workouter-api/internal/tokens"
)

// The rules are in the repo, so their ceiling is checked on every push; the
// days' facts need the person's data and are checked by cmd/budget where it lives.
func TestTheRulesFitTheirCeiling(t *testing.T) {
	raw, err := os.ReadFile("../../RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	if n := tokens.Count(strings.TrimSpace(string(raw))); n > RulesCeiling {
		t.Fatalf("the rules cost %d tokens, %d over the ceiling: want at most %d", n, n-RulesCeiling, RulesCeiling)
	}
	r := Report{Week: 7, Rules: RulesCeiling + 1, Reserve: Reserve}
	if want := "the rules cost 1063 tokens, 1 over their ceiling"; r.OK() || r.Problem() != want || !strings.Contains(r.String(), "ceiling 1062") {
		t.Fatalf("a report one token over: OK %v, problem %q, want %q at 1062", r.OK(), r.Problem(), want)
	}
	if r.Rules = RulesCeiling; !r.OK() || strings.Contains(r.String(), "OVER") {
		t.Fatalf("rules at their ceiling are refused: %q", r.Problem())
	}
}

func TestAReportSaysWhatIsOver(t *testing.T) {
	r := Report{Week: 7, Rules: 1000, Reserve: Reserve, Days: []Day{{Day: 1, Sent: 5000, Left: 3000}, {Day: 2, Sent: 6500, Left: 1500}}}
	if r.OK() || !strings.Contains(r.Problem(), "day 2") {
		t.Fatalf("OK() = %v, problem %q, want not OK and day 2 in the problem", r.OK(), r.Problem())
	}
	r.Days = r.Days[:1]
	if !r.OK() {
		t.Fatalf("OK() = false, problem %q, want OK once day 2 is gone", r.Problem())
	}
}
