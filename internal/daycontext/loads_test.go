package daycontext

import (
	"strings"
	"testing"
)

// Loads is the allowed-load column: every movement whose column gives a load
// is in it, as the column words that load, and every movement whose column is
// "-" is not.
func TestLoadsAreTheColumn(t *testing.T) {
	var checked int
	for _, c := range dayCases() {
		t.Run(c.Name, func(t *testing.T) {
			v := profiled(t, c.C)
			text, err := v.DayContext(c.Day, c.Decided)
			if err != nil {
				t.Fatal(err)
			}
			loads := v.Loads(c.Day, c.Decided)
			seen := map[string]bool{}
			for _, l := range strings.Split(text, "\n") {
				cols := strings.Split(l, " | ")
				if len(cols) < 6 || cols[0] == "movement" || strings.ContainsAny(cols[0], " :") {
					continue // not a movement line
				}
				id, col := cols[0], cols[len(cols)-1]
				seen[id] = true
				load, ok := loads[id]
				switch {
				case (col == "-" || strings.HasPrefix(col, "- (")) && ok:
					t.Errorf("%s: column %q, Loads says %q, want it absent", id, col, load)
				case col != "-" && !strings.HasPrefix(col, "- (") && !ok:
					t.Errorf("%s: column %q, Loads has none", id, col)
				case ok && col != load && !strings.HasPrefix(col, load+" ("):
					t.Errorf("%s: column %q, Loads says %q, want the column's load", id, col, load)
				}
				if ok {
					checked++
				}
			}
			for id, load := range loads {
				if seen[id] {
					continue
				}
				// A NEW line, which words its load in its own way.
				if !strings.Contains(text, id+" (") {
					t.Errorf("%s: Loads says %q, but no line of the day has it", id, load)
				}
			}
		})
	}
	if checked == 0 {
		t.Error("no movement line gave a load: the test checks nothing")
	}
}

// Each kind of line gives its load: KEEP and COULD COME IN as the allowed load says,
// OUT FOR PAIN with its return, NEW with a first assist session or a load an
// earlier day fixed; a "-" gives none.
func TestLoadsNameWhatTheLineSays(t *testing.T) {
	want := map[string]map[string]string{
		"build week, day 1": {
			"rear_delt_fly":           "20; 25 earned: step up",
			"lying_triceps_extension": "return at 7.5 (P4); 10; 12.5 not earned",
			"dip":                     "assist at least 60",
			"push_up":                 "",
		},
		"a decided day of the same type, loads fixed": {
			"pec_deck_fly": "at most 25",
			"assisted_dip": "assist at least 37.5",
		},
		"a trained day, other days, swaps used": {
			"front_raise": "at most 5",
			"shrug":       "at most 10",
		},
		"a lighter week": {"bicep_curl": "take 5"},
	}
	for _, c := range dayCases() {
		loads := profiled(t, c.C).Loads(c.Day, c.Decided)
		for id, w := range want[c.Name] {
			if got, ok := loads[id]; w == "" && ok {
				t.Errorf("%s, %s: Loads says %q, want it absent", c.Name, id, got)
			} else if w != "" && got != w {
				t.Errorf("%s, %s: Loads says %q, want %q", c.Name, id, got, w)
			}
		}
	}
}

// A bodyweight movement at 0 is 0; cardio at 0, a movement never trained with
// no first load, and one with no load recorded are not in it.
func TestLoadsOfBodyweightAtZero(t *testing.T) {
	c := profiled(t, bodyweightWeek())
	c.holds = append(c.holds, hold{ID: "ask-dead-bug", Week: 6, Scope: "patterns", Level: "hold", Movements: []string{"dead_bug"}})
	loads := c.Loads(3, nil)
	for id, want := range map[string]string{"hanging_knee_raise": "0", "dead_bug": "0", "weighted_plank": "2.5; 5 not earned"} {
		if loads[id] != want {
			t.Errorf("%s: Loads says %q, want %q", id, loads[id], want)
		}
	}
	for _, id := range []string{"elliptical", "bird_dog", "side_plank", "mixed_crunch"} {
		if got, ok := loads[id]; ok {
			t.Errorf("%s: Loads says %q, want it absent", id, got)
		}
	}
	if got := c.Loads(9, nil); got != nil {
		t.Errorf("a day not in the schedule: Loads says %v, want none", got)
	}
}
