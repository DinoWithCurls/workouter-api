// Command dbmigrate applies the numbered SQL files in migrations/ to the
// database named by DATABASE_URL, in order, exactly once each.
//
//	go run ./cmd/dbmigrate            apply everything not yet applied
//	go run ./cmd/dbmigrate -status    say what is applied and what is pending
//	go run ./cmd/dbmigrate -dry-run   name the files that would run
//
// Why hand-rolled: the whole tool is the schema_migrations table plus a loop.
// Reaching for a migration framework here would add a binary to install on
// every machine that ever touches this database, in exchange for features --
// down-migrations, branching -- that a single-writer project with one
// developer does not have a use for. If that stops being true, the SQL files
// are already in the layout every framework expects.
//
// Each file runs inside its own transaction, so a file that fails leaves the
// database exactly as it was and the version is not recorded. Every file is
// therefore written to be all-or-nothing on its own.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/migrations"
)

type migration struct {
	Version int
	Name    string
	SQL     string
	Sum     string
}

func main() {
	var (
		status = flag.Bool("status", false, "report applied and pending, change nothing")
		dryRun = flag.Bool("dry-run", false, "name what would run, run nothing")
	)
	flag.Parse()

	if err := run(*status, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "dbmigrate:", err)
		os.Exit(1)
	}
}

func run(status, dryRun bool) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}

	all, err := loadAll()
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return errors.New("no .sql files embedded: that is a build problem, not a database problem")
	}

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`", config.RedactURL(url), err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version     int PRIMARY KEY,
			name        text NOT NULL,
			checksum    text NOT NULL,
			applied_at  timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}

	applied := map[int]string{}
	rows, err := conn.Query(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		var sum string
		if err := rows.Scan(&v, &sum); err != nil {
			rows.Close()
			return err
		}
		applied[v] = sum
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	fmt.Println("database:", config.RedactURL(url))

	var pending []migration
	for _, m := range all {
		sum, ok := applied[m.Version]
		switch {
		case !ok:
			pending = append(pending, m)
		case sum != m.Sum:
			// An applied file that has since changed. Not fixed silently: the
			// database no longer matches the file that claims to describe it,
			// and guessing which one is right is how a schema drifts.
			return fmt.Errorf(
				"migration %04d_%s has been edited since it was applied\n"+
					"  recorded checksum %s\n"+
					"  file checksum     %s\n"+
					"An applied migration is history. Write a new numbered file with the change, "+
					"or -- if this database is disposable -- `docker compose down -v` and start clean.",
				m.Version, m.Name, sum[:12], m.Sum[:12])
		}
	}

	if status || dryRun {
		for _, m := range all {
			mark := "pending"
			if _, ok := applied[m.Version]; ok {
				mark = "applied"
			}
			fmt.Printf("  %-8s %04d_%s\n", mark, m.Version, m.Name)
		}
		if len(pending) == 0 {
			fmt.Println("nothing to apply")
		} else if dryRun {
			fmt.Printf("would apply %d\n", len(pending))
		}
		return nil
	}

	if len(pending) == 0 {
		fmt.Println("up to date:", len(all), "migrations applied")
		return nil
	}

	for _, m := range pending {
		fmt.Printf("applying %04d_%s ... ", m.Version, m.Name)
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, m.SQL); err != nil {
			_ = tx.Rollback(ctx)
			fmt.Println("failed")
			return fmt.Errorf("%04d_%s: %w", m.Version, m.Name, err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO schema_migrations (version, name, checksum) VALUES ($1, $2, $3)`,
			m.Version, m.Name, m.Sum); err != nil {
			_ = tx.Rollback(ctx)
			fmt.Println("failed")
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			fmt.Println("failed")
			return err
		}
		fmt.Println("ok")
	}
	fmt.Printf("applied %d\n", len(pending))
	return nil
}

// loadAll reads every embedded .sql file. The name must be NNNN_something.sql:
// the number is the order and the identity, and a file that does not say which
// it is cannot be applied exactly once.
func loadAll() ([]migration, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, err
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		numStr, rest, ok := strings.Cut(strings.TrimSuffix(name, ".sql"), "_")
		if !ok {
			return nil, fmt.Errorf("migration %q is not named NNNN_description.sql", name)
		}
		n, err := strconv.Atoi(numStr)
		if err != nil {
			return nil, fmt.Errorf("migration %q: %q is not a number", name, numStr)
		}
		if prev, dup := seen[n]; dup {
			return nil, fmt.Errorf("two migrations numbered %04d: %s and %s", n, prev, name)
		}
		seen[n] = name
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(body)
		out = append(out, migration{
			Version: n,
			Name:    rest,
			SQL:     string(body),
			Sum:     hex.EncodeToString(sum[:]),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}
