package config

import (
	"context"
	"strings"
	"testing"
)

func TestConnectNamesTheDatabaseWithoutItsPassword(t *testing.T) {
	t.Setenv(DatabaseURLName, "postgres://coach:s3cret@127.0.0.1:1/workouter?connect_timeout=2")
	_, err := Connect(context.Background())
	if err == nil {
		t.Fatal("connected to a closed port: want an error naming the database")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || !strings.Contains(msg, "postgres://coach:***@127.0.0.1:1/workouter") ||
		!strings.Contains(msg, "docker compose up -d") {
		t.Errorf("%q: want the redacted URL and how to start the database", msg)
	}
}

func TestDatabaseNameIsTheNameAlone(t *testing.T) {
	for _, c := range []struct{ name, url, want string }{
		{"with a password and options", "postgres://coach:s3cret@127.0.0.1:5433/workouter?sslmode=disable", "workouter"},
		{"a scratch database", "postgres://coach@db.example/workouter_first", "workouter_first"},
		{"no name", "postgres://coach:s3cret@127.0.0.1:5433", ""},
		{"not a URL", "%zz", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := DatabaseName(c.url); got != c.want {
				t.Errorf("DatabaseName(%q) = %q, want %q", c.url, got, c.want)
			}
		})
	}
}

func TestConnectWithoutAURLSaysWhereToPutOne(t *testing.T) {
	t.Setenv(DatabaseURLName, "")
	if _, err := Connect(context.Background()); err == nil || !strings.Contains(err.Error(), DatabaseURLName+" is not set") {
		t.Errorf("%v: want %s is not set", err, DatabaseURLName)
	}
}
