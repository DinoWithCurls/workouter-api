package validate

import (
	"testing"

	"workouter-api/internal/workout"
)

func TestAConstraintJudgesOnlyItsWeeks(t *testing.T) {
	for _, c := range []struct {
		name string
		c    Constraint
		week int
		want bool
	}{
		{"before it starts", Constraint{FromWeek: 7, ToWeek: 7}, 6, false},
		{"its week", Constraint{FromWeek: 7, ToWeek: 7}, 7, true},
		{"after its week", Constraint{FromWeek: 7, ToWeek: 7}, 8, false},
		{"open ended, much later", Constraint{FromWeek: 6}, 12, true},
		{"unknown week fails closed", Constraint{FromWeek: 7, ToWeek: 7}, 0, true},
	} {
		if got := c.c.InForce(c.week); got != c.want {
			t.Errorf("%s: InForce(%d) = %v, want %v", c.name, c.week, got, c.want)
		}
	}
}

// A hold on everything said for week 7 gates week 7 and no later week; an issue
// keeps gating every later week.
func TestAHoldEndsWithItsWeekAndAnIssueDoesNot(t *testing.T) {
	last := map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
	up := func(week int) workout.Plan {
		return slot(week, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(35), Implement: "pin_stack"})
	}
	hold := Constraint{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7, ToWeek: 7}
	issue := Constraint{ID: "knee", Level: LevelHold, Movements: map[string]bool{"lat_pulldown": true}, FromWeek: 6}
	for _, c := range []struct {
		name string
		cs   Constraint
		week int
		want int
	}{
		{"hold in its week", hold, 7, 1},
		{"hold the week after", hold, 8, 0},
		{"issue in its first week", issue, 6, 1},
		{"issue three weeks on", issue, 9, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := gym()
			f.HeldAt, f.LastCarried, f.Constraints = nil, last, []Constraint{c.cs}
			if got := count(Plan(up(c.week), c.week, f), "constraint"); got != c.want {
				t.Errorf("%d constraint findings, want %d", got, c.want)
			}
			lc, _ := NextLoad("lat_pulldown", c.week, f)
			if (lc.Up == 0) != (c.want == 1) {
				t.Errorf("NextLoad Up = %v, want a step only where the constraint is not in force (findings %d)", lc.Up, c.want)
			}
		})
	}
}

// A light constraint ends with its hold's week too: the lighter-than check and
// the reduction cover stop applying.
func TestALightHoldCoversAReductionOnlyInItsWeek(t *testing.T) {
	light := Constraint{ID: "ask", Level: LevelLight, All: true, FromWeek: 7, ToWeek: 7}
	for _, c := range []struct {
		week int
		want int
	}{{7, 0}, {8, 1}} {
		f := gym()
		f.HeldAt, f.MaxSteps = nil, 1
		f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
		f.Constraints = []Constraint{light}
		p := slot(c.week, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(25), Implement: "pin_stack"})
		if got := count(Plan(p, c.week, f), "reduction"); got != c.want {
			t.Errorf("week %d: %d reduction findings, want %d", c.week, got, c.want)
		}
	}
}

func TestABlockEndsWithItsWeek(t *testing.T) {
	cs := []Constraint{{ID: "ask", Level: LevelBlock, Movements: map[string]bool{"lat_pulldown": true}, FromWeek: 7, ToWeek: 7}}
	if got := BlockedBy("lat_pulldown", 7, cs); len(got) != 1 {
		t.Errorf("week 7: blocked by %v, want one", got)
	}
	if got := BlockedBy("lat_pulldown", 8, cs); len(got) != 0 {
		t.Errorf("week 8: blocked by %v, want none", got)
	}
}
