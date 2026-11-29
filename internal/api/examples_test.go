package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// The examples in docs/examples are the contract with the app: its schemas
// parse the same files. Each test here serves the real response and checks it
// has the example's shape, both ways: every key the same, every value the same
// JSON type. Values may differ.

func example(t *testing.T, name string) any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", name))
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// shape is a JSON value with every scalar replaced by its type and every array
// by the merged shape of its elements.
func shape(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, c := range x {
			m[k] = shape(c)
		}
		return m
	case []any:
		var merged any
		for _, c := range x {
			merged = merge(merged, shape(c))
		}
		return []any{merged}
	case nil:
		return "null"
	default:
		return fmt.Sprintf("%T", x)
	}
}

func merge(a, b any) any {
	if a == nil {
		return b
	}
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		out := map[string]any{}
		for k, v := range am {
			out[k] = v
		}
		for k, v := range bm {
			out[k] = merge(out[k], v)
		}
		return out
	}
	aa, aok := a.([]any)
	ba, bok := b.([]any)
	if aok && bok {
		return []any{merge(aa[0], ba[0])}
	}
	as, bs := fmt.Sprint(a), fmt.Sprint(b)
	if as == bs {
		return a
	}
	kinds := strings.Split(as+"|"+bs, "|")
	sort.Strings(kinds)
	return strings.Join(kinds, "|")
}

// diff lists where got's shape departs from want's. An empty array matches
// any array: it carries no shape.
func diff(path string, want, got any) []string {
	wm, wok := want.(map[string]any)
	gm, gok := got.(map[string]any)
	if wok && gok {
		var out []string
		for k := range wm {
			if _, ok := gm[k]; !ok {
				out = append(out, path+"."+k+": in the example, not served")
			}
		}
		for k := range gm {
			if _, ok := wm[k]; !ok {
				out = append(out, path+"."+k+": served, not in the example")
			}
		}
		for k := range wm {
			if _, ok := gm[k]; ok {
				out = append(out, diff(path+"."+k, wm[k], gm[k])...)
			}
		}
		return out
	}
	wa, wok := want.([]any)
	ga, gok := got.([]any)
	if wok && gok {
		if wa[0] == nil || ga[0] == nil {
			return nil
		}
		return diff(path+"[]", wa[0], ga[0])
	}
	if fmt.Sprint(want) != fmt.Sprint(got) {
		return []string{fmt.Sprintf("%s: example is %v, served %v", path, want, got)}
	}
	return nil
}

func matches(t *testing.T, name string, served any) {
	t.Helper()
	raw, _ := json.Marshal(served)
	var v any
	json.Unmarshal(raw, &v)
	for _, d := range diff("", shape(example(t, name)), shape(v)) {
		t.Errorf("%s: served shape differs, want the example's: %s", name, d)
	}
}

func exampleBody(t *testing.T, name string) string {
	t.Helper()
	raw, _ := json.Marshal(example(t, name))
	return string(raw)
}

func TestResponsesMatchTheExamples(t *testing.T) {
	m, p, srv, _ := setupWith(t, "", func(s *Server) {
		s.CheckPlan = func(context.Context, int, workout.Plan) ([]validate.Finding, error) {
			return []validate.Finding{{Severity: validate.Warn, Check: "week-shape", Where: "week", Message: "2 days, the schedule says 6"}}, nil
		}
	})
	m.docs[key(8, "plan")] = doc{`{"week":8,"generatedAt":"2026-10-05T12:00:00Z","days":[{"dayNumber":1,"label":"Push","exercises":[
		{"slotId":"01a10c276065d403beecef27","patternId":"seated_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":25,"restSeconds":90,"notes":"n","implement":"pin_stack"},
		{"slotId":"01a10c276065d403beecef28","patternId":"pec_deck_fly","targetSets":3,"targetReps":"10-12","targetWeightKg":30,"restSeconds":60,"notes":"n","implement":"pin_stack"}]}]}`, "generated"}
	m.last = map[int]bool{2: false}

	_, body, _ := call(t, srv, "GET", "/v1/weeks/8/days/1/plan", "", "")
	matches(t, "day-plan.json", body)

	// The example day log is a valid PUT body, and what GET serves back.
	c, body, _ := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", exampleBody(t, "day-log.json"))
	if c != 200 {
		t.Fatalf("PUT the example day log: status %d, body %v, want 200", c, body)
	}
	matches(t, "day-log-stored.json", body)
	_, body, _ = call(t, srv, "GET", "/v1/weeks/8/days/1/log", "", "")
	matches(t, "day-log.json", body)

	// The week reads the log the store holds as a week document.
	m.docs[key(8, "log")] = doc{`{"week":8,"days":[` + m.dayLogs["8/1"] + `]}`, "app"}
	_, body, _ = call(t, srv, "GET", "/v1/weeks/8", "", "")
	matches(t, "week.json", body)

	// The store's own test checks that Catalog serves library.json from rows.
	m.catalog = exampleBody(t, "library.json")
	_, body, _ = call(t, srv, "GET", "/v1/library", "", "")
	matches(t, "library.json", body)

	m.weeks = []store.WeekInfo{
		{Week: 7, Plan: "migrated", Log: "app", PlanDays: 6, Phase: "build", TrainedDays: 5, Sets: 92},
		{Week: 8, Plan: "generated", PlanDays: 2, Phase: "build"},
	}
	_, body, _ = call(t, srv, "GET", "/v1/weeks", "", "")
	matches(t, "weeks.json", body)

	// A pasted plan is stored with its findings, or only judged.
	paste := `{"week":9,"days":[{"dayNumber":1,"exercises":[{"patternId":"leg_press","targetSets":3,"targetReps":"8-10","targetWeightKg":80}]}]}`
	_, body, _ = call(t, srv, "PUT", "/v1/weeks/9/plan", "", paste)
	matches(t, "plan-pasted.json", body)
	_, body, _ = call(t, srv, "PUT", "/v1/weeks/9/plan?dryRun=true", "", paste)
	matches(t, "plan-checked.json", body)

	_, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":8,"days":[2]}`)
	matches(t, "job.json", body)
	<-p.runs

	_, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":8,"days":[1]}`)
	matches(t, "error.json", body)

	at := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	m.jobs["done"] = store.Job{ID: "done", Kind: "plan", Week: 8, Days: []int{1, 2}, Status: "failed", Spent: 60000,
		Error: "budget", Reason: &store.Reason{Code: "daily_budget", Text: "t", RetryAt: &at}}
	m.days["done"] = []store.JobDay{
		{Day: 1, Accepted: true, Tokens: 5300, Doc: json.RawMessage(`{"dayNumber":1,"label":"Push","exercises":[{"slotId":"a","patternId":"seated_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":25,"restSeconds":90,"implement":"pin_stack"}]}`)},
		{Day: 2, Error: "x", Reason: &store.Reason{Code: "checks", Text: "t"}},
	}
	m.steps["done"] = []store.JobStep{
		{Day: 1, N: 1, At: at, Text: "Planning Day 1 · Push"},
		{Day: 1, N: 2, At: at, Text: "Day 1 accepted: 1 exercise"},
		{Day: 2, N: 1, At: at, Text: "Stopped: The plans it wrote kept failing the checks, so nothing was saved. Planning again may work."},
	}
	_, body, _ = call(t, srv, "GET", "/v1/jobs/done", "", "")
	matches(t, "job-status.json", body)

	ms := &Server{Store: m, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Movements: limitedMovements{}}
	msrv := httptest.NewServer(ms.Handler())
	t.Cleanup(msrv.Close)
	_, body, _ = call(t, msrv, "GET", "/v1/weeks/8/days/3/movements", "", "")
	matches(t, "movements.json", body)
}

type limitedMovements struct{}

func (limitedMovements) Options(_ context.Context, week int, _ string) (OffPlanOffer, error) {
	return OffPlanOffer{Movements: []OffPlanOption{
		{PatternID: "leg_press", Implements: []string{"plate_loaded"}, Last: &LastLoad{WeightKg: 80, Implement: "plate_loaded", Week: 6},
			LimitedBy: []Limit{{ID: "knee", Level: "hold"}}},
		{PatternID: "elliptical", Implements: []string{"cardio"}},
	}, LeftOut: []LeftOut{{PatternID: "barbell_back_squat", Excluded: true}, {PatternID: "leg_extension", BlockedBy: []string{"knee"}}}}, nil
}
