package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	steps   map[string][]store.JobStep
	// spent and attempts are what today's budget checks read.
	spent    int
	attempts map[string]int
	// profile is what Person returns, when set; phase is what Phase returns;
	// last is LastAttempts' answer for every week.
	profile string
	// noProfile makes Person fail the way the store does with no row.
	noProfile bool
	phase     string
	last      map[int]bool
	// dayLogs is the stored days, by "week/day".
	dayLogs map[string]string
	// weeks is what WeekIndex returns.
	weeks []store.WeekInfo
	// catalog is what Catalog returns, when set.
	catalog string
	// tokens is every token minted, by the hash of its plaintext.
	tokens map[string]*store.DeviceToken
}

func newMem() *memStore {
	return &memStore{docs: map[string]doc{}, jobs: map[string]store.Job{}, days: map[string][]store.JobDay{}, steps: map[string][]store.JobStep{}, attempts: map[string]int{}}
}

// mint stores a token the way the store does and returns its record, which
// revoke can mark.
func (m *memStore) mint(plain, name string) *store.DeviceToken {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokens == nil {
		m.tokens = map[string]*store.DeviceToken{}
	}
	t := &store.DeviceToken{ID: "id-" + name, PersonID: PersonID, Name: name}
	m.tokens[string(store.HashToken(plain))] = t
	return t
}

func (m *memStore) revoke(plain string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.tokens[string(store.HashToken(plain))].RevokedAt = &now
}

func (m *memStore) TokenByHash(_ context.Context, hash []byte) (store.DeviceToken, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[string(hash)]
	if !ok || t.RevokedAt != nil {
		return store.DeviceToken{}, false, nil
	}
	return *t, true, nil
}

// EnrolDevice is the store's rule on a map: nothing is written while another
// token is live, and a revoked device never comes back.
func (m *memStore) EnrolDevice(_ context.Context, hash []byte) (store.DeviceToken, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokens == nil {
		m.tokens = map[string]*store.DeviceToken{}
	}
	if t, ok := m.tokens[string(hash)]; ok {
		if t.RevokedAt != nil {
			return store.DeviceToken{}, false, store.ErrDeviceRevoked
		}
		return *t, false, nil
	}
	for _, t := range m.tokens {
		if t.RevokedAt == nil {
			return store.DeviceToken{}, false, store.ErrDeviceOwned
		}
	}
	name := fmt.Sprintf("phone-%x", hash[:4])
	t := &store.DeviceToken{ID: "id-" + name, PersonID: PersonID, Name: name}
	m.tokens[string(hash)] = t
	return *t, true, nil
}

func (m *memStore) TokenCounts(context.Context) (store.TokenCounts, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c store.TokenCounts
	for _, t := range m.tokens {
		c.Ever++
		if t.RevokedAt == nil {
			c.Active++
		}
	}
	return c, nil
}

func key(w int, k string) string { return strings.Join([]string{itoa(w), k}, "/") }
func itoa(n int) string          { b, _ := json.Marshal(n); return string(b) }

func (m *memStore) Ping(context.Context) error { return m.pingErr }
func (m *memStore) Catalog(context.Context) (json.RawMessage, error) {
	if m.catalog != "" {
		return json.RawMessage(m.catalog), nil
	}
	return json.RawMessage(`{"movements":[],"implements":{}}`), nil
}
func (m *memStore) WeekIndex(context.Context) ([]store.WeekInfo, error) { return m.weeks, nil }
func (m *memStore) WeekDoc(_ context.Context, w int, k string) (json.RawMessage, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.docs[key(w, k)]
	if !ok {
		return nil, "", store.ErrNotFound
	}
	return json.RawMessage(d.raw), d.source, nil
}
func (m *memStore) Person(context.Context, string) ([]byte, error) {
	if m.noProfile {
		return nil, fmt.Errorf("person %q: %w", "default", store.ErrNotFound)
	}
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
	return map[string]bool{"leg_press": true, "cable_crunch": true, "seated_chest_press": true, "elliptical": true, "pec_deck_fly": true, "cable_crossover": true}, nil
}

func (m *memStore) MovementNames(context.Context) (map[string]string, error) {
	return map[string]string{"leg_press": "Leg Press", "leg_press_single": "Single-Leg Press", "pec_deck_fly": "Pec Deck Fly"}, nil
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
	m.profile, m.noProfile = string(raw), false
	return nil
}

// PutPastedPlan keeps the document as sent; the real store's slot ids are its
// own test.
func (m *memStore) PutPastedPlan(_ context.Context, week int, raw []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[key(week, "plan")] = doc{string(raw), "pasted"}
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
func (m *memStore) JobSteps(_ context.Context, id string) ([]store.JobStep, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.steps[id], nil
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

// setup is a running server. A token, when given, is the one token minted, named
// "phone"; none leaves /v1 open.
func setup(t *testing.T, token string) (*memStore, *fakePlanner, *httptest.Server, *int) {
	return setupWith(t, token, nil)
}

// setupWith lets the test set fields on the Server before it starts.
func setupWith(t *testing.T, token string, tune func(*Server)) (*memStore, *fakePlanner, *httptest.Server, *int) {
	t.Helper()
	m, p := newMem(), &fakePlanner{runs: make(chan store.Job, 8)}
	if token != "" {
		m.mint(token, "phone")
	}
	ingested := 0
	s := &Server{Store: m, Planner: p, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Ingest: func(context.Context) (ingest.Counts, error) {
			ingested++
			return ingest.Counts{Written: 9, Pains: []string{"week 2 d4  lateral_raise  shoulder  old", "week 7 d1  leg_press  knee  new"}}, nil
		}}
	if tune != nil {
		tune(s)
	}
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
		t.Errorf("healthz without a token: status %d, want 200", c)
	}
	for _, c := range []struct{ name, token string }{
		{"no token", ""}, {"wrong token", "wrong"}, {"one character short", "s3cre"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if status, _, _ := call(t, srv, "GET", "/v1/library", c.token, ""); status != 401 {
				t.Errorf("status %d, want 401", status)
			}
		})
	}
	if c, _, _ := call(t, srv, "GET", "/v1/library", "s3cret", ""); c != 200 {
		t.Errorf("right token: status %d, want 200", c)
	}
}

// /healthz needs no token, so the database's error goes to the log and the
// caller gets only "unavailable".
func TestHealthSaysWhenTheDatabaseIsDown(t *testing.T) {
	var buf bytes.Buffer
	m, _, srv, _ := setupWith(t, "", func(s *Server) {
		s.Log = slog.New(slog.NewJSONHandler(&buf, nil))
	})
	m.pingErr = errors.New("dial tcp 10.0.0.7:5432: connection refused")
	c, out, _ := call(t, srv, "GET", "/healthz", "", "")
	if c != 503 || out["error"] != "unavailable" || len(out) != 1 {
		t.Errorf("database down: %d %v, want 503 and only \"unavailable\"", c, out)
	}
	const logged = `"msg":"health","err":"dial tcp 10.0.0.7:5432: connection refused"`
	if !strings.Contains(buf.String(), logged) {
		t.Errorf("the cause is not logged: want %q in:\n%s", logged, buf.String())
	}
	m.pingErr = nil
	if c, out, _ := call(t, srv, "GET", "/healthz", "", ""); c != 200 || out["ok"] != true {
		t.Errorf("database back: status %d, body %v, want 200 and ok true", c, out)
	}
}

func TestAWeekNumberIsBounded(t *testing.T) {
	_, _, srv, _ := setup(t, "")
	for _, bad := range []string{"0", "-1", "x", "9999"} {
		t.Run("week "+bad, func(t *testing.T) {
			if c, _, _ := call(t, srv, "GET", "/v1/weeks/"+bad, "", ""); c != 400 {
				t.Errorf("status %d, want 400", c)
			}
		})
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
		t.Fatalf("backtest: status %d, body %v, want 202, backtest true and a Location", c, body)
	}
	select {
	case j := <-p.runs:
		if !j.Backtest || j.Week != 5 || len(j.Days) != 1 {
			t.Errorf("planner got %+v, want a backtest of week 5 with 1 day", j)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the job never ran: want it to run within 2s")
	}
}

func TestAJobRunsAndReportsItsOutcome(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	for _, c := range []struct{ name, body string }{
		{"day zero", `{"kind":"plan","week":7,"days":[0]}`},
		{"day eight", `{"kind":"plan","week":7,"days":[8]}`},
		{"day twice", `{"kind":"plan","week":7,"days":[1,1]}`},
		{"days not a list", `{"kind":"plan","week":7,"days":"x"}`},
		{"the rest day", `{"kind":"plan","week":7,"days":[7]}`},
		{"week zero", `{"kind":"plan","week":0}`},
		{"unknown kind", `{"kind":"other","week":7}`},
		{"no kind", `{"week":7}`},
		{"extra field", `{"kind":"plan","week":7,"extra":1}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if status, out, _ := call(t, srv, "POST", "/v1/jobs", "", c.body); status != 400 || out["code"] != "invalid" {
				t.Errorf("status %d, body %v, want 400 invalid", status, out)
			}
		})
	}
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7}`)
	if c != 202 || body["kind"] != "plan" {
		t.Fatalf("a job with no days named: status %d, body %v, want 202 and kind plan", c, body)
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
		t.Errorf("job: status %d, body %v, want 200 and spent 1234", c, body)
	}

	p.err = errors.New("groq: 503")
	_, body, _ = call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[2]}`)
	id = body["id"].(string)
	<-p.runs
	waitFor(t, func() bool { return m.status(id) == "failed" })
	_, body, _ = call(t, srv, "GET", "/v1/jobs/"+id, "", "")
	job := body["job"].(map[string]any)
	if job["error"] != "groq: 503" {
		t.Errorf("failed job does not keep the error: got %v, want %q", job["error"], "groq: 503")
	}
	if r, _ := job["reason"].(map[string]any); r == nil || r["code"] != "internal" || r["text"] == "" {
		t.Errorf("failed job does not say why in words: got %v, want code internal and some text", job["reason"])
	}
	if c, _, _ := call(t, srv, "GET", "/v1/jobs/nope", "", ""); c != 404 {
		t.Errorf("unknown job: status %d, want 404", c)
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
			t.Errorf("resumed %s, want j1", j.ID)
		}
		if done := <-p.done; !done[1] || done[4] {
			t.Errorf("days treated as done: %v, want only day 1", done)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the interrupted job was not resumed: want it to run within 2s")
	}
	select {
	case j := <-p.runs:
		t.Errorf("a finished job ran again: %s, want no run", j.ID)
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
	t.Fatal("timed out: want the condition true within 2s")
}

func TestAProfileMustReadTheWayTheAgentReadsIt(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	for _, c := range []struct{ name, body string }{
		{"not json", `not json`},
		{"an unknown key", `{"surpriseKey":1}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if status, _, _ := call(t, srv, "PUT", "/v1/profile", "", c.body); status != 400 {
				t.Errorf("status %d, want 400", status)
			}
		})
	}
	if _, ok := m.docs["person"]; ok {
		t.Fatal("a refused profile was stored: got a stored profile, want none")
	}
	good := `{"body":{"weightKg":90},"openIssues":[{"id":"x","text":"t","week":5,"observedOn":["leg_press"],"clearsWhen":"no pain for 2 weeks"}]}`
	if c, body, _ := call(t, srv, "PUT", "/v1/profile", "", good); c != 200 {
		t.Fatalf("a valid profile: status %d, body %v, want 200", c, body)
	}
	if got := m.docs["person"].raw; got != good {
		t.Errorf("the profile was not stored verbatim: got %q, want %q", got, good)
	}
}

// One open job per person: the same request gets that job back, a different
// one is refused until it finishes.
func TestOnlyOneJobIsOpenAtATime(t *testing.T) {
	m, p, srv, _ := setup(t, "")
	p.done = make(chan map[int]bool) // Run blocks until the test reads
	c, body, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`)
	if c != 202 {
		t.Fatalf("first: status %d, body %v, want 202", c, body)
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
		t.Errorf("after the job finished: status %d, want 202", c)
	}
}

func TestTodaysBudgetAndRegenerateLimitAreEnforced(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.spent = DailyBudget - firstTurn + 1
	c, body, h := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`)
	if c != 429 || h.Get("Retry-After") == "" || body["resetsAt"] == nil {
		t.Errorf("budget used: status %d, body %v, Retry-After %q, want 429 with a Retry-After and resetsAt", c, body, h.Get("Retry-After"))
	}
	m.spent = 0
	m.attempts[key(7, itoa(1))] = Regenerates
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1]}`); c != 429 {
		t.Errorf("day planned %d times today: %d, want 429", Regenerates, c)
	}
	m.docs[key(7, "plan")] = doc{`{"week":7,"days":[]}`, "migrated"}
	if c, _, _ := call(t, srv, "POST", "/v1/jobs", "", `{"kind":"plan","week":7,"days":[1],"backtest":true}`); c != 202 {
		t.Errorf("a backtest is not a regeneration: status %d, want 202", c)
	}
}

func TestProfileViewNamesMovementsAndKeepsReferences(t *testing.T) {
	m, _, srv, _ := setup(t, "s3cret")
	m.profile = `{"body":{"weightKg":82.5},"excludedMovements":[{"patternId":"pec_deck_fly","reason":"no leg_press_single either"}],"extra":{"deep":[{"n":1,"ok":true,"none":null}]}}`
	c, body, _ := call(t, srv, "GET", "/v1/profile/view", "s3cret", "")
	if c != 200 {
		t.Fatalf("view: status %d, body %v, want 200", c, body)
	}
	profile := body["profile"].(map[string]any)
	ex := profile["excludedMovements"].([]any)[0].(map[string]any)
	if ex["patternId"] != "pec_deck_fly" {
		t.Errorf("an id reference was changed: got %v, want pec_deck_fly", ex["patternId"])
	}
	if ex["reason"] != "no Single-Leg Press either" {
		t.Errorf("prose: got %v, want %q", ex["reason"], "no Single-Leg Press either")
	}
	deep := profile["extra"].(map[string]any)["deep"].([]any)[0].(map[string]any)
	if deep["n"] != float64(1) || deep["ok"] != true || deep["none"] != nil {
		t.Errorf("an unknown nested key was not kept: got %v, want n 1, ok true, none null", deep)
	}
	if profile["body"].(map[string]any)["weightKg"] != 82.5 {
		t.Errorf("a number changed: got %v, want weightKg 82.5", profile["body"])
	}
	names := body["names"].(map[string]any)
	if len(names) != 2 || names["pec_deck_fly"] != "Pec Deck Fly" || names["leg_press_single"] != "Single-Leg Press" {
		t.Errorf("names: got %v, want only pec_deck_fly and leg_press_single, named", names)
	}
	if c, _, _ := call(t, srv, "GET", "/v1/profile/view", "", ""); c != 401 {
		t.Errorf("view without a token: status %d, want 401", c)
	}
}

func TestProfileViewWithNoProfileAnswersAsTheProfileDoes(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	m.noProfile = true
	want, _, _ := call(t, srv, "GET", "/v1/profile", "", "")
	if want == 200 {
		t.Fatalf("the profile read succeeded with no profile: status %d, want an error", want)
	}
	if c, _, _ := call(t, srv, "GET", "/v1/profile/view", "", ""); c != want {
		t.Errorf("view with no profile: status %d, want %d as the profile answers", c, want)
	}
}

func TestAProfileIsBounded(t *testing.T) {
	_, _, srv, _ := setup(t, "")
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
		t.Error("a refused profile was stored: got a stored profile, want none")
	}
}
