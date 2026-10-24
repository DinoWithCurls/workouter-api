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

	"workouter-api/internal/model"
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
	// TrainedDays is the logged days with sets on them (model.LogDay.Trained).
	TrainedDays int `json:"trainedDays"`
	// Sets is every set logged in the week, off-plan ones too.
	Sets int `json:"sets"`
}

// WeekIndex is every week with what it holds.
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
		var l model.Log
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
func (d *DB) PutPlanDay(ctx context.Context, week int, day model.PlanDay, phase string) error {
	raw, source, err := d.WeekDoc(ctx, week, "plan")
	var p model.Plan
	switch {
	case errors.Is(err, ErrNotFound):
		p = model.Plan{Week: week}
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
	day.Exercises = append([]model.PlanExercise(nil), day.Exercises...)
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

// Reason is why a job or a day failed, for the person reading it: a stable
// code the app branches on, the words it shows, and when trying again can work.
type Reason struct {
	Code    string     `json:"code"`
	Text    string     `json:"text"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
}

// Job is one request to plan days of a week.
type Job struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	PersonID string `json:"-"`
	Week     int    `json:"week"`
	Days     []int  `json:"days"`
	Backtest bool   `json:"backtest"`
	// Phase is the kind of week the person chose when starting it: "build",
	// "ease", or empty when none was chosen.
	Phase  string `json:"phase,omitempty"`
	Status string `json:"status"`
	Spent  int    `json:"spent"`
	// Error is the technical record; Reason is what the app shows.
	Error     string    `json:"error,omitempty"`
	Reason    *Reason   `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// IdempotencyKey and RequestHash are the request that started the job.
	IdempotencyKey string `json:"-"`
	RequestHash    string `json:"-"`
}

// JobDay is what a job did with one day.
type JobDay struct {
	Day      int             `json:"day"`
	Accepted bool            `json:"accepted"`
	Doc      json.RawMessage `json:"plan,omitempty"`
	Turns    json.RawMessage `json:"-"`
	Tokens   int             `json:"tokens"`
	Error    string          `json:"error,omitempty"`
	Reason   *Reason         `json:"reason,omitempty"`
}

// JobStep is one line of what a job did, in the words the app shows.
type JobStep struct {
	Day  int       `json:"day"`
	N    int       `json:"n"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// SkippedForLogs is the reason code of a day a job left alone because it had
// logged sets by the time the job reached it. It is not an attempt to plan
// the day.
const SkippedForLogs = "day_has_logs"

const jobColumns = `id, kind, person_id, week, days, backtest, COALESCE(phase, ''), status, spent, COALESCE(error, ''), reason,
	created_at, updated_at, COALESCE(idempotency_key, ''), COALESCE(request_hash, '')`

func scanJob(row pgx.Row) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Kind, &j.PersonID, &j.Week, &j.Days, &j.Backtest, &j.Phase, &j.Status, &j.Spent, &j.Error,
		&j.Reason, &j.CreatedAt, &j.UpdatedAt, &j.IdempotencyKey, &j.RequestHash)
	return j, err
}

func (d *DB) CreateJob(ctx context.Context, j Job) error {
	_, err := d.Conn.Exec(ctx, `
		INSERT INTO jobs (id, kind, person_id, week, days, backtest, phase, idempotency_key, request_hash)
		VALUES ($1, COALESCE(NULLIF($2, ''), 'plan'), COALESCE(NULLIF($3, ''), 'default'), $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''))`,
		j.ID, j.Kind, j.PersonID, j.Week, j.Days, j.Backtest, j.Phase, j.IdempotencyKey, j.RequestHash)
	return err
}

// JobByKey is the job the person started with this idempotency key, if any.
func (d *DB) JobByKey(ctx context.Context, personID, key string) (Job, bool, error) {
	j, err := scanJob(d.Conn.QueryRow(ctx, `SELECT `+jobColumns+` FROM jobs WHERE person_id = $1 AND idempotency_key = $2`, personID, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, false, nil
	}
	return j, err == nil, err
}

// OpenJob is the person's queued or running job, if there is one.
func (d *DB) OpenJob(ctx context.Context, personID string) (Job, bool, error) {
	j, err := scanJob(d.Conn.QueryRow(ctx, `
		SELECT `+jobColumns+` FROM jobs
		WHERE person_id = $1 AND status IN ('queued', 'running') ORDER BY created_at LIMIT 1`, personID))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, false, nil
	}
	return j, err == nil, err
}

// SpentSince is the tokens the person's jobs spent on days written since then.
// A day is written as soon as it ends, so a running job's finished days count.
func (d *DB) SpentSince(ctx context.Context, personID string, since time.Time) (int, error) {
	var n int
	err := d.Conn.QueryRow(ctx, `
		SELECT COALESCE(SUM(g.tokens), 0) FROM generated_days g JOIN jobs j ON j.id = g.job_id
		WHERE j.person_id = $1 AND g.created_at >= $2`, personID, since).Scan(&n)
	return n, err
}

// attempted is a generated_days row that was an attempt to plan its day: not
// a backtest, and not a day skipped because it had logs.
const attempted = `NOT j.backtest AND COALESCE(g.reason->>'code', '') <> '` + SkippedForLogs + `'`

// Attempts is how many times a day of a week was planned since then, accepted
// or not.
func (d *DB) Attempts(ctx context.Context, personID string, week, day int, since time.Time) (int, error) {
	var n int
	err := d.Conn.QueryRow(ctx, `
		SELECT count(*) FROM generated_days g JOIN jobs j ON j.id = g.job_id
		WHERE j.person_id = $1 AND `+attempted+` AND g.week = $2 AND g.day = $3 AND g.created_at >= $4`,
		personID, week, day, since).Scan(&n)
	return n, err
}

func (d *DB) SetJob(ctx context.Context, id, status string, spent int, errText string, reason *Reason) error {
	_, err := d.Conn.Exec(ctx, `UPDATE jobs SET status = $2, spent = $3, error = NULLIF($4, ''), reason = $5, updated_at = now() WHERE id = $1`,
		id, status, spent, errText, reason)
	return err
}

func (d *DB) Job(ctx context.Context, id string) (Job, []JobDay, error) {
	j, err := scanJob(d.Conn.QueryRow(ctx, `SELECT `+jobColumns+` FROM jobs WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return j, nil, ErrNotFound
	}
	if err != nil {
		return j, nil, err
	}
	rows, err := d.Conn.Query(ctx, `SELECT day, accepted, day_doc, tokens, COALESCE(error, ''), reason FROM generated_days WHERE job_id = $1 ORDER BY created_at`, id)
	if err != nil {
		return j, nil, err
	}
	defer rows.Close()
	var days []JobDay
	for rows.Next() {
		var x JobDay
		var doc []byte
		if err := rows.Scan(&x.Day, &x.Accepted, &doc, &x.Tokens, &x.Error, &x.Reason); err != nil {
			return j, nil, err
		}
		x.Doc = doc
		days = append(days, x)
	}
	return j, days, rows.Err()
}

// AddJobStep appends a line to a job's day. The next number is taken under a
// lock on the (job, day), so steps written at once get distinct numbers.
func (d *DB) AddJobStep(ctx context.Context, jobID string, day int, text string) error {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), $2)`, jobID, day); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO job_steps (job_id, day, n, text)
		SELECT $1, $2, COALESCE(MAX(n), 0) + 1, $3 FROM job_steps WHERE job_id = $1 AND day = $2`,
		jobID, day, text); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// JobSteps is every line a job has written, by day and then in order.
func (d *DB) JobSteps(ctx context.Context, jobID string) ([]JobStep, error) {
	rows, err := d.Conn.Query(ctx, `SELECT day, n, at, text FROM job_steps WHERE job_id = $1 ORDER BY day, n`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var steps []JobStep
	for rows.Next() {
		var s JobStep
		if err := rows.Scan(&s.Day, &s.N, &s.At, &s.Text); err != nil {
			return nil, err
		}
		steps = append(steps, s)
	}
	return steps, rows.Err()
}

// PendingJobs is every job not finished, oldest first: what a restarted server
// picks up again.
func (d *DB) PendingJobs(ctx context.Context) ([]string, error) {
	rows, err := d.Conn.Query(ctx, `SELECT id FROM jobs WHERE status IN ('queued', 'running') ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (d *DB) PutJobDay(ctx context.Context, jobID string, week int, x JobDay) error {
	turns := x.Turns
	if len(turns) == 0 {
		turns = json.RawMessage("[]")
	}
	var doc any
	if len(x.Doc) > 0 {
		doc = string(x.Doc)
	}
	_, err := d.Conn.Exec(ctx, `
		INSERT INTO generated_days (job_id, week, day, accepted, day_doc, turns, tokens, error, reason)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, NULLIF($8, ''), $9)
		ON CONFLICT (job_id, day) DO UPDATE SET accepted = EXCLUDED.accepted, day_doc = EXCLUDED.day_doc,
			turns = EXCLUDED.turns, tokens = EXCLUDED.tokens, error = EXCLUDED.error, reason = EXCLUDED.reason`,
		jobID, week, x.Day, x.Accepted, doc, string(turns), x.Tokens, x.Error, x.Reason)
	return err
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

// LastAttempts is, for each day of a week the person's jobs have planned
// outside backtests, whether the latest attempt was accepted.
func (d *DB) LastAttempts(ctx context.Context, personID string, week int) (map[int]bool, error) {
	rows, err := d.Conn.Query(ctx, `
		SELECT DISTINCT ON (g.day) g.day, g.accepted FROM generated_days g JOIN jobs j ON j.id = g.job_id
		WHERE j.person_id = $1 AND `+attempted+` AND g.week = $2
		ORDER BY g.day, g.created_at DESC`, personID, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var day int
		var ok bool
		if err := rows.Scan(&day, &ok); err != nil {
			return nil, err
		}
		out[day] = ok
	}
	return out, rows.Err()
}
