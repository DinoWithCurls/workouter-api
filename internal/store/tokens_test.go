package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestATokenIsFoundByItsHashUntilRevoked(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if c, err := db.TokenCounts(ctx); err != nil || c != (TokenCounts{}) {
		t.Fatalf("empty: %+v %v", c, err)
	}
	phone, plain, err := db.CreateToken(ctx, "default", "phone")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := db.CreateToken(ctx, "default", "tablet")
	if err != nil {
		t.Fatal(err)
	}
	if plain == other || len(plain) < 40 {
		t.Errorf("tokens %q and %q are not 32 random bytes each", plain, other)
	}

	got, ok, err := db.TokenByHash(ctx, HashToken(plain))
	if err != nil || !ok || got.ID != phone.ID || got.Name != "phone" || got.PersonID != "default" {
		t.Fatalf("lookup: %+v %v %v", got, ok, err)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(plain+"x")); ok {
		t.Error("a token that was never minted was found")
	}

	// What is stored is the hash, not the token.
	var stored []byte
	if err := db.Conn.QueryRow(ctx, `SELECT hash FROM api_tokens WHERE id = $1`, phone.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(plain)) || !bytes.Equal(stored, HashToken(plain)) {
		t.Error("the stored hash is not SHA-256 of the token")
	}

	if err := db.RevokeToken(ctx, "phone"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(plain)); ok {
		t.Error("a revoked token was found")
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(other)); !ok {
		t.Error("revoking one token revoked another")
	}
	if err := db.RevokeToken(ctx, "phone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: %v, want ErrNotFound", err)
	}
	if c, _ := db.TokenCounts(ctx); c != (TokenCounts{Ever: 2, Active: 1}) {
		t.Errorf("counts after a revoke: %+v", c)
	}

	// By id, and a revoked name can be used again.
	tablet, _, _ := db.TokenByHash(ctx, HashToken(other))
	if err := db.RevokeToken(ctx, tablet.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateToken(ctx, "default", "phone"); err != nil {
		t.Errorf("reusing a revoked name: %v", err)
	}
	if _, _, err := db.CreateToken(ctx, "default", "phone"); err == nil {
		t.Error("two live tokens with one name")
	}

	list, err := db.Tokens(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %+v %v", list, err)
	}
	revoked := 0
	for _, tk := range list {
		if tk.RevokedAt != nil {
			revoked++
		}
	}
	if revoked != 2 {
		t.Errorf("%d revoked in the list, want 2", revoked)
	}
}
