package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ErrStale is an If-Match that no longer names the stored day.
var ErrStale = errors.New("the day's log has changed since it was read")

// ErrNoPrecondition is a replace without If-Match: a day already stored is
// never overwritten blind.
var ErrNoPrecondition = errors.New("the day already has a log; send its ETag in If-Match")

// ETag names one version of a stored day. raw is the day as Postgres prints
// jsonb, which is canonical, so equal days have equal tags.
func ETag(raw []byte) string {
	sum := sha256.Sum256(raw)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// dayLogSQL is the stored day of a week's log, the first if a document from
// the app's export repeats one.
const dayLogSQL = `
	SELECT x FROM weeks,
		jsonb_array_elements(CASE WHEN jsonb_typeof(doc->'days') = 'array' THEN doc->'days' ELSE '[]'::jsonb END) x
	WHERE week = $1 AND kind = 'log' AND x->>'dayNumber' = $2::int::text
	LIMIT 1`

// DayLog is one day of a week's log and its ETag.
func (d *DB) DayLog(ctx context.Context, week, day int) (json.RawMessage, string, error) {
	var raw []byte
	err := d.Conn.QueryRow(ctx, dayLogSQL, week, day).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	return raw, ETag(raw), nil
}

// PutDayLog stores one day of a week's log, leaving the other days as they
// are. Replacing a stored day needs ifMatch to be its ETag (ErrNoPrecondition,
// ErrStale); the version replaced is kept in day_log_history. Sending the day
// that is already stored changes nothing and needs no ETag, so a retried
// request succeeds. It returns the stored day's ETag and whether it changed.
func (d *DB) PutDayLog(ctx context.Context, week, day int, raw []byte, ifMatch string) (string, bool, error) {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(ctx)

	// The week's row exists before it is locked, so two days of a new week
	// sent at once queue on one row instead of racing to create it.
	if _, err := tx.Exec(ctx, `
		INSERT INTO weeks (week, kind, source, doc)
		VALUES ($1, 'log', 'app', jsonb_build_object('week', $1::int, 'days', '[]'::jsonb))
		ON CONFLICT (week, kind) DO NOTHING`, week); err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM weeks WHERE week = $1 AND kind = 'log' FOR UPDATE`, week); err != nil {
		return "", false, err
	}

	var cur []byte
	var same bool
	err = tx.QueryRow(ctx, `SELECT x, x = $3::jsonb FROM (`+dayLogSQL+`) s(x)`, week, day, string(raw)).Scan(&cur, &same)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if ifMatch != "" {
			return "", false, ErrStale
		}
	case err != nil:
		return "", false, err
	case same:
		return ETag(cur), false, nil
	case ifMatch == "":
		return "", false, ErrNoPrecondition
	case ifMatch != ETag(cur):
		return "", false, ErrStale
	default:
		if _, err := tx.Exec(ctx, `INSERT INTO day_log_history (week, day, doc) VALUES ($1, $2, $3::jsonb)`,
			week, day, string(cur)); err != nil {
			return "", false, err
		}
	}

	// Every other day kept as it is, this one replaced, in day order.
	if _, err := tx.Exec(ctx, `
		UPDATE weeks SET source = 'app', doc = jsonb_set(doc, '{days}', (
			SELECT COALESCE(jsonb_agg(x ORDER BY n), '[]'::jsonb) FROM (
				SELECT x, (x->>'dayNumber')::numeric AS n
				FROM jsonb_array_elements(CASE WHEN jsonb_typeof(doc->'days') = 'array' THEN doc->'days' ELSE '[]'::jsonb END) x
				WHERE x->>'dayNumber' IS DISTINCT FROM $2::int::text
				UNION ALL SELECT $3::jsonb, $2::int) s))
		WHERE week = $1 AND kind = 'log'`, week, day, string(raw)); err != nil {
		return "", false, err
	}
	var stored []byte
	if err := tx.QueryRow(ctx, dayLogSQL, week, day).Scan(&stored); err != nil {
		return "", false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	return ETag(stored), true, nil
}
