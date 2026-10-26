package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"workouter-api/internal/agent"
	"workouter-api/internal/groq"
	"workouter-api/internal/store"
)

func TestARetriedRequestGetsTheJobItStarted(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	req := `{"kind":"plan","week":7,"days":[1]}`
	k := map[string]string{"Idempotency-Key": "app-7f3a"}
	c, body, _ := callH(t, srv, "POST", "/v1/jobs", req, k)
	if c != 202 {
		t.Fatalf("first: status %d %v, want 202", c, body)
	}
	id := body["id"].(string)
	<-p.runs
	waitFor(t, func() bool { return m.status(id) == "done" })

	// After the job finished, and with today's budget gone, the retry still
	// gets the same job: it is the answer to a request already made.
	m.spent = DailyBudget
	if c, body, h := callH(t, srv, "POST", "/v1/jobs", req, k); c != 200 || body["id"] != id || h.Get("Location") != "/v1/jobs/"+id {
		t.Errorf("retry: status %d %v location %q, want 200, id %s, location /v1/jobs/%s", c, body, h.Get("Location"), id, id)
	}
	if c, body, _ := callH(t, srv, "POST", "/v1/jobs", `{"kind":"plan","week":7,"days":[2]}`, k); c != 422 || body["code"] != "idempotency_mismatch" {
		t.Errorf("the key with another request: status %d %v, want 422 idempotency_mismatch", c, body)
	}
	if c, _, _ := callH(t, srv, "POST", "/v1/jobs", req, map[string]string{"Idempotency-Key": "has space"}); c != 400 {
		t.Errorf("a key with a space: status %d, want 400", c)
	}
	if n := len(m.jobs); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
}

func TestADayWithLoggedSetsIsNotPlannedAgain(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	m.docs[key(7, "log")] = doc{`{"week":7,"days":[{"dayNumber":1,"exercises":[{"patternId":"leg_press","setsLogged":[{"weightKg":100,"reps":10}]}]},{"dayNumber":2,"exercises":[{"patternId":"leg_press","setsLogged":[]}]}]}`, "app"}
	m.docs[key(7, "plan")] = doc{`{"week":7,"days":[{"dayNumber":3,"exercises":[{"slotId":"a","patternId":"leg_press"}]}]}`, "generated"}
	for _, c := range []struct{ name, req string }{
		{"the logged day", `{"kind":"plan","week":7,"days":[1]}`},
		{"the logged day among others", `{"kind":"plan","week":7,"days":[2,1]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if code, body, _ := call(t, srv, "POST", "/v1/jobs", "", c.req); code != 409 || body["code"] != "day_has_logs" {
				t.Errorf("%s: status %d %v, want 409 day_has_logs", c.req, code, body)
			}
		})
	}
	// No days named leaves out day 1 (logged) and day 3 (planned). Day 2 has
	// an entry with no sets, which is not a logged set.
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7}`)
	if c != 202 || fmt.Sprint(body["days"]) != "[2 4 5 6]" {
		t.Fatalf("resolved: status %d, days %v, want 202 and [2 4 5 6]", c, body["days"])
	}
	<-p.runs
	waitFor(t, func() bool { return m.status(body["id"].(string)) == "done" })
	// A backtest never writes, so logs do not stop it.
	m.docs[key(7, "plan")] = doc{`{"week":7,"days":[]}`, "migrated"}
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1],"backtest":true}`); c != 202 {
		t.Errorf("backtest of a logged day: status %d, want 202", c)
	}
}

func TestAWeekWithNothingLeftToPlan(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.docs[key(7, "plan")] = doc{`{"week":7,"days":[` +
		`{"dayNumber":1,"exercises":[{"patternId":"a"}]},{"dayNumber":2,"exercises":[{"patternId":"a"}]},{"dayNumber":3,"exercises":[{"patternId":"a"}]},` +
		`{"dayNumber":4,"exercises":[{"patternId":"a"}]},{"dayNumber":5,"exercises":[{"patternId":"a"}]},{"dayNumber":6,"exercises":[{"patternId":"a"}]}]}`, "generated"}
	if c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7}`); c != 409 || body["code"] != "nothing_to_plan" {
		t.Errorf("status %d %v, want 409 nothing_to_plan", c, body)
	}
	// A planned day without logs can still be planned again by name.
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[3]}`); c != 202 {
		t.Errorf("re-planning day 3: status %d, want 202", c)
	}
}

func TestAskingForDaysAnOpenJobHasGetsThatJob(t *testing.T) {
	_, p, srv, _ := setup(t, "")
	p.done = make(chan map[int]bool) // Run blocks until the test reads
	_, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1,2]}`)
	id := body["id"].(string)
	<-p.runs
	if c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`); c != 200 || body["id"] != id {
		t.Errorf("a day the open job has: status %d, id %v, want 200 and %s", c, body["id"], id)
	}
	if c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[3]}`); c != 409 || body["code"] != "job_open" {
		t.Errorf("a day it does not: status %d %v, want 409 job_open", c, body)
	}
	<-p.done
}

// ctxPlanner waits for the server to stop, as a job mid-day does.
type ctxPlanner struct{ started chan struct{} }

func (c ctxPlanner) Run(ctx context.Context, _ store.Job, _ map[int]bool) (int, error) {
	close(c.started)
	<-ctx.Done()
	return 500, ctx.Err()
}

func TestAJobStoppedByShutdownResumes(t *testing.T) {
	m := newMem()
	m.jobs["j"] = store.Job{ID: "j", Week: 7, Days: []int{1}, Status: "queued"}
	p := ctxPlanner{started: make(chan struct{})}
	s := &Server{Store: m, Planner: p, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	<-p.started
	cancel()
	waitFor(t, func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.jobs["j"].Spent == 500 })
	if st := m.status("j"); st != "running" {
		t.Errorf("status after shutdown: %s, want running, so the next start resumes it", st)
	}
}

func TestReasonsAreWords(t *testing.T) {
	now := time.Date(2026, 10, 5, 0, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	for _, c := range []struct {
		err   error
		code  string
		retry *time.Time
	}{
		{errDailyBudget{resets: reset}, "daily_budget", &reset},
		{&groq.LimitError{Wait: time.Hour, Err: errors.New("429")}, "model_limit", ptr(now.Add(time.Hour))},
		{fmt.Errorf("day 1 turn 3: %w", agent.ErrCap), "token_cap", nil},
		{fmt.Errorf("day 1: refused twice: %w", agent.ErrNotConverged), "checks", nil},
		{fmt.Errorf("day 7: %w", agent.ErrNoCandidates), "no_movements", nil},
		{fmt.Errorf("%w: disk", errNotStored), "not_stored", nil},
		{fmt.Errorf("x: %w", context.Canceled), "stopped", nil},
		{fmt.Errorf("groq: %w", &groq.APIError{Status: 500}), "model_error", nil},
		{errors.New("something else"), "internal", nil},
	} {
		t.Run(c.code, func(t *testing.T) {
			r := reasonFor(c.err, now)
			if r == nil || r.Code != c.code || r.Text == "" {
				t.Errorf("%v: got %+v, want code %s and some text", c.err, r, c.code)
				return
			}
			if (r.RetryAt == nil) != (c.retry == nil) || r.RetryAt != nil && !r.RetryAt.Equal(*c.retry) {
				t.Errorf("%v: retryAt %v, want %v", c.err, r.RetryAt, c.retry)
			}
		})
	}
	if reasonFor(nil, now) != nil {
		t.Error("no error, a reason: got a reason, want nil")
	}
}

func ptr[T any](v T) *T { return &v }

func TestAJobShowsItsStepsAndNoStepsIsAnEmptyList(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	at := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	m.jobs["j"] = store.Job{ID: "j", Kind: "plan", Week: 8, Days: []int{1}, Status: "running"}
	m.steps["j"] = []store.JobStep{
		{Day: 1, N: 1, At: at, Text: "Planning Day 1 · Push"},
		{Day: 1, N: 2, At: at.Add(time.Minute), Text: "Day 1 accepted: 2 exercises"},
	}
	m.jobs["quiet"] = store.Job{ID: "quiet", Kind: "plan", Week: 8, Days: []int{1}, Status: "queued"}

	_, body, _ := call(t, srv, "GET", "/v1/jobs/j", "", "")
	steps, _ := body["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("steps: got %v, want 2 steps", body["steps"])
	}
	second := steps[1].(map[string]any)
	if second["day"] != float64(1) || second["n"] != float64(2) || second["text"] != "Day 1 accepted: 2 exercises" || second["at"] != "2026-10-05T12:01:00Z" {
		t.Errorf("second step: got %v, want day 1, n 2, text %q, at %q", second, "Day 1 accepted: 2 exercises", "2026-10-05T12:01:00Z")
	}
	_, body, _ = call(t, srv, "GET", "/v1/jobs/quiet", "", "")
	if steps, ok := body["steps"].([]any); !ok || len(steps) != 0 {
		t.Errorf("a job with no steps: %#v, want []", body["steps"])
	}
}

func TestAWeekIsStartedAsNormalOrLighter(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	for _, bad := range []string{`"deload"`, `"Ease"`} {
		t.Run(bad, func(t *testing.T) {
			c, out, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1],"phase":`+bad+`}`)
			if c != 400 || out["code"] != "invalid" || !strings.Contains(fmt.Sprint(out["error"]), `"build" and "ease"`) {
				t.Errorf("status %d %v, want 400 invalid naming both phases", c, out)
			}
		})
	}
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1],"phase":"ease"}`)
	if c != 202 || body["phase"] != "ease" {
		t.Fatalf("ease: status %d %v, want 202 and phase ease", c, body)
	}
	id := body["id"].(string)
	if j := <-p.runs; j.Phase != "ease" {
		t.Errorf("the planner got phase %q, want ease", j.Phase)
	}
	waitFor(t, func() bool { return m.status(id) == "done" })
	_, body, _ = call(t, srv, "GET", "/v1/jobs/"+id, "", "")
	if got := body["job"].(map[string]any)["phase"]; got != "ease" {
		t.Errorf("the job reads back phase %v, want ease", got)
	}
	// Not choosing is allowed, and the job does not claim a phase.
	_, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`)
	if _, ok := body["phase"]; ok {
		t.Errorf("a job started without a phase says %v, want no phase", body["phase"])
	}
}

func TestAWeekThatHasStartedKeepsItsKind(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	m.docs[key(7, "plan")] = doc{`{"week":7,"phase":"build","days":[{"dayNumber":1,"exercises":[{"slotId":"a","patternId":"leg_press"}]}]}`, "generated"}
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2],"phase":"ease"}`)
	if c != 409 || body["code"] != "week_started" {
		t.Errorf("a kind for a week with a plan: status %d %v, want 409 week_started", c, body)
	}
	if len(m.jobs) != 0 {
		t.Errorf("%d jobs were created by a refused request, want 0", len(m.jobs))
	}
	// Planning more of the week without naming a kind is the usual case.
	c, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`)
	if c != 202 {
		t.Errorf("more days, no kind: status %d, want 202", c)
	}
	<-p.runs
	waitFor(t, func() bool { return m.status(body["id"].(string)) == "done" })
	// A backtest writes nothing, so it may name a kind even for a real week.
	m.docs[key(5, "plan")] = doc{`{"week":5,"phase":"build","days":[]}`, "migrated"}
	if c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":5,"days":[1],"backtest":true,"phase":"ease"}`); c != 202 || body["phase"] != "ease" {
		t.Errorf("a backtest with a kind: status %d, phase %v, want 202 and ease", c, body["phase"])
	}
}

// The key's request hash is made of the marshaled request, so a new field that
// is empty must not change it: the app retries with the key it already sent.
func TestARequestWithoutAPhaseHashesAsItAlwaysDid(t *testing.T) {
	q := jobReq{Kind: "plan", Week: 7, Days: []int{1}}
	raw, _ := json.Marshal(q)
	if want := `{"kind":"plan","week":7,"days":[1],"backtest":false}`; string(raw) != want {
		t.Errorf("request marshals as %s, want %s", raw, want)
	}
	if q.hash() == (jobReq{Kind: "plan", Week: 7, Days: []int{1}, Phase: "ease"}).hash() {
		t.Error("a request with a phase hashes like one without: want different hashes")
	}
}
