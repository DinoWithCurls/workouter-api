package scenario

import (
	"context"
	"strings"
	"testing"

	"workouter-api/internal/daycontext"
)

// Every scenario's day is shown with nothing dropped, and get_history says a
// movement's sessions in the format of the day.
func TestScenariosDropNothing(t *testing.T) {
	rules := readRules(t)
	for _, sc := range loadAll(t) {
		t.Run(sc.ID, func(t *testing.T) {
			db := seeded(t, sc)
			c, err := daycontext.Source{Rules: rules, DB: db}.Load(context.Background(), PersonID, sc.Week)
			if err != nil {
				t.Fatal(err)
			}
			c.SetPhase(sc.Phase)
			for _, m := range c.Check(sc.day(), sc.decided()) {
				t.Error(m)
			}
			if hist, err := db.History(context.Background(), 3, sc.Week-1); err == nil && sc.Week > 1 {
				for id := range hist {
					got, err := c.MovementHistory(context.Background(), id, 3)
					if err != nil || !strings.HasPrefix(got, id+" | last range ") {
						t.Errorf("get_history(%s) = %q, %v", id, got, err)
					}
					break
				}
			}
		})
	}
}

// A scenario with a second-day list: the profile key is read through the same
// load as the stored profile, day 4 shows the rung under what day 1 fixed on
// the listed movements and only those.
func TestSecondDayLightInAScenario(t *testing.T) {
	sc := byID(t, "B16")
	db := seeded(t, sc)
	c, err := daycontext.Source{Rules: readRules(t), DB: db}.Load(context.Background(), PersonID, sc.Week)
	if err != nil {
		t.Fatal(err)
	}
	text, err := c.DayContext(sc.day(), sc.decided())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"at most 30 (set by day 1); light: 25 x 12-15",
		"at most 25 (set by day 1); light: 20 x 12-15",
		"at most 10 (set by day 1)\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the day 4 message has no %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "x 12-15") != 2 {
		t.Errorf("want a light option on the two listed movements and no other:\n%s", text)
	}
}
