// Package generate writes a week of agent 1's decisions: one request per day
// type, each checked by internal/validate before the next is sent, and sent back
// with its findings when a check fails.
//
// The unit is the pair since 2026-09-15. The whole week in one request finished
// 0 of 3 real calls -- reasoning took everything the TPM gate left -- while pairs
// finished 6 of 6. Of the five validator errors those two pair-built weeks
// carried, four were one mechanical slip and one was a validator bug, which is
// why the generator owns the mechanical fields and repairs the rest from the
// findings instead of shipping them.
package generate

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/tokens"
	"workouter-api/internal/validate"
)

// Builder is what the generator needs from the week it is writing.
// *prompt.Context is the real one.
type Builder interface {
	Target() int
	Pairs() [][]int
	Label(day int) string
	Pair(days []int, decided []model.PlanDay) (prompt.Request, error)
}

// Completer sends one chat request. *groq.Client is the real one.
type Completer interface {
	Complete(context.Context, groq.Chat) (groq.Completion, groq.RateLimits, error)
}

// tpm is the free tier's per-minute gate, checked on prompt plus
// max_completion_tokens before the model runs.
const tpm = 8000

// extraMessageOverhead is a margin for the chat template around each message
// after the first. tokens.AdmissionOverhead was measured on one user message; a
// repair carries three, and guessing short is a 413.
const extraMessageOverhead = 16

// Generator writes one week.
type Generator struct {
	Week    Builder
	Facts   validate.Facts
	LLM     Completer
	Effort  string
	Repairs int
	// Temperature and Seed are sent only when set; nil leaves Groq's default,
	// which is temperature 1 and no seed.
	Temperature *float64
	Seed        *int
	// Wait blocks until the rate limit can take the next request. nil in tests.
	Wait func(context.Context) error
	// Log receives a line per call. nil is silent.
	Log func(string)
}

// Call is one request and what came back.
type Call struct {
	// Agent is 1 for decisions and 2 for notes, so a run's tokens can be split
	// by agent.
	Agent   int
	Days    []int
	Attempt int // 0 is the first ask; each later one is a repair or a retry
	// Sent is the request as it went out. Two runs cannot be compared when only
	// the size of what they were asked survives.
	Sent      []groq.Message
	Content   int
	MaxTokens int
	Usage     groq.Usage
	Reasoning int
	Answer    int
	Finish    string
	// Filled is the implements code set on movements that load only one way.
	Filled   []string
	Findings []validate.Finding
	Reply    string
}

// Result is the week and how it was reached.
type Result struct {
	Days  []model.PlanDay
	Calls []Call
	// Findings is the assembled week, judged whole.
	Findings []validate.Finding
}

// Run writes the week, a pair at a time, in the order the day types appear.
func (g *Generator) Run(ctx context.Context) (Result, error) {
	var res Result
	for _, days := range g.Week.Pairs() {
		got, err := g.pair(ctx, days, res.Days, &res)
		if err != nil {
			return res, err
		}
		res.Days = append(res.Days, got...)
	}
	sort.Slice(res.Days, func(i, j int) bool { return res.Days[i].DayNumber < res.Days[j].DayNumber })
	res.Findings = validate.Plan(model.Plan{Week: g.Week.Target(), Days: res.Days}, g.Week.Target(), g.Facts)
	return res, nil
}

func (g *Generator) pair(ctx context.Context, days []int, decided []model.PlanDay, res *Result) ([]model.PlanDay, error) {
	req, err := g.Week.Pair(days, decided)
	if err != nil {
		// Over its budget, or not a real pair. The builder does not trim, and a
		// request that fails its own assertion is not sent.
		return nil, fmt.Errorf("days %v: %w", days, err)
	}
	ask := []groq.Message{{Role: "user", Content: req.Text()}}
	msgs := ask

	for attempt := 0; ; attempt++ {
		call := Call{Agent: 1, Days: days, Attempt: attempt, Sent: msgs}
		for _, m := range msgs {
			call.Content += tokens.Count(m.Content)
		}
		call.MaxTokens = tpm - call.Content - tokens.AdmissionOverhead - extraMessageOverhead*(len(msgs)-1)
		if g.Wait != nil {
			if err := g.Wait(ctx); err != nil {
				return nil, err
			}
		}
		comp, _, err := g.LLM.Complete(ctx, groq.Chat{
			Messages: msgs, MaxTokens: call.MaxTokens, ReasoningEffort: g.Effort,
			Temperature: g.Temperature, Seed: g.Seed,
		})
		if err != nil {
			res.Calls = append(res.Calls, call)
			return nil, fmt.Errorf("days %v, call %d: %w", days, attempt+1, err)
		}
		call.Usage, call.Finish, call.Reply = comp.Usage, comp.FinishReason, comp.Content
		call.Reasoning, call.Answer = tokens.Count(comp.Reasoning), tokens.Count(comp.Content)

		got, perr := parse(comp.Content)
		if perr != nil {
			call.Findings = []validate.Finding{{Severity: validate.Error, Check: "shape", Where: "reply", Message: perr.Error()}}
		} else {
			for i := range got {
				if strings.TrimSpace(got[i].Label) == "" {
					got[i].Label = g.Week.Label(got[i].DayNumber)
				}
			}
			call.Filled = Fill(got, g.Facts)
			call.Findings = append(shape(got, days), validate.Days(got, g.Week.Target(), g.Facts)...)
		}
		res.Calls = append(res.Calls, call)
		g.log(call)

		errs := validate.Errors(call.Findings)
		if errs == 0 {
			return got, nil
		}
		if attempt >= g.Repairs {
			return nil, fmt.Errorf("days %v: %d errors after %d repairs, first: %s", days, errs, g.Repairs, firstError(call.Findings))
		}
		if perr != nil {
			// Nothing to correct: the reply was cut off or was not JSON. Ask again.
			msgs = ask
			continue
		}
		msgs = []groq.Message{ask[0], {Role: "assistant", Content: comp.Content}, {Role: "user", Content: repair(days, call.Findings)}}
	}
}

// Fill sets the implement on every slot whose movement loads only one way.
//
// That field carries no decision -- a seated leg curl is a pin stack whatever a
// reply says -- and what is mechanical is code's (§6). Both pair-built weeks on
// 2026-09-15 named plate_loaded for seated_leg_curl, which loads only on a pin
// stack; it was four of their five errors. A movement with a real choice of
// implement is left to the model and to the validator.
func Fill(days []model.PlanDay, f validate.Facts) []string {
	var changed []string
	for di := range days {
		for ei := range days[di].Exercises {
			e := &days[di].Exercises[ei]
			if legal := f.MovementImplements[e.PatternID]; len(legal) == 1 && e.Implement != legal[0] {
				changed = append(changed, fmt.Sprintf("day %d slot %d %s: %q -> %s",
					days[di].DayNumber, ei+1, e.PatternID, e.Implement, legal[0]))
				e.Implement = legal[0]
			}
		}
	}
	return changed
}

// shape reports days that are not the ones asked for. The day checks run one
// day at a time and cannot see that day 4 never came back.
func shape(got []model.PlanDay, days []int) []validate.Finding {
	want := map[int]bool{}
	for _, d := range days {
		want[d] = true
	}
	var out []validate.Finding
	seen := map[int]bool{}
	for _, d := range got {
		where := fmt.Sprintf("day %d", d.DayNumber)
		switch {
		case !want[d.DayNumber]:
			out = append(out, validate.Finding{Severity: validate.Error, Check: "shape", Where: where,
				Message: fmt.Sprintf("was not asked for; this request decides days %v", days)})
		case seen[d.DayNumber]:
			out = append(out, validate.Finding{Severity: validate.Error, Check: "shape", Where: where, Message: "came back twice"})
		}
		seen[d.DayNumber] = true
	}
	for _, d := range days {
		if !seen[d] {
			out = append(out, validate.Finding{Severity: validate.Error, Check: "shape", Where: fmt.Sprintf("day %d", d), Message: "is missing"})
		}
	}
	return out
}

// repair is the message that sends a reply back. It names every error and asks
// for the same days again with only those slots changed, so a correct slot is
// not re-decided on the way to fixing a wrong one.
func repair(days []int, fs []validate.Finding) string {
	var b strings.Builder
	b.WriteString("Those days cannot be trained as written. The checks found:\n")
	for _, f := range fs {
		if f.Severity == validate.Error {
			fmt.Fprintf(&b, "- %s: %s\n", f.Where, f.Message)
		}
	}
	nums := make([]string, len(days))
	for i, d := range days {
		nums[i] = fmt.Sprint(d)
	}
	fmt.Fprintf(&b, "Reply with the whole JSON object for days %s again, in the same shape, with only those slots corrected, and nothing else.",
		strings.Join(nums, " and "))
	return b.String()
}

func parse(content string) ([]model.PlanDay, error) {
	s := strings.TrimSpace(content)
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return nil, fmt.Errorf("the reply has no JSON object")
	}
	var v struct {
		Days []model.PlanDay `json:"days"`
	}
	if err := json.Unmarshal([]byte(s[i:j+1]), &v); err != nil {
		return nil, fmt.Errorf("the reply is not valid JSON: %v", err)
	}
	if len(v.Days) == 0 {
		return nil, fmt.Errorf(`the reply has no "days"`)
	}
	return v.Days, nil
}

func firstError(fs []validate.Finding) string {
	for _, f := range fs {
		if f.Severity == validate.Error {
			return f.Where + ": " + f.Message
		}
	}
	return ""
}

func (g *Generator) log(c Call) {
	if g.Log == nil {
		return
	}
	logCall(g.Log, fmt.Sprintf("days %-7v", fmt.Sprint(c.Days)), c)
	for _, s := range c.Filled {
		g.Log("    filled " + s)
	}
}

// logCall is one line per call and one per finding, for either agent.
func logCall(log func(string), label string, c Call) {
	what := "ask"
	if c.Attempt > 0 {
		what = fmt.Sprintf("again %d", c.Attempt)
	}
	errs := validate.Errors(c.Findings)
	log(fmt.Sprintf("%-12s %-7s content=%4d room=%4d completion=%4d (reasoning %4d, answer %4d) finish=%-6s errors=%d warnings=%d filled=%d",
		label, what, c.Content, c.MaxTokens, c.Usage.CompletionTokens, c.Reasoning, c.Answer, c.Finish,
		errs, len(c.Findings)-errs, len(c.Filled)))
	for _, f := range c.Findings {
		log("    " + f.String())
	}
}
