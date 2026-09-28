package generate

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/validate"
)

// week is a two-day week decided as one pair, so the assembled week is 1..N.
type week struct{}

func (week) Target() int          { return 7 }
func (week) Pairs() [][]int       { return [][]int{{1, 2}} }
func (week) Label(day int) string { return "Push" }
func (week) Pair(days []int, decided []model.PlanDay) (prompt.Request, error) {
	return prompt.Request{Blocks: []prompt.Block{{Name: "task", Text: "TASK decide days 1 and 2"}}}, nil
}

// llm answers from a script and keeps every request it was sent.
type llm struct {
	replies []string
	sent    []groq.Chat
}

func (l *llm) Complete(_ context.Context, c groq.Chat) (groq.Completion, groq.RateLimits, error) {
	l.sent = append(l.sent, c)
	r := l.replies[0]
	if len(l.replies) > 1 {
		l.replies = l.replies[1:]
	}
	return groq.Completion{Content: r, FinishReason: "stop"}, groq.RateLimits{}, nil
}

func facts() validate.Facts {
	return validate.Facts{
		Movements: map[string]bool{"lat_pulldown": true, "incline_chest_press": true},
		MovementImplements: map[string][]string{
			"lat_pulldown":        {"pin_stack"},
			"incline_chest_press": {"dumbbell", "barbell", "pin_stack"},
		},
		Implements: map[string]model.Implement{
			"pin_stack": {Rungs: []float64{5}, BeyondStep: 5},
			"barbell":   {Rungs: []float64{0, 5}, BeyondStep: 5},
			"dumbbell":  {Rungs: []float64{2.5, 3, 5, 7.5, 10}, BeyondStep: 5},
		},
	}
}

// reply is a pair of one-slot days in the shape the task asks for.
func reply(press float64, pressImplement, pulldownImplement string) string {
	return `{"days":[` +
		`{"dayNumber":1,"label":"Push","exercises":[{"patternId":"incline_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":` + num(press) + `,"implement":"` + pressImplement + `"}]},` +
		`{"dayNumber":2,"label":"Push","exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"10","targetWeightKg":30,"implement":"` + pulldownImplement + `"}]}]}`
}

func num(x float64) string { b, _ := json.Marshal(x); return string(b) }

func TestAPairThatFailsIsSentBackWithItsFindings(t *testing.T) {
	l := &llm{replies: []string{reply(7.3, "dumbbell", "pin_stack"), reply(7.5, "dumbbell", "pin_stack")}}
	g := &Generator{Week: week{}, Facts: facts(), LLM: l, Repairs: 2}

	res, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(l.sent) != 2 {
		t.Fatalf("sent %d requests, want the ask and one repair", len(l.sent))
	}
	back := l.sent[1].Messages
	if len(back) != 3 || back[1].Role != "assistant" || !strings.Contains(back[2].Content, "day 1 slot 1") {
		t.Fatalf("the repair must carry the reply and name the slot:\n%+v", back)
	}
	if n := validate.Errors(res.Findings); n != 0 {
		t.Errorf("the repaired week still has %d errors: %v", n, res.Findings)
	}
}

func TestAnImplementThatIsNotAChoiceIsFilledNotRepaired(t *testing.T) {
	l := &llm{replies: []string{reply(7.5, "dumbbell", "plate_loaded")}}
	g := &Generator{Week: week{}, Facts: facts(), LLM: l, Repairs: 2}

	res, err := g.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(l.sent) != 1 || len(res.Calls[0].Filled) != 1 {
		t.Fatalf("want one call and one filled implement, got %d calls, filled %v", len(l.sent), res.Calls[0].Filled)
	}
	if got := res.Days[1].Exercises[0].Implement; got != "pin_stack" {
		t.Errorf("lat_pulldown loads only on a pin stack; got %q", got)
	}
}

func TestAPairThatNeverPassesStopsTheWeek(t *testing.T) {
	l := &llm{replies: []string{reply(7.3, "dumbbell", "pin_stack")}}
	g := &Generator{Week: week{}, Facts: facts(), LLM: l, Repairs: 2}

	if _, err := g.Run(context.Background()); err == nil {
		t.Fatal("a pair with errors after every repair produced a week")
	}
	if len(l.sent) != 3 {
		t.Errorf("sent %d requests, want the ask and two repairs", len(l.sent))
	}
}

func TestACutOffReplyIsAskedAgainNotRepaired(t *testing.T) {
	l := &llm{replies: []string{`{"days":[{"dayNumber":1,"label":"Push","exer`, reply(7.5, "dumbbell", "pin_stack")}}
	g := &Generator{Week: week{}, Facts: facts(), LLM: l, Repairs: 2}

	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(l.sent) != 2 || len(l.sent[1].Messages) != 1 {
		t.Errorf("a reply with nothing to correct should be asked for again as it was; sent %+v", l.sent)
	}
}

type details struct{}

func (details) Phase() string { return "build" }
func (details) Rest(patternID string) int {
	return map[string]int{"incline_chest_press": 90}[patternID]
}
func (details) Returning() map[string]bool { return map[string]bool{"lying_triceps_extension": true} }

func TestRenderFillsWhatTheAppRequires(t *testing.T) {
	w := 7.5
	days := []model.PlanDay{{DayNumber: 1, Label: "Push", Exercises: []model.PlanExercise{
		{PatternID: "incline_chest_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: &w, Implement: "dumbbell"},
		{PatternID: "lying_triceps_extension", TargetSets: 3, TargetReps: "10", TargetWeightKg: &w, Implement: "dumbbell"},
	}}}
	p := Render(7, days, details{}, "2026-09-15", Notes{})
	b, _ := json.Marshal(p)
	for _, want := range []string{`"phase":"build"`, `"generatedAt":"2026-09-15"`, `"coachNotes":""`, `"restSeconds":90`, `"notes":"` + ReturnNote + `"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("rendered plan missing %s:\n%s", want, b)
		}
	}
}

type notesWeek struct{}

func (notesWeek) Notes(days []model.PlanDay) (prompt.Request, validate.NoteFacts, error) {
	return prompt.Request{Agent: 2, Blocks: []prompt.Block{{Name: "notes-task", Text: "TASK write notes"}}},
		validate.NoteFacts{Slots: []string{"d1s1"}, Kg: map[string][]float64{"d1s1": {30}}}, nil
}

// Agent 2 is sent back what its checks found and fixes only that.
func TestWriterRepairsAnInventedWeight(t *testing.T) {
	l := &llm{replies: []string{
		`{"coachNotes":"Order as listed.","notes":{"d1s1":"Go to 40kg."}}`,
		`{"coachNotes":"Order as listed.","notes":{"d1s1":"Held at 30kg."}}`,
	}}
	w := &Writer{Week: notesWeek{}, LLM: l, Repairs: 1}
	res, err := w.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Notes.BySlot["d1s1"] != "Held at 30kg." || len(res.Calls) != 2 || res.Calls[1].Agent != 2 {
		t.Fatalf("got %+v after %d calls", res.Notes, len(res.Calls))
	}
	if !strings.Contains(l.sent[1].Messages[2].Content, "40kg") {
		t.Errorf("the repair should name the invented weight: %s", l.sent[1].Messages[2].Content)
	}
}
