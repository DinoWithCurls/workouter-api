package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

func callH(t *testing.T, srv *httptest.Server, method, path, body string, h map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	for k, v := range h {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out, res.Header
}

const plan8 = `{"week":8,"days":[{"dayNumber":1,"label":"Legs","exercises":[
	{"slotId":"s1","patternId":"leg_press","targetSets":3,"targetReps":"8-10","targetWeightKg":100},
	{"slotId":"s2","patternId":"leg_press","targetSets":2,"targetReps":"12-15","targetWeightKg":80}]}]}`

const day1 = `{"day":1,"loggedAt":"2026-10-05T18:00:00Z","bodyweightKg":91,"entries":[
	{"slotId":"s1","patternId":"leg_press","implement":"plate_loaded","sets":[{"weightKg":100,"reps":10},{"weightKg":100,"reps":9}],"outcome":"completed","difficulty":"moderate","performedOrder":1},
	{"slotId":null,"patternId":"cable_crunch","sets":[{"weightKg":20,"reps":15}],"outcome":"completed","performedOrder":2}]}`

func TestADayLogRoundTrips(t *testing.T) {
	m, _, srv, ingested := setup(t, "")
	m.docs[key(8, "plan")] = doc{plan8, "generated"}

	if c, out, _ := call(t, srv, "GET", "/v1/weeks/8/days/1/log", "", ""); c != 404 || out["code"] != "not_found" {
		t.Errorf("before: status %d, body %v, want 404 not_found", c, out)
	}
	c, out, h := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", day1)
	if c != 200 || out["changed"] != true || h.Get("ETag") == "" || *ingested != 1 {
		t.Fatalf("put: status %d, body %v, etag %q, ingested %d, want 200, changed true, an ETag and 1 ingest", c, out, h.Get("ETag"), *ingested)
	}
	tag := h.Get("ETag")

	// What is stored is what ingest reads: the slot, the outcome, off-plan.
	var stored workout.LogDay
	json.Unmarshal([]byte(m.dayLogs["8/1"]), &stored)
	if e := stored.Exercises; len(e) != 2 || e[0].SlotID != "s1" || e[0].Outcome != "completed" || e[0].Unplanned || !e[1].Unplanned || e[1].SlotID != "" {
		t.Errorf("stored: got %+v, want s1 completed in its slot, then an off-plan entry with no slot", stored)
	}

	c, out, h = call(t, srv, "GET", "/v1/weeks/8/days/1/log", "", "")
	if c != 200 || h.Get("ETag") != tag {
		t.Fatalf("get: status %d, etag %q, want 200 and etag %q", c, h.Get("ETag"), tag)
	}
	entries := out["entries"].([]any)
	if e := entries[0].(map[string]any); e["slotId"] != "s1" || e["outcome"] != "completed" {
		t.Errorf("entry 0: got %v, want slotId s1 and outcome completed", e)
	}
	if e := entries[1].(map[string]any); e["slotId"] != nil {
		t.Errorf("entry 1 should be off-plan: got %v, want slotId nil", e)
	}

	// A retry of the same request: no ETag needed, nothing re-ingested.
	if c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", day1); c != 200 || out["changed"] != false || *ingested != 1 {
		t.Errorf("retry: status %d, body %v, ingested %d, want 200, changed false and 1 ingest", c, out, *ingested)
	}

	changed := strings.Replace(day1, `"reps":9`, `"reps":10`, 1)
	if c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", changed); c != 428 || out["code"] != "if_match_required" {
		t.Errorf("blind replace: status %d, body %v, want 428 if_match_required", c, out)
	}
	if c, out, _ := callH(t, srv, "PUT", "/v1/weeks/8/days/1/log", changed, map[string]string{"If-Match": `"old"`}); c != 412 || out["code"] != "stale" {
		t.Errorf("stale replace: status %d, body %v, want 412 stale", c, out)
	}
	c, _, h = callH(t, srv, "PUT", "/v1/weeks/8/days/1/log", changed, map[string]string{"If-Match": tag})
	if c != 200 || h.Get("ETag") == tag || *ingested != 2 {
		t.Errorf("replace: status %d, etag %q, ingested %d, want 200, a new ETag and 2 ingests", c, h.Get("ETag"), *ingested)
	}
}

func TestADayLogIsChecked(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.docs[key(8, "plan")] = doc{plan8, "generated"}
	entry := func(s string) string { return `{"day":1,"entries":[` + s + `]}` }
	for name, body := range map[string]string{
		"day differs":        `{"day":2,"entries":[]}`,
		"unknown field":      `{"day":1,"entries":[],"mood":"ok"}`,
		"unknown movement":   entry(`{"slotId":null,"patternId":"moon_press","sets":[],"outcome":"completed"}`),
		"no outcome":         entry(`{"slotId":null,"patternId":"leg_press","sets":[]}`),
		"outcome in diff":    entry(`{"slotId":null,"patternId":"leg_press","sets":[],"outcome":"completed","difficulty":"couldn't complete"}`),
		"skipped with sets":  entry(`{"slotId":"s1","patternId":"leg_press","sets":[{"weightKg":100,"reps":10}],"outcome":"skipped"}`),
		"not a slot":         entry(`{"slotId":"s9","patternId":"leg_press","sets":[],"outcome":"skipped"}`),
		"slot twice":         entry(`{"slotId":"s1","patternId":"leg_press","sets":[],"outcome":"skipped"},{"slotId":"s1","patternId":"leg_press","sets":[],"outcome":"skipped"}`),
		"slot's movement":    entry(`{"slotId":"s1","patternId":"cable_crunch","sets":[],"outcome":"skipped"}`),
		"negative reps":      entry(`{"slotId":null,"patternId":"leg_press","sets":[{"weightKg":100,"reps":-1}],"outcome":"completed"}`),
		"absurd weight":      entry(`{"slotId":null,"patternId":"leg_press","sets":[{"weightKg":5000,"reps":1}],"outcome":"completed"}`),
		"instead, in a slot": entry(`{"slotId":"s1","insteadOf":"s2","patternId":"leg_press","sets":[],"outcome":"skipped"}`),
		"instead of no slot": entry(`{"slotId":null,"insteadOf":"s9","patternId":"cable_crunch","sets":[],"outcome":"completed"}`),
		"swapped, with sets": entry(`{"slotId":"s1","patternId":"leg_press","sets":[{"weightKg":100,"reps":10}],"outcome":"completed"},{"slotId":null,"insteadOf":"s1","patternId":"cable_crunch","sets":[],"outcome":"completed"}`),
	} {
		t.Run(name, func(t *testing.T) {
			c, out, _ := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", body)
			if c != 400 || out["code"] != "invalid" {
				t.Errorf("status %d, body %v, want 400 invalid", c, out)
			}
		})
	}
	// Two leg press slots: each can be logged, and an off-plan leg press too.
	ok := entry(`{"slotId":"s1","patternId":"leg_press","sets":[],"outcome":"skipped"},{"slotId":"s2","patternId":"leg_press","sets":[],"outcome":"skipped"},{"slotId":null,"patternId":"leg_press","sets":[{"weightKg":60,"reps":20}],"outcome":"completed"}`)
	c, out, h := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", ok)
	if c != 200 {
		t.Errorf("valid day: status %d, body %v, want 200", c, out)
	}
	// A slot swapped out may say it was skipped, or say nothing.
	swapped := entry(`{"slotId":"s1","patternId":"leg_press","sets":[],"outcome":"skipped"},{"slotId":null,"insteadOf":"s1","patternId":"cable_crunch","sets":[{"weightKg":20,"reps":15}],"outcome":"completed"},{"slotId":null,"insteadOf":"s2","patternId":"leg_press","sets":[],"outcome":"skipped"}`)
	if c, out, _ := callH(t, srv, "PUT", "/v1/weeks/8/days/1/log", swapped, map[string]string{"If-Match": h.Get("ETag")}); c != 200 {
		t.Errorf("swapped day: status %d, body %v, want 200", c, out)
	}
	var stored workout.LogDay
	json.Unmarshal([]byte(m.dayLogs["8/1"]), &stored)
	if e := stored.Exercises; len(e) != 3 || e[1].InsteadOf != "s1" || !e[1].Unplanned || e[2].InsteadOf != "s2" || e[0].InsteadOf != "" {
		t.Errorf("stored: got %+v, want 3 entries, the second instead of s1 and off-plan, the third instead of s2, the first instead of nothing", stored.Exercises)
	}
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/8/days/1/log", "", strings.Repeat(" ", maxDayBytes+1)); c != 413 {
		t.Errorf("huge body: %d, want 413", c)
	}
	// A day with no plan takes only off-plan entries.
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/8/days/7/log", "", `{"day":7,"entries":[{"slotId":null,"patternId":"elliptical","sets":[],"outcome":"completed"}]}`); c != 200 {
		t.Errorf("rest-day cardio: status %d, want 200", c)
	}
}

func TestADayLoggedBeforeSlotsReadsInTheNewShape(t *testing.T) {
	// Entries with a completed flag and no slot id or outcome.
	old := workout.LogDay{DayNumber: 1, Exercises: []workout.LogExercise{
		{PatternID: "leg_press", SetsLogged: sets100(10, 10), Completed: true},
		{PatternID: "leg_press", SetsLogged: sets100(8), Completed: true, Difficulty: "couldn't complete"},
		{PatternID: "hip_abduction", SetsLogged: []workout.LoggedSet{}, Completed: false},
		{PatternID: "elliptical", Completed: true, CompletedWithoutSets: true},
		{PatternID: "cable_crunch", SetsLogged: sets100(15), Completed: true, Unplanned: true},
	}}
	var plan workout.Plan
	json.Unmarshal([]byte(plan8), &plan)
	got := dayLogFrom(old, plan.Days[0]).Entries
	want := []struct{ slot, outcome string }{
		{"s1", "completed"}, {"s2", "incomplete"}, {"", "skipped"}, {"", "completed"}, {"", "completed"},
	}
	for i, w := range want {
		slot := ""
		if got[i].SlotID != nil {
			slot = *got[i].SlotID
		}
		if slot != w.slot || got[i].Outcome != w.outcome || got[i].Difficulty == "couldn't complete" {
			t.Errorf("entry %d: slot %q outcome %q difficulty %q, want %q %q", i, slot, got[i].Outcome, got[i].Difficulty, w.slot, w.outcome)
		}
	}
}

func sets100(reps ...int) []workout.LoggedSet {
	kg := 100.0
	out := make([]workout.LoggedSet, len(reps))
	for i, r := range reps {
		out[i] = workout.LoggedSet{WeightKg: &kg, Reps: r}
	}
	return out
}

func TestADayLoggedAgainstAReplacedPlanReadsAgainstTheNewOne(t *testing.T) {
	// Logged against s1 and s2; a paste then replaced the week, so the plan's
	// slots are n1 (the same movement) and n2 (a different one).
	logged := workout.LogDay{DayNumber: 1, Exercises: []workout.LogExercise{
		{PatternID: "leg_press", SlotID: "s1", SetsLogged: sets100(10, 10), Outcome: "completed"},
		{PatternID: "hip_abduction", SlotID: "s2", SetsLogged: sets100(12), Outcome: "completed"},
	}}
	plan := workout.PlanDay{DayNumber: 1, Exercises: []workout.PlanExercise{
		{PatternID: "leg_press", SlotID: "n1"}, {PatternID: "leg_curl", SlotID: "n2"},
	}}
	got := dayLogFrom(logged, plan).Entries
	if len(got) != 2 || got[0].SlotID == nil || *got[0].SlotID != "n1" || len(got[0].Sets) != 2 {
		t.Errorf("leg press: %+v, want it in slot n1 with its 2 sets", got[0])
	}
	if len(got) == 2 && (got[1].SlotID != nil || len(got[1].Sets) != 1) {
		t.Errorf("hip abduction: %+v, want it off-plan with its set", got[1])
	}
	if s := logState(plan, logged); s != "partial" {
		t.Errorf("state %q, want partial: the leg curl is not logged", s)
	}
	plan.Exercises = plan.Exercises[:1]
	if s := logState(plan, logged); s != "done" {
		t.Errorf("state %q, want done: every planned movement is logged", s)
	}
	if logged.Exercises[0].SlotID != "s1" {
		t.Errorf("reading the log changed it: got slot %q, want s1", logged.Exercises[0].SlotID)
	}
}
