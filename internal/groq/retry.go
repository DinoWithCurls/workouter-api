package groq

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"
)

// Retrying waits out a 429, and a connection that dropped, instead of losing the
// week to it. Any other reply from Groq, including a 413, is returned: a request
// the gate refuses on size will be refused again. The connection case was added
// on 2026-09-28, when "no route to host" ended an eval run's last pair.
// retryWait is the pause before a retry when Groq names none. A var so a test
// need not sleep.
var retryWait = 20 * time.Second

type Retrying struct {
	C *Client
	// Log receives a line per wait. nil is silent.
	Log func(string)
}

func (r Retrying) Complete(ctx context.Context, chat Chat) (Completion, RateLimits, error) {
	for attempt := 0; ; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, 180*time.Second)
		comp, limits, err := r.C.Complete(cctx, chat)
		cancel()
		if err == nil || attempt == 3 || ctx.Err() != nil {
			return comp, limits, err
		}
		var api *APIError
		var netErr net.Error
		wait, why := retryWait, "connection failed"
		switch {
		case errors.As(err, &netErr):
		case !errors.As(err, &api):
			return comp, limits, err
		default:
			if api.Status != 429 {
				return comp, limits, err
			}
			why = "429"
			if s, perr := strconv.ParseFloat(limits.RetryAfter, 64); perr == nil && s > 0 {
				wait = time.Duration(s*float64(time.Second)) + time.Second
			}
		}
		if r.Log != nil {
			r.Log("  " + why + ", waiting " + wait.Round(time.Second).String() + ": " + err.Error())
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return comp, limits, ctx.Err()
		}
	}
}
