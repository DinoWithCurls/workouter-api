// Package api is the HTTP surface the app plugs into.
//
// The app shows a Plan and records a Log; the agent decides. The API serves the
// library and the weeks, takes a log, starts the agent on some days of a week
// and reports how that is going, and serves the profile. Generation is
// asynchronous and per day: a request returns a job at once, the job plans its
// days one at a time, and each accepted day is in the week's plan as soon as it
// is accepted, so the app can show day 1 while day 2 is still being planned.
package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"workouter-api/internal/dayctx"
	"workouter-api/internal/ingest"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// PersonID is the only person: the store has no users table.
const PersonID = "default"

// Store is what the handlers read and write. *store.DB is one.
type Store interface {
	Ping(ctx context.Context) error
	Catalog(ctx context.Context) (json.RawMessage, error)
	WeekIndex(ctx context.Context) ([]store.WeekInfo, error)
	WeekDoc(ctx context.Context, week int, kind string) (json.RawMessage, string, error)
	PutLog(ctx context.Context, week int, doc []byte) error
	Person(ctx context.Context, id string) ([]byte, error)
	PutPerson(ctx context.Context, id string, raw []byte) error
	CreateJob(ctx context.Context, j store.Job) error
	SetJob(ctx context.Context, id, status string, spent int, errText string) error
	Job(ctx context.Context, id string) (store.Job, []store.JobDay, error)
	PendingJobs(ctx context.Context) ([]string, error)
	OpenJob(ctx context.Context, personID string) (store.Job, bool, error)
	SpentSince(ctx context.Context, personID string, since time.Time) (int, error)
	Attempts(ctx context.Context, personID string, week, day int, since time.Time) (int, error)
	Phase(ctx context.Context, week int) (string, error)
	LastAttempts(ctx context.Context, personID string, week int) (map[int]bool, error)
	MovementIDs(ctx context.Context) (map[string]bool, error)
	DayLog(ctx context.Context, week, day int) (json.RawMessage, string, error)
	PutDayLog(ctx context.Context, week, day int, raw []byte, ifMatch string) (string, bool, error)
}

// The limits on what one person can make the model spend. Groq's free tier is
// 200,000 tokens a day for the whole account; a clean day costs ~5.5k.
const (
	// DailyBudget is a person's tokens per UTC day: about two weeks of
	// planning, so a looping client or a leaked token spends at most this.
	DailyBudget = 60000
	// Regenerates is how often one day of a week may be planned per UTC day.
	Regenerates = 3
	// firstTurn is what a day's first request may take: the gate.
	firstTurn = 8000
)

// Planner runs the agent for a job. It records each day as it goes, so a job
// that fails on day 3 has kept days 1 and 2. done is the days this job
// already accepted before a restart; they are not planned again.
type Planner interface {
	Run(ctx context.Context, j store.Job, done map[int]bool) (spent int, err error)
}

type Server struct {
	Store   Store
	Planner Planner
	// Ingest rebuilds the digests after a log arrives.
	Ingest func(ctx context.Context) (ingest.Counts, error)
	// Token, when set, is required as "Authorization: Bearer <token>" on /v1.
	Token string
	Log   *slog.Logger
	// CheckProfile, when set, refuses a profile that would make a day's first
	// request too big to send: the profile goes whole into every turn.
	CheckProfile func(ctx context.Context, raw []byte) error
	// Claim, when set, must return true before the worker runs a job: this
	// process owns model calls (store.ClaimModel). Until it does, jobs queue.
	Claim func(ctx context.Context) (bool, error)
	// DailyBudget is a person's tokens per UTC day; 0 is the package default.
	DailyBudget int

	queue chan string
	// open serialises the check for an open job and the job's creation.
	open sync.Mutex
}

func (s *Server) dailyBudget() int {
	if s.DailyBudget > 0 {
		return s.DailyBudget
	}
	return DailyBudget
}

// today is the start of the UTC day budgets count from, and tomorrow is when
// they reset.
func today(now time.Time) (start, reset time.Time) {
	start = now.UTC().Truncate(24 * time.Hour)
	return start, start.Add(24 * time.Hour)
}

// Handler is every route, with logging and auth around it.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/library", s.library)
	mux.HandleFunc("GET /v1/weeks", s.weeks)
	mux.HandleFunc("GET /v1/weeks/{week}", s.week)
	mux.HandleFunc("GET /v1/weeks/{week}/plan", s.doc("plan"))
	mux.HandleFunc("GET /v1/weeks/{week}/days/{day}/plan", s.dayPlan)
	mux.HandleFunc("GET /v1/weeks/{week}/days/{day}/log", s.dayLog)
	mux.HandleFunc("PUT /v1/weeks/{week}/days/{day}/log", s.putDayLog)
	mux.HandleFunc("GET /v1/weeks/{week}/log", s.doc("log"))
	mux.HandleFunc("PUT /v1/weeks/{week}/log", s.putLog)
	mux.HandleFunc("POST /v1/weeks/{week}/generate", s.generate)
	mux.HandleFunc("GET /v1/jobs/{id}", s.job)
	mux.HandleFunc("GET /v1/profile", s.profile)
	mux.HandleFunc("PUT /v1/profile", s.putProfile)
	return s.logged(s.authed(mux))
}

// Start queues the jobs a previous run left unfinished and starts the one
// worker. One at a time: the free tier's 8,000 tokens a minute is one
// conversation.
func (s *Server) Start(ctx context.Context) error {
	s.queue = make(chan string, 64)
	pending, err := s.Store.PendingJobs(ctx)
	if err != nil {
		return err
	}
	for _, id := range pending {
		s.queue <- id
	}
	go s.work(ctx)
	return nil
}

// claimWait is how often a worker without the model asks again.
var claimWait = 30 * time.Second

func (s *Server) work(ctx context.Context) {
	for s.Claim != nil {
		ok, err := s.Claim(ctx)
		if ok {
			break
		}
		s.Log.Warn("model not claimed; jobs wait", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(claimWait):
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.queue:
			s.runJob(ctx, id)
		}
	}
}

func (s *Server) runJob(ctx context.Context, id string) {
	j, days, err := s.Store.Job(ctx, id)
	if err != nil {
		s.Log.Error("job lost", "job", id, "err", err)
		return
	}
	done := map[int]bool{}
	for _, d := range days {
		if d.Accepted {
			done[d.Day] = true
		}
	}
	_ = s.Store.SetJob(ctx, id, "running", j.Spent, "")
	s.Log.Info("job started", "job", id, "week", j.Week, "days", j.Days, "backtest", j.Backtest)
	spent, err := s.Planner.Run(ctx, j, done)
	status, msg := "done", ""
	if err != nil {
		status, msg = "failed", err.Error()
	}
	if serr := s.Store.SetJob(context.WithoutCancel(ctx), id, status, j.Spent+spent, msg); serr != nil {
		s.Log.Error("job status not saved", "job", id, "err", serr)
	}
	s.Log.Info("job finished", "job", id, "status", status, "tokens", spent, "err", msg)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	doc, err := s.Store.Catalog(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeRaw(w, http.StatusOK, doc)
}

func (s *Server) weeks(w http.ResponseWriter, r *http.Request) {
	idx, err := s.Store.WeekIndex(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"weeks": idx})
}

func (s *Server) doc(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		week, ok := weekParam(w, r)
		if !ok {
			return
		}
		doc, source, err := s.Store.WeekDoc(r.Context(), week, kind)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, fmt.Sprintf("week %d has no %s", week, kind))
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		w.Header().Set("X-Source", source)
		writeRaw(w, http.StatusOK, doc)
	}
}

// maxBody is far above a real week's log (~10 KB) and far below anything that
// could hurt.
const maxBody = 1 << 20

// What one logged day may hold. A real day is ~1.6 KB, at most 7 exercises of
// at most 4 sets. A bigger one is a broken client, and every byte of it would
// be read back on every planning turn.
const (
	maxDayBytes   = 64 << 10
	maxDayEntries = 20
	maxEntrySets  = 10
)

// What a profile may hold. The real one is ~10 KB, its longest field 959
// characters, and the whole of it is sent on every turn.
const (
	maxProfile = 32 << 10
	maxField   = 2000
)

func (s *Server) putLog(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "body too large or unreadable")
		return
	}
	var l model.Log
	if err := json.Unmarshal(raw, &l); err != nil {
		writeErr(w, http.StatusBadRequest, "not a log: "+err.Error())
		return
	}
	if l.Week != week {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("the log says week %d and the path says week %d", l.Week, week))
		return
	}
	for _, d := range l.Days {
		if d.DayNumber <= 0 {
			writeErr(w, http.StatusBadRequest, "a day has no dayNumber")
			return
		}
		if msg := dayTooBig(d); msg != "" {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("day %d: %s", d.DayNumber, msg))
			return
		}
	}
	if err := s.Store.PutLog(r.Context(), week, raw); err != nil {
		s.fail(w, err)
		return
	}
	resp := map[string]any{"stored": true, "week": week}
	if s.Ingest != nil {
		c, err := s.Ingest(r.Context())
		if err != nil {
			// The log is stored; the digests are derivable from it and can be
			// rebuilt. Say so rather than failing a request whose data is safe.
			s.Log.Error("ingest after log", "week", week, "err", err)
			resp["ingest"] = "failed: " + err.Error()
		} else {
			// The notes that mention the body, from this week only: the app
			// shows them back so a pain report can become an open issue.
			pains := []string{}
			for _, p := range c.Pains {
				if strings.HasPrefix(p, fmt.Sprintf("week %d ", week)) {
					pains = append(pains, p)
				}
			}
			resp["digests"], resp["painNotes"] = c.Written, pains
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func dayTooBig(d model.LogDay) string {
	if len(d.Exercises) > maxDayEntries {
		return fmt.Sprintf("%d exercises; a day holds at most %d", len(d.Exercises), maxDayEntries)
	}
	for _, e := range d.Exercises {
		if len(e.SetsLogged) > maxEntrySets {
			return fmt.Sprintf("%s has %d sets; an exercise holds at most %d", e.PatternID, len(e.SetsLogged), maxEntrySets)
		}
	}
	if raw, _ := json.Marshal(d); len(raw) > maxDayBytes {
		return fmt.Sprintf("%d bytes; a day holds at most %d", len(raw), maxDayBytes)
	}
	return ""
}

// longField is the path of the first string longer than max, or "".
func longField(v any, path string, max int) string {
	switch x := v.(type) {
	case string:
		if len([]rune(x)) > max {
			return path
		}
	case map[string]any:
		for k, c := range x {
			if p := longField(c, path+"."+k, max); p != "" {
				return p
			}
		}
	case []any:
		for i, c := range x {
			if p := longField(c, fmt.Sprintf("%s[%d]", path, i), max); p != "" {
				return p
			}
		}
	}
	return ""
}

type generateReq struct {
	// Days to plan, in order. Empty is every training day the week's plan does
	// not have yet; the planner resolves that from the schedule.
	Days     []int `json:"days"`
	Backtest bool  `json:"backtest"`
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	var req generateReq
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "body: "+err.Error())
			return
		}
	}
	seen := map[int]bool{}
	for _, d := range req.Days {
		if d < 1 || d > 7 || seen[d] {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("day %d is not a day of a week, or is listed twice", d))
			return
		}
		seen[d] = true
	}
	_, source, err := s.Store.WeekDoc(r.Context(), week, "plan")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if source == "migrated" && !req.Backtest {
		writeErr(w, http.StatusConflict, fmt.Sprintf("week %d is a week that was trained; plan it only as a backtest (\"backtest\": true), which never writes to it", week))
		return
	}
	if req.Days == nil {
		req.Days = []int{}
	}

	s.open.Lock()
	defer s.open.Unlock()
	// One open job per person. Asking again for what is already planning
	// gets that job back; asking for something else waits for it.
	open, ok, err := s.Store.OpenJob(r.Context(), PersonID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ok {
		if open.Week == week && open.Backtest == req.Backtest && slices.Equal(open.Days, req.Days) {
			w.Header().Set("Location", "/v1/jobs/"+open.ID)
			writeJSON(w, http.StatusOK, open)
			return
		}
		w.Header().Set("Location", "/v1/jobs/"+open.ID)
		writeJSON(w, http.StatusConflict, map[string]any{"error": "a job is already planning; wait for it to finish", "job": open})
		return
	}
	now := time.Now().UTC()
	start, reset := today(now)
	spent, err := s.Store.SpentSince(r.Context(), PersonID, start)
	if err != nil {
		s.fail(w, err)
		return
	}
	if left := s.dailyBudget() - spent; left < firstTurn {
		tooMany(w, now, reset, fmt.Sprintf("today's planning budget is used: %d of %d tokens spent", spent, s.dailyBudget()))
		return
	}
	if !req.Backtest {
		for _, d := range req.Days {
			n, err := s.Store.Attempts(r.Context(), PersonID, week, d, start)
			if err != nil {
				s.fail(w, err)
				return
			}
			if n >= Regenerates {
				tooMany(w, now, reset, fmt.Sprintf("week %d day %d was planned %d times today, the most a day allows", week, d, n))
				return
			}
		}
	}
	j := store.Job{ID: newID(), PersonID: PersonID, Week: week, Days: req.Days, Backtest: req.Backtest, Status: "queued", CreatedAt: now, UpdatedAt: now}
	if err := s.Store.CreateJob(r.Context(), j); err != nil {
		s.fail(w, err)
		return
	}
	select {
	case s.queue <- j.ID:
	default:
		_ = s.Store.SetJob(r.Context(), j.ID, "failed", 0, "queue full")
		writeErr(w, http.StatusServiceUnavailable, "too many jobs queued; try again later")
		return
	}
	w.Header().Set("Location", "/v1/jobs/"+j.ID)
	writeJSON(w, http.StatusAccepted, j)
}

// tooMany refuses with 429 and says when the limit resets.
func tooMany(w http.ResponseWriter, now, reset time.Time, why string) {
	w.Header().Set("Retry-After", strconv.Itoa(int(reset.Sub(now).Seconds())+1))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": why, "resetsAt": reset.Format(time.RFC3339)})
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	j, days, err := s.Store.Job(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such job")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if days == nil {
		days = []store.JobDay{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j, "days": days})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	raw, err := s.Store.Person(r.Context(), PersonID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeRaw(w, http.StatusOK, raw)
}

// putProfile replaces the profile. It must read the way the agent reads it --
// an unknown top-level key is refused, not dropped, because a field the agent
// never sees is a constraint that silently stops holding.
func (s *Server) putProfile(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProfile))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a profile is at most %d bytes", maxProfile))
		return
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		writeErr(w, http.StatusBadRequest, "not JSON")
		return
	}
	if p := longField(v, "profile", maxField); p != "" {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("%s is longer than %d characters", p, maxField))
		return
	}
	if _, err := dayctx.Person(raw, 0); err != nil {
		writeErr(w, http.StatusBadRequest, "profile: "+err.Error())
		return
	}
	if _, err := dayctx.ExcludedMovements(raw); err != nil {
		writeErr(w, http.StatusBadRequest, "profile: "+err.Error())
		return
	}
	if s.CheckProfile != nil {
		if err := s.CheckProfile(r.Context(), raw); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, "profile: "+err.Error())
			return
		}
	}
	if err := s.Store.PutPerson(r.Context(), PersonID, raw); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stored": true})
}

// --- plumbing

func (s *Server) authed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Token != "" && strings.HasPrefix(r.URL.Path, "/v1/") {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
				writeErr(w, http.StatusUnauthorized, "missing or wrong bearer token")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) { r.status = code; r.ResponseWriter.WriteHeader(code) }

func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, rec := time.Now(), &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.Log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "ms", time.Since(start).Milliseconds())
	})
}

// fail logs the cause and answers without it: a database error is ours, not
// the caller's, and its text can carry internals.
func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("handler", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

func weekParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	week, err := strconv.Atoi(r.PathValue("week"))
	if err != nil || week < 1 || week > 520 {
		writeErr(w, http.StatusBadRequest, "week must be a number from 1")
		return 0, false
	}
	return week, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		http.Error(w, `{"error":"encoding"}`, http.StatusInternalServerError)
		return
	}
	writeRaw(w, status, raw)
}

func writeRaw(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(raw)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
