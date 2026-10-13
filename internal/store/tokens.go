package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Token is one device's access, as the server knows it. The token itself is
// not here and nowhere else: only its hash is stored.
type Token struct {
	ID        string     `json:"id"`
	PersonID  string     `json:"personId"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"createdAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
}

// TokenCounts is how many tokens were ever minted and how many still work.
type TokenCounts struct{ Ever, Active int }

// HashToken is what is stored and looked up for a bearer token.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// CreateToken mints a token for a device. The plaintext is returned once and
// cannot be read back.
func (d *DB) CreateToken(ctx context.Context, personID, name string) (Token, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return Token{}, "", err
	}
	plain := base64.RawURLEncoding.EncodeToString(raw)
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return Token{}, "", err
	}
	t := Token{ID: hex.EncodeToString(id), PersonID: personID, Name: name}
	err := d.Conn.QueryRow(ctx, `
		INSERT INTO api_tokens (id, person_id, name, hash) VALUES ($1, $2, $3, $4)
		RETURNING created_at`, t.ID, t.PersonID, t.Name, HashToken(plain)).Scan(&t.CreatedAt)
	if err != nil {
		return Token{}, "", err
	}
	return t, plain, nil
}

// Tokens lists every token, newest first, revoked ones too. Never a hash.
func (d *DB) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := d.Conn.Query(ctx, `
		SELECT id, person_id, name, created_at, revoked_at FROM api_tokens ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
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
func (d *DB) TokenByHash(ctx context.Context, hash []byte) (Token, bool, error) {
	var t Token
	err := d.Conn.QueryRow(ctx, `
		SELECT id, person_id, name, created_at FROM api_tokens WHERE hash = $1 AND revoked_at IS NULL`, hash,
	).Scan(&t.ID, &t.PersonID, &t.Name, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Token{}, false, nil
	}
	return t, err == nil, err
}

func (d *DB) TokenCounts(ctx context.Context) (TokenCounts, error) {
	var c TokenCounts
	err := d.Conn.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE revoked_at IS NULL) FROM api_tokens`).Scan(&c.Ever, &c.Active)
	return c, err
}
