package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"workouter-api/internal/store"
)

// How many readings GET returns: the latest, and enough before it for a trend.
const bodyweightShown = 20

func (s *Server) bodyweight(w http.ResponseWriter, r *http.Request) {
	readings, err := s.Store.Bodyweight(r.Context(), PersonID, bodyweightShown)
	if err != nil {
		s.fail(w, err)
		return
	}
	if readings == nil {
		readings = []store.Reading{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"readings": readings})
}

// addBodyweight stores one reading, `{"kg": 90.5, "measuredAt": "<RFC 3339>"}`.
// The phone sets measuredAt when he enters it, so a retry is the same reading.
func (s *Server) addBodyweight(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		writeCode(w, http.StatusRequestEntityTooLarge, "too_large", "a reading is at most 1024 bytes")
		return
	}
	var req struct {
		Kg         *float64   `json:"kg"`
		MeasuredAt *time.Time `json:"measuredAt"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeCode(w, http.StatusBadRequest, "invalid", "not a reading: "+err.Error())
		return
	}
	switch {
	case req.Kg == nil || req.MeasuredAt == nil:
		writeCode(w, http.StatusBadRequest, "invalid", "a reading needs kg and measuredAt")
		return
	case *req.Kg < 20 || *req.Kg > 300:
		writeCode(w, http.StatusBadRequest, "invalid", "kg: from 20 to 300")
		return
	case math.Abs(*req.Kg*10-math.Round(*req.Kg*10)) > 1e-6:
		writeCode(w, http.StatusBadRequest, "invalid", "kg: at most one decimal")
		return
	case req.MeasuredAt.After(time.Now().Add(10 * time.Minute)):
		writeCode(w, http.StatusBadRequest, "invalid", "measuredAt: in the future")
		return
	}
	reading := store.Reading{Kg: math.Round(*req.Kg*10) / 10, MeasuredAt: req.MeasuredAt.UTC()}
	added, latest, err := s.Store.AddBodyweight(r.Context(), PersonID, reading)
	if errors.Is(err, store.ErrReadingTaken) {
		writeCode(w, http.StatusConflict, "reading_taken", fmt.Sprintf("a different weight is already stored at %s", reading.MeasuredAt.Format(time.RFC3339)))
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	status := http.StatusCreated
	if !added {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"stored": true, "changed": added, "latest": latest})
}
