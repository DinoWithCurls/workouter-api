package daycontext

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

// personText is what the static block says of a profile: the person, what they
// asked and their open issues.
func personText(raw []byte, week int) (string, error) {
	p, err := personSections(raw, week)
	if err != nil {
		return "", err
	}
	return (&Week{sections: p}).StaticBlock(), nil
}

// A plan for week 5 must not be sent a hold set in week 7 or an issue reported
// during week 5: the model would obey instructions that did not exist yet. An
// issue reported in the app during week 5 says so with fromWeek, and is sent.
func TestPersonIsAsOfTheTargetWeek(t *testing.T) {
	raw := []byte(`{
		"holds": [{"id": "hold-all", "week": 7, "level": "hold", "scope": "everything", "text": "no increases"}],
		"openIssues": [
			{"id": "knee", "week": 5, "text": "knee", "handling": "h", "clearsWhen": "c"},
			{"id": "shoulder", "week": 3, "text": "shoulder", "handling": "h", "clearsWhen": "c"},
			{"id": "elbow", "week": 5, "fromWeek": 5, "text": "elbow"}
		]
	}`)
	cases := []struct {
		name string
		week int
		want []string
		not  []string
	}{
		{"week 4", 4, []string{"shoulder"}, []string{"hold-all", "knee", "elbow"}},
		{"week 5", 5, []string{"shoulder", "elbow"}, []string{"hold-all", "knee"}},
		{"week 6", 6, []string{"shoulder", "knee", "elbow"}, []string{"hold-all"}},
		{"week 7", 7, []string{"shoulder", "knee", "elbow", "hold-all"}, nil},
		// An ask lasts the plan week it was said for.
		{"week 8", 8, []string{"shoulder", "knee", "elbow"}, []string{"hold-all"}},
		{"week 9", 9, []string{"shoulder", "knee", "elbow"}, []string{"hold-all"}},
		{"no week given", 0, []string{"shoulder", "knee", "elbow", "hold-all"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := personText(raw, c.week)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range c.want {
				if !strings.Contains(got, "- "+id+" ") {
					t.Errorf("%s is missing: want %q in:\n%s", id, "- "+id+" ", got)
				}
			}
			for _, id := range c.not {
				if strings.Contains(got, "- "+id+" ") {
					t.Errorf("%s sent before it existed: want no %q in:\n%s", id, "- "+id+" ", got)
				}
			}
		})
	}
}

// A bodyweight reading from the app has a decimal; a whole one reads as before.
func TestPersonBodyweight(t *testing.T) {
	for _, c := range []struct{ name, kg, want string }{
		{"a whole number", "90", "180cm 90kg."},
		{"a decimal", "90.5", "180cm 90.5kg."},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := personText([]byte(`{"body": {"heightCm": 180, "weightKg": `+c.kg+`, "trainingAge": "a year"}}`), 1)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("%s kg: want %q in:\n%s", c.kg, c.want, out)
			}
		})
	}
}

// The submit gate starts an issue on the same week the prose does: one reported
// in the app holds its movements for the rest of that week, one written before
// it from the week after.
func TestIssueConstraintStartsWhereThePromptDoes(t *testing.T) {
	c := &Week{
		lib: workout.Library{Patterns: []workout.Pattern{{ID: "leg_press", LoadPatterns: []string{"deep_knee_flexion"}}}},
		issues: []openIssue{
			{ID: "old", Week: 5, Level: "hold", LoadPatterns: []string{"deep_knee_flexion"}},
			{ID: "app", Week: 5, FromWeek: 5, Level: "hold", LoadPatterns: []string{"deep_knee_flexion"}},
		},
	}
	got := map[string]int{}
	for _, cs := range c.Constraints() {
		got[cs.ID] = cs.FromWeek
	}
	if got["old"] != 6 || got["app"] != 5 {
		t.Errorf("FromWeek old=%d app=%d, want 6 and 5", got["old"], got["app"])
	}
}

// A hold on some movements names them: the gate refuses them, and a prompt that
// only said "patterns" would leave the model to find out by being refused.
func TestHoldNamesItsMovements(t *testing.T) {
	out, err := personText([]byte(`{"holds": [
		{"id": "hold-lateral_raise", "said": "2026-10-14", "week": 7, "scope": "patterns", "level": "block", "text": "elbow", "movements": ["lateral_raise", "cable_curl"]},
		{"id": "hold-all", "said": "2026-09-16", "week": 7, "scope": "everything", "level": "hold", "text": "no increases"}
	]}`), 7)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"- hold-lateral_raise (said 2026-10-14, on lateral_raise, cable_curl): elbow — do not prescribe these at all",
		"- hold-all (said 2026-09-16, everything): no increases",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
}

// A first-run profile has no issues, holds or session sizes, and the agent's
// view of it must still read.
func TestAFirstRunProfileReads(t *testing.T) {
	raw := []byte(`{"body":{"heightCm":180,"weightKg":80,"trainingAge":"two years"},"goals":["build strength"],"schedule":{"daysPerWeek":4,` +
		`"split":["push","pull","legs","full","rest","rest","rest"],"sessionBudget":{"weekday":{"minutes":60},"saturday":{"minutes":90}}}}`)
	out, err := personText(raw, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"180cm 80kg. two years", "Goals: build strength", "Split: push/pull/legs/full/rest/rest/rest (4 days)"} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if ex, err := ExcludedMovements(raw); err != nil || len(ex) != 0 {
		t.Errorf("ExcludedMovements = %v, err %v; want none, nil", ex, err)
	}
}

// A hold gates the plan week it was said for and no later one, in the
// constraints the day's lines and the gate read; an issue goes on.
func TestAHoldEndsWithItsWeekInTheConstraints(t *testing.T) {
	c := &Week{
		lib: workout.Library{Patterns: []workout.Pattern{{ID: "leg_press", LoadPatterns: []string{"deep_knee_flexion"}}}},
		holds: []hold{
			{ID: "hold-all", Level: "hold", Scope: "everything", Week: 7},
			{ID: "no-week", Level: "hold", Scope: "everything"},
		},
		issues: []openIssue{{ID: "knee", Week: 5, Level: "hold", LoadPatterns: []string{"deep_knee_flexion"}}},
	}
	for _, w := range []struct {
		week int
		hold bool
	}{{7, true}, {8, false}, {9, false}} {
		c.target = w.week
		inForce := map[string]bool{}
		for _, cs := range c.Constraints() {
			inForce[cs.ID] = cs.InForce(w.week)
		}
		if inForce["hold-all"] != w.hold || !inForce["knee"] {
			t.Errorf("week %d: in force hold %v knee %v, want %v and true", w.week, inForce["hold-all"], inForce["knee"], w.hold)
		}
		for _, cs := range c.Constraints() {
			if cs.ID == "hold-all" && (cs.FromWeek != 7 || cs.ToWeek != 7) {
				t.Errorf("hold covers weeks %d-%d, want 7-7", cs.FromWeek, cs.ToWeek)
			}
			if cs.ID == "no-week" {
				t.Errorf("a hold with no week is a constraint: %+v", cs)
			}
		}
	}
}

// The app is told why a load is held only while the limit is in force.
func TestLimitsDropAHoldAfterItsWeek(t *testing.T) {
	c := &Week{
		lib:    workout.Library{Patterns: []workout.Pattern{{ID: "leg_press", LoadPatterns: []string{"deep_knee_flexion"}}}},
		holds:  []hold{{ID: "hold-all", Level: "hold", Scope: "everything", Week: 7}},
		issues: []openIssue{{ID: "knee", Week: 5, Level: "hold", LoadPatterns: []string{"deep_knee_flexion"}}},
	}
	for _, w := range []struct {
		week int
		want int
	}{{7, 2}, {8, 1}} {
		c.target = w.week
		if got := c.Limits("leg_press"); len(got) != w.want {
			t.Errorf("week %d: %d limits, want %d: %+v", w.week, len(got), w.want, got)
		}
	}
}

// The second-day list is the person's: code reads it, the model is never sent
// it, and a movement that is not in the library is an error, not a silent gap.
func TestSecondDayLightIsReadNotRendered(t *testing.T) {
	library := map[string]workout.Pattern{"seated_chest_press": {}, "seated_cable_row": {}}
	base := `"body": {"heightCm": 180, "weightKg": 80, "trainingAge": "two years"}`
	with := []byte(`{` + base + `, "secondDayLight": {"patternIds": ["seated_chest_press", "seated_cable_row"], "note": "go one rung lighter on the second day"}}`)
	without := []byte(`{` + base + `}`)

	got, err := personText(with, 7)
	if err != nil {
		t.Fatalf("the key is refused as unruled: %v", err)
	}
	if plain, _ := personText(without, 7); got != plain {
		t.Errorf("the key changes what the model is sent:\n%s\nagainst\n%s", got, plain)
	}
	for _, leak := range []string{"seated_chest_press", "one rung lighter"} {
		if strings.Contains(got, leak) {
			t.Errorf("the model is sent %q:\n%s", leak, got)
		}
	}

	list, err := SecondDayLight(with, library)
	if err != nil || len(list) != 2 || !list["seated_chest_press"] || !list["seated_cable_row"] {
		t.Errorf("SecondDayLight = %v, %v; want both movements", list, err)
	}
	if list, err := SecondDayLight(without, library); err != nil || len(list) != 0 {
		t.Errorf("a profile without the key: SecondDayLight = %v, %v; want none", list, err)
	}

	typo := []byte(`{"secondDayLight": {"patternIds": ["triceps_pushdwn", "seated_chest_press", "seated_chest_pres"]}}`)
	if _, err := SecondDayLight(typo, library); err == nil ||
		!strings.Contains(err.Error(), "seated_chest_pres, triceps_pushdwn") || strings.Contains(err.Error(), "seated_chest_press,") {
		t.Errorf("a typo: err = %v, want it to name seated_chest_pres and triceps_pushdwn only", err)
	}
}
