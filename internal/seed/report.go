package seed

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/workout"
)

// report is what the run learned. Printed at the end rather than streamed,
// because the useful question is "what did the whole migration do", and that
// answer is unreadable interleaved with hundreds of insert lines.
type report struct {
	implements   int
	movements    int
	loadPatterns int
	weeks        int
	skipped      int
	// untrained is plan files with no log beside them, not loaded.
	untrained []string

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
	// was meant is a judgement the store keeps out.
	outcomeDisagrees []string
	withoutSets      int
}

// inspect reads the weeks without writing anything: orphaned patternIds, and
// the counts of logged rows that are missing information.
func inspect(lib workout.Library, plans map[int]workout.Plan, logs map[int]workout.Log) report {
	known := lib.ByID()
	rep := report{orphans: map[string]map[string]int{}}

	note := func(kind, id string) {
		if _, ok := rep.orphans[kind]; !ok {
			rep.orphans[kind] = map[string]int{}
		}
		rep.orphans[kind][id]++
	}

	for _, w := range slices.Sorted(maps.Keys(plans)) {
		for _, d := range plans[w].Days {
			for _, e := range d.Exercises {
				if _, ok := known[e.PatternID]; !ok {
					note("plan", e.PatternID)
				}
			}
		}
	}

	for _, w := range slices.Sorted(maps.Keys(logs)) {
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
	want := []string{"implements", "movements", "movement_load_patterns", "person", "weeks", "week_digests"}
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
	if len(r.untrained) > 0 {
		fmt.Printf("  not loaded, no log beside them (not trained yet): %s\n", strings.Join(r.untrained, ", "))
	}

	fmt.Println()
	fmt.Println("dropped patternIds -- referenced by a week, absent from the library.")
	fmt.Println("These rows stay inside the stored document and never resolve.")
	if len(r.orphans) == 0 {
		fmt.Println("  none.")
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
	fmt.Println("logged rows, measured:")
	fmt.Printf("  %d of %d logged rows do not say what implement their number means.\n",
		r.noImplement, r.loggedRows)
	fmt.Println("    The rung check cannot run on those.")
	fmt.Printf("  completed:false        %d rows\n", r.completedFalse)
	fmt.Printf("  difficulty \"couldn't complete\"  %d rows\n", r.couldNotComplete)
	fmt.Printf("  finished but not counted       %d rows\n", r.withoutSets)
	if len(r.outcomeDisagrees) > 0 {
		fmt.Printf("  the two outcome channels DISAGREE on %d rows:\n", len(r.outcomeDisagrees))
		for _, s := range r.outcomeDisagrees {
			fmt.Println("    ", s)
		}
		fmt.Println("    Stored as found.")
	}
	fmt.Println()
}
