package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// DayLog is one day's log as the app sends and reads it.
type DayLog struct {
	Day          int        `json:"day"`
	LoggedAt     string     `json:"loggedAt,omitempty"`
	BodyweightKg *float64   `json:"bodyweightKg,omitempty"`
	Notes        string     `json:"notes,omitempty"`
	Entries      []LogEntry `json:"entries"`
}

// LogEntry is one exercise done. A null slotId is off-plan; insteadOf is the
// slot an off-plan entry replaced.
type LogEntry struct {
	SlotID         *string             `json:"slotId"`
	InsteadOf      string              `json:"insteadOf,omitempty"`
	PatternID      string              `json:"patternId"`
	Implement      string              `json:"implement,omitempty"`
	Sets           []workout.LoggedSet `json:"sets"`
	Outcome        string              `json:"outcome"`
	Difficulty     string              `json:"difficulty,omitempty"`
	Notes          string              `json:"notes,omitempty"`
	PerformedOrder int                 `json:"performedOrder,omitempty"`
}

var (
	outcomes     = map[string]bool{"completed": true, "incomplete": true, "skipped": true}
	difficulties = map[string]bool{"": true, "easy": true, "moderate": true, "hard": true}
)

const (
	maxReps     = 100
	maxWeightKg = 1000
)

// check is what is wrong with a log sent for the given day, in words for the
// app, or "". slots is the day's plan by slot id; known is the library's
// movement ids.
func (l DayLog) check(day int, slots map[string]workout.PlanExercise, known map[string]bool) string {
	if l.Day != day {
		return fmt.Sprintf("day: the body says %d and the path says %d", l.Day, day)
	}
	if len(l.Entries) > maxDayEntries {
		return fmt.Sprintf("entries: %d; a day holds at most %d", len(l.Entries), maxDayEntries)
	}
	seen := map[string]bool{}
	for i, e := range l.Entries {
		at := fmt.Sprintf("entries[%d]", i)
		if !known[e.PatternID] {
			return fmt.Sprintf("%s.patternId: %q is not in the library", at, e.PatternID)
		}
		if !outcomes[e.Outcome] {
			return fmt.Sprintf("%s.outcome: %q; it is completed, incomplete or skipped", at, e.Outcome)
		}
		if !difficulties[e.Difficulty] {
			return fmt.Sprintf("%s.difficulty: %q; it is easy, moderate, hard or absent", at, e.Difficulty)
		}
		if e.Outcome == "skipped" && len(e.Sets) > 0 {
			return fmt.Sprintf("%s: skipped, with sets logged", at)
		}
		if len(e.Sets) > maxEntrySets {
			return fmt.Sprintf("%s.sets: %d; an exercise holds at most %d", at, len(e.Sets), maxEntrySets)
		}
		for j, s := range e.Sets {
			if s.Reps < 0 || s.Reps > maxReps || s.WeightKg != nil && (*s.WeightKg < 0 || *s.WeightKg > maxWeightKg) {
				return fmt.Sprintf("%s.sets[%d]: reps 0-%d and weightKg 0-%d", at, j, maxReps, maxWeightKg)
			}
		}
		if e.PerformedOrder < 0 {
			return fmt.Sprintf("%s.performedOrder: negative", at)
		}
		if e.InsteadOf != "" {
			if e.SlotID != nil {
				return fmt.Sprintf("%s.insteadOf: an entry that fills a slot is not instead of another; slotId must be null", at)
			}
			if _, ok := slots[e.InsteadOf]; !ok {
				return fmt.Sprintf("%s.insteadOf: %q is not a slot of this day's plan", at, e.InsteadOf)
			}
		}
		if e.SlotID == nil {
			continue
		}
		slot, ok := slots[*e.SlotID]
		switch {
		case !ok:
			return fmt.Sprintf("%s.slotId: %q is not a slot of this day's plan", at, *e.SlotID)
		case seen[*e.SlotID]:
			return fmt.Sprintf("%s.slotId: %q is logged twice", at, *e.SlotID)
		case slot.PatternID != e.PatternID:
			return fmt.Sprintf("%s: slot %q is %s; a different movement is an off-plan entry (slotId null)", at, *e.SlotID, slot.PatternID)
		}
		seen[*e.SlotID] = true
	}
	// A slot swapped out was not done; sets logged against it say it was.
	for i, e := range l.Entries {
		if e.SlotID == nil || len(e.Sets) == 0 {
			continue
		}
		for _, o := range l.Entries {
			if o.InsteadOf == *e.SlotID {
				return fmt.Sprintf("entries[%d]: slot %q has sets and was swapped out", i, *e.SlotID)
			}
		}
	}
	return ""
}

// stored is the day as the log document keeps it, which is what ingest reads.
func (l DayLog) stored() workout.LogDay {
	d := workout.LogDay{DayNumber: l.Day, LoggedAt: l.LoggedAt, BodyweightKg: l.BodyweightKg, Notes: l.Notes,
		Exercises: make([]workout.LogExercise, 0, len(l.Entries))}
	for _, e := range l.Entries {
		x := workout.LogExercise{
			PatternID: e.PatternID, InsteadOf: e.InsteadOf, Implement: e.Implement, SetsLogged: e.Sets,
			Outcome: e.Outcome, Difficulty: e.Difficulty, Notes: e.Notes, PerformedOrder: e.PerformedOrder,
			// Derived from the outcome, for readers that go by these two.
			Completed:            e.Outcome == "completed",
			CompletedWithoutSets: e.Outcome == "completed" && len(e.Sets) == 0,
			Unplanned:            e.SlotID == nil,
		}
		if x.SetsLogged == nil {
			x.SetsLogged = []workout.LoggedSet{}
		}
		if e.SlotID != nil {
			x.SlotID = *e.SlotID
		}
		d.Exercises = append(d.Exercises, x)
	}
	return d
}

// dayLogFrom is a stored day as the app reads it. A day stored without slots
// or outcomes gets them here: each entry takes the first free slot of its
// movement, and the outcome is read from the fields it has instead. So does
// an entry whose slot the plan no longer has (a pasted plan replaced the week):
// the stored log keeps the id it was written with, and the entry is read as
// filling its movement's slot, or as off-plan when the plan has none.
func dayLogFrom(d workout.LogDay, plan workout.PlanDay) DayLog {
	out := DayLog{Day: d.DayNumber, LoggedAt: d.LoggedAt, BodyweightKg: d.BodyweightKg, Notes: d.Notes,
		Entries: make([]LogEntry, 0, len(d.Exercises))}
	slots := planSlots(plan)
	taken := map[string]bool{}
	for _, e := range d.Exercises {
		if e.SlotID != "" {
			taken[e.SlotID] = true
		}
	}
	for _, e := range d.Exercises {
		x := LogEntry{PatternID: e.PatternID, InsteadOf: e.InsteadOf, Implement: e.Implement, Sets: e.SetsLogged, Outcome: e.Outcome,
			Difficulty: e.Difficulty, Notes: e.Notes, PerformedOrder: e.PerformedOrder}
		if x.Sets == nil {
			x.Sets = []workout.LoggedSet{}
		}
		if x.Outcome == "" {
			switch {
			case e.Difficulty == "couldn't complete":
				x.Outcome, x.Difficulty = "incomplete", ""
			case len(e.SetsLogged) == 0 && !e.CompletedWithoutSets:
				x.Outcome = "skipped"
			case !e.Completed && len(e.SetsLogged) > 0:
				x.Outcome = "incomplete"
			default:
				x.Outcome = "completed"
			}
		}
		slot := e.SlotID
		if !slots[slot] {
			slot = ""
		}
		if slot == "" && !e.Unplanned {
			for _, pe := range plan.Exercises {
				if pe.SlotID != "" && pe.PatternID == e.PatternID && !taken[pe.SlotID] {
					slot, taken[pe.SlotID] = pe.SlotID, true
					break
				}
			}
		}
		if slot != "" {
			x.SlotID = &slot
		}
		out.Entries = append(out.Entries, x)
	}
	return out
}

// planSlots is the slot ids a day's plan has.
func planSlots(pd workout.PlanDay) map[string]bool {
	out := map[string]bool{}
	for _, e := range pd.Exercises {
		if e.SlotID != "" {
			out[e.SlotID] = true
		}
	}
	return out
}

// planDay is the stored plan for one day, empty when there is none.
func (s *Server) planDay(r *http.Request, week, day int) (workout.PlanDay, error) {
	raw, _, err := s.Store.WeekDoc(r.Context(), week, "plan")
	if errors.Is(err, store.ErrNotFound) {
		return workout.PlanDay{}, nil
	}
	if err != nil {
		return workout.PlanDay{}, err
	}
	var p workout.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return workout.PlanDay{}, fmt.Errorf("week %d plan: %w", week, err)
	}
	for _, d := range p.Days {
		if d.DayNumber == day {
			return d, nil
		}
	}
	return workout.PlanDay{}, nil
}

func (s *Server) dayLog(w http.ResponseWriter, r *http.Request) {
	week, day, ok := weekDayParams(w, r)
	if !ok {
		return
	}
	raw, tag, err := s.Store.DayLog(r.Context(), week, day)
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "not_found", fmt.Sprintf("week %d day %d has no log", week, day))
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	var d workout.LogDay
	if err := json.Unmarshal(raw, &d); err != nil {
		s.fail(w, fmt.Errorf("week %d day %d log: %w", week, day, err))
		return
	}
	pd, err := s.planDay(r, week, day)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, dayLogFrom(d, pd))
}

func (s *Server) putDayLog(w http.ResponseWriter, r *http.Request) {
	week, day, ok := weekDayParams(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDayBytes))
	if err != nil {
		writeCode(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("a day's log is at most %d bytes", maxDayBytes))
		return
	}
	var l DayLog
	dec := json.NewDecoder(bytes.NewReader(body))
	// A field this server does not know would be dropped on the way to the
	// store; refusing it is louder than losing it.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		writeCode(w, http.StatusBadRequest, "invalid", "not a day's log: "+err.Error())
		return
	}
	pd, err := s.planDay(r, week, day)
	if err != nil {
		s.fail(w, err)
		return
	}
	slots := map[string]workout.PlanExercise{}
	for _, e := range pd.Exercises {
		if e.SlotID != "" {
			slots[e.SlotID] = e
		}
	}
	known, err := s.Store.MovementIDs(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if msg := l.check(day, slots, known); msg != "" {
		writeCode(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	raw, err := json.Marshal(l.stored())
	if err != nil {
		s.fail(w, err)
		return
	}
	tag, changed, err := s.Store.PutDayLog(r.Context(), week, day, raw, r.Header.Get("If-Match"))
	switch {
	case errors.Is(err, store.ErrStale):
		writeCode(w, http.StatusPreconditionFailed, "stale", "the day's log changed since it was read; read it again and merge")
		return
	case errors.Is(err, store.ErrNoPrecondition):
		writeCode(w, http.StatusPreconditionRequired, "if_match_required", "the day already has a log; send its ETag in If-Match")
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	w.Header().Set("ETag", tag)
	resp := map[string]any{"stored": true, "week": week, "day": day, "changed": changed}
	if changed && s.Ingest != nil {
		c, err := s.Ingest(r.Context())
		if err != nil {
			// The log is stored; the history is derivable from it and can be
			// rebuilt. Say so rather than failing a request whose data is safe.
			s.Log.Error("ingest after day log", "week", week, "day", day, "err", err)
			resp["ingest"] = "failed: " + err.Error()
		} else {
			// The notes from this day that mention the body, so the app can
			// offer to turn one into an open issue.
			pains := []string{}
			for _, p := range c.Pains {
				if strings.HasPrefix(p, fmt.Sprintf("week %d d%d ", week, day)) {
					pains = append(pains, p)
				}
			}
			resp["digests"], resp["painNotes"] = c.Written, pains
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func weekDayParams(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	week, ok := weekParam(w, r)
	if !ok {
		return 0, 0, false
	}
	day, err := strconv.Atoi(r.PathValue("day"))
	if err != nil || day < 1 || day > 7 {
		writeCode(w, http.StatusBadRequest, "invalid", "day must be a number from 1 to 7")
		return 0, 0, false
	}
	return week, day, true
}

// writeCode is an error with a stable code the app branches on, so it never
// parses the words.
func writeCode(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}
