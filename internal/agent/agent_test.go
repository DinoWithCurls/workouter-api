package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"workouter-api/internal/groq"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

type week struct {
	ctxCalls, histCalls int
	// swaps is what Swaps answers; swapDays is the days it was asked about.
	swapTotal   int
	swapDropped []string
	swapDays    []workout.PlanDay
	// swapSeq, when set, is what each successive Swaps call drops, in place of
	// swapDropped; the last entry repeats.
	swapSeq   [][]string
	swapCalls int
	// keep and free are what KeptMovements answers.
	keep []string
	free int
	// label is what Label answers; "" is Push.
	label string
	// last is last week's size for the day; 0 is none. The budget is 2.
	last int
	// noRange makes ExerciseCountRange answer 0, 0: no size is known.
	noRange bool
	// noHistory is the movements get_history has nothing for.
	noHistory map[string]bool
	// firstWeek is what FirstWeek answers.
	firstWeek bool
	// loads is what Loads answers; loadsDay and loadsDecided are what it was asked.
	loads        map[string]string
	loadsDay     int
	loadsDecided []workout.PlanDay
}

func labelOrPush(label string) string {
	if label != "" {
		return label
	}
	return "Push"
}

var names = map[string]string{"incline_chest_press": "Incline Chest Press", "lat_pulldown": "Lat Pulldown"}

func (w *week) TargetWeek() int     { return 5 }
func (w *week) FirstWeek() bool     { return w.firstWeek }
func (w *week) DayLabel(int) string { return labelOrPush(w.label) }
func (w *week) ExerciseCount(int) int {
	if w.last > 0 {
		return w.last
	}
	return 2
}
func (w *week) ExerciseCountRange(int) (lo, hi int) {
	if w.noRange {
		return 0, 0
	}
	if w.last == 0 {
		return 2, 2
	}
	return min(w.last, 2), max(w.last, 2)
}
func (w *week) Rules() string  { return "RULES" }
func (w *week) System() string { return "RULES" }
func (w *week) Swaps(_ int, days []workout.PlanDay) (int, []string) {
	w.swapDays = days
	dropped := w.swapDropped
	if len(w.swapSeq) > 0 {
		dropped = w.swapSeq[min(w.swapCalls, len(w.swapSeq)-1)]
		w.swapCalls++
	}
	return w.swapTotal, dropped
}
func (w *week) KeptMovements(int) ([]string, int) { return w.keep, w.free }
func (w *week) Candidates(int) ([]string, []string) {
	return []string{"incline_chest_press", "lat_pulldown"}, []string{"dumbbell", "pin_stack"}
}
func (w *week) DayContext(day int, decided []workout.PlanDay) (string, error) {
	w.ctxCalls++
	return fmt.Sprintf("FACTS day %d, %d decided", day, len(decided)), nil
}
func (w *week) MovementName(id string) string { return names[id] }
func (w *week) MovementHistory(_ context.Context, id string, n int) (string, error) {
	w.histCalls++
	if names[id] == "" {
		return "", fmt.Errorf("no movement %q", id)
	}
	if w.noHistory[id] {
		return "no history", nil
	}
	return fmt.Sprintf("HISTORY %s %d", id, n), nil
}
func (w *week) Loads(day int, decided []workout.PlanDay) map[string]string {
	w.loadsDay, w.loadsDecided = day, decided
	return w.loads
}

func facts() validate.Facts {
	return validate.Facts{
		Movements:          map[string]bool{"lat_pulldown": true, "incline_chest_press": true},
		MovementImplements: map[string][]string{"lat_pulldown": {"pin_stack"}, "incline_chest_press": {"dumbbell", "pin_stack"}},
		Implements: map[string]workout.Implement{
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
		t.Fatalf("accepted=%v turns=%d calls=%d err=%v, want accepted=true turns=1 calls=1 err=nil", got.Accepted, len(got.Turns), len(s.got), err)
	}
	req := s.got[0]
	if req.Messages[0].Role != "system" || req.Messages[0].Content != "RULES" {
		t.Errorf("system prompt is %+v, want role system and content RULES", req.Messages[0])
	}
	if req.Messages[1].Role != "user" || !strings.HasPrefix(req.Messages[1].Content, "FACTS day 1") {
		t.Errorf("the day's facts are not the first user message: got %+v, want a user message starting FACTS day 1", req.Messages[1])
	}
	if req.ToolChoice != "required" || req.MaxTokens <= 0 || req.MaxTokens > 2000 {
		t.Errorf("tool_choice %q, max tokens %d, want required and 1 to 2000", req.ToolChoice, req.MaxTokens)
	}
	if len(got.Day.Exercises) != 2 || got.Day.DayNumber != 1 || got.Day.Label != "Push" {
		t.Errorf("stored day %+v, want 2 exercises, day 1, label Push", got.Day)
	}
}

func TestAnAcceptedDaysNotes(t *testing.T) {
	own := `{"exercises":[
	{"patternId":"incline_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":7.5,"implement":"dumbbell","notes":"x"},
	{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8-10","targetWeightKg":30,"implement":"pin_stack"}]}`
	for _, c := range []struct {
		name      string
		firstWeek bool
		reply     string
		wantNotes []string // per exercise, in order
	}{
		// A first week's exercises have no history to build on, so each says it is for
		// finding the load; code writes the note because submit_day has no field for it.
		{"a first week's day carries the finding-load note", true, good, []string{findingLoadNote, findingLoadNote}},
		{"a week with history adds no note", false, good, []string{"", ""}},
		{"a first week's own note is kept", true, own, []string{"x", findingLoadNote}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, w := &script{replies: []any{calls("submit_day", c.reply)}}, &week{firstWeek: c.firstWeek}
			got, err := agentWith(s, w).Plan(context.Background(), 1, nil)
			if err != nil || !got.Accepted || len(got.Day.Exercises) != len(c.wantNotes) {
				t.Fatalf("accepted=%v exercises=%d err=%v, want accepted=true exercises=%d err=nil", got.Accepted, len(got.Day.Exercises), err, len(c.wantNotes))
			}
			for i, e := range got.Day.Exercises {
				if e.Notes != c.wantNotes[i] {
					t.Errorf("%s notes %q, want %q", e.PatternID, e.Notes, c.wantNotes[i])
				}
			}
		})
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
		t.Fatalf("tools offered: %v, want get_history and submit_day with schemas", names)
	}
	for _, p := range []string{names["get_history"], names["submit_day"]} {
		var v any
		if err := json.Unmarshal([]byte(p), &v); err != nil {
			t.Errorf("schema is not JSON: got err %v, want valid JSON", err)
		}
	}
	if !strings.Contains(names["submit_day"], `"enum":["incline_chest_press","lat_pulldown"]`) {
		t.Errorf("movement enum is not the candidates: want %q in %s", `"enum":["incline_chest_press","lat_pulldown"]`, names["submit_day"])
	}
	// The day's lists name the ids already; the enum would be re-sent on every turn.
	if strings.Contains(names["get_history"], "enum") {
		t.Errorf("get_history repeats the movement list: want no enum in %s", names["get_history"])
	}
	if !strings.Contains(names["submit_day"], `"enum":["dumbbell","pin_stack"]`) {
		t.Errorf("implement enum is not the candidates': want %q in %s", `"enum":["dumbbell","pin_stack"]`, names["submit_day"])
	}
}

func TestARefusalNamesTheFixAndTheRetryCarriesTheCall(t *testing.T) {
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	s := &script{replies: []any{calls("submit_day", offRung), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	if n := validate.Errors(got.Turns[0].Findings); n == 0 {
		t.Fatal("37.5 on a 5kg pin stack was not refused: want at least one error finding")
	}
	msgs := s.got[1].Messages
	asst, tool := msgs[len(msgs)-2], msgs[len(msgs)-1]
	if asst.Role != "assistant" || len(asst.ToolCalls) != 1 || asst.ToolCalls[0].ID != "call_submit_day" {
		t.Errorf("the refused call is not echoed back: got %+v, want an assistant message with one call, call_submit_day", asst)
	}
	if tool.Role != "tool" || tool.ToolCallID != "call_submit_day" || !strings.HasPrefix(tool.Content, "refused") ||
		!strings.Contains(tool.Content, "day 1 slot 2") {
		t.Errorf("the refusal does not say where: got %+v, want a tool message for call_submit_day starting refused and saying day 1 slot 2", tool)
	}
}

// The reasoning text is kept on the turn so a run can say why the model chose
// what it did, and is never part of the next request: only its token count is.
func TestAThoughtIsRecordedAndNeverSentBack(t *testing.T) {
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	const secret = "PRIVATE-REASONING-xyzzy"
	first := calls("submit_day", offRung)
	first.Reasoning = secret
	s := &script{replies: []any{first, calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	if got.Turns[0].Thought != secret || got.Turns[0].Reasoning == 0 || got.Turns[1].Thought != "" {
		t.Errorf("turn thoughts: %q (%d tokens), %q, want the secret with a token count, then none", got.Turns[0].Thought, got.Turns[0].Reasoning, got.Turns[1].Thought)
	}
	b, err := json.Marshal(s.got[1])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secret) {
		t.Errorf("the reasoning went back to the model: want no %q in:\n%s", secret, b)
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
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	s := &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	back := s.got[1].Messages[len(s.got[1].Messages)-1].Content
	if !strings.HasPrefix(back, "not stored yet") || !strings.Contains(back, "day 4") {
		t.Errorf("the warning did not reach the model: got %q, want prefix %q and \"day 4\" in it", back, "not stored yet")
	}
}

// On the last turn there is no turn left to answer the warnings, so a day that
// passes is kept with them; one turn earlier it goes back first.
func TestAWarnedDayOnTheLastTurnIsKept(t *testing.T) {
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}

	s := &script{replies: []any{calls("submit_day", good)}}
	a := agentWith(s, &week{})
	a.MaxTurns = 1
	got, err := a.Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(got.Turns) != 1 {
		t.Fatalf("one turn: accepted=%v turns=%d err=%v, want accepted=true turns=1 err=nil", got.Accepted, len(got.Turns), err)
	}

	s = &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
	a = agentWith(s, &week{})
	a.MaxTurns = 2
	got, err = a.Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(got.Turns) != 2 {
		t.Fatalf("two turns: accepted=%v turns=%d err=%v, want accepted=true turns=2 err=nil", got.Accepted, len(got.Turns), err)
	}
	if !strings.HasPrefix(got.Turns[0].Result, "not stored yet") {
		t.Errorf("the first of two turns was not held for its warning: got %q, want prefix %q", got.Turns[0].Result, "not stored yet")
	}
}

// A refused submission that trips the anchor warning carries it in the refusal,
// so the fixed day does not come back for that same warning, and it is not sent
// a second time.
func TestARefusalCarriesTheWarningsAndTheFixedDayPassesSilently(t *testing.T) {
	f := facts()
	f.ExercisesPerDay = map[int]int{1: 1} // a two-exercise day 1 trips session-budget
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	s := &script{replies: []any{calls("submit_day", offRung), calls("submit_day", good)}}
	a := agentWith(s, &week{noRange: true})
	a.Facts = f
	got, err := a.Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	r := got.Turns[0].Result
	if !strings.HasPrefix(r, "refused") || !strings.Contains(r, "day 1 slot 2") || !strings.Contains(r, "session budget") {
		t.Errorf("the refusal does not carry the warning beside the fix: got %q, want prefix refused with \"day 1 slot 2\" and \"session budget\" in it", r)
	}
	if got.Turns[1].Result != "accepted" {
		t.Errorf("a warning already shown came back: got %q, want %q", got.Turns[1].Result, "accepted")
	}
}

// One warning round per day: a check that first trips after the round passes
// silently, because a second round re-sends the whole day for a judgement call.
func TestAfterTheWarningRoundANewCheckPassesSilently(t *testing.T) {
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	f := facts()
	f.ExercisesPerDay = map[int]int{4: 1}
	lighter := strings.Replace(good, `"targetWeightKg":7.5`, `"targetWeightKg":5`, 1)
	s := &script{replies: []any{calls("submit_day", lighter), calls("submit_day", good)}}
	a := agentWith(s, &week{noRange: true})
	a.Facts = f
	got, err := a.Plan(context.Background(), 4, decided)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	if r := got.Turns[0].Result; !strings.Contains(r, "session budget") {
		t.Errorf("first warning: got %q, want \"session budget\" in it", r)
	}
	if got.Turns[1].Result != "accepted" {
		t.Errorf("the copy should pass silently after the round: got %q, want %q", got.Turns[1].Result, "accepted")
	}
}

func TestTheWholeDayIsChecked(t *testing.T) {
	one := `{"exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8","targetWeightKg":30,"implement":"pin_stack"}]}`
	s := &script{replies: []any{calls("submit_day", one), calls("submit_day", "{not json"), calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 3 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=3 err=nil", got.Accepted, len(s.got), err)
	}
	if r := got.Turns[0].Result; !strings.Contains(r, "has 1 exercises; this day holds 2") {
		t.Errorf("a short day was not refused for its length: got %q, want \"has 1 exercises; this day holds 2\" in it", r)
	}
	if r := got.Turns[1].Result; !strings.HasPrefix(r, "refused: arguments are not valid JSON") {
		t.Errorf("bad JSON: got %q, want prefix \"refused: arguments are not valid JSON\"", r)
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
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=4 err=nil", got.Accepted, len(s.got), err)
	}
	if got.Turns[0].Result != "HISTORY lat_pulldown 6" || w.histCalls != 1 {
		t.Errorf("get_history returned %q after %d lookups, want %q after 1", got.Turns[0].Result, w.histCalls, "HISTORY lat_pulldown 6")
	}
	if !strings.Contains(got.Turns[1].Result, `no tool "get_day_context"`) {
		t.Errorf("an unknown tool: got %q, want %q in it", got.Turns[1].Result, `no tool "get_day_context"`)
	}
	last := s.got[3].Messages[len(s.got[3].Messages)-1]
	if last.Role != "user" || !strings.Contains(last.Content, "submit_day") {
		t.Errorf("a turn with no tool call was not nudged: got %+v, want a user message naming submit_day", last)
	}
}

func TestAToolCallThatDidNotParseIsRetried(t *testing.T) {
	failed := &groq.APIError{Status: 400, Body: `{"error":{"code":"tool_use_failed","failed_generation":""}}`}
	s := &script{replies: []any{failed, calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(got.Turns) != 2 || got.Turns[0].Err == "" {
		t.Fatalf("accepted=%v turns=%d err=%v, want accepted=true turns=2 err=nil and an error on the first turn", got.Accepted, len(got.Turns), err)
	}
	// Groq charges the failed call; the run must too, or the cap cannot see it.
	f := got.Turns[0]
	if f.Estimate == 0 || f.Usage.TotalTokens != f.Estimate {
		t.Errorf("a failed call was not charged: estimate %d, charged %d, want a nonzero estimate, charged in full", f.Estimate, f.Usage.TotalTokens)
	}
	wrote := &groq.APIError{Status: 400, Body: `{"error":{"code":"tool_use_failed","failed_generation":"| # | Exercise | Load |"}}`}
	s = &script{replies: []any{wrote, calls("submit_day", good)}}
	a := agentWith(s, &week{})
	got, _ = a.Plan(context.Background(), 1, nil)
	if f := got.Turns[0]; f.Usage.CompletionTokens == 0 || a.Spent < f.Usage.TotalTokens+got.Turns[1].Usage.TotalTokens {
		t.Errorf("what a failed call wrote was not charged: %+v, spent %d, want completion tokens and spent at least both turns' totals", f.Usage, a.Spent)
	}
	other := &groq.APIError{Status: 400, Body: `{"error":{"code":"invalid_request_error"}}`}
	s = &script{replies: []any{other}}
	if _, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil); err == nil || len(s.got) != 1 {
		t.Errorf("any other 400 must end the day, not be retried: %d requests, err %v, want 1 request and an error", len(s.got), err)
	}
}

// schemaBody is Groq's 400 for a call the tool schema refused: the errors list
// in the message, the call as written in failed_generation.
func schemaBody(t *testing.T, errs, generation string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"error": map[string]string{
		"message":           "Tool call validation failed: tool call validation failed: parameters for tool submit_day did not match schema: errors: " + errs,
		"type":              "invalid_request_error",
		"code":              "tool_use_failed",
		"failed_generation": generation,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestASchemaRefusalIsToldToTheModelBeforeTheRetry(t *testing.T) {
	errs := "[`/exercises/1/patternId`: value must be one of 'incline_chest_press', 'lat_pulldown', `/exercises/0/targetSets`: got string, want integer]"
	gen := `{"name": "submit_day", "arguments": {"exercises": [{"patternId": "incline_chest_press", "targetSets": "three"}, {"patternId": "seated_row"}]}}`
	refused := &groq.APIError{Status: 400, Body: schemaBody(t, errs, gen)}
	s := &script{replies: []any{refused, calls("submit_day", good)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v requests=%d err=%v, want accepted=true requests=2 err=nil", got.Accepted, len(s.got), err)
	}
	before, after := s.got[0].Messages, s.got[1].Messages
	if len(after) != len(before)+1 {
		t.Fatalf("the retry carries %d messages, want the first request's %d and one more", len(after), len(before))
	}
	last := after[len(after)-1]
	if last.Role != "user" {
		t.Errorf("the note is a %q message, want user", last.Role)
	}
	for _, want := range []string{
		"That call never ran: the tool schema refused it: " + errs,
		`/exercises/1/patternId was "seated_row"`,
		`/exercises/0/targetSets was "three"`,
		"Nothing was stored. Call again with values the schema allows.",
	} {
		if !strings.Contains(last.Content, want) {
			t.Errorf("want %q in the note:\n%s", want, last.Content)
		}
	}
}

func TestASchemaRefusalNoteIsCappedAndNeedsNoValueToBeNamed(t *testing.T) {
	long := "[`/exercises/0/patternId`: value must be one of " + strings.Repeat("'lat_pulldown', ", 400) + "]"
	// failed_generation that is not JSON names no value, and the list still goes back.
	refused := &groq.APIError{Status: 400, Body: schemaBody(t, long, "| a table |")}
	note := schemaRefusal(refused.Body)
	if !strings.HasPrefix(note, "That call never ran") || strings.Contains(note, "Given:") {
		t.Errorf("note %q, want the refusal and no Given clause", note)
	}
	if n := len(note); n > maxSchemaErrors+200 {
		t.Errorf("note is %d characters, want the list capped near %d", n, maxSchemaErrors)
	}
	// arguments as a JSON string, as some models write them.
	str := schemaBody(t, "[`/exercises/0/patternId`: value must be one of 'a']", `{"name":"submit_day","arguments":"{\"exercises\":[{\"patternId\":\"b\"}]}"}`)
	if note := schemaRefusal(str); !strings.Contains(note, `/exercises/0/patternId was "b"`) {
		t.Errorf("note %q, want the value out of string arguments", note)
	}
	// A path past the end of the list names no value and does not panic.
	past := schemaBody(t, "[`/exercises/1/patternId`: value must be one of 'a']", `{"name":"submit_day","arguments":{"exercises":[{"patternId":"b"}]}}`)
	if note := schemaRefusal(past); !strings.HasPrefix(note, "That call never ran") || strings.Contains(note, "Given:") {
		t.Errorf("note %q, want the refusal and no Given clause", note)
	}
}

func TestACallThatDidNotParseIsRetriedWithTheMessagesAsTheyWere(t *testing.T) {
	for name, body := range map[string]string{
		"no message":     `{"error":{"code":"tool_use_failed","failed_generation":"{\"name\": \"submit_day\", \"arguments\": {"}}`,
		"another reason": `{"error":{"message":"Failed to parse tool call arguments as JSON","code":"tool_use_failed","failed_generation":"{\"name\": \"submit_day\", \"arguments\": {"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := &script{replies: []any{&groq.APIError{Status: 400, Body: body}, calls("submit_day", good)}}
			if got, err := agentWith(s, &week{}).Plan(context.Background(), 1, nil); err != nil || !got.Accepted || len(s.got) != 2 {
				t.Fatalf("accepted=%v requests=%d err=%v, want accepted=true requests=2 err=nil", got.Accepted, len(s.got), err)
			}
			if a, b := s.got[0].Messages, s.got[1].Messages; len(a) != len(b) {
				t.Errorf("the retry carries %d messages, want the first request's %d", len(b), len(a))
			}
		})
	}
}

func TestTheCapStopsBeforeSending(t *testing.T) {
	s := &script{replies: []any{calls("submit_day", good)}}
	a := agentWith(s, &week{})
	a.Cap = 1000
	if _, err := a.Plan(context.Background(), 1, nil); !errors.Is(err, ErrCap) || len(s.got) != 0 {
		t.Fatalf("sent %d requests past the cap (err %v), want 0 requests and ErrCap", len(s.got), err)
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
		t.Fatalf("%d requests for a 3-turn cap (err %v), want 3 requests and an error", len(s.got), err)
	}
}

// A decided day's own findings are not this day's to fix: day 4 must not be
// refused for a mistake on day 1 that nothing in day 4 can change.
func TestOnlyThisDaysFindingsCount(t *testing.T) {
	bad := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: []workout.PlanExercise{
		{PatternID: "lat_pulldown", TargetSets: 3, TargetReps: "8", TargetWeightKg: kgp(37.5), Implement: "pin_stack"},
	}}}
	if validate.Errors(validate.Days(bad, 5, facts())) == 0 {
		t.Fatal("fixture: day 1 should fail on its own: want at least one error finding")
	}
	day4 := `{"exercises":[
		{"patternId":"incline_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":5,"implement":"dumbbell"},
		{"patternId":"lat_pulldown","targetSets":3,"targetReps":"10","targetWeightKg":30,"implement":"pin_stack"}]}`
	s := &script{replies: []any{calls("submit_day", day4), calls("submit_day", day4)}}
	got, err := agentWith(s, &week{}).Plan(context.Background(), 4, bad)
	if err != nil || !got.Accepted {
		t.Fatalf("day 4 blamed for day 1: accepted=%v err=%v findings=%v, want accepted=true err=nil", got.Accepted, err, got.Turns[0].Findings)
	}
	for _, turn := range got.Turns {
		for _, f := range turn.Findings {
			if strings.HasPrefix(f.Where, "day 1") {
				t.Errorf("day 1's finding shown to day 4: want none for day 1 in: %v", f)
			}
		}
	}
}

// A day that would take the week past its swaps is refused with the ids it
// drops; one inside the allowance, or one that drops nothing itself because the
// earlier days spent the swaps, is accepted.
func TestSubmitRefusesASwapThatPassesTheWeeksAllowance(t *testing.T) {
	earlier := []workout.PlanDay{{DayNumber: 1, Label: "Push"}}
	for _, tc := range []struct {
		name    string
		total   int
		dropped []string
		refused bool
	}{
		{"over, and this day drops", 3, []string{"dumbbell_fly", "lateral_raise"}, true},
		{"at the allowance", 2, []string{"dumbbell_fly"}, false},
		{"over, but earlier days did it", 3, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &week{swapTotal: tc.total, swapDropped: tc.dropped, keep: []string{"dumbbell_fly", "lateral_raise", "cable_fly"}}
			s := &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
			got, err := agentWith(s, w).Plan(context.Background(), 2, earlier)
			if tc.refused {
				// The mock keeps answering the same; the repeat stops the run.
				if err == nil || got.Accepted {
					t.Errorf("accepted=%v err=%v, want not accepted and an error", got.Accepted, err)
				}
				want := "- day 2: drops dumbbell_fly, lateral_raise from last week's day 2; with the earlier days the week swaps 3, at most 2 beyond pain or a hold: keep last week's day 2: dumbbell_fly, lateral_raise, cable_fly"
				if r := got.Turns[0].Result; !strings.Contains(r, want) {
					t.Errorf("got %q, want %q in it", r, want)
				}
			} else if err != nil || !got.Accepted || len(s.got) != 1 {
				t.Errorf("accepted=%v calls=%d err=%v, want accepted=true calls=1 err=nil", got.Accepted, len(s.got), err)
			}
			// The week asked about is the decided days plus the submitted one.
			if len(w.swapDays) != 2 || w.swapDays[0].DayNumber != 1 || w.swapDays[1].DayNumber != 2 || len(w.swapDays[1].Exercises) != 2 {
				t.Errorf("Swaps asked about %+v, want days 1 and 2, day 2 with 2 exercises", w.swapDays)
			}
		})
	}
}

// The refusal says how many of last week's movements a smaller day may let go.
func TestASwapsRefusalSaysHowManyToKeepWhenTheDayMayDropSome(t *testing.T) {
	w := &week{swapTotal: 3, swapDropped: []string{"dumbbell_fly"}, keep: []string{"a", "b", "c", "d", "e"}, free: 2}
	got, _ := agentWith(&script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}, w).Plan(context.Background(), 2, nil)
	if want := "keep 3 of last week's day 2: a, b, c, d, e"; !strings.Contains(got.Turns[0].Result, want) {
		t.Errorf("got %q, want %q in it", got.Turns[0].Result, want)
	}
}

// Dropping a different movement on the next try is not the same mistake and
// does not stop the day; dropping the same one twice is and does.
func TestTwoSwapsRefusalsStopTheDayOnlyWhenTheDropIsTheSame(t *testing.T) {
	earlier := []workout.PlanDay{{DayNumber: 1, Label: "Push"}}
	for _, tc := range []struct {
		name string
		seq  [][]string
		stop bool
	}{
		{"a different drop each time", [][]string{{"dumbbell_fly"}, {"lateral_raise"}, nil}, false},
		{"the same drop twice", [][]string{{"dumbbell_fly"}, {"dumbbell_fly"}}, true},
		{"a drop that grows is another", [][]string{{"dumbbell_fly"}, {"dumbbell_fly", "lateral_raise"}, nil}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &week{swapTotal: 3, swapSeq: tc.seq, keep: []string{"dumbbell_fly", "lateral_raise"}}
			s := &script{replies: []any{calls("submit_day", good), calls("submit_day", good), calls("submit_day", good)}}
			got, err := agentWith(s, w).Plan(context.Background(), 2, earlier)
			if tc.stop != errors.Is(err, ErrNotConverged) || got.Accepted == tc.stop {
				t.Errorf("accepted=%v err=%v, want accepted=%v and ErrNotConverged=%v", got.Accepted, err, !tc.stop, tc.stop)
			}
		})
	}
}

func kgp(x float64) *float64 { return &x }

// steps runs a day and returns the lines the agent reported.
func steps(t *testing.T, w *week, replies ...any) []string {
	t.Helper()
	var lines []string
	a := agentWith(&script{replies: replies}, w)
	a.MaxTurns = 10
	a.Step = func(day int, text string) { lines = append(lines, fmt.Sprintf("%d: %s", day, text)) }
	a.Plan(context.Background(), 3, nil)
	return lines
}

func TestAPlanningRunReportsItsStepsInPlainWords(t *testing.T) {
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	got := steps(t, &week{noHistory: map[string]bool{"incline_chest_press": true}},
		calls("get_history", `{"movement_id":"lat_pulldown"}`),
		calls("get_history", `{"movement_id":"lat_pulldown","weeks":3}`),
		calls("get_history", `{"movement_id":"incline_chest_press","weeks":4}`),
		calls("get_history", `{"movement_id":"ghost"}`),
		calls("get_history", `not json`),
		groq.Completion{Content: "thinking out loud"},
		calls("submit_day", offRung),
		calls("submit_day", good))
	want := []string{
		"3: Planning Day 3 · Push",
		"3: Looked up 6 weeks of Lat Pulldown",
		"3: Looked up 3 weeks of Lat Pulldown",
		"3: No history yet for Incline Chest Press",
		"3: No history yet for that movement",
		"3: Checked the plan: the load on Lat Pulldown is not a weight the gym has. Fixing it.",
		"3: Day 3 accepted: 2 exercises",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("steps:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, line := range got {
		for _, leak := range []string{"lat_pulldown", "incline_chest_press", "37.5", "rung of", "pin_stack"} {
			if strings.Contains(line, leak) {
				t.Errorf("step %q carries %q, which is for the model: want no %q", line, leak, leak)
			}
		}
	}
}

func TestADayWithNoTypeIsPlanningItsNumber(t *testing.T) {
	got := steps(t, &week{label: "Day 3"}, calls("submit_day", good))
	if len(got) < 1 || got[0] != "3: Planning Day 3" {
		t.Errorf("steps: %v, want first line %q", got, "3: Planning Day 3")
	}
}

// A day that passes with warnings goes back to the model once and is not yet
// accepted, so it reports nothing until the second submit.
func TestADayHeldBackForWarningsIsNotReportedAccepted(t *testing.T) {
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	var lines []string
	a := agentWith(&script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}, &week{})
	a.Step = func(day int, text string) { lines = append(lines, text) }
	if _, err := a.Plan(context.Background(), 4, decided); err != nil {
		t.Fatal(err)
	}
	if want := "Planning Day 4 · Push|Day 4 accepted: 2 exercises"; strings.Join(lines, "|") != want {
		t.Errorf("steps %q, want %q", strings.Join(lines, "|"), want)
	}
}

func TestARefusalNamesWhatBrokeInTwoPhrasesAndCountsTheRest(t *testing.T) {
	pd := workout.PlanDay{DayNumber: 3, Exercises: []workout.PlanExercise{{PatternID: "incline_chest_press"}, {PatternID: "lat_pulldown"}}}
	errf := func(check, where string) validate.Finding {
		return validate.Finding{Severity: validate.Error, Check: check, Where: where, Message: "RAW MESSAGE FOR THE MODEL"}
	}
	for _, c := range []struct {
		name string
		fs   []validate.Finding
		want string
	}{
		{"one", []validate.Finding{errf("rung", "day 3 slot 2")},
			"Checked the plan: the load on Lat Pulldown is not a weight the gym has. Fixing it."},
		{"two", []validate.Finding{errf("rung", "day 3 slot 2"), errf("reps", "day 3 slot 1")},
			"Checked the plan: the load on Lat Pulldown is not a weight the gym has and the reps on Incline Chest Press are not valid. Fixing it."},
		{"three", []validate.Finding{errf("rung", "day 3 slot 2"), errf("reps", "day 3 slot 1"), errf("sets", "day 3 slot 1")},
			"Checked the plan: the load on Lat Pulldown is not a weight the gym has, the reps on Incline Chest Press are not valid and 1 more. Fixing it."},
		{"the same thing twice is one", []validate.Finding{errf("rung", "day 3 slot 2"), errf("rung", "day 3 slot 2")},
			"Checked the plan: the load on Lat Pulldown is not a weight the gym has. Fixing it."},
		{"a day-level check names no exercise", []validate.Finding{errf("shape", "day 3"), errf("duplicate", "day 3")},
			"Checked the plan: the day has the wrong number of exercises and an exercise is in the day twice. Fixing it."},
		{"a slot that is not there", []validate.Finding{errf("load", "day 3 slot 9")},
			"Checked the plan: an exercise has no load. Fixing it."},
		{"unknown checks are counted", []validate.Finding{errf("brand-new", "day 3 slot 1")},
			"Checked the plan: 1 thing to fix. Fixing it."},
		{"unknown checks are counted together", []validate.Finding{errf("brand-new", "day 3"), errf("rung", "day 3 slot 2"), errf("newer", "day 3")},
			"Checked the plan: 2 things to fix and the load on Lat Pulldown is not a weight the gym has. Fixing it."},
		{"warnings are not what refused it", []validate.Finding{{Severity: validate.Warn, Check: "variety", Where: "day 3"}, errf("sets", "day 3 slot 1")},
			"Checked the plan: the sets on Incline Chest Press are not valid. Fixing it."},
		{"nothing to read", nil, "Checked the plan: it was not in the expected shape. Fixing it."},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got string
			a := &Agent{Week: &week{}, Step: func(_ int, text string) { got = text }}
			a.refusedStep(3, pd, c.fs)
			if got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestAcceptedStepCountsExercises(t *testing.T) {
	var got string
	a := &Agent{Week: &week{}, Step: func(_ int, text string) { got = text }}
	a.acceptedStep(2, workout.PlanDay{Exercises: make([]workout.PlanExercise, 1)})
	if got != "Day 2 accepted: 1 exercise" {
		t.Errorf("one exercise: got %q, want %q", got, "Day 2 accepted: 1 exercise")
	}
}

// Every check that can refuse a day has a phrase, and no phrase is left for a
// check that is gone: a new check without words fails here rather than reaching
// a lifter as "1 thing to fix". Read from the source, the way cmd/validate's
// pins are read from theirs.
func TestEveryRefusingCheckHasAPhrase(t *testing.T) {
	found := map[string]bool{}
	read := func(path string, re *regexp.Regexp) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			found[m[1]] = true
		}
	}
	files, _ := filepath.Glob(filepath.Join("..", "validate", "*.go"))
	for _, f := range files {
		if !strings.HasSuffix(f, "_test.go") {
			read(f, regexp.MustCompile(`add\(Error, "([a-z-]+)"`))
		}
	}
	read("agent.go", regexp.MustCompile(`Severity: validate\.Error, Check: "([a-z-]+)"`))
	if len(found) < 15 {
		t.Fatalf("read only %d refusing checks from the source, want at least 15: %v", len(found), found)
	}
	for id := range found {
		if checkPhrase[id] == "" {
			t.Errorf("check %q can refuse a day and has no phrase: want an entry in checkPhrase", id)
		}
	}
	for id := range checkPhrase {
		if !found[id] {
			t.Errorf("checkPhrase has %q, which no check refuses with: want a phrase only for checks that refuse", id)
		}
	}
}

// A day planned elsewhere is told what the model would have been told: the
// gate's text is the first turn's tool result, for every kind of outcome.
func TestGateTellsWhatThePlanLoopWouldTell(t *testing.T) {
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	copied := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	offRung := strings.Replace(good, `"targetWeightKg":30`, `"targetWeightKg":37.5`, 1)
	oneOnly := `{"exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8-10","targetWeightKg":30,"implement":"pin_stack"}]}`
	oneDay := facts()
	oneDay.ExercisesPerDay = map[int]int{1: 1}
	for _, tc := range []struct {
		name     string
		day      int
		decided  []workout.PlanDay
		facts    validate.Facts
		week     *week
		raw      string
		accepted bool
		refused  bool
		want     string // a piece of the text
	}{
		{"clean", 1, nil, facts(), &week{}, good, true, false, "accepted"},
		{"too few exercises", 1, nil, facts(), &week{}, oneOnly, false, true, "has 1 exercises; this day holds 2"},
		{"off the rungs", 1, nil, facts(), &week{}, offRung, false, true, "day 1 slot 2"},
		{"not JSON", 1, nil, facts(), &week{}, `{"exercises":`, false, true, "refused: arguments are not valid JSON"},
		{"warnings on a passing day", 4, copied, facts(), &week{}, good, false, false, "not stored yet. It passes every check, with these warnings"},
		{"warnings beside a refusal", 1, nil, oneDay, &week{noRange: true}, offRung, false, true, "Warnings, not refusals"},
		{"swaps over the allowance", 2, []workout.PlanDay{{DayNumber: 1, Label: "Push"}}, facts(),
			&week{swapTotal: 3, swapDropped: []string{"dumbbell_fly"}, keep: []string{"dumbbell_fly", "lateral_raise"}}, good, false, true, "keep last week's day 2: dumbbell_fly, lateral_raise"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &script{replies: []any{calls("submit_day", tc.raw)}}
			a := agentWith(s, tc.week)
			a.Facts = tc.facts
			turn, _ := a.Plan(context.Background(), tc.day, tc.decided)
			if len(turn.Turns) == 0 {
				t.Fatal("the loop ran no turn")
			}
			result, accepted, pd, findings := a.Gate(tc.day, tc.decided, tc.raw, true)
			if want := turn.Turns[0].Result; result != want {
				t.Errorf("gate told %q, the loop told %q", result, want)
			}
			if !strings.Contains(result, tc.want) {
				t.Errorf("got %q, want %q in it", result, tc.want)
			}
			if accepted != tc.accepted || (tc.accepted && len(pd.Exercises) != 2) {
				t.Errorf("accepted=%v with %d exercises, want accepted=%v", accepted, len(pd.Exercises), tc.accepted)
			}
			if Refused(result) != tc.refused {
				t.Errorf("Refused(%q) = %v, want %v", result, Refused(result), tc.refused)
			}
			if tc.name == "too few exercises" && !hasFinding(findings, validate.Error, "shape") {
				t.Errorf("findings %v, want a shape error", findings)
			}
		})
	}
}

// sizedFacts is the facts with five movements a day can be made of.
func sizedFacts() validate.Facts {
	f := facts()
	for _, id := range []string{"seated_row", "leg_curl", "chest_fly"} {
		f.Movements[id] = true
		f.MovementImplements[id] = []string{"pin_stack"}
	}
	return f
}

// sizedDay is a day of n exercises from sizedFacts.
func sizedDay(n int) string {
	ids := []string{"lat_pulldown", "seated_row", "leg_curl", "chest_fly", "incline_chest_press"}
	var parts []string
	for _, id := range ids[:n] {
		parts = append(parts, fmt.Sprintf(`{"patternId":%q,"targetSets":3,"targetReps":"8-10","targetWeightKg":30,"implement":"pin_stack"}`, id))
	}
	return `{"exercises":[` + strings.Join(parts, ",") + `]}`
}

// A day may be last week's size or the budget, and nothing outside them; the
// refusal names both numbers, last week's first, when they differ.
func TestTheGateAcceptsLastWeeksSizeOrTheBudget(t *testing.T) {
	f, day := sizedFacts(), sizedDay
	for _, tc := range []struct {
		name string
		last int // 0: no last week
		n    int
		want string // "" accepted
	}{
		{"no last week, the budget", 0, 2, ""},
		{"no last week, one short", 0, 1, "has 1 exercises; this day holds 2"},
		{"last week's size, over the budget", 4, 4, ""},
		{"the budget, under last week's size", 4, 2, ""},
		{"between the two", 4, 3, ""},
		{"over last week's size", 4, 5, "has 5 exercises; this day holds 4 (last week) or 2 (the budget)"},
		{"under both", 4, 1, "has 1 exercises; this day holds 4 (last week) or 2 (the budget)"},
		{"last week's size, under the budget", 1, 1, ""},
		{"over the budget, last week smaller", 1, 3, "has 3 exercises; this day holds 1 (last week) or 2 (the budget)"},
		{"last week's size is the budget", 2, 3, "has 3 exercises; this day holds 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agentWith(&script{}, &week{last: tc.last})
			a.Facts = f
			result, _, _, findings := a.Gate(1, nil, day(tc.n), true)
			var shape []string
			for _, f := range findings {
				if f.Check == "shape" {
					shape = append(shape, f.Message)
				}
			}
			switch {
			case tc.want == "" && len(shape) > 0:
				t.Errorf("%d exercises refused for size: %v", tc.n, shape)
			case tc.want != "" && (len(shape) != 1 || shape[0] != tc.want):
				t.Errorf("shape findings %v, want exactly %q", shape, tc.want)
			case tc.want != "" && !strings.Contains(result, tc.want):
				t.Errorf("the refusal %q does not carry %q", result, tc.want)
			}
		})
	}
}

// Where a size range decides the day, the validator's budget warning does not
// go back to the model: a day at last week's size, over the budget, is accepted
// on its first submit. With no range the same day is held for the warning.
func TestTheBudgetWarningStaysWithTheSizeRange(t *testing.T) {
	f := sizedFacts()
	f.ExercisesPerDay = map[int]int{1: 2}
	for _, tc := range []struct {
		name   string
		week   *week
		warned bool
	}{
		{"last week's size over the budget", &week{last: 4}, false},
		{"no size range", &week{noRange: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agentWith(&script{}, tc.week)
			a.Facts = f
			result, accepted, _, findings := a.Gate(1, nil, sizedDay(4), true)
			if got := hasFinding(findings, validate.Warn, "session-budget"); got != tc.warned {
				t.Errorf("session-budget finding present = %v, want %v: %v", got, tc.warned, findings)
			}
			if got := strings.Contains(result, "session budget"); got != tc.warned {
				t.Errorf("gate told %q, want the budget warning present = %v", result, tc.warned)
			}
			if accepted == tc.warned {
				t.Errorf("accepted = %v, want %v (a warned day is held for its round)", accepted, !tc.warned)
			}
		})
	}
}

func hasFinding(fs []validate.Finding, s validate.Severity, check string) bool {
	for _, f := range fs {
		if f.Severity == s && f.Check == check {
			return true
		}
	}
	return false
}

// With the warning round used, the same submission passes as it is.
func TestGateAfterTheWarningRoundPassesTheDay(t *testing.T) {
	var day1 struct{ Exercises []workout.PlanExercise }
	json.Unmarshal([]byte(good), &day1)
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: day1.Exercises}}
	a := &Agent{Week: &week{}, Facts: facts()}
	if r, ok, _, _ := a.Gate(4, decided, good, true); ok || !strings.HasPrefix(r, "not stored yet") {
		t.Fatalf("round open: accepted=%v result %q, want held for its warnings", ok, r)
	}
	if r, ok, _, f := a.Gate(4, decided, good, false); !ok || r != "accepted" || len(warnings(f)) == 0 {
		t.Errorf("round used: accepted=%v result %q warnings %d, want accepted, \"accepted\", and the warning still reported", ok, r, len(warnings(f)))
	}
}

// A step up the reps have not earned comes back as a warning round naming what
// would pass; submitting it again keeps it, and an earned step is stored at once.
func TestAnUnearnedStepComesBackAsAWarning(t *testing.T) {
	carried := validate.Carried{LoadKg: 25, Implement: "pin_stack", Reps: []int{10, 8, 8}, RepTop: 10}
	for _, c := range []struct {
		name   string
		earned bool
		calls  int
	}{
		{"not earned", false, 2},
		{"earned", true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := facts()
			carried.Earned = c.earned
			f.LastCarried = map[string]validate.Carried{"lat_pulldown": carried}
			s := &script{replies: []any{calls("submit_day", good), calls("submit_day", good)}}
			a := agentWith(s, &week{})
			a.Facts = f
			got, err := a.Plan(context.Background(), 1, nil)
			if err != nil || !got.Accepted || len(s.got) != c.calls {
				t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=%d err=nil", got.Accepted, len(s.got), err, c.calls)
			}
			if c.earned {
				return
			}
			back := s.got[1].Messages[len(s.got[1].Messages)-1].Content
			want := "lat_pulldown: 30kg steps up from 25kg, not earned (every set must reach 10; last 10/8/8): hold 25kg unless they asked for heavier"
			if !strings.HasPrefix(back, "not stored yet") || !strings.Contains(back, want) {
				t.Errorf("the warning round is %q, want prefix %q and %q in it", back, "not stored yet", want)
			}
			if w := *got.Day.Exercises[1].TargetWeightKg; w != 30 {
				t.Errorf("the kept day has lat_pulldown at %v, want 30 (submitted again as it was)", w)
			}
		})
	}
}

// bodyweightFacts adds a bodyweight movement, whose ladder starts at 0, and a
// timed one with no ladder: the validator takes a null load on either.
func bodyweightFacts() validate.Facts {
	f := facts()
	f.Movements["hanging_knee_raise"], f.Movements["plank"] = true, true
	f.MovementImplements["hanging_knee_raise"] = []string{"bodyweight"}
	f.MovementImplements["plank"] = []string{"cardio"}
	f.Implements["bodyweight"] = workout.Implement{Rungs: []float64{0}, BeyondStep: 2.5}
	f.Implements["cardio"] = workout.Implement{Rungs: []float64{0}}
	return f
}

// withSecond is the day with its second exercise given, as JSON.
func withSecond(id, load string) string {
	return fmt.Sprintf(`{"exercises":[
	{"patternId":"lat_pulldown","targetSets":3,"targetReps":"8-10","targetWeightKg":30,"implement":"pin_stack"},
	{"patternId":%q,"targetSets":3,"targetReps":"12-15","targetWeightKg":%s}]}`, id, load)
}

// A null load is refused where the day's line gives a load, and only there.
func TestAMissingLoadIsRefusedWhereTheLineGivesOne(t *testing.T) {
	loads := map[string]string{"hanging_knee_raise": "0"}
	for _, tc := range []struct {
		name string
		raw  string
		want string // "" accepted
	}{
		{"null where the line gives 0", withSecond("hanging_knee_raise", "null"), "day 1 slot 2: hanging_knee_raise has no load; its line gives 0"},
		{"0 where the line gives 0", withSecond("hanging_knee_raise", "0"), ""},
		{"null where the line gives none", withSecond("plank", "null"), ""},
		{"a number where the line gives none", withSecond("plank", "0"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := agentWith(&script{}, &week{loads: loads})
			a.Facts = bodyweightFacts()
			result, accepted, _, findings := a.Gate(1, nil, tc.raw, true)
			if tc.want == "" {
				if !accepted || hasFinding(findings, validate.Error, "no-load") {
					t.Errorf("accepted=%v, findings %v, want accepted with no no-load error", accepted, findings)
				}
				return
			}
			if accepted || !hasFinding(findings, validate.Error, "no-load") || !strings.Contains(result, tc.want) {
				t.Errorf("accepted=%v, result %q, want a no-load refusal saying %q", accepted, result, tc.want)
			}
		})
	}
}

// The loads are the day's own, read with the days decided before it.
func TestTheLoadsAreAskedForTheDayWithTheDaysDecided(t *testing.T) {
	decided := []workout.PlanDay{{DayNumber: 1, Label: "Push", Exercises: []workout.PlanExercise{{PatternID: "lat_pulldown"}}}}
	w := &week{}
	a := agentWith(&script{}, w)
	a.Facts = bodyweightFacts()
	a.Gate(2, decided, withSecond("plank", "0"), true)
	if w.loadsDay != 2 || len(w.loadsDecided) != 1 || w.loadsDecided[0].DayNumber != 1 {
		t.Errorf("Loads was asked for day %d with %v, want day 2 with day 1 decided", w.loadsDay, w.loadsDecided)
	}
}

// The refusal is one repair round: the model sends the load and the day passes.
func TestAMissingLoadIsRepairedInOneRound(t *testing.T) {
	s := &script{replies: []any{calls("submit_day", withSecond("hanging_knee_raise", "null")), calls("submit_day", withSecond("hanging_knee_raise", "0"))}}
	a := agentWith(s, &week{loads: map[string]string{"hanging_knee_raise": "0"}})
	a.Facts = bodyweightFacts()
	got, err := a.Plan(context.Background(), 1, nil)
	if err != nil || !got.Accepted || len(s.got) != 2 {
		t.Fatalf("accepted=%v calls=%d err=%v, want accepted=true calls=2 err=nil", got.Accepted, len(s.got), err)
	}
	if res := got.Turns[0].Result; !strings.HasPrefix(res, "refused") || !strings.Contains(res, "its line gives 0") {
		t.Errorf("the first turn was told %q, want a refusal saying its line gives 0", res)
	}
}
