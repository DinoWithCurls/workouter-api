package dayctx

import (
	"regexp"
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// A list with nothing in it is skipped, heading included; and a heading is there
// exactly when its list is.
func TestV2SkipsEmptyLists(t *testing.T) {
	for _, c := range v2Cases() {
		t.Run(c.Name, func(t *testing.T) {
			v := asV2(t, c.C)
			f, err := v.dayFacts(c.Day, c.Decided)
			if err != nil {
				t.Fatal(err)
			}
			text := f.render()
			for _, h := range []struct {
				heading string
				n       int
			}{
				{"KEEP:", len(f.Keep)}, {"COULD COME IN:", len(f.Could)}, {"OUT FOR PAIN (P4)", len(f.Out)},
				{"NEW, never trained (M5):", len(f.New)}, {"MOVEMENTS (first week", len(f.New)},
				{"BLOCKED (", len(f.Blocked)}, {"EXCLUDED now (", len(f.Excluded)},
			} {
				if got := strings.Contains(text, "\n"+h.heading) || strings.HasPrefix(text, h.heading); got != (h.n > 0) && !strings.HasPrefix(h.heading, "MOVEMENTS") && !strings.HasPrefix(h.heading, "NEW") {
					t.Errorf("%q is %v with %d entries:\n%s", h.heading, got, h.n, text)
				}
			}
			if len(f.New) > 0 != (strings.Contains(text, "NEW, never trained (M5): ") || strings.Contains(text, "MOVEMENTS (first week: all new): ")) {
				t.Errorf("the NEW list is %d long and the text disagrees:\n%s", len(f.New), text)
			}
			// No heading with nothing under it.
			if bare := regexp.MustCompile(`(?m)^(KEEP:.*|COULD COME IN:.*|OUT FOR PAIN \(P4\)|[A-Z ,()a-z;:]+: )\n(\n|$)`).FindString(text); bare != "" {
				t.Errorf("a heading with nothing under it, %q:\n%s", bare, text)
			}
			for _, empty := range []string{"NEW, never trained (M5): \n", "BLOCKED (do not prescribe; not a swap): \n", "EXCLUDED now (drop; not a swap): \n", "Other days this week use: \n", "This day varies"} {
				if strings.Contains(text, empty) && !(empty == "This day varies" && len(f.Same) > 0) {
					t.Errorf("%q in:\n%s", empty, text)
				}
			}
		})
	}
}

// COULD COME IN is by muscle (chest, shoulders, back, arms, ...) and then id;
// OUT FOR PAIN and NEW by id.
func TestV2ListsAreInTheirOrder(t *testing.T) {
	c := asV2(t, v2Week())
	f, err := c.dayFacts(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(ls []DayLine) string {
		var out []string
		for _, l := range ls {
			out = append(out, l.ID)
		}
		return strings.Join(out, ",")
	}
	if got, want := ids(f.Could), "pec_deck_fly,push_up,face_pull,assisted_dip,bicep_curl,concentration_curl"; got != want {
		t.Errorf("COULD COME IN order %s, want %s", got, want)
	}
	if got, want := ids(f.Out), "lying_triceps_extension,overhead_triceps_extension,preacher_curl"; got != want {
		t.Errorf("OUT FOR PAIN order %s, want %s", got, want)
	}
	if got, want := ids(f.Keep), "seated_chest_press,incline_chest_press,hammer_curl,rear_delt_fly,lateral_raise,triceps_pushdown"; got != want {
		t.Errorf("KEEP is last week's order: %s, want %s", got, want)
	}
	// A back movement sits between shoulders and arms.
	c.lib.Patterns = append(c.lib.Patterns, model.Pattern{ID: "straight_arm_pulldown", Muscle: "back"})
	c.gym.Movements["straight_arm_pulldown"] = []string{"pin_stack"}
	c.hist["straight_arm_pulldown"] = []store.Digest{row("straight_arm_pulldown", 4, 2, 20, []int{12, 12}, "12-15", moderate())}
	f, _ = c.dayFacts(2, nil)
	if got := ids(f.Could); !strings.HasPrefix(got, "face_pull,lateral_raise,rear_delt_fly,straight_arm_pulldown,assisted_dip") {
		t.Errorf("a back movement is not between shoulders and arms: %s", got)
	}
}

func TestV2EdgeFacts(t *testing.T) {
	t.Run("a day outside the schedule", func(t *testing.T) {
		c := asV2(t, v2Week())
		for _, d := range []int{0, len(c.split), -1} {
			if _, err := c.dayFacts(d, nil); err == nil {
				t.Errorf("dayFacts(%d) gave a day", d)
			}
		}
		if _, err := c.dayFacts(len(c.split)-1, nil); err != nil {
			t.Errorf("the last day: %v", err)
		}
	})
	t.Run("an opener the day cannot use is not told", func(t *testing.T) {
		c := asV2(t, v2Week())
		for w := 4; w <= 5; w++ {
			p := c.plans[w]
			p.Days = append(p.Days, model.PlanDay{DayNumber: 3, Exercises: exercises(3, "seated_chest_press")})
			c.plans[w] = p
		}
		text, _ := c.DayContext(3, nil)
		if strings.Contains(text, "Open with") {
			t.Errorf("a leg day is told to open with a chest press:\n%s", text)
		}
	})
	t.Run("last week's movement with no history", func(t *testing.T) {
		c := asV2(t, v2Week())
		p := c.plans[5]
		p.Days[0].Exercises = append(append([]model.PlanExercise(nil), p.Days[0].Exercises...), exercises(3, "shrug")...)
		c.plans[5] = p
		text, _ := c.DayContext(1, nil)
		if !strings.Contains(text, "shrug | shoulders | dumbbell (or barbell) | x3 | - | - | -\n") {
			t.Errorf("shrug is not a KEEP line with nothing to show:\n%s", text)
		}
		if strings.Contains(text, "front_raise (shoulders; dumbbell, pin_stack), shrug") {
			t.Errorf("shrug is on two lists:\n%s", text)
		}
		for _, m := range c.CheckV2(1, nil) {
			t.Error(m)
		}
	})
	t.Run("only the last three sessions", func(t *testing.T) {
		c := asV2(t, v2Week())
		c.hist["pec_deck_fly"] = append([]store.Digest{row("pec_deck_fly", 1, 1, 10, []int{12}, "12-15"), row("pec_deck_fly", 2, 1, 15, []int{12}, "12-15")}, c.hist["pec_deck_fly"]...)
		text, _ := c.DayContext(1, nil)
		if !strings.Contains(text, "pec_deck_fly | chest | pin_stack | 12-15 | w2d1 15 12 · w3d1 20 15/15/15 moderate · w5d4 25 12/12/10 hard later |") {
			t.Errorf("pec_deck_fly's sessions are not the last %d of four:\n%s", HistoryCap, text)
		}
		if strings.Contains(text, "w1d1 10") {
			t.Errorf("the oldest session is shown:\n%s", text)
		}
		c.hist["pec_deck_fly"] = append(c.hist["pec_deck_fly"], row("pec_deck_fly", 5, 1, 30, []int{12}, "12-15"))
		text, _ = c.DayContext(1, nil)
		if strings.Contains(text, "w2d1 15") || !strings.Contains(text, "w3d1 20 15/15/15 moderate · w5d4 25 12/12/10 hard later · w5d1 30 12") {
			t.Errorf("not the last %d sessions:\n%s", HistoryCap, text)
		}
		for _, m := range c.CheckV2(1, nil) {
			t.Error(m)
		}
	})
	t.Run("an assist stack with history and no load to step from", func(t *testing.T) {
		c := asV2(t, v2Week())
		for i := range c.hist["assisted_dip"] {
			c.hist["assisted_dip"][i].CarriedLoadKg = nil
		}
		text, _ := c.DayContext(1, nil)
		if !strings.Contains(text, "| assist at least 60 (a first session)\n") {
			t.Errorf("no first assist for an assist stack with no load:\n%s", text)
		}
		for _, m := range c.CheckV2(1, nil) {
			t.Error(m)
		}
	})
	t.Run("a pin from an issue reported this week is not in force yet", func(t *testing.T) {
		c := asV2(t, v2Week())
		c.issues[2].Week, c.issues[2].FromWeek = 6, 6
		text, _ := c.DayContext(1, nil)
		if strings.Contains(text, "wrist-note") && strings.Contains(strings.Split(strings.Split(text, "concentration_curl | ")[1], "\n")[0], "wrist-note") {
			t.Errorf("a pin that applies from next week is tagged:\n%s", text)
		}
		for _, m := range c.CheckV2(1, nil) {
			t.Error(m)
		}
	})
	t.Run("get_history with nothing to show", func(t *testing.T) {
		c := asV2(t, v2Week())
		if got, want := c.historyV2("shrug", nil), "shrug | last range - | -"; got != want {
			t.Errorf("historyV2 = %q, want %q", got, want)
		}
		if got := c.historyV2("rear_delt_fly", nil); !strings.HasPrefix(got, "rear_delt_fly | last range -") {
			t.Errorf("historyV2 of nothing = %q", got)
		}
	})
	t.Run("a block with no never-first movements", func(t *testing.T) {
		c := asV2(t, v2Week())
		c.sections.neverFirst = nil
		if s := c.StaticBlock(); strings.Contains(s, "Never first") {
			t.Errorf("an empty never-first line:\n%s", s)
		}
		if c.Prompt() != PromptV2 || v2Week().Prompt() != PromptV1 {
			t.Errorf("Prompt() = %q and %q, want v2 and v1", c.Prompt(), v2Week().Prompt())
		}
	})
}

// Person under v1 says nothing of movements never first when there are none.
func TestPersonSaysNothingOfNeverFirstWhenThereAreNone(t *testing.T) {
	raw := strings.Replace(string(v2Profile()), `"deferredInPractice": {"patternIds": ["leg_press"]}`, `"deferredInPractice": {"patternIds": []}`, 1)
	s, err := Person([]byte(raw), 6)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s, "Never first") {
		t.Errorf("an empty never-first line:\n%s", s)
	}
	withIt, _ := Person(v2Profile(), 6)
	if !strings.Contains(withIt, "\nNever first in a session: leg_press\n") {
		t.Errorf("v1 lost its never-first line:\n%s", withIt)
	}
}

// One parenthesised group per allowed-load column: the tags, comma-separated,
// then "; " and the explanatory phrases; never two groups, never one inside another.
func TestAllowedLoadIsOneGroup(t *testing.T) {
	c := asV2(t, v2Week())
	c.holds = append(c.holds, hold{ID: "ask-hammer", Week: 6, Scope: "patterns", Level: "hold", Movements: []string{"hammer_curl"}})
	text, err := c.DayContext(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// tags, then the pain phrase: one group
		"| 7.5 (ASKED; pain last session: hold, or swap it, not counted)\n",
		// a held-back step with its tag
		"| 30, or 35 (ASKED; allowed back under the hold, not earned)\n",
		// only the pain phrase
		"| 7.5; 10 not earned (pain last session: hold, or swap it, not counted)\n",
	} {
		if want == "| 7.5; 10 not earned (pain last session: hold, or swap it, not counted)\n" {
			want = strings.Replace(want, "", "", 1)
			if base, _ := asV2(t, v2Week()).DayContext(1, nil); !strings.Contains(base, want) {
				t.Errorf("want %q (the phrase alone) in:\n%s", want, base)
			}
			continue
		}
		if !strings.Contains(text, want) {
			t.Errorf("want %q in:\n%s", want, text)
		}
	}
	// A fixed load, a lighter week, a hold-back plus pain: every column has at most one "(" outside a return.
	for _, k := range v2Cases() {
		v := asV2(t, k.C)
		s, _ := v.DayContext(k.Day, k.Decided)
		for _, l := range strings.Split(s, "\n") {
			cols := splitQuoted(l, " | ")
			if len(cols) < 6 {
				continue
			}
			load := cols[len(cols)-1]
			if strings.HasPrefix(load, "return at") {
				_, load, _ = strings.Cut(load, "; ")
			}
			if strings.Count(load, "(") > 1 || strings.Count(load, ")") > 1 {
				t.Errorf("%s: %q has more than one group", k.Name, load)
			}
		}
	}
	// Held back and pain at once, with a tag: still one group.
	c2 := asV2(t, v2Week())
	c2.hist["triceps_pushdown"][1] = row("triceps_pushdown", 5, 1, 30, []int{10, 6}, "10-12", pain(), asked(35))
	if s, _ := c2.DayContext(1, nil); !strings.Contains(s, "(ASKED; allowed back under the hold, not earned; pain last session: hold, or swap it, not counted)\n") {
		t.Errorf("a held-back step with pain is not one group:\n%s", s)
	}
}
