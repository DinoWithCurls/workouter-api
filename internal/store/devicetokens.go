package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeviceToken is one device's access, as the server knows it. The token itself is
// not here and nowhere else: only its hash is stored.
type DeviceToken struct {
	ID        string     `json:"id"`
	PersonID  string     `json:"personId"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"createdAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
}

// ErrDeviceOwned refuses to enrol or restore a device while another one holds a
// live token.
var ErrDeviceOwned = errors.New("another device owns this API")

// ErrDeviceRevoked refuses a device whose token was revoked: a revoked phone
// does not enrol itself again, however free the place. RestoreToken is the way back.
var ErrDeviceRevoked = errors.New("this device was revoked")

// enrolLock serialises enrolment across connections: one advisory lock, held to
// the end of the transaction, with no other use.
const enrolLock = 7_300_001

// TokenCounts is how many tokens were ever minted and how many still work.
type TokenCounts struct{ Ever, Active int }

// HashToken is what is stored and looked up for a bearer token.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// CreateToken mints a token for a device. The plaintext is returned once and
// cannot be read back.
func (d *DB) CreateToken(ctx context.Context, personID, name string) (DeviceToken, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return DeviceToken{}, "", err
	}
	plain := base64.RawURLEncoding.EncodeToString(raw)
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return DeviceToken{}, "", err
	}
	t := DeviceToken{ID: hex.EncodeToString(id), PersonID: personID, Name: name}
	err := d.Conn.QueryRow(ctx, `
		INSERT INTO api_tokens (id, person_id, name, hash) VALUES ($1, $2, $3, $4)
		RETURNING created_at`, t.ID, t.PersonID, t.Name, HashToken(plain)).Scan(&t.CreatedAt)
	if err != nil {
		return DeviceToken{}, "", err
	}
	return t, plain, nil
}

// EnrolDevice makes the token with this hash live for the first device that
// shows it, and returns it. A token that is already live comes back as it is,
// so a phone's parallel first requests make one row. While any other token is
// live it is ErrDeviceOwned; once that one is revoked the next new device
// enrols. A hash whose row is revoked is ErrDeviceRevoked, always: a lost phone
// stays out, and RestoreToken is how a mistaken revoke is undone. created is
// false when nothing was written.
func (d *DB) EnrolDevice(ctx context.Context, hash []byte) (t DeviceToken, created bool, err error) {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return DeviceToken{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, enrolLock); err != nil {
		return DeviceToken{}, false, err
	}
	var live bool
	err = tx.QueryRow(ctx, `
		SELECT id, person_id, name, created_at, revoked_at IS NULL FROM api_tokens WHERE hash = $1`, hash,
	).Scan(&t.ID, &t.PersonID, &t.Name, &t.CreatedAt, &live)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return DeviceToken{}, false, err
	}
	if known && live {
		return t, false, tx.Commit(ctx)
	}
	if known {
		return DeviceToken{}, false, ErrDeviceRevoked
	}
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL`).Scan(&others); err != nil {
		return DeviceToken{}, false, err
	}
	if others > 0 {
		return DeviceToken{}, false, ErrDeviceOwned
	}
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return DeviceToken{}, false, err
	}
	t = DeviceToken{ID: hex.EncodeToString(id), Name: fmt.Sprintf("phone-%x", hash[:4])}
	err = tx.QueryRow(ctx, `
		INSERT INTO api_tokens (id, name, hash) VALUES ($1, $2, $3)
		RETURNING person_id, created_at`, t.ID, t.Name, hash).Scan(&t.PersonID, &t.CreatedAt)
	if err != nil {
		return DeviceToken{}, false, err
	}
	return t, true, tx.Commit(ctx)
}

// RestoreToken makes the revoked token with this name or id live again, if no
// other token is live; else the error names the live one. ErrNotFound when
// there is no revoked token by that name or id. It takes the lock enrolment
// does, so a restore and a first request cannot both win.
func (d *DB) RestoreToken(ctx context.Context, nameOrID string) (DeviceToken, error) {
	tx, err := d.Conn.Begin(ctx)
	if err != nil {
		return DeviceToken{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, enrolLock); err != nil {
		return DeviceToken{}, err
	}
	// The name first: restoring what is not revoked is not found, whoever is live.
	var t DeviceToken
	err = tx.QueryRow(ctx, `
		SELECT id, person_id, name, created_at FROM api_tokens
		WHERE revoked_at IS NOT NULL AND (name = $1 OR id = $1)
		ORDER BY revoked_at DESC LIMIT 1`, nameOrID,
	).Scan(&t.ID, &t.PersonID, &t.Name, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceToken{}, ErrNotFound
	}
	if err != nil {
		return DeviceToken{}, err
	}
	var live string
	err = tx.QueryRow(ctx, `SELECT name FROM api_tokens WHERE revoked_at IS NULL LIMIT 1`).Scan(&live)
	if err == nil {
		return DeviceToken{}, fmt.Errorf("%w: %s is live; revoke it first", ErrDeviceOwned, live)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return DeviceToken{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE api_tokens SET revoked_at = NULL WHERE id = $1`, t.ID); err != nil {
		return DeviceToken{}, err
	}
	return t, tx.Commit(ctx)
}

// Tokens lists every token, newest first, revoked ones too. Never a hash.
func (d *DB) Tokens(ctx context.Context) ([]DeviceToken, error) {
	rows, err := d.Conn.Query(ctx, `
		SELECT id, person_id, name, created_at, revoked_at FROM api_tokens ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeviceToken
	for rows.Next() {
		var t DeviceToken
		if err := rows.Scan(&t.ID, &t.PersonID, &t.Name, &t.CreatedAt, &t.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RevokeToken stops the live token with this name or id from working, from
// its next request. ErrNotFound when there is none.
func (d *DB) RevokeToken(ctx context.Context, nameOrID string) error {
	tag, err := d.Conn.Exec(ctx, `
		UPDATE api_tokens SET revoked_at = now()
		WHERE revoked_at IS NULL AND (name = $1 OR id = $1)`, nameOrID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TokenByHash is the unrevoked token whose hash this is.
func (d *DB) TokenByHash(ctx context.Context, hash []byte) (DeviceToken, bool, error) {
	var t DeviceToken
	err := d.Conn.QueryRow(ctx, `
		SELECT id, person_id, name, created_at FROM api_tokens WHERE hash = $1 AND revoked_at IS NULL`, hash,
	).Scan(&t.ID, &t.PersonID, &t.Name, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceToken{}, false, nil
	}
	return t, err == nil, err
}

// TokenCounts is how many device tokens were ever minted, and how many are
// not revoked.
func (d *DB) TokenCounts(ctx context.Context) (TokenCounts, error) {
	var c TokenCounts
	err := d.Conn.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE revoked_at IS NULL) FROM api_tokens`).Scan(&c.Ever, &c.Active)
	return c, err
}
