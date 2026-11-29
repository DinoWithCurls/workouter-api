package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// gateSays submits one slot through the real gate and returns its errors.
func gateSays(c *Context, id, impl string, kg float64) []validate.Finding {
	day := model.PlanDay{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: id, TargetSets: 3, TargetReps: "10-12", TargetWeightKg: &kg, Implement: impl}}}
	var errs []validate.Finding
	for _, f := range validate.Days([]model.PlanDay{day}, c.target, c.Facts()) {
		if f.Severity == validate.Error {
			errs = append(errs, f)
		}
	}
	return errs
}

// What the gate takes for a movement coming back from pain, which the OUT FOR
// PAIN line has to name. Pain-free load: taken. Never without pain, at the lightest
// rung: taken only where the gate cannot compare it with the last load (a
// movement with several implements and none recorded in the history); refused as
// a reduction wherever it can (one ladder, or the same implement recorded).
func TestTheGateAndTheReturnLoad(t *testing.T) {
	neverPainFree := func(edit func(c *Context)) *Context {
		c := fullWeek()
		c.hist["preacher_curl"][0].CarriedLoadKg = flt(15) // ez_bar's lightest rung is 10
		if edit != nil {
			edit(c)
		}
		return c
	}
	cases := []struct {
		name     string
		c        *Context
		id, impl string
		kg       float64
		refused  bool
	}{
		{"pain-free load below the last", fullWeek(), "lying_triceps_extension", "dumbbell", 7.5, false},
		{"a lighter load still, several implements and none recorded", fullWeek(), "lying_triceps_extension", "dumbbell", 5, false},
		{"lightest rung, several implements, none recorded", neverPainFree(nil), "preacher_curl", "ez_bar", 10, false},
		{"lightest rung, the same implement recorded", neverPainFree(func(c *Context) { c.hist["preacher_curl"][0].Implement = str("ez_bar") }), "preacher_curl", "ez_bar", 10, true},
		{"lightest rung, one ladder", neverPainFree(func(c *Context) { c.gym.Movements["preacher_curl"] = []string{"ez_bar"} }), "preacher_curl", "ez_bar", 10, true},
	}
	for _, k := range cases {
		t.Run(k.name, func(t *testing.T) {
			errs := gateSays(k.c, k.id, k.impl, k.kg)
			if got := len(errs) > 0; got != k.refused {
				t.Errorf("the gate on %s at %v: errors %v, want refused=%v", k.id, k.kg, errs, k.refused)
			}
			if k.refused && errs[0].Check != "reduction" {
				t.Errorf("refused by %q, want reduction", errs[0].Check)
			}
			// And the line says what the gate says.
			v := profiled(t, k.c)
			f, err := v.dayFacts(1, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range f.Out {
				if l.ID != k.id || l.Away.PainFreeKg > 0 {
					continue
				}
				if got := l.Load.Return != nil; got == k.refused {
					t.Errorf("%s: the line names a return (%v), the gate refuses it (%v)", k.id, got, k.refused)
				}
			}
			for _, m := range v.Check(1, nil) {
				t.Error(m)
			}
		})
	}
}

func TestOutForPainLinesNameTheReturn(t *testing.T) {
	text := func(c *Context) string {
		s, err := profiled(t, c).DayContext(1, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// An assist stack: back from pain at the assist it was last done without pain.
	assist := func(c *Context) {
		c.hist["assisted_dip"] = []store.Digest{
			row("assisted_dip", 3, 4, 45, []int{8, 8, 8}, "8-10", moderate()),
			row("assisted_dip", 4, 4, 37.5, []int{8, 6}, "8-10", pain()),
		}
		for w := 4; w <= 5; w++ {
			p := c.plans[w]
			p.Days[len(p.Days)-1].Exercises = exercises(3, "pec_deck_fly")
			if w == 5 {
				p.Days[len(p.Days)-1].Exercises = exercises(3, "pec_deck_fly", "face_pull")
			}
			c.plans[w] = p
		}
	}
	c := fullWeek()
	assist(c)
	if s := text(c); !strings.Contains(s, "| return at assist 45 (P4); ") {
		t.Errorf("an assist stack's return is not in assist numbers:\n%s", s)
	}
	for _, m := range profiled(t, c).Check(1, nil) {
		t.Error(m)
	}
	// Never without pain on an assist stack: the lightest load is the most assist,
	// and the gate refuses it (a reduction), so the line names no return.
	c = fullWeek()
	assist(c)
	c.hist["assisted_dip"] = c.hist["assisted_dip"][1:]
	if s := text(c); strings.Contains(s, "assisted_dip | arms | assist_stack | 8-10 | w4d4 37.5 8/6") && strings.Contains(strings.Split(strings.Split(s, "assisted_dip | arms")[1], "\n")[0], "return at") {
		t.Errorf("a return the gate refuses is named:\n%s", s)
	}
	if errs := gateSays(c, "assisted_dip", "assist_stack", 97.5); len(errs) == 0 {
		t.Errorf("the gate takes the lightest assist rung back after pain; the line leaves it out")
	}
	// A movement not out has no return.
	if s := text(fullWeek()); strings.Contains(strings.Split(strings.Split(s, "hammer_curl | arms")[1], "\n")[0], "return at") {
		t.Errorf("a movement with pain last session (not out) names a return:\n%s", s)
	}
}

// With no load to step from the line still says where the movement returns.
func TestReturnWithNoHint(t *testing.T) {
	c := fullWeek()
	c.hist["lying_triceps_extension"][1].ImplementOutgrown = true
	s, err := profiled(t, c).DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, "| away 2 weeks, last pain-free 7.5 | return at 7.5 (P4)\n") {
		t.Errorf("no return where there is no hint:\n%s", s)
	}
}
