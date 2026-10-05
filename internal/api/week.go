package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// Week is a week as the app renders it. Its days come from the profile's
// split, not from the plan, so a day not planned yet is a state of the week
// rather than a shorter week.
type Week struct {
	Week  int       `json:"week"`
	Phase string    `json:"phase"`
	Days  []WeekDay `json:"days"`
}

type WeekDay struct {
	Day   int    `json:"day"`
	Type  string `json:"type"`
	Label string `json:"label"`
	// Plan is none, planning (a job is on it), ready or failed.
	Plan string `json:"plan"`
	// Log is none, partial or done.
	Log            string `json:"log"`
	OffPlanAllowed bool   `json:"offPlanAllowed"`
}

// schedule is the part of the profile the week's shape comes from.
type schedule struct {
	Split       []string
	DaysPerWeek int
}

func readSchedule(profile []byte) (schedule, error) {
	var p struct {
		Schedule struct {
			Split       []string `json:"split"`
			DaysPerWeek int      `json:"daysPerWeek"`
		} `json:"schedule"`
	}
	if err := json.Unmarshal(profile, &p); err != nil {
		return schedule{}, fmt.Errorf("profile: %w", err)
	}
	s := schedule{DaysPerWeek: p.Schedule.DaysPerWeek}
	for _, t := range p.Schedule.Split {
		s.Split = append(s.Split, strings.ToLower(t))
	}
	return s, nil
}

// training says whether a day is one the agent plans: within the days per
// week, as the planner counts them, and not a rest day.
func (s schedule) training(day int) bool {
	return day >= 1 && day <= len(s.Split) && day <= s.DaysPerWeek && s.Split[day-1] != "rest"
}

func label(t string) string {
	if t == "" {
		return t
	}
	return strings.ToUpper(t[:1]) + t[1:]
}

// planning is what an open job of this week still has to do.
type planning struct {
	days     []int        // the job's days; empty means every training day without a plan
	finished map[int]bool // days the job has already written, accepted or not
}

// weekView puts a week together from what is stored. plan and log may be nil;
// job is nil when nothing is planning this week. attempts is, per day, whether
// the latest attempt to plan it was accepted.
func weekView(week int, phase string, sch schedule, plan *model.Plan, log *model.Log, job *planning, attempts map[int]bool) Week {
	planned := map[int]model.PlanDay{}
	if plan != nil {
		for _, d := range plan.Days {
			if len(d.Exercises) > 0 {
				planned[d.DayNumber] = d
			}
		}
	}
	logged := map[int]model.LogDay{}
	if log != nil {
		for _, d := range log.Days {
			logged[d.DayNumber] = d
		}
	}
	onJob := map[int]bool{}
	if job != nil {
		for _, d := range job.days {
			onJob[d] = true
		}
	}
	out := Week{Week: week, Phase: phase, Days: []WeekDay{}}
	for i, t := range sch.Split {
		day := i + 1
		wd := WeekDay{Day: day, Type: t, Label: label(t), Plan: "none", Log: "none", OffPlanAllowed: true}
		pd, ready := planned[day]
		accepted, tried := attempts[day]
		switch {
		case job != nil && !job.finished[day] && (onJob[day] || len(job.days) == 0 && sch.training(day) && !ready):
			wd.Plan = "planning"
		case ready:
			wd.Plan = "ready"
		case tried && !accepted:
			wd.Plan = "failed"
		}
		if ld, ok := logged[day]; ok {
			wd.Log = logState(pd, ld)
		}
		out.Days = append(out.Days, wd)
	}
	return out
}

// logState is done when every planned exercise has an answer (sets, a cardio
// block, or an explicit skip), partial when something does short of that, and
// none when nothing does. An entry answers its slot; one logged before slots
// answers its movement.
func logState(pd model.PlanDay, ld model.LogDay) string {
	slots, movements := map[string]bool{}, map[string]bool{}
	for _, e := range ld.Exercises {
		if len(e.SetsLogged) == 0 && !e.CompletedWithoutSets && e.Outcome != "skipped" {
			continue
		}
		if e.SlotID != "" {
			slots[e.SlotID] = true
		} else {
			movements[e.PatternID] = true
		}
	}
	if len(slots)+len(movements) == 0 {
		return "none"
	}
	for _, e := range pd.Exercises {
		if !slots[e.SlotID] && !movements[e.PatternID] {
			return "partial"
		}
	}
	return "done"
}

func (s *Server) week(w http.ResponseWriter, r *http.Request) {
	week, ok := weekParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	profile, err := s.Store.Person(ctx, PersonID)
	if err != nil {
		s.fail(w, err)
		return
	}
	sch, err := readSchedule(profile)
	if err != nil {
		s.fail(w, err)
		return
	}
	phase, err := s.Store.Phase(ctx, week)
	if err != nil {
		s.fail(w, err)
		return
	}
	plan, _, log, err := s.weekDocs(ctx, week)
	if err != nil {
		s.fail(w, err)
		return
	}
	var job *planning
	open, ok, err := s.Store.OpenJob(ctx, PersonID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if ok && open.Week == week && !open.Backtest {
		_, days, err := s.Store.Job(ctx, open.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		job = &planning{days: open.Days, finished: map[int]bool{}}
		for _, d := range days {
			job.finished[d.Day] = true
		}
	}
	attempts, err := s.Store.LastAttempts(ctx, PersonID, week)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, weekView(week, phase, sch, plan, log, job, attempts))
}

// DayPlan is one day of a week's plan, each exercise with its slot id.
type DayPlan struct {
	Day         int                  `json:"day"`
	Label       string               `json:"label"`
	GeneratedAt string               `json:"generatedAt,omitempty"`
	Source      string               `json:"source"`
	Exercises   []model.PlanExercise `json:"exercises"`
}

func (s *Server) dayPlan(w http.ResponseWriter, r *http.Request) {
	week, day, ok := weekDayParams(w, r)
	if !ok {
		return
	}
	raw, source, err := s.Store.WeekDoc(r.Context(), week, "plan")
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if err == nil {
		var p model.Plan
		if err := json.Unmarshal(raw, &p); err != nil {
			s.fail(w, fmt.Errorf("week %d plan: %w", week, err))
			return
		}
		for _, d := range p.Days {
			if d.DayNumber == day && len(d.Exercises) > 0 {
				writeJSON(w, http.StatusOK, DayPlan{Day: day, Label: d.Label, GeneratedAt: p.GeneratedAt, Source: source, Exercises: d.Exercises})
				return
			}
		}
	}
	writeCode(w, http.StatusNotFound, "not_found", fmt.Sprintf("week %d day %d has no plan", week, day))
}

// weekDocs is a week's plan, where it came from, and its log; nil where there
// is none.
func (s *Server) weekDocs(ctx context.Context, week int) (*model.Plan, string, *model.Log, error) {
	var plan *model.Plan
	var log *model.Log
	source := ""
	for _, kind := range []string{"plan", "log"} {
		raw, src, err := s.Store.WeekDoc(ctx, week, kind)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, "", nil, err
		}
		into := any(&plan)
		if kind == "log" {
			into = &log
		} else {
			source = src
		}
		if err := json.Unmarshal(raw, into); err != nil {
			return nil, "", nil, fmt.Errorf("week %d %s: %w", week, kind, err)
		}
	}
	return plan, source, log, nil
}
