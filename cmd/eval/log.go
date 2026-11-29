package main

import (
	"context"
	"strings"

	"workouter-api/internal/eval"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// loggedLoads is what the person did in a week, per movement, from the week's
// digests: the last exposure of each movement trained. Empty when the week has
// no log in the store, whether it was not trained or not ingested.
func loggedLoads(ctx context.Context, db *store.DB, week int) (map[string]eval.LoggedLoad, error) {
	rows, err := db.History(ctx, 1, week)
	if err != nil {
		return nil, err
	}
	out := map[string]eval.LoggedLoad{}
	for id, rs := range rows {
		for _, r := range rs {
			// Only the movement's latest week is read, and that may be an earlier one.
			if l, ok := loggedLoadFrom(r); ok && r.Week == week {
				out[id] = l
			}
		}
	}
	return out, nil
}

// loggedLoadFrom reads a digest row as what the person did. ok is false where the row
// cannot be graded: no load carried, or no range prescribed to reach the
// bottom of.
func loggedLoadFrom(d store.Digest) (eval.LoggedLoad, bool) {
	if d.CarriedLoadKg == nil || d.PrescribedReps == nil || len(d.Reps) == 0 {
		return eval.LoggedLoad{}, false
	}
	bottom, ok := validate.RepBottom(*d.PrescribedReps)
	if !ok {
		return eval.LoggedLoad{}, false
	}
	l := eval.LoggedLoad{Kg: *d.CarriedLoadKg, Clean: !d.PainFlag && !d.Incomplete}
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
