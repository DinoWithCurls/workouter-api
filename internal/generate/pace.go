package generate

import (
	"context"
	"time"
)

// Pace spaces requests so each starts at least gap after the one before. Each
// request asks for everything the TPM gate leaves, so two cannot share a
// minute; 62s is what cmd/generate and cmd/eval use.
func Pace(gap time.Duration) func(context.Context) error {
	var last time.Time
	return func(ctx context.Context) error {
		if !last.IsZero() {
			if wait := gap - time.Since(last); wait > 0 {
				select {
				case <-time.After(wait):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		last = time.Now()
		return nil
	}
}
