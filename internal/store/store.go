// Package store is the only thing that talks to Postgres.
//
// It reads weeks back into the shapes the rest of the code speaks -- workout.Plan
// and workout.Log -- so nothing downstream knows that the weeks are stored as
// documents.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"workouter-api/internal/workout"
)

// Conn is what the store needs from Postgres: a single *pgx.Conn for the
// commands, a *pgxpool.Pool for the server, which serves requests at once.
type Conn interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// DB is the store over one connection or pool.
type DB struct {
	Conn Conn
}

// New is a store over conn.
func New(conn Conn) *DB { return &DB{Conn: conn} }

// Weeks reads every stored plan and log.
//
// A document that does not unmarshal is an error naming the week, not a
// skipped row: the store is authoritative, and a week that cannot be read is a
// bug in what was written to it.
func (d *DB) Weeks(ctx context.Context) (map[int]workout.Plan, map[int]workout.Log, error) {
	plans := map[int]workout.Plan{}
	logs := map[int]workout.Log{}

	rows, err := d.Conn.Query(ctx, `SELECT week, kind, doc FROM weeks ORDER BY week, kind`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var week int
		var kind string
		var doc []byte
		if err := rows.Scan(&week, &kind, &doc); err != nil {
			return nil, nil, err
		}
		switch kind {
		case "plan":
			var p workout.Plan
			if err := json.Unmarshal(doc, &p); err != nil {
				return nil, nil, fmt.Errorf("week %d plan: %w", week, err)
			}
			plans[week] = p
		case "log":
			var l workout.Log
			if err := json.Unmarshal(doc, &l); err != nil {
				return nil, nil, fmt.Errorf("week %d log: %w", week, err)
			}
			logs[week] = l
		default:
			return nil, nil, fmt.Errorf("week %d has unknown kind %q", week, kind)
		}
	}
	return plans, logs, rows.Err()
}

// MovementIDs is every id in the library. Ingest needs it because the weeks
// are documents and a document has no foreign keys: an id no longer in the
// library can sit inside a stored week and would only fail on the way into
// week_digests, which does have one.
func (d *DB) MovementIDs(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := d.Conn.Query(ctx, `SELECT id FROM movements`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MovementNames is every movement's display name, by id: what the profile
// view puts where the stored text has an id.
func (d *DB) MovementNames(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	rows, err := d.Conn.Query(ctx, `SELECT id, name FROM movements`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// Digest is one movement's week, after distillation.
type Digest struct {
	Week               int
	MovementID         string
	Day                *int
	CarriedLoadKg      *float64
	Reps               []int
	Difficulty         *string
	Note               *string
	PrescribedWeightKg *float64
	PrescribedReps     *string
	Dropped            bool
	PainFlag           bool
	PainSite           *string
	RepSlope           *float64
	Exposures          int
	DigestVersion      int
	// Implement is what CarriedLoadKg was lifted on, as recorded -- the log's,
	// else the plan's. Nil when neither said, or when today's library no longer
	// allows it for the movement.
	Implement *string
	// TopLoadKg is the heaviest load carried in the week on the same implement
	// as the row's exposure. The row shows the week's heaviest exposure, so it
	// is CarriedLoadKg except on an assist stack, where it is the largest number.
	TopLoadKg *float64
	// ImplementOutgrown says the exposure named an implement today's library
	// refuses, so Implement is nil and the load's basis is unknown.
	ImplementOutgrown bool
	// Incomplete says the exposure's log called it "couldn't complete" -- an
	// outcome the difficulty column cannot hold, so it is kept here.
	Incomplete bool
	// OffPlan says the exposure the row carries was work no plan asked for.
	OffPlan bool
	// Later says the exposure the row carries was done later in its session
	// than the exposure before it.
	Later bool
}

// ReplaceDigests makes the digests of weeks up to upTo (0 is every week)
// exactly gs: rows a rebuild no longer derives -- a movement taken out of a
// day's log, a week removed -- are deleted with it, in one transaction, so a
// reader sees the old history or the new one and never a stale mix. The
// table lock queues two rebuilds (two days sent at once) instead of letting
// the later one keep rows only the earlier one wrote; reads are not blocked.
func (d *DB) ReplaceDigests(ctx context.Context, upTo int, gs []Digest) error {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `LOCK TABLE week_digests IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM week_digests WHERE $1 = 0 OR week <= $1`, upTo); err != nil {
		return err
	}
	for _, g := range gs {
		if upTo > 0 && g.Week > upTo {
			return fmt.Errorf("week %d %s: past week %d", g.Week, g.MovementID, upTo)
		}
		if g.DigestVersion == 0 {
			g.DigestVersion = 1
		}
		if g.Exposures == 0 {
			g.Exposures = 1
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO week_digests (
				week, movement_id, day, carried_load_kg, reps, difficulty, note,
				prescribed_weight_kg, prescribed_reps, dropped, pain_flag,
				pain_site, rep_slope, exposures, digest_version, implement,
				top_load_kg, implement_outgrown, incomplete, off_plan, later, computed_at)
			VALUES ($1, $2, $3, $4, $5::int[], $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, now())`,
			g.Week, g.MovementID, g.Day, g.CarriedLoadKg, intArray(g.Reps),
			g.Difficulty, g.Note, g.PrescribedWeightKg, g.PrescribedReps,
			g.Dropped, g.PainFlag, g.PainSite, g.RepSlope, g.Exposures, g.DigestVersion, g.Implement,
			g.TopLoadKg, g.ImplementOutgrown, g.Incomplete, g.OffPlan, g.Later); err != nil {
			return fmt.Errorf("week %d %s: %w", g.Week, g.MovementID, err)
		}
	}
	return tx.Commit(ctx)
}

// CountDigests is the cheap "did that do anything" check.
func (d *DB) CountDigests(ctx context.Context) (int, error) {
	var n int
	err := d.Conn.QueryRow(ctx, `SELECT count(*) FROM week_digests`).Scan(&n)
	return n, err
}

// DeleteDigests clears the distillation without touching what it was derived
// from. Safe by construction: everything in week_digests can be recomputed
// from `weeks`, which is exactly why it is the only derived table.
func (d *DB) DeleteDigests(ctx context.Context) error {
	_, err := d.Conn.Exec(ctx, `DELETE FROM week_digests`)
	return err
}

func intArray(xs []int) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, strconv.Itoa(x))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// The reads below feed internal/daycontext, so the context builder never touches a
// file: two readers of the same facts drift. The one exception is the rules,
// which come from RULES.md.

// Library is every movement, in the projected shape the agent needs.
// `cues`, `spot_it` and `youtube` are stored but are not selected: the model
// cannot act on them, and the app renders them from the library it fetches.
func (d *DB) Library(ctx context.Context) (workout.Library, error) {
	var lib workout.Library
	rows, err := d.Conn.Query(ctx, `SELECT id, muscle, name FROM movements ORDER BY id`)
	if err != nil {
		return lib, err
	}
	defer rows.Close()
	for rows.Next() {
		var p workout.Pattern
		if err := rows.Scan(&p.ID, &p.Muscle, &p.Name); err != nil {
			return lib, err
		}
		lib.Patterns = append(lib.Patterns, p)
	}
	if err := rows.Err(); err != nil {
		return lib, err
	}

	// Load patterns come from their own table and are attached here rather than
	// joined above: the join would repeat a movement's row once per label.
	// Two queries and a map is the clearer shape.
	lp, err := d.loadPatterns(ctx)
	if err != nil {
		return lib, err
	}
	for i := range lib.Patterns {
		lib.Patterns[i].LoadPatterns = lp[lib.Patterns[i].ID]
	}
	return lib, nil
}

// loadPatterns is what each movement asks of a joint, by movement id.
func (d *DB) loadPatterns(ctx context.Context) (map[string][]string, error) {
	rows, err := d.Conn.Query(ctx,
		`SELECT movement_id, pattern FROM movement_load_patterns ORDER BY movement_id, pattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, pattern string
		if err := rows.Scan(&id, &pattern); err != nil {
			return nil, err
		}
		out[id] = append(out[id], pattern)
	}
	return out, rows.Err()
}

// GymProfile reassembles the two halves of the gym: the ladders, and which
// ladder each movement can be loaded on: two tables read as one.
func (d *DB) GymProfile(ctx context.Context) (workout.GymProfile, error) {
	g := workout.GymProfile{Implements: map[string]workout.Implement{}, Movements: map[string][]string{}}

	rows, err := d.Conn.Query(ctx,
		`SELECT id, label, basis, coalesce(note, ''), rungs, beyond_step, inverted
		   FROM implements ORDER BY id`)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var id string
		var im workout.Implement
		var beyond *float64
		if err := rows.Scan(&id, &im.Label, &im.Basis, &im.Note, &im.Rungs, &beyond, &im.Inverted); err != nil {
			rows.Close()
			return g, err
		}
		if beyond != nil {
			im.BeyondStep = *beyond
		}
		g.Implements[id] = im
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return g, err
	}

	mrows, err := d.Conn.Query(ctx, `SELECT id, implements FROM movements ORDER BY id`)
	if err != nil {
		return g, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var id string
		var impls []string
		if err := mrows.Scan(&id, &impls); err != nil {
			return g, err
		}
		g.Movements[id] = impls
	}
	return g, mrows.Err()
}

// Person is the profile as raw JSON, passed through untouched for the same
// reason load.UserProfile is: its shape still moves, and a struct round-trip
// drops every field the struct does not know. ErrNotFound before one is stored.
func (d *DB) Person(ctx context.Context, id string) ([]byte, error) {
	var doc []byte
	err := d.Conn.QueryRow(ctx, `SELECT profile FROM person WHERE id = $1`, id).Scan(&doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("person %q: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("person %q: %w", id, err)
	}
	return doc, nil
}

// History is the digest, most recent `perMovement` weeks of each movement,
// returned oldest first within each movement and grouped by movement id.
//
// The cap is the reason a movement's history is not a growth term. It is applied
// here, in SQL, rather than by the renderer: a builder that assembles
// everything and then trims has already paid for what it discards.
func (d *DB) History(ctx context.Context, perMovement int, upToWeek int) (map[string][]Digest, error) {
	if perMovement <= 0 {
		return nil, fmt.Errorf("history: cap must be positive, got %d", perMovement)
	}
	rows, err := d.Conn.Query(ctx, `
		SELECT week, movement_id, day, carried_load_kg, reps, difficulty, note,
		       prescribed_weight_kg, prescribed_reps, dropped, pain_flag,
		       pain_site, rep_slope, exposures, digest_version, implement,
		       top_load_kg, implement_outgrown, incomplete, off_plan, later
		  FROM (
		    SELECT *, row_number() OVER (PARTITION BY movement_id ORDER BY week DESC) AS rn
		      FROM week_digests
		     WHERE $2 <= 0 OR week <= $2
		  ) t
		 WHERE rn <= $1
		 ORDER BY movement_id, week`, perMovement, upToWeek)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string][]Digest{}
	for rows.Next() {
		var g Digest
		if err := rows.Scan(&g.Week, &g.MovementID, &g.Day, &g.CarriedLoadKg, &g.Reps,
			&g.Difficulty, &g.Note, &g.PrescribedWeightKg, &g.PrescribedReps,
			&g.Dropped, &g.PainFlag, &g.PainSite, &g.RepSlope, &g.Exposures,
			&g.DigestVersion, &g.Implement, &g.TopLoadKg, &g.ImplementOutgrown, &g.Incomplete, &g.OffPlan, &g.Later); err != nil {
			return nil, err
		}
		out[g.MovementID] = append(out[g.MovementID], g)
	}
	return out, rows.Err()
}
