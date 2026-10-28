// Package testdb gives a test, or a command, its own migrated Postgres database.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"workouter-api/migrations"
)

// prefix starts every scratch database's name, whoever made it, so one pattern
// finds whatever a killed run left behind.
const prefix = "workouter_test_"

// URL is the server TEST_DATABASE_URL names: a role that may create databases.
// Without it the test is skipped.
func URL(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		// CI has a database; a test that skips there has stopped testing.
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL not set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set")
	}
	return admin
}

// New is a new, empty database with every migration applied, dropped when the
// test ends. It never touches the database the URL names.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	conn, drop, err := Create(context.Background(), URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
	return conn
}

// Create is a new, empty database with every migration applied, on the server
// adminURL names, and the function that drops it. The database adminURL names
// is only connected to, to issue CREATE and DROP; nothing is written to it.
// The drop does not depend on ctx, so a cancelled run still cleans up, and
// calling it twice is harmless.
func Create(ctx context.Context, adminURL string) (*pgxpool.Pool, func(), error) {
	b := make([]byte, 6)
	rand.Read(b)
	name := prefix + hex.EncodeToString(b)

	ac, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return nil, nil, err
	}
	if _, err := ac.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		ac.Close(ctx)
		return nil, nil, err
	}
	var conn *pgxpool.Pool
	var once sync.Once
	drop := func() {
		once.Do(func() {
			if conn != nil {
				conn.Close()
			}
			ac.Exec(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
			ac.Close(context.Background())
		})
	}

	u, err := url.Parse(adminURL)
	if err != nil {
		drop()
		return nil, nil, err
	}
	u.Path = "/" + name
	if conn, err = pgxpool.New(ctx, u.String()); err != nil {
		drop()
		return nil, nil, err
	}
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		drop()
		return nil, nil, err
	}
	sort.Strings(files)
	for _, f := range files {
		sql, _ := fs.ReadFile(migrations.FS, f)
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			drop()
			return nil, nil, fmt.Errorf("%s: %w", f, err)
		}
	}
	return conn, drop, nil
}
