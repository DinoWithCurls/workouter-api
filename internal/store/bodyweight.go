package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrReadingTaken is a different weight already stored at that moment.
var ErrReadingTaken = errors.New("a different reading is already stored at that time")

// Reading is one bodyweight measurement.
type Reading struct {
	Kg         float64   `json:"kg"`
	MeasuredAt time.Time `json:"measuredAt"`
}

// Bodyweight is the person's latest readings, newest first, at most limit.
func (d *DB) Bodyweight(ctx context.Context, personID string, limit int) ([]Reading, error) {
	rows, err := d.Conn.Query(ctx, `
		SELECT kg::float8, measured_at FROM bodyweight_readings
		WHERE person_id = $1 ORDER BY measured_at DESC LIMIT $2`, personID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Reading, error) {
		var r Reading
		err := row.Scan(&r.Kg, &r.MeasuredAt)
		return r, err
	})
}

// AddBodyweight stores a reading. The same reading again is a retry and
// changes nothing (added false). A reading newer than every other becomes the
// profile's body.weightKg, the version it replaces kept in person_history, so
// the planner reads the latest weight and what was true before stays on
// record.
func (d *DB) AddBodyweight(ctx context.Context, personID string, r Reading) (added, latest bool, err error) {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		INSERT INTO bodyweight_readings (person_id, measured_at, kg) VALUES ($1, $2, $3)
		ON CONFLICT (person_id, measured_at) DO NOTHING`, personID, r.MeasuredAt, r.Kg)
	if err != nil {
		return false, false, err
	}
	if tag.RowsAffected() == 0 {
		var kg float64
		if err := tx.QueryRow(ctx, `SELECT kg::float8 FROM bodyweight_readings WHERE person_id = $1 AND measured_at = $2`,
			personID, r.MeasuredAt).Scan(&kg); err != nil {
			return false, false, err
		}
		if kg != r.Kg {
			return false, false, ErrReadingTaken
		}
		return false, false, nil
	}

	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM bodyweight_readings WHERE person_id = $1 AND measured_at > $2)`,
		personID, r.MeasuredAt).Scan(&latest); err != nil {
		return false, false, err
	}
	if latest {
		if _, err := tx.Exec(ctx, `
			INSERT INTO person_history (id, profile, source)
			SELECT id, profile, source FROM person WHERE id = $1`, personID); err != nil {
			return false, false, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE person SET profile = jsonb_set(profile, '{body,weightKg}', to_jsonb($2::float8)),
				source = 'app', updated_at = now()
			WHERE id = $1`, personID, r.Kg); err != nil {
			return false, false, err
		}
	}
	return true, latest, tx.Commit(ctx)
}
