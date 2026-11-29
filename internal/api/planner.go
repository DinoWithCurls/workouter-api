package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"workouter-api/internal/agent"
	"workouter-api/internal/daycontext"
	"workouter-api/internal/groq"
	"workouter-api/internal/store"
	"workouter-api/internal/workout"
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
	// Daily is the person's tokens per UTC day; 0 is DailyBudget. A job spends
	// at most what is left of it.
	Daily int
	Log   func(string)
}

// Run plans the job's days that are not in done, recording each day as it
// ends, and returns the tokens spent.
func (p *AgentPlanner) Run(ctx context.Context, j store.Job, done map[int]bool) (int, error) {
	c, err := daycontext.Source{Rules: p.Rules, DB: p.DB}.Load(ctx, PersonID, j.Week)
	if err != nil {
		return 0, err
	}
	c.SetPhase(j.Phase)
	decided, err := p.decidedDays(ctx, c, j)
	if err != nil {
		return 0, err
	}
	// The handler resolves and checks the days before the job exists.
	days := j.Days
	if len(days) == 0 {
		return 0, fmt.Errorf("job %s names no days", j.ID)
	}
	b, err := p.budget(ctx, j.PersonID)
	if err != nil {
		return 0, err
	}
	// The agent reads a cap of 0 as no cap at all.
	if b.daily && b.cap <= 0 {
		return 0, errDailyBudget{resets: b.resets}
	}
	// A step the store cannot take is lost, not fatal: the job is the plan.
	step := func(day int, text string) {
		if err := p.DB.AddJobStep(context.WithoutCancel(ctx), j.ID, day, text); err != nil && p.Log != nil {
			p.Log(fmt.Sprintf("job %s day %d: step not saved: %v", j.ID, day, err))
		}
	}
	a := &agent.Agent{Week: c, Facts: c.Facts(), LLM: p.LLM, Effort: p.Effort, MaxOut: p.MaxOut, MaxTurns: 6, Cap: b.cap, Log: p.Log, Step: step}
	for _, day := range days {
		if done[day] {
			continue
		}
		// Sets logged while the job waited: the day is trained, and planning it
		// again would take away the slots those sets were logged against.
		if !j.Backtest {
			logged, err := p.loggedDays(ctx, j.Week)
			if err != nil {
				return a.Spent, err
			}
			if logged[day] {
				x := store.JobDay{Day: day, Error: "day has logged sets", Reason: skippedForLogs()}
				step(day, fmt.Sprintf("Skipped: Day %d has logged sets", day))
				if err := p.DB.PutJobDay(context.WithoutCancel(ctx), j.ID, j.Week, x); err != nil {
					return a.Spent, err
				}
				continue
			}
		}
		got, err := a.Plan(ctx, day, decided)
		turns, _ := json.Marshal(got.Turns)
		x := store.JobDay{Day: day, Accepted: got.Accepted, Turns: turns, Tokens: got.Tokens()}
		if err != nil {
			x.Error, x.Reason = err.Error(), reasonFor(err, time.Now())
		}
		if got.Accepted {
			// Rest is what the latest stored plan gave the movement: one legal
			// value, so code fills it.
			for i := range got.Day.Exercises {
				if got.Day.Exercises[i].RestSeconds == 0 {
					got.Day.Exercises[i].RestSeconds = c.Rest(got.Day.Exercises[i].PatternID)
				}
			}
			x.Doc, _ = json.Marshal(got.Day)
			if !j.Backtest {
				if perr := p.DB.PutPlanDay(ctx, j.Week, got.Day, c.Phase()); perr != nil {
					perr = fmt.Errorf("%w: %v", errNotStored, perr)
					x.Error, x.Reason, x.Accepted = perr.Error(), reasonFor(perr, time.Now()), false
				}
			}
		}
		if !x.Accepted && x.Reason != nil {
			step(day, "Stopped: "+x.Reason.Text)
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
		// Past either limit every later day would stop the same way: stop the
		// job, and say which limit and when it lifts.
		var lim *groq.LimitError
		switch {
		case errors.Is(err, agent.ErrCap) && b.daily:
			return a.Spent, errDailyBudget{resets: b.resets}
		case errors.Is(err, agent.ErrCap):
			return a.Spent, err
		case errors.As(err, &lim):
			return a.Spent, lim
		}
	}
	return a.Spent, nil
}

// decidedDays is what the job's days are planned against: the days of the
// week already planned or trained. A backtest decides against nothing.
func (p *AgentPlanner) decidedDays(ctx context.Context, c *daycontext.Week, j store.Job) ([]workout.PlanDay, error) {
	// The days already in the week's plan are decided; the job's days are not.
	var planDays []workout.PlanDay
	if raw, source, err := p.DB.WeekDoc(ctx, j.Week, "plan"); err == nil && (!store.Fixed(source) || j.Backtest) {
		var plan workout.Plan
		if err := json.Unmarshal(raw, &plan); err != nil {
			return nil, fmt.Errorf("week %d plan: %w", j.Week, err)
		}
		mine := map[int]bool{}
		for _, d := range j.Days {
			mine[d] = true
		}
		for _, d := range plan.Days {
			// A backtest decides against nothing but itself: the real week's
			// days would give the answer away.
			if !mine[d.DayNumber] && !j.Backtest {
				planDays = append(planDays, d)
			}
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	var decided []workout.PlanDay
	if !j.Backtest {
		log, err := p.weekLog(ctx, j.Week)
		if err != nil {
			return nil, err
		}
		decided = c.WeekSoFar(planDays, log)
	}
	return decided, nil
}

// jobBudget is the most one job may spend: its own cap, or what is left of
// the person's day when that is less. daily says the day's budget is the
// limit, so running out stops the job until resets.
type jobBudget struct {
	cap    int
	daily  bool
	resets time.Time
}

func (p *AgentPlanner) budget(ctx context.Context, personID string) (jobBudget, error) {
	daily := p.Daily
	if daily <= 0 {
		daily = DailyBudget
	}
	start, reset := today(time.Now())
	spentToday, err := p.DB.SpentSince(ctx, personID, start)
	if err != nil {
		return jobBudget{}, err
	}
	jobCap, budgetCap := p.Cap, false
	if left := daily - spentToday; jobCap <= 0 || left < jobCap {
		jobCap, budgetCap = left, true
	}
	return jobBudget{cap: jobCap, daily: budgetCap, resets: reset}, nil
}

// loggedDays is the trained days of a week's stored log.
func (p *AgentPlanner) loggedDays(ctx context.Context, week int) (map[int]bool, error) {
	l, err := p.weekLog(ctx, week)
	if err != nil {
		return nil, err
	}
	return loggedDays(l), nil
}

// weekLog is a week's stored log, nil when there is none.
func (p *AgentPlanner) weekLog(ctx context.Context, week int) (*workout.Log, error) {
	raw, _, err := p.DB.WeekDoc(ctx, week, "log")
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l workout.Log
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("week %d log: %w", week, err)
	}
	return &l, nil
}
