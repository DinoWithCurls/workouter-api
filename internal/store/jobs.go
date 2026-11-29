package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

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

// CreateJob stores a new job as queued.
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

// SetJob records a job's status, its spend and, when it failed, why.
func (d *DB) SetJob(ctx context.Context, id, status string, spent int, errText string, reason *Reason) error {
	_, err := d.Conn.Exec(ctx, `UPDATE jobs SET status = $2, spent = $3, error = NULLIF($4, ''), reason = $5, updated_at = now() WHERE id = $1`,
		id, status, spent, errText, reason)
	return err
}

// Job is one job and what it did with each day, ErrNotFound when there is
// none.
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

// PutJobDay records what a job did with one day, replacing an earlier record
// of the same day.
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
