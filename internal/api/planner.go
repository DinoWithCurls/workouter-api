package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"workouter-api/internal/agent"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
)

// AgentPlanner is the Planner that runs the agent against the store.
type AgentPlanner struct {
	DB     *store.DB
	Rules  []byte
	LLM    agent.Completer
	Effort string
	MaxOut int
	// Cap is the most one job may spend. A week is six days at ~5.5k clean.
	Cap int
	Log func(string)
}

func (p *AgentPlanner) Run(ctx context.Context, j store.Job, done map[int]bool) (int, error) {
	c, err := prompt.Source{Rules: p.Rules, DB: p.DB}.Load(ctx, PersonID, j.Week)
	if err != nil {
		return 0, err
	}
	// The days already in the week's plan are decided; the job's days are not.
	var decided []model.PlanDay
	have := map[int]bool{}
	if raw, source, err := p.DB.WeekDoc(ctx, j.Week, "plan"); err == nil && (source != "migrated" || j.Backtest) {
		var plan model.Plan
		if err := json.Unmarshal(raw, &plan); err != nil {
			return 0, fmt.Errorf("week %d plan: %w", j.Week, err)
		}
		mine := map[int]bool{}
		for _, d := range j.Days {
			mine[d] = true
		}
		for _, d := range plan.Days {
			have[d.DayNumber] = true
			// A backtest decides against nothing but itself: the real week's
			// days would give the answer away.
			if !mine[d.DayNumber] && !j.Backtest {
				decided = append(decided, d)
			}
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	days := j.Days
	if len(days) == 0 {
		for _, d := range c.Days() {
			if !have[d] || j.Backtest {
				days = append(days, d)
			}
		}
	}
	a := &agent.Agent{Week: c, Facts: c.Facts(), LLM: p.LLM, Effort: p.Effort, MaxOut: p.MaxOut, MaxTurns: 6, Cap: p.Cap, Log: p.Log}
	for _, day := range days {
		if done[day] {
			continue
		}
		got, err := a.Plan(ctx, day, decided)
		turns, _ := json.Marshal(got.Turns)
		x := store.JobDay{Day: day, Accepted: got.Accepted, Turns: turns, Tokens: got.Tokens()}
		if err != nil {
			x.Error = err.Error()
		}
		if got.Accepted {
			// Rest is what his latest stored plan gave the movement: one legal
			// value, so code fills it.
			for i := range got.Day.Exercises {
				if got.Day.Exercises[i].RestSeconds == 0 {
					got.Day.Exercises[i].RestSeconds = c.Rest(got.Day.Exercises[i].PatternID)
				}
			}
			x.Doc, _ = json.Marshal(got.Day)
			if !j.Backtest {
				if perr := p.DB.PutPlanDay(ctx, j.Week, got.Day, c.Phase()); perr != nil {
					x.Error, x.Accepted = "accepted but not stored: "+perr.Error(), false
				}
			}
		}
		if rerr := p.DB.PutJobDay(context.WithoutCancel(ctx), j.ID, j.Week, x); rerr != nil {
			return a.Spent, rerr
		}
		if x.Accepted {
			decided = append(decided, got.Day)
		}
		if ctx.Err() != nil {
			return a.Spent, ctx.Err()
		}
		if errors.Is(err, agent.ErrCap) {
			return a.Spent, err
		}
	}
	return a.Spent, nil
}
