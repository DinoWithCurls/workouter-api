// Package testdb gives a test its own migrated Postgres database.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"workouter-api/migrations"
)

// New is a new, empty database with every migration applied, dropped when the
// test ends. TEST_DATABASE_URL names a server and a role that may create
// databases; without it the test is skipped. It never touches the database
// the URL names.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		// CI has a database; a test that skips there has stopped testing.
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL not set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	rand.Read(b)
	name := "workouter_test_" + hex.EncodeToString(b)

	ac, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ac.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ac.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
		ac.Close(context.Background())
	})

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	conn, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)

	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, f := range files {
		sql, _ := fs.ReadFile(migrations.FS, f)
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	return conn
}
