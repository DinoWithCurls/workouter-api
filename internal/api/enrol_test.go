package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"workouter-api/internal/ingest"
	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
)

const appKey = "app-key-from-the-build"

// withKey sets the app key on the Server.
func withKey(s *Server) { s.AppKey = appKey }

// live and rows are the memStore's tokens that work and that exist.
func (m *memStore) live() (live, rows int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tokens {
		rows++
		if t.RevokedAt == nil {
			live++
		}
	}
	return live, rows
}

func TestTheFirstDeviceWithTheAppKeyEnrolsAndIsThenKnown(t *testing.T) {
	var buf bytes.Buffer
	m, _, srv, _ := setupWith(t, "", func(s *Server) { withKey(s); s.Log = slog.New(slog.NewJSONHandler(&buf, nil)) })

	for i := 0; i < 2; i++ {
		if c, _, _ := get(t, srv, appKey+":a1b2c3"); c != 200 {
			t.Fatalf("request %d from the phone: %d, want 200", i+1, c)
		}
		if live, rows := m.live(); live != 1 || rows != 1 {
			t.Fatalf("after request %d: %d live of %d rows, want 1 of 1", i+1, live, rows)
		}
	}
	lines := strings.Count(buf.String(), `"enrolled device `)
	if lines != 1 {
		t.Errorf("%d enrol lines, want 1: only the request that wrote the row logs it:\n%s", lines, buf.String())
	}
	if !strings.Contains(buf.String(), `"level":"WARN","msg":"enrolled device `) || !strings.Contains(buf.String(), ` phone-`) {
		t.Errorf("the enrol line is not a warning:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), appKey) {
		t.Errorf("the log carries the app key:\n%s", buf.String())
	}
	if strings.Contains(buf.String(), "a1b2c3") {
		t.Errorf("the log carries the device ID:\n%s", buf.String())
	}
}

func TestOnlyOneDeviceOwnsTheAPIUntilItIsRevoked(t *testing.T) {
	m, _, srv, _ := setupWith(t, "", withKey)
	phone, other := appKey+":phone", appKey+":other"
	if c, _, _ := get(t, srv, phone); c != 200 {
		t.Fatalf("first device: %d, want 200", c)
	}
	if c, _, _ := get(t, srv, other); c != 401 {
		t.Errorf("a second device with the right key: %d, want 401", c)
	}
	if live, rows := m.live(); live != 1 || rows != 1 {
		t.Errorf("%d live of %d rows after a refused device, want 1 of 1", live, rows)
	}

	m.revoke(phone)
	if c, _, _ := get(t, srv, other); c != 200 {
		t.Errorf("a new device after the revoke: %d, want 200", c)
	}
	if c, _, _ := get(t, srv, phone); c != 401 {
		t.Errorf("the revoked phone once another device owns the API: %d, want 401", c)
	}
}

func TestARevokedPhoneStaysOutEvenWhenNoOtherDeviceHoldsTheAPI(t *testing.T) {
	m, _, srv, _ := setupWith(t, "", withKey)
	phone := appKey + ":phone"
	get(t, srv, phone)
	m.revoke(phone)
	for i := 0; i < 2; i++ {
		if c, _, _ := get(t, srv, phone); c != 401 {
			t.Errorf("revoked phone, request %d: %d, want 401: a lost phone must not re-enrol", i+1, c)
		}
	}
	if live, rows := m.live(); live != 0 || rows != 1 {
		t.Errorf("%d live of %d rows, want 0 of 1: the revoked row stays revoked", live, rows)
	}
	if c, _, _ := get(t, srv, appKey+":new-phone"); c != 200 {
		t.Errorf("a new device after the revoke: %d, want 200", c)
	}
}

func TestWithAnAppKeyV1IsNeverOpenAndAWrongKeyEnrolsNothing(t *testing.T) {
	m, _, srv, _ := setupWith(t, "", withKey)
	for _, tok := range []string{
		"",               // no bearer at all
		"anything",       // no colon
		appKey,           // the key alone, no device
		appKey + ":",     // an empty device ID
		"wrong-key:dev",  // a wrong key
		appKey + "x:dev", // a key that only starts like it
		appKey[:len(appKey)-1] + ":dev",
		":dev",          // no key
		appKey + ":a:b", // the split is at the last colon: the key would be "key:a"
		"x" + appKey + ":dev",
	} {
		if c, _, _ := get(t, srv, tok); c != 401 {
			t.Errorf("token %q: %d, want 401: nothing was ever minted, but a key is set", tok, c)
		}
	}
	if _, rows := m.live(); rows != 0 {
		t.Errorf("%d rows after only wrong tokens, want 0", rows)
	}
	if c, _, _ := call(t, srv, "GET", "/healthz", "", ""); c != 200 {
		t.Errorf("healthz needs no token: %d, want 200", c)
	}
}

func TestWithoutAnAppKeyTheKeyShapedTokenEnrolsNothing(t *testing.T) {
	m, _, srv, _ := setup(t, "")
	if c, _, _ := get(t, srv, appKey+":dev"); c != 200 {
		t.Errorf("no key, nothing minted: %d, want 200: open as before", c)
	}
	if _, rows := m.live(); rows != 0 {
		t.Errorf("%d rows, want 0: no key is set, so nothing enrols", rows)
	}
	m.mint("tok-phone", "phone")
	m.revoke("tok-phone")
	if c, _, _ := get(t, srv, appKey+":dev"); c != 401 {
		t.Errorf("no key, every token revoked: %d, want 401", c)
	}
	if c, _, _ := get(t, srv, ":dev"); c != 401 {
		t.Errorf("no key set, an empty key and a device: %d, want 401: an empty key matches nothing", c)
	}
	if live, _ := m.live(); live != 0 {
		t.Errorf("%d live, want 0: no key is set, so nothing enrols", live)
	}
}

func TestAMintedTokenStillWorksWithTheKeySetAndHoldsThePlace(t *testing.T) {
	_, _, srv, _ := setupWith(t, "tok-phone", withKey)
	if c, _, _ := get(t, srv, "tok-phone"); c != 200 {
		t.Errorf("a minted token with the key set: %d, want 200", c)
	}
	if c, _, _ := get(t, srv, appKey+":dev"); c != 401 {
		t.Errorf("a device with the key while a minted token is live: %d, want 401", c)
	}
}

func TestWrongKeysAreSlowedLikeAnyWrongToken(t *testing.T) {
	_, _, srv, _ := setupWith(t, "", func(s *Server) { withKey(s); s.Now = newClock().Now })
	for i := 0; i < BadAuthBurst; i++ {
		if c, _, _ := get(t, srv, fmt.Sprintf("guess-%d:dev", i)); c != 401 {
			t.Fatalf("guess %d: %d, want 401", i, c)
		}
	}
	if c, _, _ := get(t, srv, "guess-again:dev"); c != 429 {
		t.Errorf("a guess after %d failures: %d, want 429", BadAuthBurst, c)
	}
	if c, _, _ := get(t, srv, appKey+":phone"); c != 200 {
		t.Errorf("the right key from the same address: %d, want 200: guesses must not lock the phone out", c)
	}
}

// A phone fires several reads when it starts. On the real store they race to
// enrol, and the answer is one row and every request let through.
func TestAPhonesFirstRequestsAtOnceMakeOneRowAndAllSucceed(t *testing.T) {
	db := store.New(testdb.New(t))
	var logs bytes.Buffer
	s := &Server{Store: db, AppKey: appKey, Log: slog.New(slog.NewTextHandler(&logs, nil)),
		Ingest: func(context.Context) (ingest.Counts, error) { return ingest.Counts{}, nil }}
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	for round := 0; round < 3; round++ {
		device := fmt.Sprintf("%s:android-%d", appKey, round)
		const n = 10
		codes := make([]int, n)
		var wg sync.WaitGroup
		for i := range codes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i], _, _ = get(t, srv, device)
			}()
		}
		wg.Wait()
		for i, c := range codes {
			if c != 200 {
				t.Errorf("round %d, request %d: %d, want 200", round, i, c)
			}
		}
		if c, _ := db.TokenCounts(t.Context()); c.Ever != round+1 || c.Active != 1 {
			t.Fatalf("round %d: %+v, want ever %d, active 1", round, c, round+1)
		}
		if c, _, _ := get(t, srv, fmt.Sprintf("%s:intruder-%d", appKey, round)); c != 401 {
			t.Errorf("round %d: another device: %d, want 401", round, c)
		}
		if err := db.RevokeToken(t.Context(), fmt.Sprintf("phone-%x", store.HashToken(device)[:4])); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(logs.String(), "enrolled device"); n != 3 {
		t.Errorf("%d enrol lines for 3 phones, want 3: the requests that lost the race write nothing and log nothing", n)
	}
}
