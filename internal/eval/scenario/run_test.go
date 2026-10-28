package scenario

import (
	"errors"
	"fmt"
	"testing"

	"workouter-api/internal/agent"
)

func TestDetailAndInfrastructure(t *testing.T) {
	wrap := func(e error) error { return fmt.Errorf("day 1 turn 2: %w", e) }
	for _, c := range []struct {
		name   string
		res    Result
		detail string
		infra  bool
	}{
		{"refused until it gave up",
			Result{Refused: map[string]int{"reduction": 2, "shape": 1}, Err: wrap(agent.ErrNotConverged), Expect: failAll([]Expect{{Movement: "a", Is: "up"}}, "refused")},
			"refused by reduction x2; refused by shape x1", false},
		{"the cap stopped it", Result{Err: wrap(agent.ErrCap)}, "day 1 turn 2: token cap reached", false},
		{"no room for a reply", Result{Err: wrap(agent.ErrNoRoom)}, "day 1 turn 2: no room left for a reply", false},
		{"the API failed", Result{Err: errors.New("503 from groq")}, "503 from groq", true},
		{"the API failed after a refusal", Result{Refused: map[string]int{"shape": 1}, Err: errors.New("503 from groq")}, "refused by shape x1", true},
		{"stopped with nothing to say", Result{}, "no day accepted", false},
		{"accepted and missed an expectation",
			Result{Accepted: true, Expect: []ExpectResult{{Text: "a up", Pass: true}, {Text: "b hold", Msg: "b went to 30 kg"}}},
			"b went to 30 kg", false},
		{"accepted and right", Result{Accepted: true, Expect: []ExpectResult{{Pass: true}}}, "accepted and every expectation passed", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := c.res.Detail(); got != c.detail {
				t.Errorf("Detail = %q, want %q", got, c.detail)
			}
			if got := c.res.Infrastructure(); got != c.infra {
				t.Errorf("Infrastructure = %v, want %v", got, c.infra)
			}
		})
	}
}
