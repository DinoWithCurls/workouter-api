// Command dbseed loads the JSON files into a migrated database.
//
//	go run ./cmd/dbseed              seed, then report
//	go run ./cmd/dbseed -reset       throw the weeks and digests away first
//	go run ./cmd/dbseed -dry-run     read everything, write nothing, still report
//
// Rewritten 2026-09-07 alongside the schema. It was 559 lines, most of which
// shredded a plan or a log into four tables so the database could reassemble
// it later. Weeks are now stored as the documents they already are, so that
// code is gone; what is left is four inserts and a report.
//
// The report is the part that matters, and it is why this is a command rather
// than a shell script. Two things in it cannot be recovered later:
//
// The six orphaned patternIds are DROPPED (decided 2026-09-04): leg_curl,
// hip_adductor_abductor, chest_press_machine, incline_walk_cycle,
// single_arm_dumbbell_row and dumbbell_romanian_deadlift, all confined to
// weeks 1-2, and the 3-exposure history cap means they could never reach a
// prompt anyway. They are no longer dropped by a foreign key -- a document in
// a jsonb column has no foreign keys -- so they are found by a validation pass
// and PRINTED. A migration that silently discards a fifth of week 1 is
// indistinguishable from one that has a bug, and six weeks later nobody can
// tell which it was.
//
// The §12 counts are measured here and nowhere else: how many logged rows do
// not say what implement their number means, and how many rows have the two
// outcome channels disagreeing. Both are owed by the app, and both are easier
// to argue about with a number.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/load"
	"workouter-api/internal/model"
)

const personID = "default"

func main() {
	var (
		root   = flag.String("root", "..", "the workout folder: the parent of this repo")
		reset  = flag.Bool("reset", false, "delete weeks and digests before seeding")
		dryRun = flag.Bool("dry-run", false, "read and report, write nothing")
	)
	flag.Parse()

	if err := run(*root, *reset, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "dbseed:", err)
		os.Exit(1)
	}
}

// report is what the run learned. Printed at the end rather than streamed,
// because the useful question is "what did the whole migration do", and that
// answer is unreadable interleaved with three hundred insert lines.
type report struct {
	implements   int
	movements    int
	loadPatterns int
	weeks        int
	skipped      int

	// orphans counts references to a patternId that is not in the library,
	// per kind ("plan" or "log"). These rows are stored inside the document
	// and will never resolve; the context builder skips them.
	orphans map[string]map[string]int

	loggedRows  int
	noImplement int

	completedFalse   int
	couldNotComplete int
	// Rows where `completed` is true and difficulty says "couldn't complete".
	// Two channels disagreeing. Reported, never reconciled: guessing which one
	// he meant is exactly the judgement the store exists to keep out.
	outcomeDisagrees []string
	withoutSets      int
}

func run(root string, reset, dryRun bool) error {
	_ = config.LoadEnvFile(".env")

	paths := load.Paths{Root: root}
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
	plans, logs, err := load.Weeks(paths)
	if err != nil {
		return fmt.Errorf("weeks: %w", err)
	}

	rep := inspect(lib, plans, logs)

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

	if dryRun {
		rep.implements = len(gym.Implements)
		rep.movements = len(lib.Patterns)
		rep.weeks = len(files)
		printReport(rep, true)
		return nil
	}

	if reset {
		for _, stmt := range []string{`DELETE FROM week_digests`, `DELETE FROM weeks`} {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("reset: %w", err)
			}
		}
		fmt.Println("reset: weeks and digests deleted")
	}

	// --- drift. `implements` and `movements` are append-only, so a row that
	// already exists and no longer matches its file is not something a re-seed
	// can fix: ON CONFLICT DO NOTHING skips it and says nothing, and every load
	// check downstream then runs against a ladder the file no longer describes.
	// Adding a rung to gym-profile.json and reseeding looked like it worked and
	// changed nothing -- review_doc item 6.
	//
	// Reported, never repaired. Repairing it means an UPDATE on an append-only
	// table, which the trigger refuses and the hard rule refuses louder; the
	// honest move is to fail and say exactly which fields differ, so the fix is
	// a migration someone wrote on purpose.
	if err := reportDrift(ctx, conn, lib, gym); err != nil {
		return err
	}

	// --- implements. Append-only: a changed ladder is a new rung, not an
	// UPDATE, so a re-run is DO NOTHING and nothing else.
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

	// --- movements, with gym-profile.movements absorbed as the implements
	// array. A pattern the gym profile does not mention gets an empty array
	// rather than being skipped: the library is the authority on what exists,
	// the profile only on how it can be loaded HERE.
	for _, p := range lib.Patterns {
		cues, err := json.Marshal(p.Cues)
		if err != nil {
			return fmt.Errorf("movement %s cues: %w", p.ID, err)
		}
		if p.Cues == nil {
			cues = []byte(`[]`)
		}
		tag, err := conn.Exec(ctx, `
			INSERT INTO movements (id, muscle, name, implements, spot_it, youtube, cues)
			VALUES ($1, $2, $3, $4::text[], $5, $6, $7::jsonb)
			ON CONFLICT (id) DO NOTHING`,
			p.ID, p.Muscle, p.Name, textArray(gym.Movements[p.ID]),
			nilIfEmpty(p.SpotIt), nilIfEmpty(p.Youtube), string(cues))
		if err != nil {
			return fmt.Errorf("movement %s: %w", p.ID, err)
		}
		rep.movements += int(tag.RowsAffected())
	}

	// --- load patterns. A separate table and a separate loop because
	// `movements` is DO NOTHING on conflict: a label added to the library after
	// a movement's row exists would never land if it were a column on it. Here
	// a new label is a new row, which inserts on a re-run without touching what
	// is already there. That is the same append-only shape, and it is the
	// reason review_doc item 6 does not bite this data.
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

	// --- the person. Not append-only: the profile is a living document. A
	// re-seed lands an edit made in the file, but never over one made in the
	// app (0009): that row says source = 'app', and the file stops being its
	// source of truth.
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

	// --- the weeks, verbatim. Everything on disk is history he actually
	// trained, so it is 'migrated' by definition; nothing this system writes
	// ever comes from this folder.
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

// inspect reads the weeks without writing anything: orphaned patternIds, and
// the §12 counts the app owes a fix for.
func inspect(lib model.Library, plans map[int]model.Plan, logs map[int]model.Log) report {
	known := lib.ByID()
	rep := report{orphans: map[string]map[string]int{}}

	note := func(kind, id string) {
		if _, ok := rep.orphans[kind]; !ok {
			rep.orphans[kind] = map[string]int{}
		}
		rep.orphans[kind][id]++
	}

	for _, w := range load.SortedWeeks(plans) {
		for _, d := range plans[w].Days {
			for _, e := range d.Exercises {
				if _, ok := known[e.PatternID]; !ok {
					note("plan", e.PatternID)
				}
			}
		}
	}

	for _, w := range load.SortedWeeks(logs) {
		for _, d := range logs[w].Days {
			for _, e := range d.Exercises {
				if _, ok := known[e.PatternID]; !ok {
					note("log", e.PatternID)
				}
				rep.loggedRows++
				if e.Implement == "" {
					rep.noImplement++
				}
				if !e.Completed {
					rep.completedFalse++
				}
				if e.Difficulty == "couldn't complete" {
					rep.couldNotComplete++
					if e.Completed {
						rep.outcomeDisagrees = append(rep.outcomeDisagrees,
							fmt.Sprintf("week %d day %d %s", w, d.DayNumber, e.PatternID))
					}
				}
				if e.CompletedWithoutSets {
					rep.withoutSets++
				}
			}
		}
	}
	return rep
}

// requireSchema fails with the command to run rather than with a missing-table
// error from three inserts later.
func requireSchema(ctx context.Context, conn *pgx.Conn) error {
	want := []string{"implements", "movements", "movement_load_patterns", "person", "weeks", "week_digests", "rules"}
	var missing []string
	for _, t := range want {
		var exists bool
		if err := conn.QueryRow(ctx,
			`SELECT to_regclass($1::text) IS NOT NULL`, t).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			missing = append(missing, t)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("schema is missing %s: run `go run ./cmd/dbmigrate` first",
			strings.Join(missing, ", "))
	}
	return nil
}

func printReport(r report, dryRun bool) {
	head := "seeded"
	if dryRun {
		head = "would seed"
	}
	fmt.Println()
	fmt.Printf("%s: %d implements, %d movements (%d load patterns), 1 person, %d weeks\n",
		head, r.implements, r.movements, r.loadPatterns, r.weeks)
	if r.skipped > 0 {
		fmt.Printf("  %d weeks already present, left alone (use -reset to reload)\n", r.skipped)
	}

	fmt.Println()
	fmt.Println("dropped patternIds -- referenced by a week, absent from the library.")
	fmt.Println("These rows stay inside the stored document and never resolve.")
	if len(r.orphans) == 0 {
		fmt.Println("  none. If you expected six, that is a bug, not a policy.")
	}
	for _, kind := range []string{"plan", "log"} {
		ids := r.orphans[kind]
		if len(ids) == 0 {
			continue
		}
		names := make([]string, 0, len(ids))
		for id := range ids {
			names = append(names, id)
		}
		sort.Strings(names)
		fmt.Printf("  in %ss:\n", kind)
		for _, id := range names {
			fmt.Printf("    %-32s %d references\n", id, ids[id])
		}
	}

	fmt.Println()
	fmt.Println("§12, measured:")
	fmt.Printf("  %d of %d logged rows do not say what implement their number means.\n",
		r.noImplement, r.loggedRows)
	fmt.Println("    The rung check cannot run on those, and ladder_state cannot be built.")
	fmt.Printf("  completed:false        %d rows\n", r.completedFalse)
	fmt.Printf("  difficulty \"couldn't complete\"  %d rows\n", r.couldNotComplete)
	fmt.Printf("  finished but not counted       %d rows\n", r.withoutSets)
	if len(r.outcomeDisagrees) > 0 {
		fmt.Printf("  the two outcome channels DISAGREE on %d rows:\n", len(r.outcomeDisagrees))
		for _, s := range r.outcomeDisagrees {
			fmt.Println("    ", s)
		}
		fmt.Println("    Stored as found. One outcome channel is still owed by the app.")
	}
	fmt.Println()
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// numericArray renders a Postgres array literal. The value is cast to
// numeric[] in the statement rather than encoded by the driver, because an
// exact weight that round-trips through a float is the one bug this column
// type exists to prevent.
func numericArray(xs []float64) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, strconv.FormatFloat(x, 'f', -1, 64))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func textArray(xs []string) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, `"`+strings.ReplaceAll(x, `"`, `\"`)+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nilIfZero(x float64) *float64 {
	if x == 0 {
		return nil
	}
	return &x
}

// reportDrift compares what the files say against what the store already holds,
// for the two append-only tables, and fails if they disagree.
//
// A new row is not drift -- that is the additive case these tables are built
// for, and the inserts below handle it. Drift is a row that exists and differs.
func reportDrift(ctx context.Context, conn *pgx.Conn, lib model.Library, gym model.GymProfile) error {
	var diffs []string

	rows, err := conn.Query(ctx, `SELECT id, label, basis, rungs, beyond_step, inverted FROM implements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	stored := map[string]model.Implement{}
	for rows.Next() {
		var id string
		var im model.Implement
		var beyond *float64
		if err := rows.Scan(&id, &im.Label, &im.Basis, &im.Rungs, &beyond, &im.Inverted); err != nil {
			rows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		if beyond != nil {
			im.BeyondStep = *beyond
		}
		stored[id] = im
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, id := range sortedKeys(gym.Implements) {
		was, ok := stored[id]
		if !ok {
			continue
		}
		f := gym.Implements[id]
		if !sameFloats(was.Rungs, f.Rungs) {
			diffs = append(diffs, fmt.Sprintf("implement %s: rungs stored %v, file %v", id, was.Rungs, f.Rungs))
		}
		if was.BeyondStep != f.BeyondStep {
			diffs = append(diffs, fmt.Sprintf("implement %s: beyondStep stored %v, file %v", id, was.BeyondStep, f.BeyondStep))
		}
		if was.Inverted != f.Inverted {
			diffs = append(diffs, fmt.Sprintf("implement %s: inverted stored %v, file %v", id, was.Inverted, f.Inverted))
		}
	}

	mrows, err := conn.Query(ctx, `SELECT id, muscle, name, implements FROM movements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	type mrow struct {
		muscle, name string
		implements   []string
	}
	storedM := map[string]mrow{}
	for mrows.Next() {
		var id string
		var m mrow
		if err := mrows.Scan(&id, &m.muscle, &m.name, &m.implements); err != nil {
			mrows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		storedM[id] = m
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, p := range lib.Patterns {
		was, ok := storedM[p.ID]
		if !ok {
			continue
		}
		if was.muscle != p.Muscle {
			diffs = append(diffs, fmt.Sprintf("movement %s: muscle stored %q, file %q", p.ID, was.muscle, p.Muscle))
		}
		if was.name != p.Name {
			diffs = append(diffs, fmt.Sprintf("movement %s: name stored %q, file %q", p.ID, was.name, p.Name))
		}
		if !sameStrings(was.implements, gym.Movements[p.ID]) {
			diffs = append(diffs, fmt.Sprintf("movement %s: implements stored %v, file %v",
				p.ID, was.implements, gym.Movements[p.ID]))
		}
	}

	if len(diffs) == 0 {
		return nil
	}
	sort.Strings(diffs)
	return fmt.Errorf("the files and the store disagree on %d field(s), and these tables are\nappend-only so a re-seed cannot reconcile them:\n\n  %s\n\nWrite a migration, or start clean:\n  docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed",
		len(diffs), strings.Join(diffs, "\n  "))
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
