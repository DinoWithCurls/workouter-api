package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
)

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
		week int
		want []string
		not  []string
	}{
		{4, []string{"shoulder"}, []string{"hold-all", "knee", "elbow"}},
		{5, []string{"shoulder", "elbow"}, []string{"hold-all", "knee"}},
		{6, []string{"shoulder", "knee", "elbow"}, []string{"hold-all"}},
		{7, []string{"shoulder", "knee", "elbow", "hold-all"}, nil},
		{0, []string{"shoulder", "knee", "elbow", "hold-all"}, nil},
	}
	for _, c := range cases {
		got, err := Person(raw, c.week)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range c.want {
			if !strings.Contains(got, "- "+id+" ") {
				t.Errorf("week %d: %s missing", c.week, id)
			}
		}
		for _, id := range c.not {
			if strings.Contains(got, "- "+id+" ") {
				t.Errorf("week %d: %s sent before it existed", c.week, id)
			}
		}
	}
}

// A bodyweight reading from the app has a decimal; a whole one reads as before.
func TestPersonBodyweight(t *testing.T) {
	for kg, want := range map[string]string{"90": "180cm 90kg.", "90.5": "180cm 90.5kg."} {
		out, err := Person([]byte(`{"body": {"heightCm": 180, "weightKg": `+kg+`, "trainingAge": "a year"}}`), 1)
		if err != nil {
			t.Fatalf("%s: %v", kg, err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s kg: no %q in\n%s", kg, want, out)
		}
	}
}

// The submit gate starts an issue on the same week the prose does: one reported
// in the app holds its movements for the rest of that week, one written before
// it from the week after.
func TestIssueConstraintStartsWhereThePromptDoes(t *testing.T) {
	c := &Context{
		lib: model.Library{Patterns: []model.Pattern{{ID: "leg_press", LoadPatterns: []string{"deep_knee_flexion"}}}},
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
	out, err := Person([]byte(`{"holds": [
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
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

// A first-run profile has no issues, holds or session sizes, and the agent's
// view of it must still read.
func TestAFirstRunProfileReads(t *testing.T) {
	raw := []byte(`{"body":{"heightCm":180,"weightKg":80,"trainingAge":"two years"},"goals":["build strength"],"schedule":{"daysPerWeek":4,` +
		`"split":["push","pull","legs","full","rest","rest","rest"],"sessionBudget":{"weekday":{"minutes":60},"saturday":{"minutes":90}}}}`)
	out, err := Person(raw, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"180cm 80kg. two years", "Goals: build strength", "Split: push/pull/legs/full/rest/rest/rest (4 days)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if ex, err := ExcludedMovements(raw); err != nil || len(ex) != 0 {
		t.Errorf("excluded: %v %v", ex, err)
	}
}
