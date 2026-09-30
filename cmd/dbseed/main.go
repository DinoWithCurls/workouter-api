// Command dbseed loads the JSON files into a migrated database.
//
//	go run ./cmd/dbseed              seed, then report
//	go run ./cmd/dbseed -reset       throw the weeks and digests away first
//	go run ./cmd/dbseed -dry-run     read everything, write nothing, still report
package main

import (
	"flag"
	"fmt"
	"os"

	"workouter-api/internal/seed"
)

func main() {
	var (
		root   = flag.String("root", "..", "the data folder: the parent of this repo")
		reset  = flag.Bool("reset", false, "delete weeks and digests before seeding")
		dryRun = flag.Bool("dry-run", false, "read and report, write nothing")
	)
	flag.Parse()

	if err := seed.Run(seed.Options{Root: *root, Reset: *reset, DryRun: *dryRun}); err != nil {
		fmt.Fprintln(os.Stderr, "dbseed:", err)
		os.Exit(1)
	}
}
