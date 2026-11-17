package scenario

import (
	"context"
	"os"
	"strings"
	"testing"

	"workouter-api/internal/dayctx"
)

// Every scenario's day is shown under v2 with nothing dropped, and its golden
// day meets the same gate and the same grader as under v1: the gate does not
// read the prompt, so a v2 message that told the model something else would be
// caught here as a different verdict.
func TestScenariosUnderV2(t *testing.T) {
	v1rules := readRules(t)
	v2rules, err := os.ReadFile("../../../RULES_V2.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range loadAll(t) {
		t.Run(sc.ID, func(t *testing.T) {
			db := seeded(t, sc)
			c, err := dayctx.Source{Rules: v2rules, DB: db, Prompt: "v2"}.Load(context.Background(), PersonID, sc.Week)
			if err != nil {
				t.Fatal(err)
			}
			c.SetPhase(sc.Phase)
			for _, m := range c.CheckV2(sc.day(), sc.decided()) {
				t.Error(m)
			}
			// get_history says a movement's sessions in the format of the day.
			if hist, err := db.History(context.Background(), 3, sc.Week-1); err == nil && sc.Week > 1 {
				for id := range hist {
					got, err := c.MovementHistory(context.Background(), id, 3)
					if err != nil || !strings.HasPrefix(got, id+" | last range ") || strings.Contains(got, "HISTORY —") {
						t.Errorf("get_history(%s) under v2 = %q, %v", id, got, err)
					}
					c1, err := dayctx.Source{Rules: v1rules, DB: db}.Load(context.Background(), PersonID, sc.Week)
					if err != nil {
						t.Fatal(err)
					}
					if old, err := c1.MovementHistory(context.Background(), id, 3); err != nil || !strings.Contains(old, "HISTORY —") {
						t.Errorf("get_history(%s) under v1 = %q, %v", id, old, err)
					}
					break
				}
			}
			want := Run(context.Background(), sc, db, v1rules, "v1", Scripted(sc.Golden), 0)
			got := Run(context.Background(), sc, db, v2rules, "v2", Scripted(sc.Golden), 0)
			if got.Accepted != want.Accepted || got.Failure() != want.Failure() {
				t.Errorf("golden day: v1 %q (accepted %v), v2 %q (accepted %v)", want.Failure(), want.Accepted, got.Failure(), got.Accepted)
			}
		})
	}
}
