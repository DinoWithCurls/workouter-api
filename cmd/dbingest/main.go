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
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/ingest"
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

	if reset && !dryRun {
		if err := db.DeleteDigests(ctx); err != nil {
			return err
		}
		fmt.Println("reset: digests deleted")
	}

	c, err := ingest.Rebuild(ctx, db, upTo, dryRun)
	if err != nil {
		return err
	}
	total, err := db.CountDigests(ctx)
	if err != nil {
		return err
	}
	printReport(c, total, dryRun)
	return nil
}

func printReport(c ingest.Counts, total int, dryRun bool) {
	head := "wrote"
	if dryRun {
		head = "would write"
	}
	fmt.Println()
	fmt.Printf("%s %d digests. week_digests now holds %d rows.\n", head, c.Written, total)
	if c.Collapsed > 0 {
		fmt.Printf("  %d of them collapsed more than one exposure in the week\n", c.Collapsed)
		fmt.Println("    (the row carries the LAST session's load and reps; every note is kept)")
	}
	if c.Skipped > 0 {
		fmt.Printf("  %d prescribed exposures had nothing logged against them\n", c.Skipped)
	}
	fmt.Printf("  %d of them say what their load was lifted on; the rest name none, and the\n", c.WithImplement)
	fmt.Println("    history block reads those as the movement's first listed implement, the app's fallback")
	if len(c.UnknownImplements) > 0 {
		fmt.Printf("  implements the store does not have, stored as none: %v\n", c.UnknownImplements)
	}
	if len(c.Outgrown) > 0 {
		fmt.Printf("  recorded under an older library, stored as none: %v\n", c.Outgrown)
	}

	fmt.Println()
	fmt.Printf("the load came down in %d of them.\n", c.Dropped)
	fmt.Println("  Why it came down is NOT stored. It is in `note`, in his words, and")
	fmt.Println("  a model reads it at generation time. Three attempts to classify the")
	fmt.Println("  reason from keywords were wrong three different ways; see 0004.")

	if len(c.Pains) > 0 {
		fmt.Println()
		fmt.Println("notes mentioning the body -- FLAGGED, not judged:")
		for _, s := range c.Pains {
			fmt.Println("  ", s)
		}
		fmt.Println("  These are flags for you to read, in any load direction. The digest")
		fmt.Println("  does not decide what they mean: `openIssues` in user-profile.json is")
		fmt.Println("  where a pain report becomes a dated entry with a clearsWhen, and that")
		fmt.Println("  is yours to write. Anything here that is not already in openIssues is")
		fmt.Println("  either not worth an entry or is one you have not made yet.")
	}

	if len(c.Orphans) > 0 {
		names := make([]string, 0, len(c.Orphans))
		for k := range c.Orphans {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Println()
		fmt.Printf("skipped %d retired patternIds -- in the documents, not in the library:\n", len(names))
		fmt.Println("  ", strings.Join(names, ", "))
	}

	if c.OutcomeInDifficulty > 0 {
		fmt.Println()
		fmt.Printf("%d rows had \"couldn't complete\" in the difficulty field.\n", c.OutcomeInDifficulty)
		fmt.Println("  Stored as NULL difficulty; the raw value is still in the document.")
		fmt.Println("  One outcome channel is still owed by the app.")
	}
	fmt.Println()
}
