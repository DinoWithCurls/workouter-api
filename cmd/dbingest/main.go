// Command dbingest distils the stored weeks into week_digests.
//
//	go run ./cmd/dbingest              distil every week, then report
//	go run ./cmd/dbingest -reset       clear the digests first
//	go run ./cmd/dbingest -up-to 4     only weeks 1-4
//	go run ./cmd/dbingest -dry-run     compute and report, write nothing
//
// This is Phase 2, and it is the first code that WRITES to the store rather
// than reading files. Everything it produces is derivable from `weeks`, which
// is what makes -reset safe and what makes week_digests the only table that
// can be thrown away without losing anything.
//
// The judgement it makes and stores is the drop classification: when a load
// came down, was that pain, a deliberate hold, or silence. See internal/classify.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/classify"
	"workouter-api/internal/config"
	"workouter-api/internal/digest"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

func main() {
	var (
		upTo   = flag.Int("up-to", 0, "only weeks up to this one; 0 means all")
		reset  = flag.Bool("reset", false, "delete existing digests first")
		dryRun = flag.Bool("dry-run", false, "compute and report, write nothing")
	)
	flag.Parse()

	if err := run(*upTo, *reset, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "dbingest:", err)
		os.Exit(1)
	}
}

type counts struct {
	written   int
	skipped   int
	orphans   map[string]int
	dropped   int
	collapsed int
	// pains is every pain_override, in the order found, so the run can be read
	// against what he remembers happening.
	pains []string
	// noDifficulty counts rows whose difficulty said "couldn't complete",
	// which is an outcome and not a difficulty. Stored as NULL here; the raw
	// value is still in the document.
	outcomeInDifficulty int
	// withImplement counts rows that say what their load was lifted on.
	// unknownImplements is names a week recorded that the store does not have;
	// outgrown is movement@implement pairs recorded under an older library that
	// today's no longer allows. Both are stored with no implement rather than
	// failing the run.
	withImplement     int
	unknownImplements map[string]int
	outgrown          map[string]int
}

func run(upTo int, reset, dryRun bool) error {
	_ = config.LoadEnvFile(".env")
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
	db := store.New(conn)

	fmt.Println("database:", config.RedactURL(url))

	plans, logs, err := db.Weeks(ctx)
	if err != nil {
		return fmt.Errorf("reading weeks: %w", err)
	}
	if len(plans) == 0 {
		return fmt.Errorf("no weeks in the store: run `go run ./cmd/dbseed` first")
	}
	known, err := db.MovementIDs(ctx)
	if err != nil {
		return err
	}
	gym, err := db.GymProfile(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("read %d plans, %d logs, %d movements\n", len(plans), len(logs), len(known))

	if reset && !dryRun {
		if err := db.DeleteDigests(ctx); err != nil {
			return err
		}
		fmt.Println("reset: digests deleted")
	}

	c := counts{orphans: map[string]int{}, unknownImplements: map[string]int{}, outgrown: map[string]int{}}
	movements := digest.Build(plans, logs, upTo)

	for _, m := range movements {
		if !known[m.PatternID] {
			// A retired patternId, sitting inside a stored document. The
			// document keeps it; the digest cannot reference it.
			c.orphans[m.PatternID]++
			continue
		}

		// One flat list, oldest first. The comparison that classifies a drop
		// is exposure-to-exposure, not week-to-week: 5kg on Monday and 2.5kg
		// on Thursday is a drop, and the week-to-week version of this could
		// not see it. That is exactly how the week 2 lateral_raise flare was
		// missed on the first run.
		var all []digest.Exposure
		for _, e := range m.Exposures {
			if e.Skipped || len(e.Reps) == 0 {
				c.skipped++
				continue
			}
			all = append(all, e)
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].Week != all[j].Week {
				return all[i].Week < all[j].Week
			}
			return all[i].Day < all[j].Day
		})

		byWeek := map[int][]digest.Exposure{}
		droppedAt := map[int]bool{} // week -> did the load come down at any point in it
		var prev *float64
		for _, e := range all {
			if classify.Dropped(prev, e.WeightKg) {
				droppedAt[e.Week] = true
			}
			byWeek[e.Week] = append(byWeek[e.Week], e)
			if e.WeightKg != nil {
				prev = e.WeightKg
			}
		}

		weeks := make([]int, 0, len(byWeek))
		for w := range byWeek {
			weeks = append(weeks, w)
		}
		sort.Ints(weeks)

		for _, w := range weeks {
			exs := byWeek[w]
			last := exs[len(exs)-1]
			if len(exs) > 1 {
				c.collapsed++
			}

			note := joinNotes(exs)
			// ANY exposure in the week, not just the last one. incline_chest_press
			// week 2 fell 10 to 5 on day 1 and held at 5 on day 4; reading only
			// the final exposure called that week "no change".
			dropped := droppedAt[w]
			if dropped {
				c.dropped++
			}

			// Pain is asked of the whole week's notes and asked regardless of
			// what the load did. It is a flag for a human read, not a ruling.
			painFlag, site := classify.Pain(note)
			if painFlag {
				where := site
				if where == "" {
					where = "site not named"
				}
				c.pains = append(c.pains,
					fmt.Sprintf("week %d d%d  %-26s %-14s %s", w, last.Day, m.PatternID, where, firstLine(note)))
			}

			diff := last.Difficulty
			if diff == "couldn't complete" {
				// An outcome wearing a difficulty. The CHECK on this column
				// only knows easy/moderate/hard, and reconciling the two
				// channels is the app's job, not this command's.
				c.outcomeInDifficulty++
				diff = ""
			}

			// The implement of the LAST exposure, because that is the exposure
			// whose load the row carries -- an earlier session's implement would
			// describe a different number.
			//
			// History is read in today's library, not the one the week was
			// logged under. The library evolves -- on 2026-07-26 the Smith machine
			// got its own implement, and week 3 still calls a Smith squat "barbell"
			// -- and a line naming an implement the movement can no longer use
			// would tell agent 1 to keep something the validator refuses. Weeks
			// logged against the current library never hit this.
			impl := last.Implement
			outgrown := false
			if impl != "" {
				if _, ok := gym.Implements[impl]; !ok {
					c.unknownImplements[impl]++
					impl = ""
				} else if legal := gym.Movements[m.PatternID]; len(legal) > 0 && !slices.Contains(legal, impl) {
					c.outgrown[fmt.Sprintf("w%d %s@%s", w, m.PatternID, impl)]++
					impl = ""
					outgrown = true
				}
			}
			if impl != "" {
				c.withImplement++
			}

			day := last.Day
			g := store.Digest{
				Week:               w,
				MovementID:         m.PatternID,
				Day:                &day,
				CarriedLoadKg:      last.WeightKg,
				Implement:          nilIfEmpty(impl),
				TopLoadKg:          topLoad(exs, last.Implement),
				ImplementOutgrown:  outgrown,
				Reps:               last.Reps,
				Difficulty:         nilIfEmpty(diff),
				Note:               nilIfEmpty(note),
				PrescribedWeightKg: last.Prescribed,
				PrescribedReps:     nilIfEmpty(prescribedReps(plans, w, last.Day, m.PatternID)),
				Dropped:            dropped,
				PainFlag:           painFlag,
				PainSite:           nilIfEmpty(site),
				RepSlope:           classify.Slope(last.Reps),
				Exposures:          len(exs),
				// 3: rows carry the implement (0005).
				DigestVersion: 3,
			}
			if !dryRun {
				if err := db.PutDigest(ctx, g); err != nil {
					return err
				}
			}
			c.written++
		}
	}

	total, err := db.CountDigests(ctx)
	if err != nil {
		return err
	}
	printReport(c, total, dryRun)
	return nil
}

// joinNotes keeps every note from the week, not just the last one. A pain note
// on Monday must not disappear because Thursday was quiet -- rule 4 reads this
// string, and it is the only thing that separates a pain override from a
// silent consolidation.
func joinNotes(exs []digest.Exposure) string {
	var parts []string
	for _, e := range exs {
		if s := strings.TrimSpace(e.Notes); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " | ")
}

func prescribedReps(plans map[int]model.Plan, week, day int, id string) string {
	p, ok := plans[week]
	if !ok {
		return ""
	}
	for _, d := range p.Days {
		if d.DayNumber != day {
			continue
		}
		for _, e := range d.Exercises {
			if e.PatternID == id {
				return e.TargetReps
			}
		}
	}
	return ""
}

func printReport(c counts, total int, dryRun bool) {
	head := "wrote"
	if dryRun {
		head = "would write"
	}
	fmt.Println()
	fmt.Printf("%s %d digests. week_digests now holds %d rows.\n", head, c.written, total)
	if c.collapsed > 0 {
		fmt.Printf("  %d of them collapsed more than one exposure in the week\n", c.collapsed)
		fmt.Println("    (the row carries the LAST session's load and reps; every note is kept)")
	}
	if c.skipped > 0 {
		fmt.Printf("  %d prescribed exposures had nothing logged against them\n", c.skipped)
	}
	fmt.Printf("  %d of them say what their load was lifted on; the rest name none, and the\n", c.withImplement)
	fmt.Println("    history block reads those as the movement's first listed implement, the app's fallback")
	if len(c.unknownImplements) > 0 {
		fmt.Printf("  implements the store does not have, stored as none: %v\n", c.unknownImplements)
	}
	if len(c.outgrown) > 0 {
		fmt.Printf("  recorded under an older library, stored as none: %v\n", c.outgrown)
	}

	fmt.Println()
	fmt.Printf("the load came down in %d of them.\n", c.dropped)
	fmt.Println("  Why it came down is NOT stored. It is in `note`, in his words, and")
	fmt.Println("  a model reads it at generation time. Three attempts to classify the")
	fmt.Println("  reason from keywords were wrong three different ways; see 0004.")

	if len(c.pains) > 0 {
		fmt.Println()
		fmt.Println("notes mentioning the body -- FLAGGED, not judged:")
		for _, s := range c.pains {
			fmt.Println("  ", s)
		}
		fmt.Println("  These are flags for you to read, in any load direction. The digest")
		fmt.Println("  does not decide what they mean: `openIssues` in user-profile.json is")
		fmt.Println("  where a pain report becomes a dated entry with a clearsWhen, and that")
		fmt.Println("  is yours to write. Anything here that is not already in openIssues is")
		fmt.Println("  either not worth an entry or is one you have not made yet.")
	}

	if len(c.orphans) > 0 {
		names := make([]string, 0, len(c.orphans))
		for k := range c.orphans {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Println()
		fmt.Printf("skipped %d retired patternIds -- in the documents, not in the library:\n", len(names))
		fmt.Println("  ", strings.Join(names, ", "))
	}

	if c.outcomeInDifficulty > 0 {
		fmt.Println()
		fmt.Printf("%d rows had \"couldn't complete\" in the difficulty field.\n", c.outcomeInDifficulty)
		fmt.Println("  Stored as NULL difficulty; the raw value is still in the document.")
		fmt.Println("  One outcome channel is still owed by the app.")
	}
	fmt.Println()
}

// firstLine keeps the report readable when a week's notes were joined.
func firstLine(s string) string {
	if i := strings.Index(s, " | "); i >= 0 {
		s = s[:i] + " …"
	}
	if len(s) > 64 {
		s = s[:61] + "..."
	}
	return s
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// topLoad is the heaviest load carried in a week's exposures on the implement
// the last one was lifted on. A heavy day and a light day of one movement are
// both real; a step is measured from the heavy one (0007).
func topLoad(exs []digest.Exposure, implement string) *float64 {
	var top *float64
	for _, e := range exs {
		if e.WeightKg == nil || e.Implement != implement {
			continue
		}
		if top == nil || *e.WeightKg > *top {
			w := *e.WeightKg
			top = &w
		}
	}
	return top
}
