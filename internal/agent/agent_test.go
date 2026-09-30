package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/validate"
)

type week struct{ ctxCalls, histCalls int }

func (w *week) Target() int      { return 5 }
func (w *week) Label(int) string { return "Push" }
func (w *week) Budget(int) int   { return 2 }
func (w *week) Rules() string    { return "RULES" }
func (w *week) Candidates(int) ([]string, []string) {
	return []string{"incline_chest_press", "lat_pulldown"}, []string{"dumbbell", "pin_stack"}
}
func (w *week) DayContext(day int, decided []model.PlanDay) (string, error) {
	w.ctxCalls++
	return fmt.Sprintf("FACTS day %d, %d decided", day, len(decided)), nil
}
func (w *week) MovementHistory(_ context.Context, id string, n int) (string, error) {
	w.histCalls++
	return fmt.Sprintf("HISTORY %s %d", id, n), nil
}

func facts() validate.Facts {
	return validate.Facts{
		Movements:          map[string]bool{"lat_pulldown": true, "incline_chest_press": true},
		MovementImplements: map[string][]string{"lat_pulldown": {"pin_stack"}, "incline_chest_press": {"dumbbell", "pin_stack"}},
		Implements: map[string]model.Implement{
			"pin_stack": {Rungs: []float64{5}, BeyondStep: 5},
			"dumbbell":  {Rungs: []float64{2.5, 5, 7.5}, BeyondStep: 2.5},
		},
	}
}

// script is a model that answers from a list and records every request.
type script struct {
	replies []any // groq.Completion or error
	got     []groq.Chat
}

func (s *script) Complete(_ context.Context, c groq.Chat) (groq.Completion, groq.RateLimits, error) {
	s.got = append(s.got, c)
	if len(s.got) > len(s.replies) {
		return groq.Completion{}, groq.RateLimits{}, fmt.Errorf("script ran out at call %d", len(s.got))
	}
	switch r := s.replies[len(s.got)-1].(type) {
	case error:
		return groq.Completion{}, groq.RateLimits{}, r
	default:
		return r.(groq.Completion), groq.RateLimits{}, nil
	}
}

func calls(name, args string) groq.Completion {
	c := groq.ToolCall{ID: "call_" + name, Type: "function"}
	c.Function.Name, c.Function.Arguments = name, args
	return groq.Completion{ToolCalls: []groq.ToolCall{c}, Usage: groq.Usage{TotalTokens: 100}}
}

const good = `{"exercises":[
	{"patternId":"incline_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":7.5,"implement":"dumbbell"},
	{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8-10","targetWeightKg":30,"implement":"pin_stack"}]}`

func agentWith(s *script, w *week) *Agent {
	return &Agent{Week: w, Facts: facts(), LLM: s, MaxOut: 2000, MaxTurns: 6}
}

func TestACleanDayIsOneTurnAndTheFactsComeFirst(t *testing.T) {
	s, w := &script{replies: []any{calls("submit_day", good)}}, &week{}
	got, err := agentWith(s, w).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(got.Turns) != 1 || len(s.got) != 1 {
		t.Fatalf("accepted=%v turns=%d calls=%d err=%v", got.Accepted, len(got.Turns), len(s.got), err)
	}
	req := s.got[0]
	if req.Messages[0].Role != "system" || req.Messages[0].Content != "RULES" {
		t.Errorf("system prompt is %+v", req.Messages[0])
	}
	if req.Messages[1].Role != "user" || !strings.HasPrefix(req.Messages[1].Content, "FACTS day 1") {
		t.Errorf("the day's facts are not the first user message: %+v", req.Messages[1])
	}
	if req.ToolChoice != "required" || req.MaxTokens <= 0 || req.MaxTokens > 2000 {
		t.Errorf("tool_choice %q, max tokens %d", req.ToolChoice, req.MaxTokens)
	}
	if len(got.Day.Exercises) != 2 || got.Day.DayNumber != 1 || got.Day.Label != "Push" {
		t.Errorf("stored day %+v", got.Day)
	}
}

// The candidates are what the enums offer: a movement added to the store is
// offered with no code change, and nothing else is.
func TestToolEnumsAreTheDaysCandidates(t *testing.T) {
	s := &script{replies: []any{calls("submit_day", good)}}
	agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	names := map[string]string{}
	for _, tool := range s.got[0].Tools {
		names[tool.Function.Name] = string(tool.Function.Parameters)
	}
	if len(names) != 2 || names["get_history"] == "" || names["submit_day"] == "" {
		t.Fatalf("tools offered: %v", names)
	}
	for _, p := range []string{names["get_history"], names["submit_day"]} {
		var v any
		if err := json.Unmarshal([]byte(p), &v); err != nil {
			t.Errorf("schema is not JSON: %v", err)
		}
	}
	if !strings.Contains(names["submit_day"], `"enum":["incline_chest_press","lat_pulldown"]`) {
		t.Errorf("movement enum is not the candidates: %s", names["submit_day"])
	}
	// MOVEMENTS lists the ids already; the enum was ~120 tokens a turn for a
	// tool week 5 never called.
	if strings.Contains(names["get_history"], "enum") {
		t.Errorf("get_history repeats the movement list: %s", names["get_history"])
	}
	if !strings.Contains(names["submit_day"], `"enum":["dumbbell","pin_stack"]`) {
		t.Errorf("implement enum is not the candidates': %s", names["submit_day"])
	}
}

func TestARefusalNamesTheFixAndTheRetryCarriesTheCall(t *testing.T) {
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	s := &script{replies: []any{calls("submit_day", offRung), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	if n := validate.Errors(got.Turns[0].Findings); n == 0 {
		t.Fatal("37.5 on a 5kg pin stack was not refused")
	}
	msgs := s.got[1].Messages
	asst, tool := msgs[len(msgs)-2], msgs[len(msgs)-1]
	if asst.Role != "assistant" || len(asst.ToolCalls) != 1 || asst.ToolCalls[0].ID != "call_submit_day" {
		t.Errorf("the refused call is not echoed back: %+v", asst)
	}
	if tool.Role != "tool" || tool.ToolCallID != "call_submit_day" || !strings.HasPrefix(tool.Content, "refused") ||
		!strings.Contains(tool.Content, "day 1 slot 2") {
		t.Errorf("the refusal does not say where: %+v", tool)
	}
}

func TestTheSameRefusalTwiceStops(t *testing.T) {
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	offAgain := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":32`, 1)
	s := &script{replies: []any{calls("submit_day", offRung), calls("submit_day", offAgain), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err == nil || got.Accepted || len(s.got) != 2 {
		t.Fatalf("a model repeating one mistake was sent %d requests (err %v); want a stop after 2", len(s.got), err)
	}
}

func TestWarningsGoBackOnceThenTheModelDecides(t *testing.T) {
	var day1 struct{ Exercises []model.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []model.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	s := &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	back := s.got[1].Messages[len(s.got[1].Messages)-1].Content
	if !strings.HasPrefix(back, "not stored yet") || !strings.Contains(back, "day 4") {
		t.Errorf("the warning did not reach the model: %q", back)
	}
}

// Week 5 day 3: a refused submission tripped the anchor warning, the refusal
// hid it, and the fixed day then came back for that same warning, one more turn
// at ~5k. The refusal carries it now, and it is not sent a second time.
func TestARefusalCarriesTheWarningsAndTheFixedDayPassesSilently(t *testing.T) {
	f := facts()
	f.ExercisesPerDay = map[int]int{1: 1} // a two-exercise day 1 trips session-budget
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	s := &script{replies: []any{calls("submit_day", offRung), calls("submit_day", good)}}
	a := agentWith(s, &week{})
	a.Facts = f
	got, err := a.Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	r := got.Turns[0].Result
	if !strings.HasPrefix(r, "refused") || !strings.Contains(r, "day 1 slot 2") || !strings.Contains(r, "session budget") {
		t.Errorf("the refusal does not carry the warning beside the fix: %q", r)
	}
	if got.Turns[1].Result != "accepted" {
		t.Errorf("a warning already shown came back: %q", got.Turns[1].Result)
	}
}

// One warning round per day: a check that first trips after the round passes
// silently, because a second round re-sends the whole day for a judgement call.
func TestAfterTheWarningRoundANewCheckPassesSilently(t *testing.T) {
	var day1 struct{ Exercises []model.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []model.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	f := facts()
	f.ExercisesPerDay = map[int]int{4: 1}
	lighter := strings.Replace(good, `"targetWeightKg":7.5`, `"targetWeightKg":5`, 1)
	s := &script{replies: []any{calls("submit_day", lighter), calls("submit_day", good)}}
	a := agentWith(s, &week{})
	a.Facts = f
	got, err := a.Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	if r := got.Turns[0].Result; !strings.Contains(r, "session budget") {
		t.Errorf("first warning: %q", r)
	}
	if got.Turns[1].Result != "accepted" {
		t.Errorf("the copy should pass silently after the round: %q", got.Turns[1].Result)
	}
}

func TestTheWholeDayIsChecked(t *testing.T) {
	one := `{"exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8","targetWeightKg":30,"implement":"pin_stack"}]}`
	s := &script{replies: []any{calls("submit_day", one), calls("submit_day", "{not json"), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 3 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	if r := got.Turns[0].Result; !strings.Contains(r, "has 1 exercises; this day holds 2") {
		t.Errorf("a short day was not refused for its length: %q", r)
	}
	if r := got.Turns[1].Result; !strings.HasPrefix(r, "refused: arguments are not valid JSON") {
		t.Errorf("bad JSON: %q", r)
	}
}

func TestHistoryAndUnknownToolsAreAnsweredNotFatal(t *testing.T) {
	w := &week{}
	s := &script{replies: []any{
		calls("get_history", `{"movement_id":"lat_pulldown","weeks":6}`),
		calls("get_day_context", `{}`),
		groq.Completion{Content: "thinking out loud"},
		calls("submit_day", good),
	}}
	got, err := agentWith(s, w).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 4 {
		t.Fatalf("accepted=%v calls=%d err=%v", got.Accepted, len(s.got), err)
	}
	if got.Turns[0].Result != "HISTORY lat_pulldown 6" || w.histCalls != 1 {
		t.Errorf("get_history returned %q", got.Turns[0].Result)
	}
	if !strings.Contains(got.Turns[1].Result, `no tool "get_day_context"`) {
		t.Errorf("an unknown tool: %q", got.Turns[1].Result)
	}
	last := s.got[3].Messages[len(s.got[3].Messages)-1]
	if last.Role != "user" || !strings.Contains(last.Content, "submit_day") {
		t.Errorf("a turn with no tool call was not nudged: %+v", last)
	}
}

func TestAToolCallThatDidNotParseIsRetried(t *testing.T) {
	failed := &groq.APIError{Status: 400, Body: `{"error":{"code":"tool_use_failed","failed_generation":""}}`}
	s := &script{replies: []any{failed, calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(got.Turns) != 2 || got.Turns[0].Err == "" {
		t.Fatalf("accepted=%v turns=%d err=%v", got.Accepted, len(got.Turns), err)
	}
	// Groq charges the failed call; the run must too, or the cap cannot see it.
	f := got.Turns[0]
	if f.Estimate == 0 || f.Usage.TotalTokens != f.Estimate {
		t.Errorf("a failed call was not charged: estimate %d, charged %d", f.Estimate, f.Usage.TotalTokens)
	}
	wrote := &groq.APIError{Status: 400, Body: `{"error":{"code":"tool_use_failed","failed_generation":"| # | Exercise | Load |"}}`}
	s = &script{replies: []any{wrote, calls("submit_day", good)}}
	a := agentWith(s, &week{})
	got, _ = a.Plan(context.Background(), 1, nil)
	if f := got.Turns[0]; f.Usage.CompletionTokens == 0 || a.Spent < f.Usage.TotalTokens+got.Turns[1].Usage.TotalTokens {
		t.Errorf("what a failed call wrote was not charged: %+v, spent %d", f.Usage, a.Spent)
	}
	other := &groq.APIError{Status: 400, Body: `{"error":{"code":"invalid_request_error"}}`}
	s = &script{replies: []any{other}}
	if _, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil); err == nil || len(s.got) != 1 {
		t.Errorf("any other 400 must end the day, not be retried: %d requests, err %v", len(s.got), err)
	}
}

func TestTheCapStopsBeforeSending(t *testing.T) {
	s := &script{replies: []any{calls("submit_day", good)}}
	a := agentWith(s, &week{})
	a.Cap = 1000
	if _, err := a.Plan(context.Background(), 1, nil); !errors.Is(err, ErrCap) || len(s.got) != 0 {
		t.Fatalf("sent %d requests past the cap (err %v)", len(s.got), err)
	}
	// Spent carries across days, so a run's cap covers every day it plans.
	s = &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
	a = agentWith(s, &week{})
	a.Cap = 2000 + 400
	if _, err := a.Plan(context.Background(), 1, nil); err != nil {
		t.Fatal(err)
	}
	if a.Spent != 100 {
		t.Errorf("spent %d, want the reply's 100", a.Spent)
	}
}

func TestTurnsAreCapped(t *testing.T) {
	var replies []any
	for i := 0; i < 10; i++ {
		replies = append(replies, calls("get_history", `{"movement_id":"lat_pulldown"}`))
	}
	s := &script{replies: replies}
	a := agentWith(s, &week{})
	a.MaxTurns = 3
	if _, err := a.Plan(context.Background(), 1, nil); err == nil || len(s.got) != 3 {
		t.Fatalf("%d requests for a 3-turn cap (err %v)", len(s.got), err)
	}
}

// A decided day's own findings are not this day's to fix: day 4 must not be
// refused for a mistake on day 1 that nothing in day 4 can change.
func TestOnlyThisDaysFindingsCount(t *testing.T) {
	bad := []model.PlanDay{{DayNumber: 1, Label: "Push", Exercises: []model.PlanExercise{
		{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "8", TargetWeightKg: kgp(37.5), Implement: "pin_stack"},
	}}}
	if validate.Errors(validate.Days(bad, 5, facts())) == 0 {
		t.Fatal("fixture: day 1 should fail on its own")
	}
	day4 := `{"exercises":[
		{"patternId":"incline_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":5,"implement":"dumbbell"},
		{"patternId":"lat_pulldown","targetSets":3,"targetReps":"10","targetWeightKg":30,"implement":"pin_stack"}]}`
	s := &script{replies: []any{calls("submit_day", day4), calls("submit_day", day4)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 4, bad)
	if err != nil || !got.Accepted {
		t.Fatalf("day 4 blamed for day 1: accepted=%v err=%v findings=%v", got.Accepted, err, got.Turns[0].Findings)
	}
	for _, turn := range got.Turns {
		for _, f := range turn.Findings {
			if strings.HasPrefix(f.Where, "day 1") {
				t.Errorf("day 1's finding shown to day 4: %v", f)
			}
		}
	}
}

func kgp(x float64) *float64 { return &x }
