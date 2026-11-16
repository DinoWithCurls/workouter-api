package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestATokenIsFoundByItsHashUntilRevoked(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if c, err := db.TokenCounts(ctx); err != nil || c != (TokenCounts{}) {
		t.Fatalf("empty: got %+v err %v, want zero counts and err nil", c, err)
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
		t.Errorf("tokens %q and %q are not 32 random bytes each: want them different and at least 40 characters", plain, other)
	}

	got, ok, err := db.TokenByHash(ctx, HashToken(plain))
	if err != nil || !ok || got.ID != phone.ID || got.Name != "phone" || got.PersonID != "default" {
		t.Fatalf("lookup: got %+v ok=%v err=%v, want id %s, name phone, person default, ok=true, err nil", got, ok, err, phone.ID)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(plain+"x")); ok {
		t.Error("a token that was never minted was found: got ok=true, want false")
	}

	// What is stored is the hash, not the token.
	var stored []byte
	if err := db.Conn.QueryRow(ctx, `SELECT hash FROM api_tokens WHERE id = $1`, phone.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(plain)) || !bytes.Equal(stored, HashToken(plain)) {
		t.Error("the stored hash is not SHA-256 of the token: want the hash stored and the token not in it")
	}

	if err := db.RevokeToken(ctx, "phone"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(plain)); ok {
		t.Error("a revoked token was found: got ok=true, want false")
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken(other)); !ok {
		t.Error("revoking one token revoked another: got ok=false, want true")
	}
	if err := db.RevokeToken(ctx, "phone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: got err %v, want ErrNotFound", err)
	}
	if c, _ := db.TokenCounts(ctx); c != (TokenCounts{Ever: 2, Active: 1}) {
		t.Errorf("counts after a revoke: got %+v, want ever 2, active 1", c)
	}

	// By id, and a revoked name can be used again.
	tablet, _, _ := db.TokenByHash(ctx, HashToken(other))
	if err := db.RevokeToken(ctx, tablet.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateToken(ctx, "default", "phone"); err != nil {
		t.Errorf("reusing a revoked name: got err %v, want nil", err)
	}
	if _, _, err := db.CreateToken(ctx, "default", "phone"); err == nil {
		t.Error("two live tokens with one name: got err nil, want an error")
	}

	list, err := db.Tokens(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("list: got %d tokens, err %v, want 3 and nil: %+v", len(list), err, list)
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

func TestEnrollingADeviceMakesOneLiveRowAndOnlyWhileNoOtherIsLive(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	phone, other := HashToken("key:phone"), HashToken("key:other")

	got, created, err := db.EnrolDevice(ctx, phone)
	if err != nil || !created || got.PersonID != "default" || got.ID == "" {
		t.Fatalf("first device: got %+v created=%v err=%v, want a row for person default, created, err nil", got, created, err)
	}
	if want := fmt.Sprintf("phone-%x", phone[:4]); got.Name != want {
		t.Errorf("name %q, want %q: phone- and the first 8 hex of the hash", got.Name, want)
	}
	if found, ok, _ := db.TokenByHash(ctx, phone); !ok || found.ID != got.ID {
		t.Errorf("the enrolled token is not found by its hash: got %+v ok=%v", found, ok)
	}

	again, created, err := db.EnrolDevice(ctx, phone)
	if err != nil || created || again.ID != got.ID {
		t.Errorf("same device again: got %+v created=%v err=%v, want the same row, created=false, err nil", again, created, err)
	}
	if _, _, err := db.EnrolDevice(ctx, other); !errors.Is(err, ErrDeviceOwned) {
		t.Errorf("a second device while the first is live: err %v, want ErrDeviceOwned", err)
	}
	if c, _ := db.TokenCounts(ctx); c != (TokenCounts{Ever: 1, Active: 1}) {
		t.Errorf("counts %+v, want ever 1, active 1: a refused device leaves no row", c)
	}

	if err := db.RevokeToken(ctx, got.Name); err != nil {
		t.Fatal(err)
	}
	if _, created, err := db.EnrolDevice(ctx, other); err != nil || !created {
		t.Fatalf("a new device after the revoke: created=%v err=%v, want created, err nil", created, err)
	}
	if _, ok, _ := db.TokenByHash(ctx, phone); ok {
		t.Error("the revoked device is live again: got ok=true, want false")
	}

	// A revoked device never enrols again, whether or not another is live.
	if _, _, err := db.EnrolDevice(ctx, phone); !errors.Is(err, ErrDeviceRevoked) {
		t.Errorf("a revoked device while another is live: err %v, want ErrDeviceRevoked", err)
	}
	if err := db.RevokeToken(ctx, fmt.Sprintf("phone-%x", other[:4])); err != nil {
		t.Fatal(err)
	}
	for _, h := range [][]byte{phone, other} {
		if _, created, err := db.EnrolDevice(ctx, h); !errors.Is(err, ErrDeviceRevoked) || created {
			t.Errorf("a revoked device with the place free: created=%v err=%v, want ErrDeviceRevoked", created, err)
		}
	}
	if c, _ := db.TokenCounts(ctx); c != (TokenCounts{Ever: 2, Active: 0}) {
		t.Errorf("counts %+v, want ever 2, active 0: nothing came back", c)
	}
	if _, _, err := db.EnrolDevice(ctx, HashToken("key:third")); err != nil {
		t.Errorf("a new device with the place free: err %v, want nil", err)
	}
}

func TestARevokedTokenIsRestoredOnlyWhenNoOtherIsLive(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	phone, _, err := db.EnrolDevice(ctx, HashToken("key:phone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RestoreToken(ctx, phone.Name); !errors.Is(err, ErrNotFound) {
		t.Errorf("restoring a live token: err %v, want ErrNotFound: only revoked ones", err)
	}
	if _, err := db.RestoreToken(ctx, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Errorf("restoring an unknown name: err %v, want ErrNotFound", err)
	}
	if err := db.RevokeToken(ctx, phone.Name); err != nil {
		t.Fatal(err)
	}

	// Nothing live: by name, then the phone is known again.
	got, err := db.RestoreToken(ctx, phone.Name)
	if err != nil || got.ID != phone.ID {
		t.Fatalf("restore with nothing live: got %+v err %v, want row %s, err nil", got, err, phone.ID)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken("key:phone")); !ok {
		t.Error("the restored token is not live: got ok=false, want true")
	}

	// Another live: refused, naming it, nothing changed.
	if err := db.RevokeToken(ctx, phone.Name); err != nil {
		t.Fatal(err)
	}
	_, _, err = db.CreateToken(ctx, "default", "tablet")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.RestoreToken(ctx, phone.ID)
	if !errors.Is(err, ErrDeviceOwned) || !strings.Contains(err.Error(), "tablet") {
		t.Errorf("restore while the tablet is live: err %v, want ErrDeviceOwned naming tablet", err)
	}
	if c, _ := db.TokenCounts(ctx); c != (TokenCounts{Ever: 2, Active: 1}) {
		t.Errorf("counts %+v after a refused restore, want ever 2, active 1", c)
	}
	if _, ok, _ := db.TokenByHash(ctx, HashToken("key:phone")); ok {
		t.Error("a refused restore made the phone live: got ok=true, want false")
	}
}

func TestDevicesEnrollingAtOnceLeaveExactlyOneLive(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	for round := 0; round < 5; round++ {
		var wg sync.WaitGroup
		var mu sync.Mutex
		won, owned := 0, 0
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, created, err := db.EnrolDevice(ctx, HashToken(fmt.Sprintf("key:device-%d-%d", round, i)))
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err == nil && created:
					won++
				case errors.Is(err, ErrDeviceOwned):
					owned++
				default:
					t.Errorf("round %d: created=%v err=%v, want a win or ErrDeviceOwned", round, created, err)
				}
			}()
		}
		wg.Wait()
		if c, _ := db.TokenCounts(ctx); won != 1 || owned != 7 || c.Active != 1 {
			t.Fatalf("round %d: %d won, %d refused, %d live; want 1, 7, 1", round, won, owned, c.Active)
		}
		if err := db.RevokeToken(ctx, "phone-"+fmt.Sprintf("%x", liveHash(t, db)[:4])); err != nil {
			t.Fatal(err)
		}
	}
}

// liveHash is the hash of the one live token.
func liveHash(t *testing.T, db *DB) []byte {
	t.Helper()
	var h []byte
	if err := db.Conn.QueryRow(context.Background(), `SELECT hash FROM api_tokens WHERE revoked_at IS NULL`).Scan(&h); err != nil {
		t.Fatal(err)
	}
	return h
}
