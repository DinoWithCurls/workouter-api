// Package seed loads the JSON inputs (movement library, gym profile, user
// profile, stored plans and logs) into a migrated database and reports what it
// found. cmd/dbseed is a thin wrapper around Run.
//
// Weeks are stored as the documents they already are, verbatim. The report is
// the reason this is code rather than a shell script: two things in it cannot
// be recovered later.
//
// Movement ids that a stored week references but the library no longer has are
// not dropped by a foreign key (a document in a jsonb column has none), so a
// validation pass finds them and prints them. A migration that silently
// discards part of a week is indistinguishable from one that has a bug.
//
// The logged-row counts (rows with no implement, rows whose two outcome
// channels disagree) are measured here and nowhere else.
package seed

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/load"
)

const personID = "default"

// Options says where the inputs are and what to do with them.
type Options struct {
	// Root is the data folder: the parent of this repo by default.
	Root string
	// Reset deletes weeks and digests before seeding.
	Reset bool
	// DryRun reads and reports, and writes nothing.
	DryRun bool
}

// Run seeds the database named by DATABASE_URL and prints the report.
func Run(o Options) error {
	_ = config.LoadEnvFile(".env")

	paths := load.Paths{Root: o.Root}
	lib, err := load.Library(paths)
	if err != nil {
		return fmt.Errorf("movement library: %w", err)
	}
	gym, err := load.GymProfile(paths)
	if err != nil {
		return fmt.Errorf("gym profile: %w", err)
	}
	profileRaw, err := load.UserProfile(paths)
	if err != nil {
		return fmt.Errorf("user profile: %w", err)
	}
	if !json.Valid(profileRaw) {
		return fmt.Errorf("user profile is not valid JSON")
	}
	files, err := load.WeekFiles(paths)
	if err != nil {
		return fmt.Errorf("weeks: %w", err)
	}
	files, untrained := trainedOnly(files)
	plans, logs, err := load.Weeks(paths)
	if err != nil {
		return fmt.Errorf("weeks: %w", err)
	}

	rep := inspect(lib, plans, logs)
	rep.untrained = untrained

	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`",
			config.RedactURL(url), err)
	}
	defer conn.Close(ctx)

	if err := requireSchema(ctx, conn); err != nil {
		return err
	}
	fmt.Println("database:", config.RedactURL(url))

	if o.DryRun {
		rep.implements = len(gym.Implements)
		rep.movements = len(lib.Patterns)
		rep.weeks = len(files)
		printReport(rep, true)
		return nil
	}

	if o.Reset {
		for _, stmt := range []string{`DELETE FROM week_digests`, `DELETE FROM weeks`} {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("reset: %w", err)
			}
		}
		fmt.Println("reset: weeks and digests deleted")
	}

	// Drift. `implements`, and `movements.id`, `muscle` and `implements`, are
	// append-only, so a row that already exists and no longer matches its file
	// is not something a re-seed can fix: ON CONFLICT DO NOTHING skips it
	// silently, and every load check downstream then runs against a ladder the
	// file no longer describes.
	//
	// Reported, never repaired. Repairing it means an UPDATE the trigger
	// refuses; the honest move is to fail and say exactly which fields differ,
	// so the fix is a migration written on purpose. A movement's display text is
	// the exception and is updated below. This runs first, so a refusal leaves
	// the store untouched.
	if err := reportDrift(ctx, conn, lib, gym); err != nil {
		return err
	}

	// Implements. Append-only: a changed ladder is a new rung, not an UPDATE,
	// so a re-run is DO NOTHING and nothing else.
	for _, id := range sortedKeys(gym.Implements) {
		im := gym.Implements[id]
		tag, err := conn.Exec(ctx, `
			INSERT INTO implements (id, label, basis, note, rungs, beyond_step, inverted)
			VALUES ($1, $2, $3, $4, $5::numeric(6,2)[], $6, $7)
			ON CONFLICT (id) DO NOTHING`,
			id, im.Label, im.Basis, nilIfEmpty(im.Note),
			numericArray(im.Rungs), nilIfZero(im.BeyondStep), im.Inverted)
		if err != nil {
			return fmt.Errorf("implement %s: %w", id, err)
		}
		rep.implements += int(tag.RowsAffected())
	}

	// Movements, with gym-profile.movements absorbed as the implements array. A
	// pattern the gym profile does not mention gets an empty array rather than
	// being skipped: the library is the authority on what exists, the profile
	// only on how it can be loaded here.
	for _, p := range lib.Patterns {
		cues, err := cuesJSON(p.Cues)
		if err != nil {
			return fmt.Errorf("movement %s cues: %w", p.ID, err)
		}
		rom, err := romVariantsJSON(p.RomVariants)
		if err != nil {
			return fmt.Errorf("movement %s rom variants: %w", p.ID, err)
		}
		tag, err := conn.Exec(ctx, `
			INSERT INTO movements (id, muscle, name, implements, spot_it, youtube, cues, rom_variants, default_rom_variant)
			VALUES ($1, $2, $3, $4::text[], $5, $6, $7::jsonb, $8::jsonb, $9)
			ON CONFLICT (id) DO NOTHING`,
			p.ID, p.Muscle, p.Name, textArray(gym.Movements[p.ID]),
			nilIfEmpty(p.SpotIt), nilIfEmpty(p.Youtube), cues, rom, nilIfEmpty(p.DefaultRomVariant))
		if err != nil {
			return fmt.Errorf("movement %s: %w", p.ID, err)
		}
		rep.movements += int(tag.RowsAffected())
	}

	// Display text is the part of a movement the file may change after the row
	// exists. One line per movement, printed as it happens.
	updated, err := syncDisplayText(ctx, conn, lib)
	if err != nil {
		return err
	}
	for _, line := range updated {
		fmt.Println(line)
	}

	// Load patterns. A separate table and a separate loop because `movements`
	// is DO NOTHING on conflict: a label added to the library after a
	// movement's row exists would never land if it were a column on it. Here a
	// new label is a new row, which inserts on a re-run without touching what is
	// already there.
	for _, p := range lib.Patterns {
		for _, lp := range p.LoadPatterns {
			tag, err := conn.Exec(ctx, `
				INSERT INTO movement_load_patterns (movement_id, pattern)
				VALUES ($1, $2)
				ON CONFLICT (movement_id, pattern) DO NOTHING`, p.ID, lp)
			if err != nil {
				return fmt.Errorf("movement %s load pattern %s: %w", p.ID, lp, err)
			}
			rep.loadPatterns += int(tag.RowsAffected())
		}
	}

	// The person. Not append-only: the profile is a living document. A re-seed
	// lands an edit made in the file, but never over one made in the app: that
	// row says source = 'app', and the file stops being its source of truth.
	tag, err := conn.Exec(ctx, `
		INSERT INTO person (id, profile) VALUES ($1, $2::jsonb)
		ON CONFLICT (id) DO UPDATE SET profile = EXCLUDED.profile, updated_at = now()
		WHERE person.source = 'file'`,
		personID, string(profileRaw))
	if err != nil {
		return fmt.Errorf("person: %w", err)
	}
	if tag.RowsAffected() == 0 {
		fmt.Println("person: edited in the app since; user-profile.json NOT applied (GET /v1/profile is current)")
	}

	// The weeks, verbatim. What is loaded is history that was actually trained
	// (trainedOnly), so it is 'migrated' by definition; nothing this system
	// writes ever comes from this folder.
	for _, f := range files {
		tag, err := conn.Exec(ctx, `
			INSERT INTO weeks (week, kind, source, doc)
			VALUES ($1, $2, 'migrated', $3::jsonb)
			ON CONFLICT (week, kind) DO NOTHING`,
			f.Week, f.Kind, string(f.Raw))
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		if tag.RowsAffected() == 0 {
			rep.skipped++
		} else {
			rep.weeks++
		}
	}

	printReport(rep, false)
	return nil
}

// trainedOnly keeps the weeks that were trained: every log, and a plan only
// beside its week's log. A plan on disk with no log is a week not trained yet,
// and loading it as 'migrated' would mark it trained, which refuses planning
// it. It is returned by name, to be reported.
func trainedOnly(files []load.WeekFile) ([]load.WeekFile, []string) {
	logged := map[int]bool{}
	for _, f := range files {
		if f.Kind == "log" {
			logged[f.Week] = true
		}
	}
	var keep []load.WeekFile
	var untrained []string
	for _, f := range files {
		if f.Kind == "plan" && !logged[f.Week] {
			untrained = append(untrained, f.Name)
			continue
		}
		keep = append(keep, f)
	}
	return keep, untrained
}
