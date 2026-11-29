// Package agent is the planning agent: a model with tools over the store that
// decides one training day per conversation.
//
// The model decides; this package serves the tools, runs them one at a time
// (gpt-oss-120b on Groq does not make parallel calls), and refuses a day that
// breaks a check. When the model gets something wrong the fix is a better tool
// result or a check whose message names what would pass, never moving the
// decision in here.
//
// Tokens are the budget. Each turn re-sends the whole conversation, so: one
// fresh conversation per day that opens with the day's facts, the decided days
// held here and summarised in those facts rather than carried along, and the
// conversation ends the moment a submit is accepted. The model's reasoning is
// not sent back, which saves its tokens on every later turn.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"workouter-api/internal/daycontext"
	"workouter-api/internal/groq"
	"workouter-api/internal/tokens"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// findingLoadNote is the note a first week's exercises carry: the rules ask
// for it, the same every time, and the phone shows only what is in Notes.
const findingLoadNote = "Finding your working load: an easy effort, about 5-6 of 10. Next week builds on what you log."

// Week is what the tools read. *daycontext.Week is one.
type Week interface {
	TargetWeek() int
	FirstWeek() bool
	DayLabel(day int) string
	MovementName(id string) string
	ExerciseCount(day int) int
	ExerciseCountRange(day int) (lo, hi int)
	Swaps(day int, days []workout.PlanDay) (int, []string)
	KeptMovements(day int) (ids []string, freeDrops int)
	Rules() string
	// System is the system message: the rules, then the week context.
	System() string
	Candidates(day int) (movements, implements []string)
	DayContext(day int, decided []workout.PlanDay) (string, error)
	// Loads is the load the day's lines give each movement they give one for.
	Loads(day int, decided []workout.PlanDay) map[string]string
	MovementHistory(ctx context.Context, id string, weeks int) (string, error)
}

// Completer sends one chat request. *groq.Client and groq.Retrying are two.
type Completer interface {
	Complete(context.Context, groq.Chat) (groq.Completion, groq.RateLimits, error)
}

// ErrCap is a turn not sent because it could take the run past its cap. Every
// later day would be refused the same way.
var ErrCap = errors.New("token cap reached")

// ErrNotConverged is a day whose submits kept failing the checks.
var ErrNotConverged = errors.New("no submit passed the checks")

// ErrNoRoom is a turn not sent because the conversation so far leaves too
// little of the minute's tokens for the model to reply.
var ErrNoRoom = errors.New("no room left for a reply")

// ErrNoCandidates is a day no movement can fill.
var ErrNoCandidates = errors.New("no candidate movements")

// tpm is the free tier's gate: prompt plus max_completion_tokens, checked
// before the model runs.
const tpm = 8000

// Agent plans the days of one week, one conversation per day, with Week as
// its tools and Facts as the gate on submit.
type Agent struct {
	Week   Week
	Facts  validate.Facts
	LLM    Completer
	Effort string
	// MaxOut caps max_completion_tokens. Reasoning spends from it before the
	// tool call is written; too little and Groq answers 400 tool_use_failed.
	MaxOut int
	// MaxTurns ends a conversation that is not converging.
	MaxTurns int
	// Cap is the most a run may spend, across every day it plans; a turn that
	// could take it past the cap is not sent. 0 is no cap. It stops a day stuck
	// on a refusal it cannot satisfy from spending without limit.
	Cap   int
	Spent int
	Log   func(string)
	// Step, when set, is told what a day is doing in words for the person, as
	// it happens; see steps.go.
	Step func(day int, text string)
}

// Turn is one request and what came of it.
type Turn struct {
	N         int
	Estimate  int // local count of what was sent, tools included
	MaxTokens int
	Usage     groq.Usage
	Reasoning int
	Thought   string // the reasoning text as returned: for reading a run, never sent back
	Finish    string
	Tool      string
	Args      string
	Result    string
	ResultTok int
	Findings  []validate.Finding
	Err       string
}

// Day is one conversation's outcome.
type Day struct {
	Day      workout.PlanDay
	Accepted bool
	Turns    []Turn
	Messages []groq.Message
}

// Tokens is what the day's turns spent, as Groq counted them.
func (d Day) Tokens() int {
	n := 0
	for _, t := range d.Turns {
		n += t.Usage.TotalTokens
	}
	return n
}

// Plan decides one day. decided is the days of this week already accepted.
func (a *Agent) Plan(ctx context.Context, day int, decided []workout.PlanDay) (Day, error) {
	var out Day
	a.startStep(day)
	movements, implements := a.Week.Candidates(day)
	if len(movements) == 0 {
		return out, fmt.Errorf("day %d: %w", day, ErrNoCandidates)
	}
	// The day's facts go in the first message. Every day needs all of them, so
	// a turn spent fetching them would buy nothing and cost the whole prompt
	// again. The tools are for what a day may or may not need, and for the gate.
	dayCtx, err := a.Week.DayContext(day, decided)
	if err != nil {
		return out, err
	}
	tools := toolDefs(movements, implements)
	toolTok := toolTokens(tools)
	msgs := opening(a.Week, dayCtx)
	maxTurns := a.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 6
	}
	lastRefusal, warned := "", false
	for n := 1; n <= maxTurns; n++ {
		t := Turn{N: n, Estimate: estimate(msgs, toolTok)}
		t.MaxTokens = min(a.MaxOut, tpm-t.Estimate)
		if a.Cap > 0 && a.Spent+t.Estimate+t.MaxTokens > a.Cap {
			out.Messages = msgs
			return out, fmt.Errorf("day %d turn %d: %d spent, and this turn could take up to %d more, past the %d cap: %w", day, n, a.Spent, t.Estimate+t.MaxTokens, a.Cap, ErrCap)
		}
		if t.MaxTokens < 800 {
			out.Messages = msgs
			return out, fmt.Errorf("day %d turn %d: %d tokens sent leaves %d for the reply; stopping before a refusal: %w", day, n, t.Estimate, t.MaxTokens, ErrNoRoom)
		}
		comp, _, err := a.LLM.Complete(ctx, groq.Chat{
			Messages: msgs, Tools: tools, ToolChoice: "required",
			MaxTokens: t.MaxTokens, ReasoningEffort: a.Effort,
		})
		if err != nil {
			var api *groq.APIError
			if errors.As(err, &api) && api.Status == 400 && strings.Contains(api.Body, "tool_use_failed") {
				// The model wrote a call that did not parse. Sampled, so the same
				// request can succeed; it counts as a turn and is logged. Groq
				// charges it, but the response carries no usage, so it is charged
				// here at the prompt estimate plus what it generated, and the cap
				// and the run totals see it.
				t.Err = err.Error()
				gen := tokens.Count(failedGeneration(api.Body))
				t.Usage.PromptTokens, t.Usage.CompletionTokens = t.Estimate, gen
				t.Usage.TotalTokens = t.Estimate + gen
				a.Spent += t.Usage.TotalTokens
				out.Turns = append(out.Turns, t)
				a.log(day, t)
				// A call the schema refused is sampled the same way again unless
				// the model is told which value it refused.
				if note := schemaRefusal(api.Body); note != "" {
					msgs = append(msgs, groq.Message{Role: "user", Content: note})
				}
				continue
			}
			out.Messages = msgs
			return out, fmt.Errorf("day %d turn %d: %w", day, n, err)
		}
		t.Usage, t.Finish, t.Reasoning, t.Thought = comp.Usage, comp.FinishReason, tokens.Count(comp.Reasoning), comp.Reasoning
		a.Spent += comp.Usage.TotalTokens

		if len(comp.ToolCalls) == 0 {
			t.Err = "no tool call"
			out.Turns = append(out.Turns, t)
			a.log(day, t)
			msgs = append(msgs, groq.Message{Role: "assistant", Content: comp.Content},
				groq.Message{Role: "user", Content: "Call a tool. When the day is decided, call submit_day."})
			continue
		}
		// One call at a time; any extra is dropped unanswered, which the API
		// allows only if it is not echoed back, so keep the first alone.
		call := comp.ToolCalls[0]
		t.Tool, t.Args = call.Function.Name, call.Function.Arguments
		// Warnings go back in one round per day: see Gate. On the last turn
		// there is none left to answer the round, so a day that passes is kept
		// with its warnings rather than lost.
		warn := !warned && n < maxTurns
		result, accepted, pd, findings := a.run(ctx, day, decided, call, warn)
		if askedRepair(warn, findings) {
			warned = true
		}
		t.Result, t.ResultTok, t.Findings = result, tokens.Count(result), findings
		out.Turns = append(out.Turns, t)
		a.log(day, t)
		if t.Tool == "submit_day" {
			switch {
			case accepted:
				a.acceptedStep(day, pd)
			case Refused(result):
				a.refusedStep(day, pd, findings)
			}
		}
		if accepted {
			if a.Week.FirstWeek() {
				for i := range pd.Exercises {
					if pd.Exercises[i].Notes == "" {
						pd.Exercises[i].Notes = findingLoadNote
					}
				}
			}
			out.Day, out.Accepted = pd, true
			out.Messages = msgs
			return out, nil
		}
		// The same slots refused for the same reason twice running is not
		// converging, and every further turn re-sends the whole conversation.
		if k := refusalKey(findings); k != "" && k == lastRefusal {
			out.Messages = msgs
			return out, fmt.Errorf("day %d: refused twice for the same thing (%s); stopping: %w", day, k, ErrNotConverged)
		} else {
			lastRefusal = k
		}
		msgs = append(msgs,
			groq.Message{Role: "assistant", Content: comp.Content, ToolCalls: []groq.ToolCall{call}},
			groq.Message{Role: "tool", ToolCallID: call.ID, Content: result})
	}
	out.Messages = msgs
	return out, fmt.Errorf("day %d: no accepted submit in %d turns: %w", day, maxTurns, ErrNotConverged)
}

// run executes one tool call and returns what goes back to the model.
func (a *Agent) run(ctx context.Context, day int, decided []workout.PlanDay, call groq.ToolCall, warn bool) (string, bool, workout.PlanDay, []validate.Finding) {
	var zero workout.PlanDay
	switch call.Function.Name {
	case "get_history":
		var args struct {
			MovementID string `json:"movement_id"`
			Weeks      int    `json:"weeks"`
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
			return "error: arguments are not valid JSON: " + err.Error(), false, zero, nil
		}
		s, err := a.Week.MovementHistory(ctx, args.MovementID, args.Weeks)
		if err != nil {
			// An id the library lacks is told to the person; a failed read is not.
			if a.Week.MovementName(args.MovementID) == "" {
				a.historyStep(day, args.MovementID, 0, "")
			}
			return "error: " + err.Error(), false, zero, nil
		}
		a.historyStep(day, args.MovementID, daycontext.HistoryWeeks(args.Weeks), s)
		return s, false, zero, nil
	case "submit_day":
		return a.Gate(day, decided, call.Function.Arguments, warn)
	}
	return fmt.Sprintf("error: no tool %q; the tools are get_history and submit_day", call.Function.Name), false, zero, nil
}

// Gate is what submit_day does with a day's arguments: the checks, and the
// text the model is told. It is the whole of the gate, so a day planned
// elsewhere goes through the same one.
//
// Warnings go back in one round per day, whichever submission first trips one,
// and warn says that round is still open. Warnings are the checks that are
// judgement, not arithmetic (a day that copies the other day of its type), so
// they do not refuse; but the conversation ends on accept, so without this
// round the model never sees them. A day that passes with warnings goes back
// once: submitting again as it is keeps it. A refusal carries the warnings
// too, so the fix and the second thoughts come in one turn, not two. After
// that round every warning passes silently: a round per check would cost a
// further turn for each judgement call.
func (a *Agent) Gate(day int, decided []workout.PlanDay, raw string, warn bool) (string, bool, workout.PlanDay, []validate.Finding) {
	result, accepted, pd, findings := a.submit(day, decided, raw)
	if !askedRepair(warn, findings) {
		return result, accepted, pd, findings
	}
	fresh := warnings(findings)
	var b strings.Builder
	if accepted {
		b.WriteString("not stored yet. It passes every check, with these warnings:\n")
		writeFindings(&b, fresh)
		b.WriteString("Change it, or submit it again as it is to keep it.")
		return b.String(), false, pd, findings
	}
	b.WriteString(result)
	b.WriteString("Warnings, not refusals; change it or keep it, no warning is sent again:\n")
	writeFindings(&b, fresh)
	return b.String(), false, pd, findings
}

// askedRepair is whether Gate puts the warnings in the result: the round is
// open and the submission has some.
func askedRepair(warn bool, findings []validate.Finding) bool {
	return warn && len(warnings(findings)) > 0
}

// Refused is whether a gate result is a refusal.
func Refused(result string) bool {
	return strings.HasPrefix(result, "refused")
}

// submit judges one day. The day is judged with the week's decided days beside it,
// so a check that spans days (a load going up inside a week) sees them, and
// only this day's findings are returned.
func (a *Agent) submit(day int, decided []workout.PlanDay, raw string) (string, bool, workout.PlanDay, []validate.Finding) {
	var args struct {
		Exercises []workout.PlanExercise `json:"exercises"`
	}
	pd := workout.PlanDay{DayNumber: day, Label: a.Week.DayLabel(day)}
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return "refused: arguments are not valid JSON: " + err.Error(), false, pd, nil
	}
	pd.Exercises = args.Exercises
	week := append(append([]workout.PlanDay{}, decided...), pd)
	filled := Fill(week[len(week)-1:], a.Facts)
	var mine []validate.Finding
	where := fmt.Sprintf("day %d", day)
	for _, f := range validate.Days(week, a.Week.TargetWeek(), a.Facts) {
		if f.Where == where || strings.HasPrefix(f.Where, where+" ") {
			mine = append(mine, f)
		}
	}
	lo, hi := a.Week.ExerciseCountRange(day)
	if hi > 0 {
		// The range decides a day's size, so the validator's budget warning would
		// come back as a demand for the smaller day.
		mine = slices.DeleteFunc(mine, func(f validate.Finding) bool { return f.Check == "session-budget" })
	}
	if hi > 0 && (len(args.Exercises) < lo || len(args.Exercises) > hi) {
		holds := fmt.Sprint(lo)
		if lo != hi {
			// Both ends are known, and ExerciseCount is last week's, so the other end is the budget.
			last := a.Week.ExerciseCount(day)
			holds = fmt.Sprintf("%d (last week) or %d (the budget)", last, lo+hi-last)
		}
		mine = append(mine, validate.Finding{Severity: validate.Error, Check: "shape", Where: where,
			Message: fmt.Sprintf("has %d exercises; this day holds %s", len(args.Exercises), holds)})
	}
	loads := a.Week.Loads(day, decided)
	for i, e := range args.Exercises {
		if load, ok := loads[e.PatternID]; ok && e.TargetWeightKg == nil {
			mine = append(mine, validate.Finding{Severity: validate.Error, Check: "no-load", Where: fmt.Sprintf("day %d slot %d", day, i+1),
				Message: fmt.Sprintf("%s has no load; its line gives %s", e.PatternID, load)})
		}
	}
	if total, dropped := a.Week.Swaps(day, week); total > daycontext.MaxSwapsPerWeek && len(dropped) > 0 {
		// The refusal names what to keep as well as what went: told only the
		// one dropped, the model drops another from a list it has not got.
		keep, free := a.Week.KeptMovements(day)
		which := fmt.Sprintf("keep last week's day %d", day)
		if free > 0 && free < len(keep) {
			which = fmt.Sprintf("keep %d of last week's day %d", len(keep)-free, day)
		}
		mine = append(mine, validate.Finding{Severity: validate.Error, Check: "swaps", Where: where,
			Message: fmt.Sprintf("drops %s from last week's day %d; with the earlier days the week swaps %d, at most %d beyond pain or a hold: %s: %s",
				strings.Join(dropped, ", "), day, total, daycontext.MaxSwapsPerWeek, which, strings.Join(keep, ", ")),
			Key: strings.Join(dropped, ",")})
	}
	if validate.Errors(mine) == 0 {
		msg := "accepted"
		if len(filled) > 0 {
			msg += "; implement filled where only one is legal: " + strings.Join(filled, "; ")
		}
		return msg, true, pd, mine
	}
	var b strings.Builder
	b.WriteString("refused. Fix these and submit the whole day again:\n")
	for _, f := range mine {
		if f.Severity == validate.Error {
			fmt.Fprintf(&b, "- %s: %s\n", f.Where, f.Message)
		}
	}
	return b.String(), false, pd, mine
}

func (a *Agent) log(day int, t Turn) {
	if a.Log == nil {
		return
	}
	a.Log(fmt.Sprintf("day %d turn %d  sent~%4d room=%4d prompt=%4d completion=%4d (reasoning %4d)  %-15s result=%4d tok  errors=%d %s",
		day, t.N, t.Estimate, t.MaxTokens, t.Usage.PromptTokens, t.Usage.CompletionTokens, t.Reasoning,
		t.Tool, t.ResultTok, validate.Errors(t.Findings), t.Err))
	for _, f := range t.Findings {
		a.Log("    " + f.String())
	}
}

// failedGeneration is what the model wrote in a tool_use_failed 400.
func failedGeneration(body string) string {
	var e struct {
		Error struct {
			FailedGeneration string `json:"failed_generation"`
		} `json:"error"`
	}
	json.Unmarshal([]byte(body), &e)
	return e.Error.FailedGeneration
}

// maxSchemaErrors caps the errors list quoted back, which Groq fills with the
// day's candidate ids.
const maxSchemaErrors = 1500

var errorPath = regexp.MustCompile("`(/[^`]*)`")

// schemaRefusal is what to tell the model after a 400 whose message says the
// tool schema refused its call: Groq's list of errors, and the value it gave
// at each path that resolves in its arguments. "" for any other 400.
func schemaRefusal(body string) string {
	var e struct {
		Error struct {
			Message          string `json:"message"`
			FailedGeneration string `json:"failed_generation"`
		} `json:"error"`
	}
	json.Unmarshal([]byte(body), &e)
	_, errs, ok := strings.Cut(e.Error.Message, "did not match schema: errors: ")
	if !ok {
		return ""
	}
	if len(errs) > maxSchemaErrors {
		errs = errs[:maxSchemaErrors]
	}
	var given []string
	var gen struct {
		Arguments any `json:"arguments"`
	}
	json.Unmarshal([]byte(e.Error.FailedGeneration), &gen)
	if s, ok := gen.Arguments.(string); ok {
		json.Unmarshal([]byte(s), &gen.Arguments)
	}
	seen := map[string]bool{}
	for _, m := range errorPath.FindAllStringSubmatch(errs, -1) {
		if v, ok := scalarAt(gen.Arguments, m[1]); ok && !seen[m[1]] {
			seen[m[1]] = true
			given = append(given, fmt.Sprintf("%s was %s", m[1], v))
		}
	}
	note := "That call never ran: the tool schema refused it: " + errs
	if len(given) > 0 {
		note += ". Given: " + strings.Join(given, "; ")
	}
	return note + ". Nothing was stored. Call again with values the schema allows."
}

// scalarAt is the string, number or bool at a JSON pointer such as /exercises/2/patternId,
// as JSON.
func scalarAt(v any, path string) (string, bool) {
	for _, key := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		switch x := v.(type) {
		case map[string]any:
			v = x[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(x) {
				return "", false
			}
			v = x[i]
		default:
			return "", false
		}
	}
	switch v.(type) {
	case string, float64, bool:
		raw, err := json.Marshal(v)
		return string(raw), err == nil
	}
	return "", false
}

func warnings(fs []validate.Finding) []validate.Finding {
	var out []validate.Finding
	for _, f := range fs {
		if f.Severity == validate.Warn {
			out = append(out, f)
		}
	}
	return out
}

func writeFindings(b *strings.Builder, fs []validate.Finding) {
	for _, f := range fs {
		fmt.Fprintf(b, "- %s: %s\n", f.Where, f.Message)
	}
}

// refusalKey is which slots failed which checks, ignoring the numbers in the
// messages, so a model that changes the load but not the mistake is caught. A
// finding with a Key adds it: dropping a different movement is a different
// mistake, one the model is still working through.
func refusalKey(fs []validate.Finding) string {
	var parts []string
	for _, f := range fs {
		if f.Severity == validate.Error {
			k := f.Check + "@" + f.Where
			if f.Key != "" {
				k += ":" + f.Key
			}
			parts = append(parts, k)
		}
	}
	return strings.Join(parts, ",")
}

func opening(w Week, dayCtx string) []groq.Message {
	return []groq.Message{{Role: "system", Content: w.System()}, {Role: "user", Content: dayCtx}}
}

func toolTokens(tools []groq.Tool) int {
	raw, err := json.Marshal(tools)
	if err != nil {
		return 0
	}
	return tokens.Count(string(raw))
}

// estimate is what a request will count at admission, locally, close to
// Groq's prompt_tokens.
func estimate(msgs []groq.Message, toolTok int) int {
	n := toolTok + tokens.AdmissionOverhead + 16*len(msgs)
	for _, m := range msgs {
		n += tokens.Count(m.Content)
		for _, c := range m.ToolCalls {
			n += tokens.Count(c.Function.Name+c.Function.Arguments) + 8
		}
	}
	return n
}

// FirstTurn is what a day's first request would count at admission, and what
// it leaves of the 8,000-token gate for the reply. cmd/budget asserts it for
// every day; a clean day is this one turn.
func FirstTurn(w Week, day int, decided []workout.PlanDay) (sent, left int, err error) {
	movements, implements := w.Candidates(day)
	if len(movements) == 0 {
		return 0, 0, fmt.Errorf("day %d: %w", day, ErrNoCandidates)
	}
	dayCtx, err := w.DayContext(day, decided)
	if err != nil {
		return 0, 0, err
	}
	sent = estimate(opening(w, dayCtx), toolTokens(toolDefs(movements, implements)))
	return sent, tpm - sent, nil
}
