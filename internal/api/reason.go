package api

import (
	"context"
	"errors"
	"net"
	"time"

	"workouter-api/internal/agent"
	"workouter-api/internal/groq"
	"workouter-api/internal/store"
)

// errDailyBudget stops a job at the person's daily token budget; retryAt is
// when the budget resets.
type errDailyBudget struct{ resets time.Time }

func (e errDailyBudget) Error() string {
	return "today's planning budget is used; it resets at " + e.resets.Format(time.RFC3339)
}

// errNotStored is a day that passed the checks and could not be saved.
var errNotStored = errors.New("accepted but not stored")

// reasonFor turns what stopped a job or a day into words for the app. now is
// when it stopped, for limits that say how long they last. nil is no failure.
func reasonFor(err error, now time.Time) *store.Reason {
	if err == nil {
		return nil
	}
	var budget errDailyBudget
	var limit *groq.LimitError
	var api *groq.APIError
	var netErr net.Error
	switch {
	case errors.As(err, &budget):
		return &store.Reason{Code: "daily_budget", RetryAt: &budget.resets,
			Text: "Today's planning budget is used up. Planning works again after it resets."}
	case errors.As(err, &limit):
		at := now.Add(limit.Wait).UTC()
		return &store.Reason{Code: "model_limit", RetryAt: &at,
			Text: "The model's usage limit is reached. Planning works again after it resets."}
	case errors.Is(err, agent.ErrCap):
		return &store.Reason{Code: "token_cap",
			Text: "This day used its whole token allowance before a plan passed the checks. Nothing was saved."}
	case errors.Is(err, agent.ErrNotConverged):
		return &store.Reason{Code: "checks",
			Text: "The plans it wrote kept failing the checks, so nothing was saved. Planning again may work."}
	case errors.Is(err, agent.ErrNoCandidates):
		return &store.Reason{Code: "no_movements",
			Text: "No movement fits this day: every one it could use is excluded or blocked by an open issue."}
	case errors.Is(err, errNotStored):
		return &store.Reason{Code: "not_stored",
			Text: "A plan passed the checks but could not be saved. Planning again should work."}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &store.Reason{Code: "stopped",
			Text: "The server stopped while planning. The job carries on when it starts again."}
	case errors.As(err, &api), errors.As(err, &netErr):
		return &store.Reason{Code: "model_error",
			Text: "The model could not be reached or answered with an error. Planning again may work."}
	default:
		return &store.Reason{Code: "internal",
			Text: "Something went wrong on the server while planning."}
	}
}

// skippedForLogs is the reason for a day a job left alone because sets were
// logged on it after the job was started.
func skippedForLogs() *store.Reason {
	return &store.Reason{Code: store.SkippedForLogs,
		Text: "Sets were logged on this day before it was planned, so it was left as it is. Add exercises off-plan instead."}
}
