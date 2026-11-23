// Package budget asserts that every day's first request fits Groq's gate.
//
// The free tier admits a request when its prompt plus max_completion_tokens is
// under 8,000 tokens a minute, and refuses it before the model runs. A clean
// day is one turn: the rules, the tool definitions and the day's facts, plus
// room for the reply. Check measures that for every day, with every other day
// of the week already decided (the latest stored plan's days stand in for
// them), which is the largest a day's facts get. It spends nothing.
package budget

import (
	"context"
	"fmt"
	"strings"

	"workouter-api/internal/agent"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/model"
	"workouter-api/internal/tokens"
)

// RulesCeiling is what RULES_OF_CREATION.md may cost: it is re-sent on every
// turn of every day, so it grows only with a rule that earns it.
const RulesCeiling = 1840

// RulesCeilingV2 is what RULES_V2.md may cost under prompt v2, against v1's
// 1,840. M3's light-load clause is what took it from 1,020.
const RulesCeilingV2 = 1062

// Reserve is the room a reply needs. The largest reply measured, over
// twenty-odd turns, was 1,152 tokens, reasoning included; 1,800 is that and a
// margin. Below the agent's own floor of 800 a turn is not sent at all.
const Reserve = 1800

// Day is one day's first request.
type Day struct {
	Day   int
	Label string
	Sent  int
	Left  int
}

// Report is the whole week's.
type Report struct {
	Week    int
	Rules   int
	Reserve int
	// Prompt is "v1" or "v2". Under v2 the rules are held to RulesCeilingV2 and
	// the first turn is counted with the system message's static block.
	Prompt string
	Days   []Day
}

// OK is every day leaving the reserve, and the rules under their ceiling.
func (r Report) OK() bool { return r.Problem() == "" }

// Problem is the first thing over, in words, or "".
func (r Report) Problem() string {
	if r.Rules > r.ceiling() {
		return fmt.Sprintf("the rules cost %d tokens, %d over their ceiling", r.Rules, r.Rules-r.ceiling())
	}
	for _, d := range r.Days {
		if d.Left < r.Reserve {
			return fmt.Sprintf("day %d's first request would be %d tokens, leaving %d for the reply, %d short of the %d it needs", d.Day, d.Sent, d.Left, r.Reserve-d.Left, r.Reserve)
		}
	}
	return ""
}

// ceiling is what the rules may cost under the report's prompt.
func (r Report) ceiling() int {
	if r.Prompt == dayctx.PromptV2 {
		return RulesCeilingV2
	}
	return RulesCeiling
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "week %d; rules %d tokens (ceiling %d); reply reserve %d; gate 8000\n", r.Week, r.Rules, r.ceiling(), r.Reserve)
	if r.Rules > r.ceiling() {
		fmt.Fprintf(&b, "  RULES OVER by %d\n", r.Rules-r.ceiling())
	}
	fmt.Fprintf(&b, "%-5s %-6s %6s %6s  %s\n", "day", "type", "sent", "left", "")
	for _, d := range r.Days {
		verdict := "ok"
		if d.Left < r.Reserve {
			verdict = fmt.Sprintf("** OVER: %d short of the reserve **", r.Reserve-d.Left)
		}
		fmt.Fprintf(&b, "%-5d %-6s %6d %6d  %s\n", d.Day, d.Label, d.Sent, d.Left, verdict)
	}
	return b.String()
}

// Check measures week, or one past the last stored plan when week is 0.
func Check(ctx context.Context, src dayctx.Source, personID string, week, reserve int) (Report, error) {
	plans, _, err := src.DB.Weeks(ctx)
	if err != nil {
		return Report{}, err
	}
	latest := 0
	for w := range plans {
		if w > latest && (week == 0 || w < week) {
			latest = w
		}
	}
	if week == 0 {
		week = latest + 1
	}
	c, err := src.Load(ctx, personID, week)
	if err != nil {
		return Report{}, err
	}
	r := Report{Week: week, Rules: tokens.Count(c.Rules()), Reserve: reserve, Prompt: c.Prompt()}
	for _, d := range c.Days() {
		var others []model.PlanDay
		for _, pd := range plans[latest].Days {
			if pd.DayNumber != d {
				others = append(others, pd)
			}
		}
		sent, left, err := agent.FirstTurn(c, d, others)
		if err != nil {
			return r, err
		}
		r.Days = append(r.Days, Day{Day: d, Label: c.Label(d), Sent: sent, Left: left})
	}
	return r, nil
}
