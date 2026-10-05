package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
)

type doc struct {
	raw    string
	source string
}

type memStore struct {
	mu      sync.Mutex
	pingErr error
	docs    map[string]doc // "5/plan"
	jobs    map[string]store.Job
	days    map[string][]store.JobDay
	logs    int
	// spent and attempts are what today's budget checks read.
	spent    int
	attempts map[string]int
	// profile is what Person returns, when set; phase is what Phase returns;
	// last is LastAttempts' answer for every week.
	profile string
	phase   string
	last    map[int]bool
	// dayLogs is the stored days, by "week/day".
	dayLogs map[string]string
}

func newMem() *memStore {
	return &memStore{docs: map[string]doc{}, jobs: map[string]store.Job{}, days: map[string][]store.JobDay{}, attempts: map[string]int{}}
}

func key(w int, k string) string { return strings.Join([]string{itoa(w), k}, "/") }
func itoa(n int) string          { b, _ := json.Marshal(n); return string(b) }

func (m *memStore) Ping(context.Context) error { return m.pingErr }
func (m *memStore) Catalog(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"movements":[],"implements":{}}`), nil
}
func (m *memStore) WeekIndex(context.Context) ([]store.WeekInfo, error) { return nil, nil }
func (m *memStore) WeekDoc(_ context.Context, w int, k string) (json.RawMessage, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.docs[key(w, k)]
	if !ok {
		return nil, "", store.ErrNotFound
	}
	return json.RawMessage(d.raw), d.source, nil
}
func (m *memStore) PutLog(_ context.Context, w int, raw []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[key(w, "log")] = doc{string(raw), "app"}
	m.logs++
	return nil
}
func (m *memStore) Person(context.Context, string) ([]byte, error) {
	if m.profile != "" {
		return []byte(m.profile), nil
	}
	return []byte(sixDays), nil
}
func (m *memStore) Phase(context.Context, int) (string, error) {
	if m.phase != "" {
		return m.phase, nil
	}
	return "build", nil
}
func (m *memStore) LastAttempts(context.Context, string, int) (map[int]bool, error) {
	return m.last, nil
}
func (m *memStore) MovementIDs(context.Context) (map[string]bool, error) {
	return map[string]bool{"leg_press": true, "cable_crunch": true, "seated_chest_press": true, "elliptical": true}, nil
}

// DayLog and PutDayLog keep the store's rules: a retry is free, a replace
// needs the current ETag.
func (m *memStore) DayLog(_ context.Context, w, d int) (json.RawMessage, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.dayLogs[key(w, itoa(d))]
	if !ok {
		return nil, "", store.ErrNotFound
	}
	return json.RawMessage(raw), store.ETag([]byte(raw)), nil
}
func (m *memStore) PutDayLog(_ context.Context, w, d int, raw []byte, ifMatch string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dayLogs == nil {
		m.dayLogs = map[string]string{}
	}
	cur, ok := m.dayLogs[key(w, itoa(d))]
	switch {
	case !ok && ifMatch != "":
		return "", false, store.ErrStale
	case ok && cur == string(raw):
		return store.ETag(raw), false, nil
	case ok && ifMatch == "":
		return "", false, store.ErrNoPrecondition
	case ok && ifMatch != store.ETag([]byte(cur)):
		return "", false, store.ErrStale
	}
	m.dayLogs[key(w, itoa(d))] = string(raw)
	return store.ETag(raw), true, nil
}
func (m *memStore) PutPerson(_ context.Context, _ string, raw []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs["person"] = doc{string(raw), "app"}
	return nil
}
func (m *memStore) CreateJob(_ context.Context, j store.Job) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.jobs[j.ID] = j
	return nil
}
func (m *memStore) SetJob(_ context.Context, id, status string, spent int, e string, r *store.Reason) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	j.Status, j.Spent, j.Error, j.Reason = status, spent, e, r
	m.jobs[id] = j
	return nil
}
func (m *memStore) Job(_ context.Context, id string) (store.Job, []store.JobDay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return j, nil, store.ErrNotFound
	}
	return j, m.days[id], nil
}
func (m *memStore) PendingJobs(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, j := range m.jobs {
		if j.Status == "queued" || j.Status == "running" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
func (m *memStore) OpenJob(context.Context, string) (store.Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var open store.Job
	for _, j := range m.jobs {
		if (j.Status == "queued" || j.Status == "running") && (open.ID == "" || j.CreatedAt.Before(open.CreatedAt)) {
			open = j
		}
	}
	return open, open.ID != "", nil
}
func (m *memStore) JobByKey(_ context.Context, _ string, k string) (store.Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if k != "" && j.IdempotencyKey == k {
			return j, true, nil
		}
	}
	return store.Job{}, false, nil
}
func (m *memStore) SpentSince(context.Context, string, time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.spent, nil
}
func (m *memStore) Attempts(_ context.Context, _ string, week, day int, _ time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.attempts[key(week, itoa(day))], nil
}
func (m *memStore) status(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id].Status
}

type fakePlanner struct {
	err  error
	runs chan store.Job
	done chan map[int]bool
}

func (f *fakePlanner) Run(_ context.Context, j store.Job, done map[int]bool) (int, error) {
	f.runs <- j
	if f.done != nil {
		f.done <- done
	}
	return 1234, f.err
}

func setup(t *testing.T, token string) (*memStore, *fakePlanner, *httptest.Server, *int) {
	t.Helper()
	m, p := newMem(), &fakePlanner{runs: make(chan store.Job, 8)}
	ingested := 0
	s := &Server{Store: m, Planner: p, Token: token, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Ingest: func(context.Context) (ingest.Counts, error) {
			ingested++
			return ingest.Counts{Written: 9, Pains: []string{"week 2 d4  lateral_raise  shoulder  old", "week 7 d1  leg_press  knee  new"}}, nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return m, p, srv, &ingested
}

func call(t *testing.T, srv *httptest.Server, method, path, token, body string) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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

func TestTheTokenGuardsV1AndNotHealth(t *testing.T) {
	_, _, srv, _ := setup(t, "s3cret")
	if c, _, _ := call(t, srv, "GET", "/healthz", "", ""); c != 200 {
		t.Errorf("healthz without a token: %d", c)
	}
	for _, tok := range []string{"", "wrong", "s3cre"} {
		if c, _, _ := call(t, srv, "GET", "/v1/library", tok, ""); c != 401 {
			t.Errorf("token %q: %d, want 401", tok, c)
		}
	}
	if c, _, _ := call(t, srv, "GET", "/v1/library", "s3cret", ""); c != 200 {
		t.Errorf("right token: %d", c)
	}
}

func TestHealthSaysWhenTheDatabaseIsDown(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.pingErr = errors.New("down")
	if c, _, _ := call(t, srv, "GET", "/healthz", "", ""); c != 503 {
		t.Errorf("database down: %d, want 503", c)
	}
}

func TestPlansAreServedVerbatimWithTheirSource(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	if c, _, _ := call(t, srv, "GET", "/v1/weeks/7/plan", "", ""); c != 404 {
		t.Errorf("no plan: %d", c)
	}
	m.docs[key(5, "plan")] = doc{`{"week":5,"days":[]}`, "migrated"}
	c, body, h := call(t, srv, "GET", "/v1/weeks/5/plan", "", "")
	if c != 200 || body["week"] != float64(5) || h.Get("X-Source") != "migrated" {
		t.Errorf("plan: %d %v %q", c, body, h.Get("X-Source"))
	}
	for _, bad := range []string{"0", "-1", "x", "9999"} {
		if c, _, _ := call(t, srv, "GET", "/v1/weeks/"+bad+"/plan", "", ""); c != 400 {
			t.Errorf("week %q: %d, want 400", bad, c)
		}
	}
}

func TestALogIsCheckedStoredAndIngested(t *testing.T) {
	m, _, srv, ingested := setup(t, "")
	cases := []struct {
		body string
		want int
	}{
		{`not json`, 400},
		{`{"week":6,"days":[]}`, 400},                // path says 7
		{`{"week":7,"days":[{"dayNumber":0}]}`, 400}, // a day with no number
		{`{"week":7,"days":[{"dayNumber":1,"exercises":[]}]}`, 200},
	}
	for _, tc := range cases {
		c, body, _ := call(t, srv, "PUT", "/v1/weeks/7/log", "", tc.body)
		if c != tc.want {
			t.Errorf("%s: %d %v, want %d", tc.body, c, body, tc.want)
		}
		if c == 200 {
			if pains, _ := body["painNotes"].([]any); len(pains) != 1 || !strings.HasPrefix(pains[0].(string), "week 7 ") {
				t.Errorf("pain notes are not this week's only: %v", body["painNotes"])
			}
		}
	}
	if m.logs != 1 || *ingested != 1 {
		t.Errorf("stored %d logs and ingested %d times; only the valid one should count", m.logs, *ingested)
	}
	big := `{"week":7,"days":[],"pad":"` + strings.Repeat("x", maxBody) + `"}`
	if c, _, _ := call(t, srv, "PUT", "/v1/weeks/7/log", "", big); c != 413 {
		t.Errorf("oversized log: %d, want 413", c)
	}
}

func TestHisRealWeeksArePlannedOnlyAsBacktests(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	m.docs[key(5, "plan")] = doc{`{"week":5,"days":[]}`, "migrated"}
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":5,"days":[1]}`); c != 409 {
		t.Errorf("planning a real week: %d, want 409", c)
	}
	c, body, h := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":5,"days":[1],"backtest":true}`)
	if c != 202 || body["backtest"] != true || h.Get("Location") == "" {
		t.Fatalf("backtest: %d %v", c, body)
	}
	select {
	case j := <-p.runs:
		if !j.Backtest || j.Week != 5 || len(j.Days) != 1 {
			t.Errorf("planner got %+v", j)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the job never ran")
	}
}

func TestAJobRunsAndReportsItsOutcome(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	for _, bad := range []string{
		`{"kind":"plan","week":7,"days":[0]}`, `{"kind":"plan","week":7,"days":[8]}`,
		`{"kind":"plan","week":7,"days":[1,1]}`, `{"kind":"plan","week":7,"days":"x"}`,
		`{"kind":"plan","week":7,"days":[7]}`, // the rest day
		`{"kind":"plan","week":0}`, `{"kind":"other","week":7}`, `{"week":7}`, `{"kind":"plan","week":7,"extra":1}`,
	} {
		if c, out, _ := call(t, srv, "POST", "/v1/jobs", "", bad); c != 400 || out["code"] != "invalid" {
			t.Errorf("%s: %d %v, want 400 invalid", bad, c, out)
		}
	}
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7}`)
	if c != 202 || body["kind"] != "plan" {
		t.Fatalf("a job with no days named: %d %v", c, body)
	}
	// No days named is every training day: the six of the split, not the rest day.
	if days := body["days"].([]any); len(days) != 6 {
		t.Errorf("days resolved to %v, want 1-6", days)
	}
	id := body["id"].(string)
	<-p.runs
	waitFor(t, func() bool { return m.status(id) == "done" })
	c, body, _ = call(t, srv, "GET", "/v1/jobs/"+id, "", "")
	if c != 200 || body["job"].(map[string]any)["spent"] != float64(1234) {
		t.Errorf("job: %d %v", c, body)
	}

	p.err = errors.New("groq: 503")
	_, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`)
	id = body["id"].(string)
	<-p.runs
	waitFor(t, func() bool { return m.status(id) == "failed" })
	_, body, _ = call(t, srv, "GET", "/v1/jobs/"+id, "", "")
	job := body["job"].(map[string]any)
	if job["error"] != "groq: 503" {
		t.Errorf("failed job does not keep the error: %v", body)
	}
	if r, _ := job["reason"].(map[string]any); r == nil || r["code"] != "internal" || r["text"] == "" {
		t.Errorf("failed job does not say why in words: %v", job["reason"])
	}
	if c, _, _ := call(t, srv, "GET", "/v1/jobs/nope", "", ""); c != 404 {
		t.Errorf("unknown job: %d", c)
	}
}

// A job interrupted by a restart runs again, skipping the days it had
// already got accepted.
func TestARestartResumesUnfinishedJobs(t *testing.T) {
	m := newMem()
	m.jobs["j1"] = store.Job{ID: "j1", Week: 7, Days: []int{1, 4}, Status: "running"}
	m.days["j1"] = []store.JobDay{{Day: 1, Accepted: true}}
	m.jobs["j2"] = store.Job{ID: "j2", Week: 7, Status: "done"}
	p := &fakePlanner{runs: make(chan store.Job, 8), done: make(chan map[int]bool, 8)}
	s := &Server{Store: m, Planner: p, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case j := <-p.runs:
		if j.ID != "j1" {
			t.Errorf("resumed %s", j.ID)
		}
		if done := <-p.done; !done[1] || done[4] {
			t.Errorf("days treated as done: %v, want only day 1", done)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the interrupted job was not resumed")
	}
	select {
	case j := <-p.runs:
		t.Errorf("a finished job ran again: %s", j.ID)
	case <-time.After(100 * time.Millisecond):
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestAProfileMustReadTheWayTheAgentReadsIt(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	for _, bad := range []string{`not json`, `{"surpriseKey":1}`} {
		if c, _, _ := call(t, srv, "PUT", "/v1/profile", "", bad); c != 400 {
			t.Errorf("%s: %d, want 400", bad, c)
		}
	}
	if _, ok := m.docs["person"]; ok {
		t.Fatal("a refused profile was stored")
	}
	good := `{"body":{"weightKg":90},"openIssues":[{"id":"x","text":"t","week":5,"observedOn":["leg_press"],"clearsWhen":"no pain for 2 weeks"}]}`
	if c, body, _ := call(t, srv, "PUT", "/v1/profile", "", good); c != 200 {
		t.Fatalf("a valid profile: %d %v", c, body)
	}
	if m.docs["person"].raw != good {
		t.Error("the profile was not stored verbatim")
	}
}

// One open job per person: the same request gets that job back, a different
// one is refused until it finishes.
func TestOnlyOneJobIsOpenAtATime(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	p.done = make(chan map[int]bool) // Run blocks until the test reads
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`)
	if c != 202 {
		t.Fatalf("first: %d %v", c, body)
	}
	id := body["id"].(string)
	<-p.runs
	if c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`); c != 200 || body["id"] != id {
		t.Errorf("the same request again: %d %v, want 200 and job %s", c, body, id)
	}
	if c, _, h := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`); c != 409 || h.Get("Location") != "/v1/jobs/"+id {
		t.Errorf("another request while one is open: %d %s, want 409 pointing at %s", c, h.Get("Location"), id)
	}
	<-p.done
	waitFor(t, func() bool { return m.status(id) == "done" })
	p.done = nil
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`); c != 202 {
		t.Errorf("after the job finished: %d", c)
	}
}

func TestTodaysBudgetAndRegenerateLimitAreEnforced(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.spent = DailyBudget - firstTurn + 1
	c, body, h := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`)
	if c != 429 || h.Get("Retry-After") == "" || body["resetsAt"] == nil {
		t.Errorf("budget used: %d %v retry-after %q", c, body, h.Get("Retry-After"))
	}
	m.spent = 0
	m.attempts[key(7, itoa(1))] = Regenerates
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`); c != 429 {
		t.Errorf("day planned %d times today: %d, want 429", Regenerates, c)
	}
	m.docs[key(7, "plan")] = doc{`{"week":7,"days":[]}`, "migrated"}
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1],"backtest":true}`); c != 202 {
		t.Errorf("a backtest is not a regeneration: %d", c)
	}
}

func TestALogDayAndAProfileAreBounded(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	sets := strings.TrimSuffix(strings.Repeat(`{"reps":10,"weightKg":20},`, maxEntrySets+1), ",")
	big := `{"week":7,"days":[{"dayNumber":1,"exercises":[{"patternId":"leg_press","setsLogged":[` + sets + `]}]}]}`
	if c, body, _ := call(t, srv, "PUT", "/v1/weeks/7/log", "", big); c != 413 {
		t.Errorf("%d sets in one exercise: %d %v, want 413", maxEntrySets+1, c, body)
	}
	if m.logs != 0 {
		t.Error("a refused log was stored")
	}
	long := `{"body":{"weightKg":90},"holdsNote":"` + strings.Repeat("x", maxField+1) + `"}`
	if c, body, _ := call(t, srv, "PUT", "/v1/profile", "", long); c != 413 || !strings.Contains(body["error"].(string), "profile.holdsNote") {
		t.Errorf("a field over %d characters: %d %v, want 413 naming it", maxField, c, body)
	}
}

func TestAProfileTooBigToPlanWithIsRefused(t *testing.T) {
	m := newMem()
	s := &Server{Store: m, Planner: &fakePlanner{runs: make(chan store.Job, 1)}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		CheckProfile: func(context.Context, []byte) error { return errors.New("day 1 is over") }}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	if c, body, _ := call(t, srv, "PUT", "/v1/profile", "", `{"body":{"weightKg":90}}`); c != 422 || !strings.Contains(body["error"].(string), "day 1 is over") {
		t.Errorf("%d %v, want 422 with the reason", c, body)
	}
	if _, ok := m.docs["person"]; ok {
		t.Error("a refused profile was stored")
	}
}
