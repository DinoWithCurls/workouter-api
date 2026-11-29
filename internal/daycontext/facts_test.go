package daycontext

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

// profiled is a copy of a fixture's context with the test profile's sections
// the way Load reads them.
func profiled(t *testing.T, c *Week) *Week {
	t.Helper()
	v := *c
	var err error
	if v.sections, err = personSections(testProfile(), v.target); err != nil {
		t.Fatal(err)
	}
	return &v
}

func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) && i < len(w); i++ {
		if g[i] != w[i] {
			return "got  " + g[i] + "\nwant " + w[i]
		}
	}
	return "lengths differ"
}

// TestDayDropsNothing is the nothing-dropped test on every fixture: the checks
// of Check (each candidate on exactly one list, every session, the allowed
// load against the allowed load, tags, sets, range, implements, pain, the header
// facts), and for each case what it has to show.
func TestDayDropsNothing(t *testing.T) {
	wants := map[string][]string{
		"build week, day 1": {
			"KEEP: last week's day 1, in its order; sets carry over\n",
			"movement | muscle | implement | sets | last range | last sessions, oldest first | allowed load\n",
			// a step earned, and one allowed back under a hold (and its tag)
			"rear_delt_fly | shoulders | pin_stack | x3 | 12-15 | w4d1 15 15/15/15 easy (asked 10) · w5d1 20 15/15/15 easy | 20; 25 earned: step up\n",
			"| 30, or 35 (ASKED; allowed back under the hold, not earned)\n",
			// a light issue, with "or lower"
			"| 5, or lower (light: elbow-light)\n",
			// a pin without a level: its issue's id
			"concentration_curl | arms | dumbbell | 10-12 | w4d2 5 10/10/8 moderate later | 5 (wrist-note)\n",
			// an implement the history used, first; a session on an implement that is not the first
			"incline_chest_press | chest | barbell (or dumbbell, pin_stack) | x3 | 8-10 | w4d1 7.5 10/9/8 moderate \"Shoulder started flaring up\" · w5d1 5@barbell 12/12/8 hard | 5 (shoulder-flare)\n",
			// pain at away 0 stays where it was, tagged
			"| 7.5; 10 not earned (pain last session: hold, or swap it, not counted)\n",
			"NEW, never trained (M5): dip (arms; assist_stack; a first session starts at 60 assist or more, below bodyweight 91), front_raise (shoulders; dumbbell, pin_stack), shrug (shoulders; dumbbell, barbell)\n",
			"away 2 weeks, last pain-free 7.5 |", "away 1 week, last pain-free 10 |", "away 2 weeks, never without pain |",
			// P4's return load leads the allowed load, as the gate takes it
			"| return at 7.5 (P4); 10; 12.5 not earned\n", "| return at 10 (P4); 12.5; 15 not earned\n",
			"| return at 10 (P4, never without pain); 10; 15 not earned\n",
			"BLOCKED (do not prescribe; not a swap): cable_crossover (no-crossover), upright_row (neck-block)\n",
			"EXCLUDED now (drop; not a swap): dumbbell_fly\n",
			"Swaps left today: 2 (the week has used 0 of 2). 1 of KEEP may go without counting if the day goes down to its budget of 4.\n",
			"New movements: at most 3 today (the week has used 0 of 3).\n",
			"Open with seated_chest_press (M2: it has opened every push day for 2 weeks).\n",
			// every flag of a session, and a note with the separators in it
			"w3d4 15 15/15/15 x2 hard couldn't complete off-plan dropped later (asked 20) \"Needed 'help' on the last one\"",
			"\"Was slightly difficult | on the last set\"",
			// no load to step from, and an assist stack
			"push_up | chest | bodyweight | 12-15 | w4d1 bw 15/12/10 moderate | -\n",
			"| assist 37.5; 30 not earned\n",
		},
		"a lighter week": {
			"LIGHTER WEEK (his choice)", "KEEP: last week's day 1, in its order\n", "| - | 12-15 |",
			"take 15 (shoulder-flare; a rung below 20)", "take 25 (ASKED; a rung below 30)", "take assist 45 (a rung below assist 37.5)",
		},
		"a first week": {
			"FIRST WEEK:", "SLOTS:", "MOVEMENTS (first week: all new): ",
			"dip (arms; assist_stack; a first session starts at 60 assist or more, below bodyweight 91)",
		},
		"a decided day of the same type, loads fixed": {
			"WEEK SO FAR:\nAlready decided, same day type, day 1: seated_chest_press 3x12-15 20@pin_stack | ",
			"This day varies it, never copies it (M3): swap one or two accessories; a load does not rise to make it differ.\n",
			"Swaps left today: none (the week has used both).\n",
			"New movements: at most 2 today (the week has used 1 of 3).\n",
			"| at most 20 (shoulder-flare; set by day 1)\n", "| assist at least 37.5 (set by day 1)\n",
			"below bodyweight 91; assist at least 60, set by day 1)",
		},
		"a trained day, other days, swaps used": {
			"Trained, same day type, day 1:", "Other days this week use: bicep_curl, lat_pulldown\n",
			"New movements: none today; every movement must have history.\n",
			"front_raise (shoulders; dumbbell, pin_stack; at most 5, set by day 1)",
		},
		"a smaller day than last week's":                           {"2 of KEEP may go without counting if the day goes down to its budget of 3."},
		"an opener that has stayed two weeks":                      {"KEEP: last week's day 4, in its order"},
		"a hold asked light":                                       {"rear_delt_fly | shoulders | pin_stack | x3 | 12-15 | w4d1 15 15/15/15 easy (asked 10) · w5d1 20 15/15/15 easy | 20, or lower (light: ASKED)"},
		"a person's hold on everything, one issue level hold only": {"(ASKED, shoulder-flare)", "(ASKED)"},
	}
	for _, c := range dayCases() {
		t.Run(c.Name, func(t *testing.T) {
			v := profiled(t, c.C)
			for _, m := range v.Check(c.Day, c.Decided) {
				t.Error(m)
			}
			text, err := v.DayContext(c.Day, c.Decided)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range wants[c.Name] {
				if !strings.Contains(text, w) {
					t.Errorf("want %q in:\n%s", w, text)
				}
			}
			// A rule is cited by its id, never as "rule N".
			for _, bad := range []string{"rule 3", "rule 4"} {
				if strings.Contains(text, bad) {
					t.Errorf("the day message says %q:\n%s", bad, text)
				}
			}
		})
	}
}

// A movement with pain last session is in KEEP, with the pain tag, and not in
// OUT FOR PAIN, which is for what has been away.
func TestNoOutForPainAtAwayZero(t *testing.T) {
	c := profiled(t, fullWeek())
	f, err := c.dayFacts(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range f.Out {
		if l.Away.WeeksAway < 1 {
			t.Errorf("%s is out for pain at away %d", l.ID, l.Away.WeeksAway)
		}
		if l.ID == "hammer_curl" {
			t.Errorf("hammer_curl had pain last session and is out for pain")
		}
	}
	var keep *MovementLine
	for i, l := range f.Keep {
		if l.ID == "hammer_curl" {
			keep = &f.Keep[i]
		}
	}
	if keep == nil || !keep.Load.PainHold || !strings.Contains(keep.Load.Text(), painHoldTag) {
		t.Fatalf("hammer_curl in KEEP = %+v, want it there with the pain tag", keep)
	}
	text := f.render()
	out := text[strings.Index(text, "OUT FOR PAIN (P4)"):]
	if end := strings.Index(out, "\n\n"); end > 0 {
		out = out[:end]
	}
	if strings.Contains(out, "hammer_curl") {
		t.Errorf("hammer_curl is in OUT FOR PAIN:\n%s", out)
	}
	// And when the pain was a week before that, it is out, with its way back.
	c.hist["hammer_curl"] = c.hist["hammer_curl"][:1]
	c.hist["hammer_curl"] = append(c.hist["hammer_curl"], row("hammer_curl", 4, 1, 7.5, []int{10, 6}, "10-12", pain(), incomplete()))
	c.plans[5].Days[0].Exercises = exercises(3, "seated_chest_press") // not prescribed since
	f, _ = c.dayFacts(1, nil)
	found := false
	for _, l := range f.Out {
		found = found || (l.ID == "hammer_curl" && l.Away.WeeksAway == 1)
	}
	if !found {
		t.Errorf("pain a week earlier: hammer_curl is not out for pain at away 1")
	}
}

// TestCheckSeesWhatIsDropped hands Check a day with one thing taken out or
// changed, each of which has to be a miss: the hand mutations of the renderer.
func TestCheckSeesWhatIsDropped(t *testing.T) {
	base := dayCases()[0]
	c := profiled(t, base.C)
	f, err := c.dayFacts(base.Day, base.Decided)
	if err != nil {
		t.Fatal(err)
	}
	text := f.render()
	if got := c.checkFacts(base.Day, base.Decided, f, text); len(got) != 0 {
		t.Fatalf("the base day already has misses: %v", got)
	}
	cut := func(s string) string { return strings.Replace(text, s, "", 1) }
	line := func(prefix string) string {
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, prefix) {
				return l + "\n"
			}
		}
		t.Fatalf("no line %q", prefix)
		return ""
	}
	for _, m := range []struct {
		name string
		text string
		edit func(f *DayFacts)
		want string
	}{
		{"a list dropped (KEEP)", strings.Replace(text, line("seated_chest_press"), "", 1), nil, "seated_chest_press"},
		{"a whole list heading and lines dropped (COULD COME IN)", text[:strings.Index(text, "COULD COME IN")] + text[strings.Index(text, "NEW, never"):], nil, "pec_deck_fly"},
		{"a line told twice", strings.Replace(text, line("rear_delt_fly"), line("rear_delt_fly")+line("rear_delt_fly"), 1), nil, "rear_delt_fly"},
		{"a tag dropped", strings.Replace(text, "| 20 (shoulder-flare)\n", "| 20\n", 1), nil, "tag"},
		{"the ASKED tag dropped", strings.Replace(text, "(ASKED; allowed back", "(allowed back", 1), nil, "ASKED"},
		{"Up and Last swapped", strings.Replace(text, "| 20; 25 earned: step up\n", "| 25; 20 earned: step up\n", 1), nil, "rear_delt_fly"},
		{"earned dropped", strings.Replace(text, "20; 25 earned: step up", "20; 25", 1), nil, "earned"},
		{"earned said as an offer", strings.Replace(text, "20; 25 earned: step up", "20, or 25 earned", 1), nil, "25"},
		{"not earned said as an offer", strings.Replace(text, "pec_deck_fly | chest | pin_stack | 12-15 | w3d1 20 15/15/15 moderate · w5d4 25 12/12/10 hard later | 25; 30 not earned", "pec_deck_fly | chest | pin_stack | 12-15 | w3d1 20 15/15/15 moderate · w5d4 25 12/12/10 hard later | 25, or 30", 1), nil, "30"},
		{"or lower dropped", strings.Replace(text, "| 5, or lower (light", "| 5 (light", 1), nil, "lower"},
		{"the hold-back wording dropped", strings.Replace(text, "(ASKED; allowed back under the hold, not earned)", "(ASKED)", 1), nil, "allowed back"},
		{"a session dropped", strings.Replace(text, "w4d1 15 15/15/15 easy (asked 10) · ", "", 1), nil, "rear_delt_fly"},
		{"a session's difficulty dropped", strings.Replace(text, "w5d1 20 15/15/15 easy", "w5d1 20 15/15/15", 1), nil, "difficulty"},
		{"a session's note dropped", strings.Replace(text, ` "Shoulder started flaring up"`, "", 1), nil, "note"},
		{"a session's implement dropped", strings.Replace(text, "w5d1 5@barbell 12/12/8", "w5d1 5 12/12/8", 1), nil, "implement"},
		{"a session's (asked N) dropped", strings.Replace(text, " (asked 10)", "", 1), nil, "asked"},
		{"an implement dropped", strings.Replace(text, "barbell (or dumbbell, pin_stack)", "barbell", 1), nil, "implement"},
		{"the carried sets dropped", strings.Replace(text, "| pin_stack | x3 | 12-15 | w4d1 15", "| pin_stack | - | 12-15 | w4d1 15", 1), nil, "sets"},
		{"the last range dropped", strings.Replace(text, "| x3 | 12-15 | w4d1 15", "| x3 | - | w4d1 15", 1), nil, "last range"},
		{"the pain tag dropped (away 0)", strings.Replace(text, " (pain last session: hold, or swap it, not counted)", "", 1), nil, "pain last session"},
		{"an away-0 movement rendered out for pain", strings.Replace(strings.Replace(text, line("hammer_curl"), "", 1), "OUT FOR PAIN (P4)\n", "OUT FOR PAIN (P4)\n"+strings.TrimSuffix(strings.Replace(line("hammer_curl"), " (pain last session: hold, or swap it, not counted)", "", 1), "\n")+" | away 0 weeks, never without pain | 7.5\n", 1), nil, "hammer_curl"},
		{"the away line dropped", strings.Replace(text, "away 2 weeks, last pain-free 7.5 | ", "", 1), nil, "columns"},
		{"the return load dropped", strings.Replace(text, "return at 7.5 (P4); ", "", 1), nil, "return"},
		{"the return rung dropped", strings.Replace(text, "return at 10 (P4, never without pain); ", "", 1), nil, "return"},
		{"a return shown where there is none", strings.Replace(text, "| 5, or lower (light", "| return at 5 (P4); 5, or lower (light", 1), nil, "should not"},
		{"the pain-free load dropped", strings.Replace(text, "away 2 weeks, last pain-free 7.5", "away 2 weeks, never without pain", 1), nil, "away"},
		{"the blocked list dropped", cut(line("BLOCKED")), nil, "cable_crossover"},
		{"the excluded list dropped", cut(line("EXCLUDED")), nil, "excluded"},
		{"the new list dropped", cut(line("NEW, never")), nil, "front_raise"},
		{"the first assist dropped", strings.Replace(text, "; a first session starts at 60 assist or more, below bodyweight 91", "", 1), nil, "first assist"},
		{"the swaps line dropped", cut(line("Swaps left")), nil, "swaps"},
		{"the free drops dropped", strings.Replace(text, " 1 of KEEP may go without counting if the day goes down to its budget of 4.", "", 1), nil, "free drops"},
		{"the new-movement count dropped", cut(line("New movements")), nil, "new-movement"},
		{"the opener dropped", cut(line("Open with")), nil, "opener"},
		{"the task line dropped", cut(line("Plan day")), nil, "task line"},
		{"an away-1 movement listed as a swap", text, func(f *DayFacts) {
			f.Could = append(f.Could, f.Out[1])
			f.Out = append([]MovementLine{f.Out[0]}, f.Out[2:]...)
		}, "out for pain"},
		{"a candidate left out of every list in the facts", text, func(f *DayFacts) { f.Could = f.Could[1:] }, "0 lists"},
		{"a candidate on two lists in the facts", text, func(f *DayFacts) { f.Could = append(f.Could, f.Keep[0]) }, "2 lists"},
		{"a blocked movement left in KEEP", text, func(f *DayFacts) { f.Blocked = f.Blocked[1:]; f.Keep = append(f.Keep, MovementLine{ID: "upright_row"}) }, "upright_row"},
	} {
		t.Run(m.name, func(t *testing.T) {
			ff := f
			if m.edit != nil {
				ff.Keep, ff.Could = append([]MovementLine(nil), f.Keep...), append([]MovementLine(nil), f.Could...)
				ff.Blocked = append([]BlockedLine(nil), f.Blocked...)
				ff.Out = append([]MovementLine(nil), f.Out...)
				m.edit(&ff)
			} else if m.text == text {
				t.Fatal("the mutation changed nothing")
			}
			got := c.checkFacts(base.Day, base.Decided, ff, m.text)
			if len(got) == 0 {
				t.Fatalf("a day with %s has no misses", m.name)
			}
			if joined := strings.Join(got, "\n"); !strings.Contains(joined, m.want) {
				t.Errorf("misses %q do not mention %q", joined, m.want)
			}
		})
	}
}

// The week context is the same for every day of the week, carries the person,
// what they asked, their open issues, and the ladders of every implement.
func TestWeekContext(t *testing.T) {
	c := profiled(t, fullWeek())
	s := c.WeekContext()
	for _, want := range []string{
		"PERSON\n189cm 91kg.",
		"\nASKED (authority 1): the person's own instructions for this plan week.\n- ask-pushdown (said 2026-10-02, on triceps_pushdown): No more weight on the pushdown — keep prescribing these, add no weight\n",
		"\nPAIN (authority 2): open issues. \"do\" is this week's instruction; P3 says when one ends.\n- shoulder-flare (reported 2026-09-20, week 4, observed on incline_chest_press)\n  what: Front of the shoulder flared\n  do: Do not increase pressing\n  clears when: two clean sessions\n",
		"\nNever first in a session: leg_press\n",
		"\nLOADING: every load lands on a rung of the implement it uses.\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("want %q in the week context:\n%s", want, s)
		}
	}
	for im := range c.gym.Implements {
		if !strings.Contains(s, "\n"+im+": ") {
			t.Errorf("the ladder of %s is not in the week context", im)
		}
	}
	for _, gone := range []string{"RETIRED", "OPENED", "SETS PER MUSCLE", "THE PERSON HAS ASKED FOR", "OPEN ISSUES", "old-knee"} {
		if strings.Contains(s, gone) {
			t.Errorf("the week context carries %q, which the rulings dropped", gone)
		}
	}
	// The same for every day, so it can be a cached prefix.
	for _, other := range dayCases() {
		if other.C.target == c.target && other.Name != "a hold asked light" && other.Name != "a person's hold on everything, one issue level hold only" {
			if got := profiled(t, other.C).WeekContext(); got != s {
				t.Errorf("the week context differs for %q:\n%s", other.Name, firstDiff(got, s))
			}
		}
	}
	if sys := c.System(); sys != "THE RULES\n\n"+s {
		t.Errorf("System() = rules, a blank line and the week context; got %q...", sys[:min(len(sys), 80)])
	}
	if c.Rules() != "THE RULES" {
		t.Errorf("Rules() = %q, want the rules file alone", c.Rules())
	}
}

func TestSessionLineFormat(t *testing.T) {
	got := SessionLine(row("face_pull", 3, 4, 15, []int{15, 15, 15}, "12-15", hard(), exposures(2), incomplete(), offPlan(), dropped(), later(), asked(20), noteOf(`say "hi"`), onImpl("dumbbell")), []string{"pin_stack", "dumbbell"})
	if want := `w3d4 15@dumbbell 15/15/15 x2 hard couldn't complete off-plan dropped later (asked 20) "say 'hi'"`; got != want {
		t.Errorf("Session = %q, want %q", got, want)
	}
	if got, want := SessionLine(row("push_up", 4, 1, 0, []int{15}, "", noLoad(), noDay(), onImpl("bodyweight")), []string{"bodyweight"}), "w4 bw 15"; got != want {
		t.Errorf("Session = %q, want %q", got, want)
	}
	c := profiled(t, fullWeek())
	if got, want := c.historyLine("rear_delt_fly", c.hist["rear_delt_fly"]), "rear_delt_fly | last range 12-15 | w4d1 15 15/15/15 easy (asked 10) · w5d1 20 15/15/15 easy"; got != want {
		t.Errorf("get_history = %q, want %q", got, want)
	}
}

// TestPromptLint: no rule reaches the model that the rules do not define, and no
// list reaches it that no rule refers to.
func TestPromptLint(t *testing.T) {
	raw, err := os.ReadFile("../../RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	rules := string(raw)
	defined := map[string]int{}
	idRe := regexp.MustCompile(`\b[LPMR][0-9]+\b`)
	for _, l := range strings.Split(rules, "\n") {
		if m := regexp.MustCompile(`^([LPMR][0-9]+) `).FindStringSubmatch(l); m != nil {
			defined[m[1]]++
		}
	}
	// (2) unique.
	for id, n := range defined {
		if n > 1 {
			t.Errorf("rule %s is defined %d times in RULES.md", id, n)
		}
	}
	if len(defined) < 20 {
		t.Errorf("only %d rule ids found in RULES.md: the lint is reading the wrong thing", len(defined))
	}
	// (1) every id in what the model is sent is defined at the start of a line there.
	var sent []string
	for _, c := range dayCases() {
		v := profiled(t, c.C)
		s, err := v.DayContext(c.Day, c.Decided)
		if err != nil {
			t.Fatal(err)
		}
		sent = append(sent, s, v.WeekContext())
	}
	for _, s := range sent {
		for _, id := range idRe.FindAllString(s, -1) {
			if defined[id] == 0 {
				t.Errorf("the model is sent %q, which RULES.md does not define", id)
			}
		}
	}
	// The repair texts: what the agent and the gate say back, as written in code.
	for _, s := range sourceStrings(t, "../agent", "../validate") {
		for _, id := range idRe.FindAllString(s, -1) {
			if defined[id] == 0 {
				t.Errorf("a repair text says %q, which RULES.md does not define: %q", id, s)
			}
		}
	}
	// (3) no "rule N": rules are cited by id.
	ruleN := regexp.MustCompile(`(?i)rule [0-9]`)
	if ruleN.MatchString(rules) {
		t.Errorf("RULES.md says %q: rules are cited by id", ruleN.FindString(rules))
	}
	for _, s := range sent {
		if m := ruleN.FindString(s); m != "" {
			t.Errorf("a day message says %q: rules are cited by id", m)
		}
	}
	// (4) every list the day shows is a heading the rules use.
	for _, h := range []string{"KEEP", "COULD COME IN", "NEW", "OUT FOR PAIN", "BLOCKED", "EXCLUDED"} {
		if !strings.Contains(rules, h) {
			t.Errorf("a list is headed %q and RULES.md never mentions it", h)
		}
	}
	// The headings the day writes are the ones lint (4) names.
	text, _ := profiled(t, fullWeek()).DayContext(1, nil)
	for _, h := range []string{"KEEP:", "COULD COME IN:", "NEW, never trained (M5):", "OUT FOR PAIN (P4)", "BLOCKED (", "EXCLUDED now ("} {
		if !strings.Contains(text, h) {
			t.Errorf("the day message has no %q heading", h)
		}
	}
	_ = workout.PlanDay{}
}
