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
	raw, err := os.ReadFile("../../RULES_OF_CREATION.md")
	if err != nil {
		t.Fatal(err)
	}
	if n := tokens.Count(strings.TrimSpace(string(raw))); n > RulesCeiling {
		t.Fatalf("the rules cost %d tokens, %d over the ceiling: want at most %d", n, n-RulesCeiling, RulesCeiling)
	}
}

// RULES_V2.md has its own, lower ceiling, and under v2 the report holds the
// rules to it.
func TestTheRulesFitTheirCeilingV2(t *testing.T) {
	raw, err := os.ReadFile("../../RULES_V2.md")
	if err != nil {
		t.Fatal(err)
	}
	if n := tokens.Count(strings.TrimSpace(string(raw))); n > RulesCeilingV2 {
		t.Fatalf("the v2 rules cost %d tokens, %d over the ceiling: want at most %d", n, n-RulesCeilingV2, RulesCeilingV2)
	}
	r := Report{Week: 7, Rules: RulesCeilingV2 + 1, Reserve: Reserve, Prompt: "v2"}
	if want := "the rules cost 1021 tokens, 1 over their ceiling"; r.OK() || r.Problem() != want || !strings.Contains(r.String(), "ceiling 1020") {
		t.Fatalf("a v2 report one token over: OK %v, problem %q, want %q at 1020", r.OK(), r.Problem(), want)
	}
	if r.Rules = RulesCeilingV2; !r.OK() || strings.Contains(r.String(), "OVER") {
		t.Fatalf("rules at their ceiling are refused: %q", r.Problem())
	}
	r.Prompt = ""
	if !r.OK() {
		t.Fatalf("the same rules under v1 (ceiling %d) are refused: %q", RulesCeiling, r.Problem())
	}
}

func TestAReportSaysWhatIsOver(t *testing.T) {
	r := Report{Week: 7, Rules: 1700, Reserve: Reserve, Days: []Day{{Day: 1, Sent: 5000, Left: 3000}, {Day: 2, Sent: 6500, Left: 1500}}}
	if r.OK() || !strings.Contains(r.Problem(), "day 2") {
		t.Fatalf("OK() = %v, problem %q, want not OK and day 2 in the problem", r.OK(), r.Problem())
	}
	r.Days = r.Days[:1]
	if !r.OK() {
		t.Fatalf("OK() = false, problem %q, want OK once day 2 is gone", r.Problem())
	}
}
