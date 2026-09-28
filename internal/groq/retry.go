package groq

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// Retrying waits out a 429 instead of losing the week to it. Anything else,
// including a 413, is returned: a request the gate refuses on size will be
// refused again.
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
		var api *APIError
		if !errors.As(err, &api) || api.Status != 429 || attempt == 3 {
			return comp, limits, err
		}
		wait := 20 * time.Second
		if s, perr := strconv.ParseFloat(limits.RetryAfter, 64); perr == nil && s > 0 {
			wait = time.Duration(s*float64(time.Second)) + time.Second
		}
		if r.Log != nil {
			r.Log("  429, waiting " + wait.Round(time.Second).String())
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return comp, limits, ctx.Err()
		}
	}
}
