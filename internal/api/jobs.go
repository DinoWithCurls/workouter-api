package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// jobReq starts a job. Days empty is every training day the week has neither
// a plan nor logged sets for (a backtest: every training day). Phase is the
// kind of week the person chose as they started it: "build" (normal) or "ease" (lighter).
// It is omitted when empty so the hash of a request without one stays what is
// already stored.
type jobReq struct {
	Kind     string `json:"kind"`
	Week     int    `json:"week"`
	Days     []int  `json:"days"`
	Backtest bool   `json:"backtest"`
	Phase    string `json:"phase,omitempty"`
}

// hash names the request, so a key sent again with a different one is caught.
func (q jobReq) hash() string {
	raw, _ := json.Marshal(q)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

const maxIdempotencyKey = 200

// loggedDays is the days of a log with sets on them, or a cardio block done
// without sets. Such a day is never planned again: its logged entries would
// lose the slots they filled.
func loggedDays(l *workout.Log) map[int]bool {
	out := map[int]bool{}
	if l == nil {
		return out
	}
	for _, d := range l.Days {
		if d.Trained() {
			out[d.DayNumber] = true
		}
	}
	return out
}

func (s *Server) createJob(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeCode(w, http.StatusRequestEntityTooLarge, "too_large", "a job request is at most 4096 bytes")
		return
	}
	var req jobReq
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeCode(w, http.StatusBadRequest, "invalid", "not a job request: "+err.Error())
		return
	}
	if req.Kind != "plan" {
		writeCode(w, http.StatusBadRequest, "invalid", fmt.Sprintf("kind: %q; the only kind is \"plan\"", req.Kind))
		return
	}
	if req.Week < 1 || req.Week > maxWeek {
		writeCode(w, http.StatusBadRequest, "invalid", fmt.Sprintf("week: a number from 1 to %d", maxWeek))
		return
	}
	if req.Phase != "" && req.Phase != "build" && req.Phase != "ease" {
		writeCode(w, http.StatusBadRequest, "invalid", fmt.Sprintf("phase: %q; the phases are \"build\" and \"ease\"", req.Phase))
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) > maxIdempotencyKey || strings.ContainsFunc(key, func(c rune) bool { return c < 0x21 || c > 0x7e }) {
		writeCode(w, http.StatusBadRequest, "invalid", fmt.Sprintf("Idempotency-Key: printable ASCII, at most %d characters", maxIdempotencyKey))
		return
	}

	s.open.Lock()
	defer s.open.Unlock()
	// The same key is the same request, sent again: whatever became of the
	// job, it is the answer. Checked first, because a retry must not be
	// refused by limits the first request already passed.
	if key != "" {
		j, ok, err := s.Store.JobByKey(ctx, PersonID, key)
		if err != nil {
			s.fail(w, err)
			return
		}
		if ok {
			if j.RequestHash != req.hash() {
				writeCode(w, http.StatusUnprocessableEntity, "idempotency_mismatch", "this Idempotency-Key started a different job; use a new key for a new request")
				return
			}
			w.Header().Set("Location", "/v1/jobs/"+j.ID)
			writeJSON(w, http.StatusOK, j)
			return
		}
	}

	days, no, err := s.resolveDays(r, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	if no != nil {
		writeCode(w, no.status, no.code, no.msg)
		return
	}

	// One open job per person. Asking for days an open job is already
	// planning gets that job back; anything else waits for it.
	open, ok, err := s.Store.OpenJob(ctx, PersonID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ok {
		w.Header().Set("Location", "/v1/jobs/"+open.ID)
		if open.Week == req.Week && open.Backtest == req.Backtest && contains(open.Days, days) {
			writeJSON(w, http.StatusOK, open)
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "a job is already planning; wait for it to finish", "code": "job_open", "job": open})
		return
	}

	now := time.Now().UTC()
	start, reset := today(now)
	spent, err := s.Store.SpentSince(ctx, PersonID, start)
	if err != nil {
		s.fail(w, err)
		return
	}
	if left := s.dailyBudget() - spent; left < firstTurn {
		tooMany(w, now, reset, "daily_budget", fmt.Sprintf("Today's planning budget is used up (%d of %d tokens). Planning works again after it resets.", spent, s.dailyBudget()))
		return
	}
	if !req.Backtest {
		for _, d := range days {
			n, err := s.Store.Attempts(ctx, PersonID, req.Week, d, start)
			if err != nil {
				s.fail(w, err)
				return
			}
			if n >= Regenerates {
				tooMany(w, now, reset, "rate_limited", fmt.Sprintf("Day %d of Week %d was planned %d times today, the most a day allows. Try again tomorrow.", d, req.Week, n))
				return
			}
		}
	}

	j := store.Job{ID: newID(), Kind: req.Kind, PersonID: PersonID, Week: req.Week, Days: days, Backtest: req.Backtest, Phase: req.Phase,
		Status: "queued", CreatedAt: now, UpdatedAt: now, IdempotencyKey: key, RequestHash: req.hash()}
	if err := s.Store.CreateJob(ctx, j); err != nil {
		s.fail(w, err)
		return
	}
	select {
	case s.queue <- j.ID:
	default:
		_ = s.Store.SetJob(ctx, j.ID, "failed", 0, "queue full", &store.Reason{Code: "busy", Text: "Too many jobs are waiting. Try again in a few minutes."})
		writeCode(w, http.StatusServiceUnavailable, "busy", "Too many plans are waiting. Try again in a few minutes.")
		return
	}
	w.Header().Set("Location", "/v1/jobs/"+j.ID)
	writeJSON(w, http.StatusAccepted, j)
}

// refusal is a request the app can be told no to, and why.
type refusal struct {
	status    int
	code, msg string
}

// resolveDays is the days a request will plan, or why it cannot. err is a
// failure of the server's own.
func (s *Server) resolveDays(r *http.Request, req jobReq) ([]int, *refusal, error) {
	ctx := r.Context()
	profile, err := s.Store.Person(ctx, PersonID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &refusal{http.StatusConflict, "no_profile", "There is no profile yet. Set one up first."}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sch, err := readSchedule(profile)
	if err != nil {
		return nil, nil, err
	}
	plan, source, log, err := s.weekDocs(ctx, req.Week)
	if err != nil {
		return nil, nil, err
	}
	if store.Fixed(source) && !req.Backtest {
		return nil, &refusal{http.StatusConflict, "real_week", fmt.Sprintf("Week %d came from a pasted plan, so the coach can't plan it again. Add exercises off-plan instead.", req.Week)}, nil
	}
	// A week's kind is chosen when it starts: once a plan is stored it has one.
	if req.Phase != "" && !req.Backtest && plan != nil {
		return nil, &refusal{http.StatusConflict, "week_started", fmt.Sprintf("Week %d has already started, and its kind was chosen then.", req.Week)}, nil
	}

	seen := map[int]bool{}
	for _, d := range req.Days {
		if seen[d] {
			return nil, &refusal{http.StatusBadRequest, "invalid", fmt.Sprintf("days: %d is listed twice", d)}, nil
		}
		seen[d] = true
		if !sch.training(d) {
			return nil, &refusal{http.StatusBadRequest, "invalid", fmt.Sprintf("days: %d is not a training day of the schedule", d)}, nil
		}
	}
	logged := loggedDays(log)
	planned := map[int]bool{}
	if plan != nil {
		for _, d := range plan.Days {
			if len(d.Exercises) > 0 {
				planned[d.DayNumber] = true
			}
		}
	}
	days := slices.Clone(req.Days)
	if len(days) == 0 {
		for d := 1; d <= len(sch.Split); d++ {
			if sch.training(d) && (req.Backtest || !planned[d] && !logged[d]) {
				days = append(days, d)
			}
		}
		if len(days) == 0 {
			return nil, &refusal{http.StatusConflict, "nothing_to_plan", fmt.Sprintf("Every training day of Week %d is already planned or has sets logged.", req.Week)}, nil
		}
	}
	if !req.Backtest {
		var has []string
		for _, d := range days {
			if logged[d] {
				has = append(has, fmt.Sprint(d))
			}
		}
		if len(has) > 0 {
			return nil, &refusal{http.StatusConflict, "day_has_logs", fmt.Sprintf("Day %s of Week %d has sets logged, so it can't be planned again. Add exercises off-plan instead.", strings.Join(has, ", "), req.Week)}, nil
		}
	}
	return days, nil, nil
}

// contains says whether every day of want is in have.
func contains(have, want []int) bool {
	for _, d := range want {
		if !slices.Contains(have, d) {
			return false
		}
	}
	return true
}
