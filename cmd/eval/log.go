package main

import (
	"context"
	"strings"

	"workouter-api/internal/eval"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// lifted is what he did in a week, per movement, from the week's digests: the
// last exposure of each movement trained. Empty when the week has no log in the
// store, whether it was not trained or not ingested.
func lifted(ctx context.Context, db *store.DB, week int) (map[string]eval.Lifted, error) {
	rows, err := db.History(ctx, 1, week)
	if err != nil {
		return nil, err
	}
	out := map[string]eval.Lifted{}
	for id, rs := range rows {
		for _, r := range rs {
			// Only the movement's latest week is read, and that may be an earlier one.
			if l, ok := liftedFrom(r); ok && r.Week == week {
				out[id] = l
			}
		}
	}
	return out, nil
}

// liftedFrom reads a digest row as what he did. ok is false where the row
// cannot be graded: no load carried, or no range prescribed to reach the
// bottom of.
func liftedFrom(d store.Digest) (eval.Lifted, bool) {
	if d.CarriedLoadKg == nil || d.PrescribedReps == nil || len(d.Reps) == 0 {
		return eval.Lifted{}, false
	}
	bottom, ok := validate.RepBottom(*d.PrescribedReps)
	if !ok {
		return eval.Lifted{}, false
	}
	l := eval.Lifted{Kg: *d.CarriedLoadKg, Clean: !d.PainFlag && !d.Incomplete}
	if d.Difficulty != nil && strings.EqualFold(*d.Difficulty, "hard") {
		l.Clean = false
	}
	for _, r := range d.Reps {
		if r < bottom {
			l.Clean = false
		}
	}
	if d.Implement != nil {
		l.Implement = *d.Implement
	}
	return l, true
}
