package generate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/tokens"
	"workouter-api/internal/validate"
)

// NotesBuilder is what agent 2 needs from the week. *prompt.Context is the
// real one.
type NotesBuilder interface {
	Notes(days []model.PlanDay) (prompt.Request, validate.NoteFacts, error)
}

// Writer is agent 2: it writes the notes for a week agent 1 decided and the
// validator passed. It sees the decisions and the facts behind them, never the
// rules that made them, and code merges what it writes -- so it cannot change a
// number (design §4).
type Writer struct {
	Week        NotesBuilder
	LLM         Completer
	Effort      string
	Repairs     int
	Temperature *float64
	Seed        *int
	Wait        func(context.Context) error
	Log         func(string)
}

// Notes is agent 2's reply: coachNotes and a note per slot key.
type Notes struct {
	Coach  string            `json:"coachNotes"`
	BySlot map[string]string `json:"notes"`
}

// NotesResult is the notes and how they were reached.
type NotesResult struct {
	Notes    Notes
	Calls    []Call
	Findings []validate.Finding
}

// Run writes the notes for days, repairing from the checks' findings up to
// Repairs times. It is one request for the whole week: the coachNotes is about
// the week, and a 33-slot week fits the gate with room to write.
func (w *Writer) Run(ctx context.Context, days []model.PlanDay) (NotesResult, error) {
	var res NotesResult
	req, facts, err := w.Week.Notes(days)
	if err != nil {
		return res, fmt.Errorf("notes: %w", err)
	}
	ask := []groq.Message{{Role: "user", Content: req.Text()}}
	msgs := ask
	for attempt := 0; ; attempt++ {
		call := Call{Agent: 2, Attempt: attempt, Sent: msgs}
		for _, m := range msgs {
			call.Content += tokens.Count(m.Content)
		}
		call.MaxTokens = tpm - call.Content - tokens.AdmissionOverhead - extraMessageOverhead*(len(msgs)-1)
		if w.Wait != nil {
			if err := w.Wait(ctx); err != nil {
				return res, err
			}
		}
		comp, _, err := w.LLM.Complete(ctx, groq.Chat{
			Messages: msgs, MaxTokens: call.MaxTokens, ReasoningEffort: w.Effort,
			Temperature: w.Temperature, Seed: w.Seed,
		})
		if err != nil {
			res.Calls = append(res.Calls, call)
			return res, fmt.Errorf("notes, call %d: %w", attempt+1, err)
		}
		call.Usage, call.Finish, call.Reply = comp.Usage, comp.FinishReason, comp.Content
		call.Reasoning, call.Answer = tokens.Count(comp.Reasoning), tokens.Count(comp.Content)

		got, perr := parseNotes(comp.Content)
		if perr != nil {
			call.Findings = []validate.Finding{{Severity: validate.Error, Check: "shape", Where: "reply", Message: perr.Error()}}
		} else {
			call.Findings = validate.Notes(got.Coach, got.BySlot, facts)
		}
		res.Calls = append(res.Calls, call)
		if w.Log != nil {
			logCall(w.Log, "notes", call)
		}

		errs := validate.Errors(call.Findings)
		if errs == 0 {
			res.Notes, res.Findings = got, call.Findings
			return res, nil
		}
		if attempt >= w.Repairs {
			res.Findings = call.Findings
			return res, fmt.Errorf("notes: %d errors after %d repairs, first: %s", errs, w.Repairs, firstError(call.Findings))
		}
		if perr != nil {
			msgs = ask
			continue
		}
		msgs = []groq.Message{ask[0], {Role: "assistant", Content: comp.Content}, {Role: "user", Content: repairNotes(call.Findings)}}
	}
}

func repairNotes(fs []validate.Finding) string {
	var b strings.Builder
	b.WriteString("Those notes cannot be used as written. The checks found:\n")
	for _, f := range fs {
		if f.Severity == validate.Error {
			fmt.Fprintf(&b, "- %s: %s\n", f.Where, f.Message)
		}
	}
	b.WriteString("Reply with the whole JSON object again, in the same shape, with only those notes corrected, and nothing else.")
	return b.String()
}

func parseNotes(content string) (Notes, error) {
	var n Notes
	s := strings.TrimSpace(content)
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j <= i {
		return n, fmt.Errorf("the reply has no JSON object")
	}
	if err := json.Unmarshal([]byte(s[i:j+1]), &n); err != nil {
		return n, fmt.Errorf("the reply is not valid JSON: %v", err)
	}
	if n.BySlot == nil {
		return n, fmt.Errorf(`the reply has no "notes"`)
	}
	return n, nil
}
