// Command dbseed loads the JSON files into a migrated database.
//
//	go run ./cmd/dbseed              seed, then report
//	go run ./cmd/dbseed -reset       throw away plans, logs and digests first
//	go run ./cmd/dbseed -dry-run     read everything, write nothing, still report
//
// Two things about this command are not obvious.
//
// It is not idempotent by accident. `movements`, `implements` and their join
// are append-only at the database level, so re-seeding them is ON CONFLICT DO
// NOTHING and nothing else -- a changed movement name is a NEW row's problem,
// not an UPDATE. The history tables are not append-only, so -reset exists to
// clear them; without it a second run conflicts loudly rather than quietly
// producing duplicates.
//
// The six orphaned patternIds are DROPPED (decided 2026-09-04). They are
// leg_curl, hip_adductor_abductor, chest_press_machine, incline_walk_cycle,
// single_arm_dumbbell_row and dumbbell_romanian_deadlift, all confined to
// weeks 1-2, and the 3-exposure history cap means they could never reach a
// prompt anyway. The alternative was a movement_lineage table mapping them
// forward; that was rejected as a table earning its place against a rename
// that has not happened yet. Every dropped row is COUNTED AND PRINTED. A
// migration that silently discards a fifth of week 1 is indistinguishable
// from one that has a bug, and six weeks later nobody can tell which it was.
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
		reset  = flag.Bool("reset", false, "delete plans, logs, digests and ladder state before seeding")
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
	pairs        int
	plans        int
	planSlots    int
	logs         int
	logExercises int
	logSets      int
	// dropped counts skipped rows per unknown patternId, per file kind.
	droppedPlan map[string]int
	droppedLog  map[string]int
	// noImplement is the §12 gap, counted: logged rows whose number does not
	// say what it means. The rung check cannot run on these.
	noImplement int
	loggedRows  int
	// The §12 finding, counted rather than asserted.
	completedFalse   int
	couldNotComplete int
	// Rows where `completed` is true and difficulty says "couldn't complete".
	// Two channels disagreeing. Not reconciled here; reported.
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
	plans, logs, err := load.Weeks(paths)
	if err != nil {
		return fmt.Errorf("plans and logs: %w", err)
	}

	known := lib.ByID()
	rep := report{droppedPlan: map[string]int{}, droppedLog: map[string]int{}}

	// The library and the gym profile must agree before anything is written.
	// They do today; the check is here because they have disagreed before, and
	// a movement with no implements is a movement whose loads can never be
	// checked against a rung.
	var orphanGym []string
	for id := range gym.Movements {
		if _, ok := known[id]; !ok {
			orphanGym = append(orphanGym, id)
		}
	}
	if len(orphanGym) > 0 {
		sort.Strings(orphanGym)
		return fmt.Errorf("gym-profile.movements names %d patternIds the library does not have: %s",
			len(orphanGym), strings.Join(orphanGym, ", "))
	}

	if dryRun {
		fmt.Println("dry run: nothing will be written")
	}

	ctx := context.Background()
	var conn *pgx.Conn
	var tx pgx.Tx
	if !dryRun {
		url, err := config.DatabaseURL()
		if err != nil {
			return err
		}
		conn, err = pgx.Connect(ctx, url)
		if err != nil {
			return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`",
				config.RedactURL(url), err)
		}
		defer conn.Close(ctx)
		fmt.Println("database:", config.RedactURL(url))

		if err := requireSchema(ctx, conn); err != nil {
			return err
		}

		// One transaction for the whole seed. A half-migrated database is
		// worse than an empty one: it looks usable.
		tx, err = conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after a successful commit
	}

	exec := func(sql string, args ...any) error {
		if dryRun {
			return nil
		}
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}

	if reset && !dryRun {
		// Order matters only for readability -- the FKs cascade -- but naming
		// each table is deliberate. A TRUNCATE with CASCADE would also empty
		// whatever gets added later, silently.
		for _, t := range []string{"week_digests", "ladder_state", "log_sets", "log_exercises",
			"log_day_notes", "logs", "plan_slots", "plans", "bodyweight_log"} {
			if err := exec("DELETE FROM " + t); err != nil {
				return fmt.Errorf("reset %s: %w", t, err)
			}
		}
		fmt.Println("reset: history tables emptied")
	}

	// ---- implements ------------------------------------------------------
	implNames := make([]string, 0, len(gym.Implements))
	for id := range gym.Implements {
		implNames = append(implNames, id)
	}
	sort.Strings(implNames)
	for _, id := range implNames {
		im := gym.Implements[id]
		// `inverted` is only present on assist_stack, where a smaller number is
		// a harder set. model.Implement does not carry it yet, so it is read
		// from the id until the type catches up.
		inverted := id == "assist_stack"
		// Rungs go over as a numeric[] literal rather than a Go slice. A
		// []float64 is sent as float8[], and Postgres has no assignment cast
		// from float8[] to numeric[] -- which would fail here as a type error
		// about arrays, three layers from the actual cause. Rungs are exact
		// weights; float8 is the wrong type for them twice over.
		if err := exec(`
			INSERT INTO implements (id, label, basis, note, rungs, beyond_step, inverted)
			VALUES ($1, $2, $3, NULLIF($4, ''), $5::numeric[], $6, $7)
			ON CONFLICT (id) DO NOTHING`,
			id, im.Label, im.Basis, im.Note, numericArray(im.Rungs), nilIfZero(im.BeyondStep), inverted); err != nil {
			return fmt.Errorf("implement %s: %w", id, err)
		}
		rep.implements++
	}

	// ---- movements, and the join that absorbs gym-profile.movements -------
	for _, p := range lib.Patterns {
		cues, _ := json.Marshal(p.Cues)
		// Every jsonb parameter is passed as a string with an explicit cast. A
		// []byte is encoded as bytea, and bytea into a jsonb column is a type
		// error at insert time rather than at compile time.
		if err := exec(`
			INSERT INTO movements (id, muscle, name, spot_it, youtube, cues)
			VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, ''), $6::jsonb)
			ON CONFLICT (id) DO NOTHING`,
			p.ID, p.Muscle, p.Name, p.SpotIt, p.Youtube, string(cues)); err != nil {
			return fmt.Errorf("movement %s: %w", p.ID, err)
		}
		rep.movements++
	}
	movIDs := make([]string, 0, len(gym.Movements))
	for id := range gym.Movements {
		movIDs = append(movIDs, id)
	}
	sort.Strings(movIDs)
	for _, mid := range movIDs {
		for _, iid := range gym.Movements[mid] {
			if _, ok := gym.Implements[iid]; !ok {
				return fmt.Errorf("movement %s names implement %q, which the gym profile does not define", mid, iid)
			}
			if err := exec(`
				INSERT INTO movement_implements (movement_id, implement_id)
				VALUES ($1, $2) ON CONFLICT DO NOTHING`, mid, iid); err != nil {
				return fmt.Errorf("movement_implements %s/%s: %w", mid, iid, err)
			}
			rep.pairs++
		}
	}

	// ---- the person ------------------------------------------------------
	var prof struct {
		Body struct {
			HeightCm    *float64 `json:"heightCm"`
			WeightKg    *float64 `json:"weightKg"`
			TrainingAge string   `json:"trainingAge"`
		} `json:"body"`
		Goals    []string `json:"goals"`
		Schedule struct {
			DaysPerWeek   int             `json:"daysPerWeek"`
			Split         []string        `json:"split"`
			SessionBudget json.RawMessage `json:"sessionBudget"`
		} `json:"schedule"`
		ExcludedMovements  json.RawMessage `json:"excludedMovements"`
		RuledOutEquipment  json.RawMessage `json:"ruledOutEquipment"`
	}
	if err := json.Unmarshal(profileRaw, &prof); err != nil {
		return fmt.Errorf("user profile: %w", err)
	}
	goals, _ := json.Marshal(prof.Goals)
	split, _ := json.Marshal(prof.Schedule.Split)
	budget := orEmptyObject(prof.Schedule.SessionBudget)
	excluded := orEmptyArray(prof.ExcludedMovements)
	ruledOut := orEmptyObject(prof.RuledOutEquipment)
	// raw_profile keeps the whole file, openIssues included. Nothing reads it
	// yet -- issues are deferred (§9) -- and dropping a key at migration
	// because nothing consumes it is how the entry that mattered goes missing.
	if err := exec(`
		INSERT INTO person (id, height_cm, weight_kg, training_age, goals,
		                    days_per_week, split, session_budget,
		                    excluded_movements, ruled_out_equipment, raw_profile)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5::jsonb, NULLIF($6, 0), $7::jsonb, $8::jsonb,
		        $9::jsonb, $10::jsonb, $11::jsonb)
		ON CONFLICT (id) DO UPDATE SET
			height_cm = EXCLUDED.height_cm, weight_kg = EXCLUDED.weight_kg,
			training_age = EXCLUDED.training_age, goals = EXCLUDED.goals,
			days_per_week = EXCLUDED.days_per_week, split = EXCLUDED.split,
			session_budget = EXCLUDED.session_budget,
			excluded_movements = EXCLUDED.excluded_movements,
			ruled_out_equipment = EXCLUDED.ruled_out_equipment,
			raw_profile = EXCLUDED.raw_profile, updated_at = now()`,
		personID, prof.Body.HeightCm, prof.Body.WeightKg, prof.Body.TrainingAge, string(goals),
		prof.Schedule.DaysPerWeek, string(split), string(budget), string(excluded),
		string(ruledOut), string(profileRaw)); err != nil {
		return fmt.Errorf("person: %w", err)
	}

	// ---- plans -----------------------------------------------------------
	// Seeded before logs, so a log row can borrow the day kind its plan knows.
	for _, w := range load.SortedWeeks(plans) {
		pl := plans[w]
		if err := exec(`
			INSERT INTO plans (week, phase, generated_at, coach_notes, source)
			VALUES ($1, NULLIF($2, ''), NULLIF($3, '')::date, NULLIF($4, ''), 'migrated')
			ON CONFLICT (week) DO NOTHING`,
			w, pl.Phase, pl.GeneratedAt, pl.CoachNotes); err != nil {
			return fmt.Errorf("plan week %d: %w", w, err)
		}
		rep.plans++

		for _, day := range pl.Days {
			kind := kindOf(day.Label)
			slot := 0
			for _, ex := range day.Exercises {
				if _, ok := known[ex.PatternID]; !ok {
					rep.droppedPlan[ex.PatternID]++
					continue
				}
				slot++
				if err := exec(`
					INSERT INTO plan_slots (week, day_number, day_kind, day_label, slot_index,
					                        movement_id, implement_id, target_sets, target_reps,
					                        target_weight_kg, rest_seconds, notes)
					VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, NULLIF($7, ''),
					        NULLIF($8, 0), NULLIF($9, ''), $10, NULLIF($11, 0), NULLIF($12, ''))`,
					w, day.DayNumber, kind, day.Label, slot, ex.PatternID, ex.Implement,
					ex.TargetSets, ex.TargetReps, ex.TargetWeightKg, ex.RestSeconds, ex.Notes); err != nil {
					return fmt.Errorf("plan week %d day %d %s: %w", w, day.DayNumber, ex.PatternID, err)
				}
				rep.planSlots++
			}
		}
	}

	// ---- logs ------------------------------------------------------------
	for _, w := range load.SortedWeeks(logs) {
		lg := logs[w]
		if err := exec(`
			INSERT INTO logs (week, logged_at)
			VALUES ($1, NULLIF($2, '')::date) ON CONFLICT (week) DO NOTHING`,
			w, lg.LoggedAt); err != nil {
			return fmt.Errorf("log week %d: %w", w, err)
		}
		rep.logs++

		for _, day := range lg.Days {
			if day.Notes != "" {
				if err := exec(`
					INSERT INTO log_day_notes (week, day_number, notes)
					VALUES ($1, $2, $3) ON CONFLICT (week, day_number) DO NOTHING`,
					w, day.DayNumber, day.Notes); err != nil {
					return fmt.Errorf("log note week %d day %d: %w", w, day.DayNumber, err)
				}
			}
			for _, ex := range day.Exercises {
				rep.loggedRows++
				if _, ok := known[ex.PatternID]; !ok {
					rep.droppedLog[ex.PatternID]++
					continue
				}
				if ex.Implement == "" {
					rep.noImplement++
				}
				// Three outcome channels, kept apart because the data keeps
				// them apart and inconsistently. `completed` is as logged.
				// "couldn't complete" is lifted out of difficulty into its own
				// flag -- it is an outcome, not a difficulty. And
				// completedWithoutSets is "finished, not counted", which is
				// neither of the other two.
				difficulty := ex.Difficulty
				couldNot := false
				if strings.EqualFold(strings.TrimSpace(difficulty), "couldn't complete") {
					couldNot = true
					difficulty = ""
					rep.couldNotComplete++
					if ex.Completed {
						rep.outcomeDisagrees = append(rep.outcomeDisagrees,
							fmt.Sprintf("week %d day %d %s", w, day.DayNumber, ex.PatternID))
					}
				}
				if !ex.Completed {
					rep.completedFalse++
				}
				if ex.CompletedWithoutSets {
					rep.withoutSets++
				}

				var exID int64
				if dryRun {
					exID = 0
				} else {
					if err := tx.QueryRow(ctx, `
						INSERT INTO log_exercises (week, day_number, movement_id, implement_id,
						                           performed_order, target_sets, target_reps,
						                           target_weight_kg, completed, could_not_complete,
						                           completed_without_sets, difficulty,
						                           notes, unplanned)
						VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, 0), NULLIF($6, 0),
						        NULLIF($7, ''), $8, $9, $10, $11, NULLIF($12, ''),
						        NULLIF($13, ''), $14)
						RETURNING id`,
						w, day.DayNumber, ex.PatternID, ex.Implement, ex.PerformedOrder,
						ex.TargetSets, ex.TargetReps, ex.TargetWeightKg, ex.Completed, couldNot,
						ex.CompletedWithoutSets, difficulty, ex.Notes, ex.Unplanned).Scan(&exID); err != nil {
						return fmt.Errorf("log week %d day %d %s: %w", w, day.DayNumber, ex.PatternID, err)
					}
				}
				rep.logExercises++

				for i, s := range ex.SetsLogged {
					if err := exec(`
						INSERT INTO log_sets (exercise_id, set_index, weight_kg, reps)
						VALUES ($1, $2, $3, $4)`, exID, i+1, s.WeightKg, s.Reps); err != nil {
						return fmt.Errorf("log week %d day %d %s set %d: %w",
							w, day.DayNumber, ex.PatternID, i+1, err)
					}
					rep.logSets++
				}
			}
		}
	}
	if !dryRun {
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
	}

	printReport(rep, dryRun)
	return nil
}

// requireSchema fails with the fix rather than with a missing-relation error
// from three frames down.
func requireSchema(ctx context.Context, conn *pgx.Conn) error {
	var exists bool
	if err := conn.QueryRow(ctx,
		`SELECT to_regclass('public.movements') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("the schema is not there: run `go run ./cmd/dbmigrate` first")
	}
	return nil
}

// kindOf normalises a day label to one of the three kinds.
//
// Weeks 1-2 predate the settled split and use descriptive labels: "Chest &
// Triceps", "Back & Biceps", "Legs & Core". Those map cleanly and are mapped.
// "Full Body + Fat-loss Conditioning" does not map to anything and returns
// empty, which stores NULL -- the honest answer. The original string is kept
// in plan_slots.day_label either way, so a mapping that turns out to be wrong
// is visible rather than lost.
func kindOf(label string) string {
	l := strings.ToLower(strings.TrimSpace(label))
	switch {
	case l == "":
		return ""
	case strings.HasPrefix(l, "push"), strings.Contains(l, "chest"), strings.Contains(l, "shoulders"):
		return "push"
	case strings.HasPrefix(l, "pull"), strings.Contains(l, "back"):
		return "pull"
	case strings.HasPrefix(l, "legs"), strings.HasPrefix(l, "leg "):
		return "legs"
	case l == "rest":
		return "rest"
	default:
		// "Full Body + Fat-loss Conditioning" lands here, and should.
		return ""
	}
}

func orEmptyArray(r json.RawMessage) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage(`[]`)
	}
	return r
}

func orEmptyObject(r json.RawMessage) json.RawMessage {
	if len(r) == 0 {
		return json.RawMessage(`{}`)
	}
	return r
}

func printReport(r report, dryRun bool) {
	verb := "wrote"
	if dryRun {
		verb = "would write"
	}
	fmt.Println()
	fmt.Printf("%s:\n", verb)
	fmt.Printf("  implements          %4d\n", r.implements)
	fmt.Printf("  movements           %4d\n", r.movements)
	fmt.Printf("  movement_implements %4d\n", r.pairs)
	fmt.Printf("  plans               %4d  (%d slots)\n", r.plans, r.planSlots)
	fmt.Printf("  logs                %4d  (%d exercises, %d sets)\n", r.logs, r.logExercises, r.logSets)

	if len(r.droppedPlan) > 0 || len(r.droppedLog) > 0 {
		fmt.Println("\ndropped -- patternIds the library no longer has:")
		ids := map[string]bool{}
		for id := range r.droppedPlan {
			ids[id] = true
		}
		for id := range r.droppedLog {
			ids[id] = true
		}
		names := make([]string, 0, len(ids))
		for id := range ids {
			names = append(names, id)
		}
		sort.Strings(names)
		for _, id := range names {
			fmt.Printf("  %-28s %d plan slots, %d logged rows\n", id, r.droppedPlan[id], r.droppedLog[id])
		}
		fmt.Println("  These are confined to weeks 1-2 and the 3-exposure history cap drops them")
		fmt.Println("  anyway. Decided 2026-09-04: dropped, not mapped. If a number here surprises")
		fmt.Println("  you, that is the finding -- the drop was supposed to be invisible.")
	}

	if r.completedFalse > 0 || r.couldNotComplete > 0 || r.withoutSets > 0 {
		fmt.Println("\noutcomes -- this answers the open question in design §12:")
		fmt.Printf("  completed:false               %3d  (yes, the app writes it; it was listed as unverified)\n", r.completedFalse)
		fmt.Printf("  difficulty \"couldn't complete\" %3d  (lifted into could_not_complete; it is an outcome, not a difficulty)\n", r.couldNotComplete)
		fmt.Printf("  completedWithoutSets          %3d  (finished, not counted -- a busy machine, not a collapse)\n", r.withoutSets)
		if n := len(r.outcomeDisagrees); n > 0 {
			fmt.Printf("\n  %d rows say BOTH completed:true and \"couldn't complete\":\n", n)
			for _, d := range r.outcomeDisagrees {
				fmt.Println("    ", d)
			}
			fmt.Println("  Two channels for one fact, disagreeing. Stored as found, not reconciled --")
			fmt.Println("  guessing which he meant is the judgment this table exists to keep out.")
			fmt.Println("  The UI owes one of them; §12 is the place to settle which.")
		}
	}

	if r.loggedRows > 0 {
		fmt.Printf("\nimplement gap: %d of %d logged rows do not say what their number means (%.0f%%).\n",
			r.noImplement, r.loggedRows, 100*float64(r.noImplement)/float64(r.loggedRows))
		fmt.Println("The rung check cannot run on those. docs/generation-design.md §12 owes the fix,")
		fmt.Println("and it is the app's export, not this migration's, to make.")
	}
}

// numericArray renders rungs as a Postgres array literal. Exact decimal text,
// so 2.5 arrives as 2.5 and not as 2.4999999999999996.
func numericArray(xs []float64) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.FormatFloat(x, 'f', -1, 64)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// nilIfZero maps an absent number to SQL NULL. Zero is a legal load on a Smith
// bar -- the empty bar is his squat on-ramp -- so this is only ever used for
// beyondStep, where zero means "the file did not say".
func nilIfZero(x float64) *float64 {
	if x == 0 {
		return nil
	}
	return &x
}
