package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const pasted = `{"week":8,"days":[
	{"dayNumber":1,"label":"Push","exercises":[{"patternId":"seated_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":25}]},
	{"dayNumber":2,"label":"Pull","exercises":[{"patternId":"pec_deck_fly","targetSets":3,"targetReps":"10-12","targetWeightKg":30}]}]}`

// withCheck is a server whose CheckPlan returns one error and records the
// week and plan it was asked about.
func withCheck(t *testing.T, asked *model.Plan) (*memStore, *httptest.Server) {
	t.Helper()
	m, _, srv, _ := setupWith(t, "", func(s *Server) {
		s.CheckPlan = func(_ context.Context, week int, p model.Plan) ([]validate.Finding, error) {
			*asked = p
			return []validate.Finding{{Severity: validate.Error, Check: "rung", Where: "day 1 pec_deck_fly", Message: "pec_deck_fly at 27kg is not a rung"}}, nil
		}
	})
	return m, srv
}

func TestAPastedPlanIsRefusedOnlyWhenItIsNotAPlan(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	for name, body := range map[string]string{
		"not JSON":        `{"week":8,`,
		"not an object":   `[1,2]`,
		"wrong field":     `{"week":8,"days":"Monday"}`,
		"another week":    `{"week":7,"days":[{"dayNumber":1,"exercises":[]}]}`,
		"no week":         `{"days":[{"dayNumber":1,"exercises":[]}]}`,
		"no days":         `{"week":8,"days":[]}`,
		"days missing":    `{"week":8}`,
		"day skipped":     `{"week":8,"days":[{"dayNumber":1,"exercises":[]},{"dayNumber":3,"exercises":[]}]}`,
		"day repeated":    `{"week":8,"days":[{"dayNumber":1,"exercises":[]},{"dayNumber":1,"exercises":[]}]}`,
		"day unnumbered":  `{"week":8,"days":[{"exercises":[]}]}`,
		"starts at zero":  `{"week":8,"days":[{"dayNumber":0,"exercises":[]},{"dayNumber":1,"exercises":[]}]}`,
		"empty body":      ``,
		"a bare string":   `"week 8"`,
		"a null document": `null`,
	} {
		c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/plan", "", body)
		if c != 400 || out["error"] == nil {
			t.Errorf("%s: %d %v, want 400 with an error", name, c, out)
		}
	}
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/0/plan", "", pasted); c != 400 {
		t.Errorf("week 0: %d, want 400", c)
	}
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/8/plan", "", strings.Repeat(" ", maxPlan+1)); c != 413 {
		t.Errorf("an oversize body: %d, want 413", c)
	}
	if _, ok := m.docs[key(8, "plan")]; ok {
		t.Fatal("a refused plan was stored")
	}
}

func TestADryRunStoresNothingAndSaysWhatIsWrong(t *testing.T) {
	var asked model.Plan
	m, srv := withCheck(t, &asked)
	c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/plan?dryRun=true", "", pasted)
	if c != 200 || out["stored"] != nil {
		t.Fatalf("dry run: %d %v", c, out)
	}
	fs := out["findings"].([]any)
	if len(fs) != 1 {
		t.Fatalf("findings: %v", fs)
	}
	f := fs[0].(map[string]any)
	if f["severity"] != "error" || f["check"] != "rung" || f["where"] != "day 1 Pec Deck Fly" || f["message"] != "Pec Deck Fly at 27kg is not a rung" {
		t.Errorf("finding: %v", f)
	}
	if asked.Week != 8 || len(asked.Days) != 2 {
		t.Errorf("the check was given %+v", asked)
	}
	if _, ok := m.docs[key(8, "plan")]; ok {
		t.Error("a dry run stored the plan")
	}
}

func TestAPlanWithFindingsIsStillStored(t *testing.T) {
	var asked model.Plan
	m, srv := withCheck(t, &asked)
	c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/plan", "", pasted)
	if c != 200 || out["stored"] != true || len(out["findings"].([]any)) != 1 {
		t.Fatalf("stored: %d %v", c, out)
	}
	if d := m.docs[key(8, "plan")]; d.source != "pasted" || d.raw != pasted {
		t.Errorf("stored %q from %q", d.raw, d.source)
	}
}

func TestAPlanWithNoCheckWiredIsStoredWithNoFindings(t *testing.T) {
	_, _, srv, _ := setup(t, "")
	c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/plan", "", pasted)
	fs, ok := out["findings"].([]any)
	if c != 200 || out["stored"] != true || !ok || len(fs) != 0 {
		t.Errorf("%d %v, want stored with findings []", c, out)
	}
}

func TestNothingIsPastedWhileAJobIsPlanning(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.jobs["j"] = store.Job{ID: "j", Week: 9, Days: []int{1}, Status: "running"}
	if c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/plan", "", pasted); c != 409 || out["code"] != "planning" {
		t.Errorf("%d %v, want 409 planning", c, out)
	}
	if _, ok := m.docs[key(8, "plan")]; ok {
		t.Error("the plan was stored under an open job")
	}
	// Nothing is stored by a dry run, so it has nothing to race.
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/8/plan?dryRun=true", "", pasted); c != 200 {
		t.Errorf("dry run under an open job: %d", c)
	}
}

func TestACoachDoesNotReplanAPastedWeek(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	call(t, srv, "PUT", "/v1/weeks/8/plan", "", pasted)
	if m.docs[key(8, "plan")].source != "pasted" {
		t.Fatal("not stored")
	}
	if c, out, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":8,"days":[3]}`); c != 409 || out["code"] != "real_week" {
		t.Errorf("planning a pasted week: %d %v, want 409 real_week", c, out)
	}
	// A backtest never writes.
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":8,"days":[1],"backtest":true}`); c != 202 {
		t.Errorf("backtest of a pasted week: %d, want 202", c)
	}
}

// A first run has no profile row. Reading it is a 404 the app can branch on,
// what needs it says so rather than 500, and the first PUT creates it.
func TestAPasteWithNoProfileSaysSo(t *testing.T) {
	m, _, srv, _ := setupWith(t, "", func(s *Server) {
		s.CheckPlan = func(context.Context, int, model.Plan) ([]validate.Finding, error) {
			return nil, fmt.Errorf("person %q: %w", PersonID, store.ErrNotFound)
		}
	})
	for _, path := range []string{"/v1/weeks/8/plan", "/v1/weeks/8/plan?dryRun=true"} {
		if c, out, _ := call(t, srv, "PUT", path, "", pasted); c != 409 || out["code"] != "no_profile" {
			t.Errorf("PUT %s: %d %v, want 409 no_profile", path, c, out)
		}
	}
	if _, ok := m.docs[key(8, "plan")]; ok {
		t.Error("a paste with no profile was stored")
	}
}

func TestAFirstRunHasNoProfileUntilOneIsPut(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.noProfile = true
	for path, want := range map[string]int{
		"/v1/profile": 404, "/v1/profile/view": 404,
		"/v1/weeks/1": 409, "/v1/weeks/1/days/1/movements": 409,
	} {
		if c, out, _ := call(t, srv, "GET", path, "", ""); c != want || out["code"] != "no_profile" {
			t.Errorf("GET %s: %d %v, want %d no_profile", path, c, out, want)
		}
	}
	if c, out, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":1}`); c != 409 || out["code"] != "no_profile" {
		t.Errorf("POST /v1/jobs: %d %v, want 409 no_profile", c, out)
	}

	first := `{"body":{"heightCm":180,"weightKg":80,"trainingAge":"two years"},"goals":["build strength"],"schedule":{"daysPerWeek":4,` +
		`"split":["push","pull","legs","full","rest","rest","rest"],"sessionBudget":{"weekday":{"minutes":60},"saturday":{"minutes":90}}}}`
	if c, out, _ := call(t, srv, "PUT", "/v1/profile", "", first); c != 200 {
		t.Fatalf("the first profile: %d %v", c, out)
	}
	if c, _, _ := call(t, srv, "GET", "/v1/profile", "", ""); c != 200 {
		t.Errorf("GET /v1/profile after the first: %d", c)
	}
	c, out, _ := call(t, srv, "GET", "/v1/weeks/1", "", "")
	if days, _ := out["days"].([]any); c != 200 || len(days) != 7 {
		t.Errorf("the week of a first-run profile: %d %v", c, out)
	}
}
