package seed

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/model"
)

// reportDrift compares what the files say against what the store already holds,
// for the two append-only tables, and fails if they disagree.
//
// A new row is not drift -- that is the additive case these tables are built
// for, and the inserts handle it. Drift is a row that exists and differs.
func reportDrift(ctx context.Context, conn *pgx.Conn, lib model.Library, gym model.GymProfile) error {
	var diffs []string

	rows, err := conn.Query(ctx, `SELECT id, label, basis, rungs, beyond_step, inverted FROM implements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	stored := map[string]model.Implement{}
	for rows.Next() {
		var id string
		var im model.Implement
		var beyond *float64
		if err := rows.Scan(&id, &im.Label, &im.Basis, &im.Rungs, &beyond, &im.Inverted); err != nil {
			rows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		if beyond != nil {
			im.BeyondStep = *beyond
		}
		stored[id] = im
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, id := range sortedKeys(gym.Implements) {
		was, ok := stored[id]
		if !ok {
			continue
		}
		f := gym.Implements[id]
		if !sameFloats(was.Rungs, f.Rungs) {
			diffs = append(diffs, fmt.Sprintf("implement %s: rungs stored %v, file %v", id, was.Rungs, f.Rungs))
		}
		if was.BeyondStep != f.BeyondStep {
			diffs = append(diffs, fmt.Sprintf("implement %s: beyondStep stored %v, file %v", id, was.BeyondStep, f.BeyondStep))
		}
		if was.Inverted != f.Inverted {
			diffs = append(diffs, fmt.Sprintf("implement %s: inverted stored %v, file %v", id, was.Inverted, f.Inverted))
		}
	}

	mrows, err := conn.Query(ctx, `SELECT id, muscle, name, implements FROM movements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	type mrow struct {
		muscle, name string
		implements   []string
	}
	storedM := map[string]mrow{}
	for mrows.Next() {
		var id string
		var m mrow
		if err := mrows.Scan(&id, &m.muscle, &m.name, &m.implements); err != nil {
			mrows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		storedM[id] = m
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, p := range lib.Patterns {
		was, ok := storedM[p.ID]
		if !ok {
			continue
		}
		if was.muscle != p.Muscle {
			diffs = append(diffs, fmt.Sprintf("movement %s: muscle stored %q, file %q", p.ID, was.muscle, p.Muscle))
		}
		if was.name != p.Name {
			diffs = append(diffs, fmt.Sprintf("movement %s: name stored %q, file %q", p.ID, was.name, p.Name))
		}
		if !sameStrings(was.implements, gym.Movements[p.ID]) {
			diffs = append(diffs, fmt.Sprintf("movement %s: implements stored %v, file %v",
				p.ID, was.implements, gym.Movements[p.ID]))
		}
	}

	if len(diffs) == 0 {
		return nil
	}
	sort.Strings(diffs)
	return fmt.Errorf("the files and the store disagree on %d field(s), and these tables are\nappend-only so a re-seed cannot reconcile them:\n\n  %s\n\nWrite a migration, or start clean:\n  docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed",
		len(diffs), strings.Join(diffs, "\n  "))
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
