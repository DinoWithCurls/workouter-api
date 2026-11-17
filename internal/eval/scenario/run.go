package scenario

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"workouter-api/internal/agent"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// What the production planner gives a day: reasoning effort, reply room per
// turn, and turns before giving up.
const (
	Effort   = "low"
	MaxOut   = 2500
	MaxTurns = 6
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
	// Conversation is the day as the agent kept it: every turn with the
	// model's reasoning, so a failure can be read turn by turn.
	Conversation agent.Day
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

// Detail is what a failed run did, in words: the checks that refused it and the
// expectations it missed. A run that passed says so.
func (r Result) Detail() string {
	var parts []string
	for _, c := range r.checks() {
		parts = append(parts, fmt.Sprintf("refused by %s x%d", c, r.Refused[c]))
	}
	// A day that was never accepted fails every expectation alike, which says
	// nothing the refusals and the error do not.
	for _, e := range r.Expect {
		if !e.Pass && r.Accepted {
			parts = append(parts, e.Msg)
		}
	}
	if len(parts) == 0 && !r.Accepted {
		parts = append(parts, "no day accepted")
		if r.Err != nil {
			parts[0] = r.Err.Error()
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "accepted and every expectation passed")
	}
	return strings.Join(parts, "; ")
}

// Infrastructure says the conversation stopped for a reason that is not the
// model's: the store could not be read, or the API failed. A cap reached, no
// room for a reply, or a model that would not change its day are what the
// model did, and are measurements.
func (r Result) Infrastructure() bool {
	if r.Err == nil || r.Accepted {
		return false
	}
	for _, e := range []error{agent.ErrCap, agent.ErrNoRoom, agent.ErrNotConverged} {
		if errors.Is(r.Err, e) {
			return false
		}
	}
	return true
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
// spend; 0 is no cap. prompt is the prompt version the caller chose (v1 or v2).
// Nothing is written to the store.
func Run(ctx context.Context, sc Scenario, db *store.DB, rules []byte, prompt string, llm agent.Completer, cap int) Result {
	var res Result
	c, err := dayctx.Source{Rules: rules, DB: db, Prompt: prompt}.Load(ctx, PersonID, sc.Week)
	if err != nil {
		res.Err = err
		res.Expect = failAll(sc.Expect, err.Error())
		return res
	}
	c.SetPhase(sc.Phase)
	facts := c.Facts()
	a := &agent.Agent{Week: c, Facts: facts, LLM: llm, Effort: Effort, MaxOut: MaxOut, MaxTurns: MaxTurns, Cap: cap}
	day, err := a.Plan(ctx, sc.day(), sc.decided())

	res.Accepted, res.Day, res.Err, res.Conversation = day.Accepted, day.Day, err, day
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
//
// It refuses to submit an id the request's submit_day schema does not offer: the
// real model cannot name one (Groq answers 400 tool_use_failed), so a golden day
// that does is a fixture no model could pass.
func Scripted(day []Slot) agent.Completer { return scripted(day) }

type scripted []Slot

func (s scripted) Complete(_ context.Context, chat groq.Chat) (groq.Completion, groq.RateLimits, error) {
	if err := s.offered(chat.Tools); err != nil {
		return groq.Completion{}, groq.RateLimits{}, err
	}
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

// offered checks the day's movements and implements against the enums of the
// submit_day tool in the request, which are Week.Candidates for the day. A
// request with no such tool is not checked.
func (s scripted) offered(tools []groq.Tool) error {
	for _, t := range tools {
		if t.Function.Name != "submit_day" {
			continue
		}
		var schema struct {
			Properties struct {
				Exercises struct {
					Items struct {
						Properties struct {
							PatternID struct{ Enum []string } `json:"patternId"`
							Implement struct{ Enum []string } `json:"implement"`
						} `json:"properties"`
					} `json:"items"`
				} `json:"exercises"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(t.Function.Parameters, &schema); err != nil {
			return fmt.Errorf("scripted day: submit_day schema: %w", err)
		}
		props := schema.Properties.Exercises.Items.Properties
		for i, slot := range s {
			if !slices.Contains(props.PatternID.Enum, slot.Movement) {
				return fmt.Errorf("scripted day: slot %d %s is not a candidate for the day (%s); Groq's schema enum refuses it, so the model cannot submit it",
					i+1, slot.Movement, strings.Join(props.PatternID.Enum, ", "))
			}
			if slot.On != "" && !slices.Contains(props.Implement.Enum, slot.On) {
				return fmt.Errorf("scripted day: slot %d %s on %s, which is not an implement the day offers (%s); Groq's schema enum refuses it",
					i+1, slot.Movement, slot.On, strings.Join(props.Implement.Enum, ", "))
			}
		}
	}
	return nil
}
