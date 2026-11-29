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
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"workouter-api/internal/daycontext"
	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// PersonID is the only person: the store has no users table.
const PersonID = "default"

// Store is what the handlers read and write. *store.DB is one.
type Store interface {
	Ping(ctx context.Context) error
	Catalog(ctx context.Context) (json.RawMessage, error)
	WeekIndex(ctx context.Context) ([]store.WeekInfo, error)
	WeekDoc(ctx context.Context, week int, kind string) (json.RawMessage, string, error)
	Person(ctx context.Context, id string) ([]byte, error)
	PutPerson(ctx context.Context, id string, raw []byte) error
	PutPastedPlan(ctx context.Context, week int, doc []byte) error
	CreateJob(ctx context.Context, j store.Job) error
	SetJob(ctx context.Context, id, status string, spent int, errText string, reason *store.Reason) error
	Job(ctx context.Context, id string) (store.Job, []store.JobDay, error)
	JobSteps(ctx context.Context, jobID string) ([]store.JobStep, error)
	PendingJobs(ctx context.Context) ([]string, error)
	OpenJob(ctx context.Context, personID string) (store.Job, bool, error)
	JobByKey(ctx context.Context, personID, key string) (store.Job, bool, error)
	SpentSince(ctx context.Context, personID string, since time.Time) (int, error)
	Attempts(ctx context.Context, personID string, week, day int, since time.Time) (int, error)
	Phase(ctx context.Context, week int) (string, error)
	LastAttempts(ctx context.Context, personID string, week int) (map[int]bool, error)
	MovementIDs(ctx context.Context) (map[string]bool, error)
	MovementNames(ctx context.Context) (map[string]string, error)
	DayLog(ctx context.Context, week, day int) (json.RawMessage, string, error)
	PutDayLog(ctx context.Context, week, day int, raw []byte, ifMatch string) (string, bool, error)
	TokenByHash(ctx context.Context, hash []byte) (store.DeviceToken, bool, error)
	TokenCounts(ctx context.Context) (store.TokenCounts, error)
	EnrolDevice(ctx context.Context, hash []byte) (t store.DeviceToken, created bool, err error)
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

// Server is the HTTP API. Handler serves it; Start also resumes the jobs a
// restart left unfinished.
type Server struct {
	Store   Store
	Planner Planner
	// Ingest rebuilds the digests after a log arrives.
	Ingest func(ctx context.Context) (ingest.Counts, error)
	Log    *slog.Logger
	// TrustForwarded takes the client address from the last hop of
	// X-Forwarded-For instead of the connection: for a proxy on this machine.
	TrustForwarded bool
	// AppKey, when set, closes /v1 from the start and lets the first device
	// that sends "<AppKey>:<device id>" as its bearer enrol itself.
	AppKey string
	// Now is the clock the limiters read; time.Now when nil.
	Now func() time.Time
	// CheckProfile, when set, refuses a profile that would make a day's first
	// request too big to send: the profile goes whole into every turn.
	CheckProfile func(ctx context.Context, raw []byte) error
	// CheckPlan, when set, judges a pasted plan against the week's facts. Its
	// findings are returned with the plan, never a reason to refuse it.
	CheckPlan func(ctx context.Context, week int, p workout.Plan) ([]validate.Finding, error)
	// Claim, when set, must return true before the worker runs a job: this
	// process owns model calls (store.ClaimModel). Until it does, jobs queue.
	Claim func(ctx context.Context) (bool, error)
	// DailyBudget is a person's tokens per UTC day; 0 is the package default.
	DailyBudget int
	// Movements lists what a day offers for off-plan work.
	Movements Movements

	queue chan string
	// requests and jobs limit a token; badAuth limits an address.
	requests, jobs, badAuth *limiters
	// mux names the route of a request that was refused before it got there.
	mux *http.ServeMux
	// open serialises the check for an open job and the job's creation.
	open sync.Mutex
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) dailyBudget() int {
	if s.DailyBudget > 0 {
		return s.DailyBudget
	}
	return DailyBudget
}

// today is the start of the UTC day budgets count from, and the moment they
// reset.
func today(now time.Time) (start, reset time.Time) {
	start = now.UTC().Truncate(24 * time.Hour)
	return start, start.Add(24 * time.Hour)
}

// Handler is every route, with logging and auth around it.
func (s *Server) Handler() http.Handler {
	s.requests = newLimiters(RequestsPerSecond, RequestBurst)
	s.jobs = newLimiters(rate.Every(time.Hour/JobsPerHour), JobsBurst)
	s.badAuth = newLimiters(rate.Every(time.Minute/BadAuthPerMinute), BadAuthBurst)
	s.mux = http.NewServeMux()
	mux := s.mux
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/library", s.library)
	mux.HandleFunc("GET /v1/weeks", s.weeks)
	mux.HandleFunc("GET /v1/weeks/{week}", s.week)
	mux.HandleFunc("PUT /v1/weeks/{week}/plan", s.putPlan)
	mux.HandleFunc("GET /v1/weeks/{week}/days/{day}/plan", s.dayPlan)
	mux.HandleFunc("GET /v1/weeks/{week}/days/{day}/log", s.dayLog)
	mux.HandleFunc("PUT /v1/weeks/{week}/days/{day}/log", s.putDayLog)
	mux.HandleFunc("GET /v1/weeks/{week}/days/{day}/movements", s.dayMovements)
	mux.HandleFunc("POST /v1/jobs", s.jobsLimited(s.createJob))
	mux.HandleFunc("GET /v1/jobs/{id}", s.job)
	mux.HandleFunc("GET /v1/profile", s.profile)
	mux.HandleFunc("PUT /v1/profile", s.putProfile)
	mux.HandleFunc("GET /v1/profile/view", s.profileView)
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
	_ = s.Store.SetJob(ctx, id, "running", j.Spent, "", nil)
	s.Log.Info("job started", "job", id, "week", j.Week, "days", j.Days, "backtest", j.Backtest)
	spent, err := s.Planner.Run(ctx, j, done)
	status, msg, reason := "done", "", (*store.Reason)(nil)
	switch {
	case ctx.Err() != nil:
		// The server is stopping, not the job failing: it stays running, so
		// the next start picks it up and skips the days it finished.
		status = "running"
	case err != nil:
		status, msg, reason = "failed", err.Error(), reasonFor(err, time.Now())
	}
	if serr := s.Store.SetJob(context.WithoutCancel(ctx), id, status, j.Spent+spent, msg, reason); serr != nil {
		s.Log.Error("job status not saved", "job", id, "err", serr)
	}
	s.Log.Info("job finished", "job", id, "status", status, "tokens", spent, "err", msg)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Ping(r.Context()); err != nil {
		s.Log.Error("health", "err", err)
		writeErr(w, http.StatusServiceUnavailable, "unavailable")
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

// tooMany refuses with 429 and says when the limit resets.
func tooMany(w http.ResponseWriter, now, reset time.Time, code, why string) {
	w.Header().Set("Retry-After", strconv.Itoa(int(reset.Sub(now).Seconds())+1))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": why, "code": code, "resetsAt": reset.Format(time.RFC3339)})
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	j, days, err := s.Store.Job(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "not_found", "no such job")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	steps, err := s.Store.JobSteps(r.Context(), j.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if days == nil {
		days = []store.JobDay{}
	}
	if steps == nil {
		steps = []store.JobStep{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": j, "days": days, "steps": steps})
}

// profileOf is the stored profile. With none stored (a first run) it answers
// with status and the code no_profile, so the app can send the person to set
// one up instead of showing an error.
func (s *Server) profileOf(w http.ResponseWriter, r *http.Request, status int) ([]byte, bool) {
	raw, err := s.Store.Person(r.Context(), PersonID)
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, status, "no_profile", "There is no profile yet. Set one up first.")
		return nil, false
	}
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	return raw, true
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.profileOf(w, r, http.StatusNotFound)
	if !ok {
		return
	}
	writeRaw(w, http.StatusOK, raw)
}

// profileView is the profile as the app shows it: the same document with the
// movement ids in its prose turned into names, and the names it used.
func (s *Server) profileView(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.profileOf(w, r, http.StatusNotFound)
	if !ok {
		return
	}
	all, err := s.Store.MovementNames(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		s.fail(w, err)
		return
	}
	view, names := nameMovements(doc, all)
	writeJSON(w, http.StatusOK, map[string]any{"profile": view, "names": names})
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
	if err := daycontext.CheckProfile(raw); err != nil {
		writeErr(w, http.StatusBadRequest, "profile: "+err.Error())
		return
	}
	if _, err := daycontext.ExcludedMovements(raw); err != nil {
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

// authed lets a /v1 request through when its bearer token is one that has not
// been revoked, looked up by hash on every request so that a revoke is felt at
// once. Until the first token is ever minted /v1 is open: local development.
// After that it is never open again, however many tokens are revoked. With an
// app key set it is never open at all: a bearer of the form key:deviceID is
// enrolled when no token is live and that device was never revoked, so the
// phone's build is its credential and a revoked phone stays out until
// cmd/token -restore. An
// address that keeps failing is slowed down, but a right token is always
// looked up first: behind a proxy every caller can share one address, and a
// caller guessing tokens must not lock the phone out.
func (s *Server) authed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		info, now := infoOf(r), s.now()
		if bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && bearer != "" {
			t, found, err := s.Store.TokenByHash(r.Context(), store.HashToken(bearer))
			if err == nil && !found {
				t, found, err = s.enrol(r.Context(), bearer)
			}
			if err != nil {
				s.fail(w, err)
				return
			}
			if found {
				info.tokenID, info.tokenName = t.ID, t.Name
				if ok, wait := s.requests.allow(t.ID, now); !ok {
					refuse(w, wait, "too many requests from this device; slow down")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
		}
		counts, err := s.Store.TokenCounts(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		if counts.Ever == 0 && s.AppKey == "" {
			next.ServeHTTP(w, r)
			return
		}
		if ok, wait := s.badAuth.allow(info.ip, now); !ok {
			refuse(w, wait, "too many requests with a wrong token from this address; wait and try again")
			return
		}
		writeErr(w, http.StatusUnauthorized, "missing or wrong bearer token")
	})
}

// enrol makes the bearer a live token when it is the app key, a colon and a
// device ID, no other device holds a token and this one was never revoked.
// found is false for anything else, a second device or a revoked phone: the
// caller answers 401.
func (s *Server) enrol(ctx context.Context, bearer string) (t store.DeviceToken, found bool, err error) {
	// The key has no colon; the device ID is what follows the last one.
	i := strings.LastIndex(bearer, ":")
	if s.AppKey == "" || i < 0 || i == len(bearer)-1 || subtle.ConstantTimeCompare([]byte(bearer[:i]), []byte(s.AppKey)) != 1 {
		return store.DeviceToken{}, false, nil
	}
	t, created, err := s.Store.EnrolDevice(ctx, store.HashToken(bearer))
	if errors.Is(err, store.ErrDeviceOwned) || errors.Is(err, store.ErrDeviceRevoked) {
		return store.DeviceToken{}, false, nil
	}
	if err != nil {
		return store.DeviceToken{}, false, err
	}
	// The token's id and name, never the device ID: the server keeps only a hash
	// of it, and a log line would be a plaintext copy.
	if created {
		s.Log.Warn(fmt.Sprintf("enrolled device %s %s", t.ID, t.Name))
	}
	return t, true, nil
}

// jobsLimited holds a token to a few new jobs an hour: each can spend the
// model's day. A request with no token (open, local) is not held.
func (s *Server) jobsLimited(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := infoOf(r).tokenID; id != "" {
			if ok, wait := s.jobs.allow(id, s.now()); !ok {
				refuse(w, wait, "too many planning requests from this device; try again later")
				return
			}
		}
		next(w, r)
	}
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(code int) { r.status = code; r.ResponseWriter.WriteHeader(code) }

// logged writes one line per request: what was asked (the matched route, not
// the path with its ids), how it went, and who asked. Never a header or a body.
func (s *Server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, rec := time.Now(), &recorder{ResponseWriter: w, status: http.StatusOK}
		info := &reqInfo{ip: clientIP(r, s.TrustForwarded)}
		r = withInfo(r, info)
		next.ServeHTTP(rec, r)
		route := r.Pattern
		if route == "" {
			_, route = s.mux.Handler(r)
		}
		if _, after, ok := strings.Cut(route, " "); ok {
			route = after
		}
		s.Log.Info("request", "method", r.Method, "route", route, "status", rec.status,
			"ms", time.Since(start).Milliseconds(), "token", info.tokenName, "ip", info.ip)
	})
}

// fail logs the cause and answers without it: a database error is ours, not
// the caller's, and its text can carry internals.
func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("handler", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal error")
}

// maxWeek is ten years of weeks: far past any real one, and a bound on what a
// path or a body can name.
const maxWeek = 520

func weekParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	week, err := strconv.Atoi(r.PathValue("week"))
	if err != nil || week < 1 || week > maxWeek {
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
