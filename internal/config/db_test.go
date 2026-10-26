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

func TestConnectWithoutAURLSaysWhereToPutOne(t *testing.T) {
	t.Setenv(DatabaseURLName, "")
	if _, err := Connect(context.Background()); err == nil || !strings.Contains(err.Error(), DatabaseURLName+" is not set") {
		t.Errorf("%v: want %s is not set", err, DatabaseURLName)
	}
}
