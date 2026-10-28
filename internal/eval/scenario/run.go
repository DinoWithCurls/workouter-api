package scenario

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"workouter-api/internal/agent"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// maxOut and maxTurns are what the production planner gives a day.
const (
	maxOut   = 2500
	maxTurns = 6
)

// Result is one run of a scenario: what the model did and how it was graded.
type Result struct {
	// Accepted says a submit passed the gate; Day is that day.
	Accepted bool
	Day      model.PlanDay
	// Refused counts, by check, the errors that refused a submit, over every
	// turn. Warned counts the warnings the gate raised.
	Refused map[string]int
	Warned  map[string]int
	// Expect is one outcome per expectation, in the scenario's order.
	Expect []ExpectResult
	Tokens int
	Turns  int
	// Err is why the conversation stopped without an accepted day, if it did.
	Err error
}

// Passed is an accepted day that meets every expectation.
func (r Result) Passed() bool {
	if !r.Accepted {
		return false
	}
	for _, e := range r.Expect {
		if !e.Pass {
			return false
		}
	}
	return true
}

// Failure is how a run failed, or "" if it passed: "refused:check,check" when
// the gate stopped the day, "expect" when an accepted day missed an
// expectation, "not-accepted" when the conversation ended with neither. The
// pins file names failures in these words.
func (r Result) Failure() string {
	switch {
	case r.Passed():
		return ""
	case r.Accepted:
		return "expect"
	case len(r.Refused) > 0:
		return "refused:" + strings.Join(r.checks(), ",")
	}
	return "not-accepted"
}

func (r Result) checks() []string {
	var out []string
	for c := range r.Refused {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// Run plans the scenario's day through the production path -- dayctx reads the
// store the scenario was seeded into, the agent converses with llm, submit_day
// is the gate -- and grades the accepted day. cap is the most the run may
// spend; 0 is no cap. Nothing is written to the store.
func Run(ctx context.Context, sc Scenario, db *store.DB, rules []byte, llm agent.Completer, cap int) Result {
	var res Result
	c, err := dayctx.Source{Rules: rules, DB: db}.Load(ctx, PersonID, sc.Week)
	if err != nil {
		res.Err = err
		res.Expect = failAll(sc.Expect, err.Error())
		return res
	}
	c.SetPhase(sc.Phase)
	facts := c.Facts()
	a := &agent.Agent{Week: c, Facts: facts, LLM: llm, Effort: "low", MaxOut: maxOut, MaxTurns: maxTurns, Cap: cap}
	day, err := a.Plan(ctx, 1, nil)

	res.Accepted, res.Day, res.Err = day.Accepted, day.Day, err
	res.Tokens, res.Turns = day.Tokens(), len(day.Turns)
	res.Refused, res.Warned = map[string]int{}, map[string]int{}
	for _, t := range day.Turns {
		for _, f := range t.Findings {
			if f.Severity == validate.Error {
				res.Refused[f.Check]++
			} else {
				res.Warned[f.Check]++
			}
		}
	}
	if res.Accepted {
		res.Expect = Grade(sc.Expect, res.Day, facts)
	} else {
		why := "stopped"
		if len(res.Refused) > 0 {
			why = "refused by " + strings.Join(res.checks(), ", ")
		} else if err != nil {
			why = err.Error()
		}
		res.Expect = failAll(sc.Expect, why)
	}
	return res
}

// Scripted is a model that submits the same day on every turn: the free way to
// send a fixture's day through the gate. A day that is refused is refused again
// and the agent gives up on it, as it does on a model that will not change.
func Scripted(day []Slot) agent.Completer { return scripted(day) }

type scripted []Slot

func (s scripted) Complete(_ context.Context, _ groq.Chat) (groq.Completion, groq.RateLimits, error) {
	ex := make([]model.PlanExercise, len(s))
	for i, slot := range s {
		ex[i] = slot.exercise()
	}
	args, err := json.Marshal(map[string]any{"exercises": ex})
	if err != nil {
		return groq.Completion{}, groq.RateLimits{}, err
	}
	call := groq.ToolCall{ID: "call_submit", Type: "function"}
	call.Function.Name, call.Function.Arguments = "submit_day", string(args)
	return groq.Completion{ToolCalls: []groq.ToolCall{call}}, groq.RateLimits{}, nil
}
