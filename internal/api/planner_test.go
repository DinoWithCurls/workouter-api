package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"workouter-api/internal/groq"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
)

// submitter is a model that submits one lat pulldown day and records what it
// was sent.
type submitter struct{ sent []groq.Chat }

func (s *submitter) Complete(_ context.Context, c groq.Chat) (groq.Completion, groq.RateLimits, error) {
	s.sent = append(s.sent, c)
	call := groq.ToolCall{ID: "c1", Type: "function"}
	call.Function.Name = "submit_day"
	call.Function.Arguments = `{"exercises":[{"patternId":"lat_pulldown","targetSets":3,"targetReps":"12-15","targetWeightKg":20,"implement":"pin_stack"}]}`
	return groq.Completion{ToolCalls: []groq.ToolCall{call}, Usage: groq.Usage{TotalTokens: 100}}, groq.RateLimits{}, nil
}

// plannerDB is a store with one movement, one machine and a one-day week.
func plannerDB(t *testing.T) *store.DB {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO implements (id, label, basis, rungs, beyond_step) VALUES ('pin_stack', 'Pin stack', 'stack', '{5,10,15,20,25,30}', 5)`,
		`INSERT INTO movements (id, muscle, name, implements) VALUES ('lat_pulldown', 'back', 'Lat Pulldown', '{pin_stack}')`,
		`INSERT INTO person (id, profile) VALUES ('default', '{"schedule":{"daysPerWeek":1,"split":["pull"],"sessionBudget":{"weekday":{"Exercises":1},"saturday":{"Exercises":1}}}}')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return store.New(pool)
}

func storedPhase(t *testing.T, db *store.DB, week int) string {
	t.Helper()
	raw, _, err := db.WeekDoc(context.Background(), week, "plan")
	if err != nil {
		t.Fatal(err)
	}
	var p model.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p.Phase
}

func TestALighterWeekIsPlannedAsOneAndRecordedAsOne(t *testing.T) {
	db, ctx := plannerDB(t), context.Background()
	llm := &submitter{}
	p := &AgentPlanner{DB: db, Rules: []byte("RULES"), LLM: llm, MaxOut: 2000}

	// Week 1 has no history, so it is a first week whatever was asked; a movement
	// trained in week 1 makes the weeks after it ordinary ones.
	for _, c := range []struct {
		week  int
		phase string
		want  string
		line  string // what the day's context says about the week's kind, "" for nothing
	}{{1, "ease", "ease", "FIRST WEEK"}, {2, "", "build", ""}, {3, "build", "build", ""}, {4, "ease", "ease", "LIGHTER WEEK"}} {
		llm.sent = nil
		if c.week == 2 {
			if _, err := db.Conn.Exec(ctx, `INSERT INTO week_digests (week, movement_id, carried_load_kg, reps) VALUES (1, 'lat_pulldown', 20, '{12,12,12}')`); err != nil {
				t.Fatal(err)
			}
		}
		j := store.Job{ID: fmt.Sprint("j", c.week), Week: c.week, Days: []int{1}, Phase: c.phase}
		if err := db.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Run(ctx, j, nil); err != nil {
			t.Fatalf("week %d: %v", c.week, err)
		}
		if got := storedPhase(t, db, c.week); got != c.want {
			t.Errorf("week %d chosen %q: plan phase %q, want %q", c.week, c.phase, got, c.want)
		}
		if len(llm.sent) == 0 {
			t.Fatalf("week %d: the model was never asked", c.week)
		}
		ctxText := llm.sent[0].Messages[1].Content
		for _, line := range []string{"FIRST WEEK", "LIGHTER WEEK"} {
			if got := strings.Contains(ctxText, line); got != (line == c.line) {
				t.Errorf("week %d chosen %q: the day says %q = %v, want %v", c.week, c.phase, line, got, line == c.line)
			}
		}
	}
}
