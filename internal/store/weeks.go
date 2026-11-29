package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/workout"
)

// ErrNotFound is a row that is not there. The API answers it with a 404.
var ErrNotFound = errors.New("not found")

// ErrMigrated refuses to overwrite a plan that was trained from or pasted.
var ErrMigrated = errors.New("this week's plan is a migrated or pasted one and is never overwritten")

// Fixed says whether a plan of this source is one the coach never replans: a
// migrated week was trained, a pasted one is the person's own.
func Fixed(source string) bool { return source == "migrated" || source == "pasted" }

// WeekInfo is one row of the week index.
type WeekInfo struct {
	Week     int    `json:"week"`
	Plan     string `json:"plan,omitempty"` // the source, or empty when there is none
	Log      string `json:"log,omitempty"`
	PlanDays int    `json:"planDays"`
	// Phase is the week's own, or the latest earlier week's, as Phase reads it.
	Phase string `json:"phase"`
	// TrainedDays is the logged days with sets on them (workout.LogDay.Trained).
	TrainedDays int `json:"trainedDays"`
	// Sets is every set logged in the week, off-plan ones too.
	Sets int `json:"sets"`
}

// WeekIndex is one row per stored week, what its plan and log are, in week
// order.
func (d *DB) WeekIndex(ctx context.Context) ([]WeekInfo, error) {
	rows, err := d.Conn.Query(ctx, `
		SELECT week, kind, source, COALESCE(jsonb_array_length(doc->'days'), 0),
			COALESCE(doc->>'phase', ''), CASE WHEN kind = 'log' THEN doc END
		FROM weeks ORDER BY week`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[int]*WeekInfo{}
	for rows.Next() {
		var w, n int
		var kind, source, phase string
		var doc []byte
		if err := rows.Scan(&w, &kind, &source, &n, &phase, &doc); err != nil {
			return nil, err
		}
		if by[w] == nil {
			by[w] = &WeekInfo{Week: w}
		}
		if kind == "plan" {
			by[w].Plan, by[w].PlanDays, by[w].Phase = source, n, phase
			continue
		}
		by[w].Log = source
		var l workout.Log
		if err := json.Unmarshal(doc, &l); err != nil {
			return nil, fmt.Errorf("week %d log: %w", w, err)
		}
		for _, day := range l.Days {
			if day.Trained() {
				by[w].TrainedDays++
			}
			for _, e := range day.Exercises {
				by[w].Sets += len(e.SetsLogged)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]WeekInfo, 0, len(by))
	for _, v := range by {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Week < out[j].Week })
	phase := "build"
	for i := range out {
		if out[i].Phase == "" {
			out[i].Phase = phase
		}
		phase = out[i].Phase
	}
	return out, nil
}

// WeekDoc is one stored document, verbatim, and where it came from.
func (d *DB) WeekDoc(ctx context.Context, week int, kind string) (json.RawMessage, string, error) {
	var doc []byte
	var source string
	err := d.Conn.QueryRow(ctx, `SELECT doc, source FROM weeks WHERE week = $1 AND kind = $2`, week, kind).Scan(&doc, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	return doc, source, err
}

// archive keeps the version about to be replaced.
func (d *DB) archive(ctx context.Context, week int, kind string) error {
	_, err := d.Conn.Exec(ctx, `
		INSERT INTO week_history (week, kind, source, doc)
		SELECT week, kind, source, doc FROM weeks WHERE week = $1 AND kind = $2`, week, kind)
	return err
}

// PutPlanDay stores one accepted day in the week's plan, replacing that day if
// the plan has it. A migrated plan is a week that was actually trained and a
// pasted one is the person's own; neither is ever touched: ErrMigrated.
func (d *DB) PutPlanDay(ctx context.Context, week int, day workout.PlanDay, phase string) error {
	raw, source, err := d.WeekDoc(ctx, week, "plan")
	var p workout.Plan
	switch {
	case errors.Is(err, ErrNotFound):
		p = workout.Plan{Week: week}
	case err != nil:
		return err
	case Fixed(source):
		return ErrMigrated
	default:
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("week %d plan: %w", week, err)
		}
		if err := d.archive(ctx, week, "plan"); err != nil {
			return err
		}
	}
	// A new plan for the day is new slots: whatever ids came in are dropped and
	// the store assigns fresh ones (0012). The days kept below keep theirs.
	day.Exercises = append([]workout.PlanExercise(nil), day.Exercises...)
	for i := range day.Exercises {
		day.Exercises[i].SlotID = ""
	}
	kept := p.Days[:0]
	for _, x := range p.Days {
		if x.DayNumber != day.DayNumber {
			kept = append(kept, x)
		}
	}
	p.Days = append(kept, day)
	sort.Slice(p.Days, func(i, j int) bool { return p.Days[i].DayNumber < p.Days[j].DayNumber })
	p.Week, p.GeneratedAt = week, time.Now().UTC().Format(time.RFC3339)
	if phase != "" {
		p.Phase = phase
	}
	doc, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = d.Conn.Exec(ctx, `
		INSERT INTO weeks (week, kind, source, doc) VALUES ($1, 'plan', 'generated', $2::jsonb)
		ON CONFLICT (week, kind) DO UPDATE SET doc = EXCLUDED.doc WHERE weeks.source = 'generated'`, week, string(doc))
	return err
}

// PutPastedPlan stores a plan the person pasted as the week's plan, whatever
// it was before; the plan it replaces is kept. The document is stored as sent
// except that its slot ids are dropped, so the store assigns fresh ones (0012):
// an id from outside names no slot a log was ever written against.
func (d *DB) PutPastedPlan(ctx context.Context, week int, raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	// Numbers stay as written; a float64 round trip would not keep them.
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("week %d plan: %w", week, err)
	}
	days, _ := doc["days"].([]any)
	for _, day := range days {
		dm, _ := day.(map[string]any)
		exercises, _ := dm["exercises"].([]any)
		for _, e := range exercises {
			if em, ok := e.(map[string]any); ok {
				delete(em, "slotId")
			}
		}
	}
	clean, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if err := d.archive(ctx, week, "plan"); err != nil {
		return err
	}
	_, err = d.Conn.Exec(ctx, `
		INSERT INTO weeks (week, kind, source, doc) VALUES ($1, 'plan', 'pasted', $2::jsonb)
		ON CONFLICT (week, kind) DO UPDATE SET source = 'pasted', doc = EXCLUDED.doc`, week, string(clean))
	return err
}

// Catalog is the library the app fetches and keeps: every movement with its
// cues (and its rom variants, when it has any), and every implement with its
// ladder.
func (d *DB) Catalog(ctx context.Context) (json.RawMessage, error) {
	var doc []byte
	err := d.Conn.QueryRow(ctx, `
		SELECT jsonb_build_object(
			'movements', (SELECT COALESCE(jsonb_agg(jsonb_build_object(
				'id', id, 'muscle', muscle, 'name', name, 'implements', implements,
				'spotIt', spot_it, 'youtube', youtube, 'cues', cues)
				|| CASE WHEN rom_variants IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('romVariants', rom_variants) END
				|| CASE WHEN default_rom_variant IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('defaultRomVariant', default_rom_variant) END
				ORDER BY id), '[]'::jsonb) FROM movements),
			'implements', (SELECT COALESCE(jsonb_object_agg(id, jsonb_build_object(
				'label', label, 'basis', basis, 'rungs', rungs, 'beyondStep', beyond_step, 'inverted', inverted)), '{}'::jsonb) FROM implements))`).Scan(&doc)
	return doc, err
}

// Ping is the health check's question: is Postgres answering.
func (d *DB) Ping(ctx context.Context) error {
	var one int
	return d.Conn.QueryRow(ctx, `SELECT 1`).Scan(&one)
}

// PutPerson replaces the profile with one edited in the app. The version it
// replaces is kept first.
func (d *DB) PutPerson(ctx context.Context, id string, raw []byte) error {
	if _, err := d.Conn.Exec(ctx, `
		INSERT INTO person_history (id, profile, source)
		SELECT id, profile, source FROM person WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := d.Conn.Exec(ctx, `
		INSERT INTO person (id, profile, source) VALUES ($1, $2::jsonb, 'app')
		ON CONFLICT (id) DO UPDATE SET profile = EXCLUDED.profile, source = 'app', updated_at = now()`, id, string(raw))
	return err
}

// Phase is the phase of the week's plan, or of the latest plan before it that
// names one, or "build" when none does.
func (d *DB) Phase(ctx context.Context, week int) (string, error) {
	var phase string
	err := d.Conn.QueryRow(ctx, `
		SELECT doc->>'phase' FROM weeks
		WHERE kind = 'plan' AND week <= $1 AND COALESCE(doc->>'phase', '') <> ''
		ORDER BY week DESC LIMIT 1`, week).Scan(&phase)
	if errors.Is(err, pgx.ErrNoRows) {
		return "build", nil
	}
	return phase, err
}
