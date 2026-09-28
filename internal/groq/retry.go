package groq

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"
)

// Retrying waits out what is Groq's to recover from -- a 429, a 5xx, a dropped
// connection -- instead of losing the week to it. Any other reply, including a
// 413, is returned: a request the gate refuses on size will be refused again.
// Connections were added on 2026-09-28 when "no route to host" ended an eval
// run's last pair, and 5xx the same evening when "over capacity" (503) ended
// another. A 5xx waits twice as long each time, as Groq's own error asks.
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
		case api.Status == 429:
			why = "429"
			if s, perr := strconv.ParseFloat(limits.RetryAfter, 64); perr == nil && s > 0 {
				wait = time.Duration(s*float64(time.Second)) + time.Second
			}
		case api.Status >= 500:
			why = strconv.Itoa(api.Status)
			wait = retryWait << attempt
		default:
			return comp, limits, err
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
