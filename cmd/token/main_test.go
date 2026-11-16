package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestAnAppKeyIs32RandomBytesWithoutAColon(t *testing.T) {
	a, err := newAppKey()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newAppKey()
	raw, err := base64.RawURLEncoding.DecodeString(a)
	if err != nil || len(raw) != 32 {
		t.Errorf("key %q: decoded %d bytes, err %v, want 32 and nil", a, len(raw), err)
	}
	if a == b || strings.Contains(a, ":") {
		t.Errorf("keys %q and %q: want different, and no colon: the bearer splits at the last one", a, b)
	}
}

func TestKeyTouchesNoDatabaseAndExcludesTheOtherModes(t *testing.T) {
	// -key succeeds with no database reachable.
	t.Setenv("DATABASE_URL", "postgres://nobody@127.0.0.1:1/none")
	if err := run("", false, "", "", true); err != nil {
		t.Errorf("-key: %v, want nil", err)
	}
	if err := run("phone", false, "", "", true); err == nil {
		t.Error("-key with -new: got nil, want an error: exactly one mode")
	}
	if err := run("", false, "phone", "phone", false); err == nil {
		t.Error("-restore with -revoke: got nil, want an error: exactly one mode")
	}
}
