package main

import (
	"strings"
	"testing"

	"workouter-api/internal/store"
)

func TestListenCheck(t *testing.T) {
	none := store.TokenCounts{}
	allRevoked := store.TokenCounts{Ever: 1}
	live := store.TokenCounts{Ever: 1, Active: 1}
	for _, c := range []struct {
		name    string
		addr    string
		trust   bool
		key     bool
		counts  store.TokenCounts
		wantErr string // a fragment of the refusal, "" to start
		wantLog string // a fragment of the warning, "" for none
	}{
		{"loopback, nothing minted", "127.0.0.1:8080", false, false, none, "", "loopback only"},
		{"loopback, all revoked", "localhost:8080", false, false, allRevoked, "", "revoked"},
		{"public address, no token, no key", ":8080", false, false, none, "refusing to listen", ""},
		{"public address, a live token", ":8080", false, false, live, "", ""},
		{"behind a proxy, no key, no token", "127.0.0.1:8080", true, false, none, "WORKOUTER_APP_KEY", ""},
		{"behind a proxy, no key, all revoked", "127.0.0.1:8080", true, false, allRevoked, "WORKOUTER_APP_KEY", ""},
		{"behind a proxy, no key, a live token", "127.0.0.1:8080", true, false, live, "", ""},
		{"behind a proxy, key, no device yet", "127.0.0.1:8080", true, true, none, "", "the first request with the app key enrols it"},
		{"behind a proxy, key, device revoked", "127.0.0.1:8080", true, true, allRevoked, "", "no device enrolled"},
		{"behind a proxy, key, enrolled", "127.0.0.1:8080", true, true, live, "", ""},
		{"public address, key, no device yet", ":8080", false, true, none, "", "no device enrolled"},
	} {
		t.Run(c.name, func(t *testing.T) {
			warn, err := listenCheck(c.addr, c.trust, c.key, c.counts)
			if (c.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.wantErr)) {
				t.Fatalf("err %v, want one containing %q", err, c.wantErr)
			}
			if !strings.Contains(warn, c.wantLog) || (c.wantLog == "") != (warn == "") {
				t.Errorf("warning %q, want one containing %q", warn, c.wantLog)
			}
		})
	}
}
