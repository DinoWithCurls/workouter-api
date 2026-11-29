package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// bodyweightWeek is the full week with last week's day 3 also holding core work
// and cardio: seven movements whose last session was at 0, 2.5 or never.
func bodyweightWeek() *Week {
	c := fullWeek()
	for _, p := range []struct{ id, muscle string }{
		{"hanging_knee_raise", "core"}, {"elliptical", "cardio"}, {"weighted_plank", "core"},
		{"dead_bug", "core"}, {"bird_dog", "core"}, {"mixed_crunch", "core"}, {"side_plank", "core"},
	} {
		c.lib.Patterns = append(c.lib.Patterns, workout.Pattern{ID: p.id, Muscle: p.muscle, Name: p.id})
	}
	c.gym.Implements["cardio"] = workout.Implement{Rungs: []float64{0}, BeyondStep: 0, Basis: "Minutes."}
	c.gym.Movements["hanging_knee_raise"] = []string{"bodyweight"}
	c.gym.Movements["elliptical"] = []string{"cardio"}
	c.gym.Movements["weighted_plank"] = []string{"bodyweight"}
	c.gym.Movements["dead_bug"] = []string{"bodyweight"}
	c.gym.Movements["mixed_crunch"] = []string{"bodyweight", "dumbbell"}
	c.gym.Movements["side_plank"] = []string{"bodyweight"}
	c.gym.Movements["bird_dog"] = []string{"bodyweight"}
	reps := []int{12, 12, 12}
	c.hist["hanging_knee_raise"] = []store.Digest{
		row("hanging_knee_raise", 4, 3, 0, reps, "12-15", moderate()),
		row("hanging_knee_raise", 5, 3, 0, []int{12, 12, 6}, "12-15", easy(), onImpl("bodyweight")),
	}
	c.hist["elliptical"] = []store.Digest{row("elliptical", 5, 3, 0, []int{1}, "-", easy(), onImpl("cardio"))}
	c.hist["weighted_plank"] = []store.Digest{row("weighted_plank", 5, 3, 2.5, reps, "12-15", moderate(), onImpl("bodyweight"))}
	c.hist["dead_bug"] = []store.Digest{row("dead_bug", 5, 3, 0, reps, "12-15", moderate())}
	c.hist["mixed_crunch"] = []store.Digest{row("mixed_crunch", 5, 3, 0, reps, "12-15", moderate())}
	c.hist["side_plank"] = []store.Digest{row("side_plank", 5, 3, 0, reps, "12-15", moderate(), noLoad())}
	p := c.plans[5]
	p.Days = append(append([]workout.PlanDay(nil), p.Days...), workout.PlanDay{DayNumber: 3, Label: "Legs",
		Exercises: exercises(3, "leg_press", "hanging_knee_raise", "elliptical", "weighted_plank", "dead_bug", "mixed_crunch", "side_plank", "bird_dog")})
	c.plans[5] = p
	return c
}

func lineOf(t *testing.T, text, id string) string {
	t.Helper()
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, id+" | ") {
			return l[strings.LastIndex(l, " | ")+3:]
		}
	}
	t.Fatalf("no line for %s in:\n%s", id, text)
	return ""
}

// A bodyweight movement whose last session was at 0 says 0 where it has no
// allowed load to give, instead of "-", which the model copies as a null load.
func TestBodyweightAtZeroSaysZero(t *testing.T) {
	c := profiled(t, bodyweightWeek())
	c.holds = append(c.holds, hold{ID: "ask-dead-bug", Week: 6, Scope: "patterns", Level: "hold", Movements: []string{"dead_bug"}})
	text, err := c.DayContext(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"hanging_knee_raise": "0",                 // the row's own implement, and the only one
		"dead_bug":           "0 (ASKED)",         // a tag stays
		"mixed_crunch":       "-",                 // two implements, none recorded: not known to be bodyweight
		"elliptical":         "-",                 // cardio at 0 is not bodyweight
		"bird_dog":           "-",                 // never trained
		"side_plank":         "-",                 // no load recorded
		"weighted_plank":     "2.5; 5 not earned", // a bodyweight movement above 0 keeps its allowed load
	} {
		if got := lineOf(t, text, id); !strings.HasPrefix(got, want) {
			t.Errorf("%s: allowed load %q, want it to start %q", id, got, want)
		}
	}
	if got := lineOf(t, text, "hanging_knee_raise"); got != "0" {
		t.Errorf("hanging_knee_raise: allowed load %q, want exactly 0", got)
	}
	for _, m := range c.Check(3, nil) {
		t.Error(m)
	}
	// The same movement on two implements is bodyweight when the row says so.
	c.hist["mixed_crunch"][0].Implement = str("bodyweight")
	if text, _ = c.DayContext(3, nil); lineOf(t, text, "mixed_crunch") != "0" {
		t.Errorf("mixed_crunch done on bodyweight at 0 does not say 0:\n%s", text)
	}
	c.hist["mixed_crunch"][0].Implement = str("dumbbell")
	if text, _ = c.DayContext(3, nil); lineOf(t, text, "mixed_crunch") != "-" {
		t.Errorf("mixed_crunch done on a dumbbell at 0 does not say -:\n%s", text)
	}
}

// A movement coming back from pain has its return where the 0 would be, and a
// load an earlier day fixed replaces it.
func TestBodyweightZeroGivesWay(t *testing.T) {
	if got, want := (LoadFact{Bodyweight: true, Return: &ReturnFact{Kg: 2.5}}).Text(), "return at 2.5 (P4)"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got, want := (LoadFact{Bodyweight: true, Fixed: &fixedLoad{Kg: 0, Day: 1}}).Text(), "at most 0 (set by day 1)"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got, want := (LoadFact{Bodyweight: true, Tags: []string{"ASKED"}}).Text(), "0 (ASKED)"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

// Check holds the column to the 0: a "-" for a bodyweight movement at 0, and
// a 0 for one that is not, are misses.
func TestCheckSeesTheBodyweightZero(t *testing.T) {
	c := profiled(t, bodyweightWeek())
	f, err := c.dayFacts(3, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := f.render()
	// swap replaces the allowed load on id's line, which has to be from.
	swap := func(id, from, to string) string {
		if got := lineOf(t, text, id); got != from {
			t.Fatalf("%s: allowed load %q, want %q", id, got, from)
		}
		return strings.Replace(text, " | "+from+"\n", " | "+to+"\n", 1)
	}
	t.Run("a bodyweight zero said as -", func(t *testing.T) {
		got := c.checkFacts(3, nil, f, swap("hanging_knee_raise", "0", "-"))
		if joined := strings.Join(got, "\n"); !strings.Contains(joined, "bodyweight at 0") {
			t.Errorf("misses %q do not mention bodyweight at 0", joined)
		}
	})
	t.Run("a zero where the movement is cardio", func(t *testing.T) {
		if misses := c.checkFacts(3, nil, f, swap("elliptical", "-", "0")); len(misses) == 0 {
			t.Errorf("elliptical's load column says 0 and Check has no miss")
		}
	})
}
