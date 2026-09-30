// Command validate checks a week against the store.
//
//	go run ./cmd/validate -all -pins f.txt        every stored plan against the reviewed errors in f.txt
//	go run ./cmd/validate -all -pins f.txt -pin   rewrite f.txt from what -all finds now
//	go run ./cmd/validate -week 4                 one stored plan
//	go run ./cmd/validate -file p.json -week 7    a plan file, or a runs/*.json reply, asked for week 7
//
// **Run -all before trusting a single finding.** Stored weeks that were really
// trained are not always clean, so -all does not ask for zero errors. It asks
// for exactly the errors pinned in the pins file, each one reviewed: a NEW
// error is a check that got stricter or broke, a GONE one is a check that got
// looser. Either fails, and the answer is to read it, fix the check or rule on
// the week, and only then -pin. The pins are data about the stored weeks, so
// they live outside the repo.
//
// With -file, -week is the week the reply was asked for, and the reply is judged
// against it rather than against the week it claims. Leave -week off and the
// claimed week is used; a reply that claims none is judged as though every open
// issue applies.
//
// Exit code 1 if anything is an error (with -all: anything unpinned); warnings
// do not fail.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/dayctx"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

func main() {
	var (
		all  = flag.Bool("all", false, "validate every stored plan against the pinned errors (needs -pins)")
		week = flag.Int("week", 0, "the stored plan to validate; with -file, the week the file was asked for")
		file = flag.String("file", "", "validate a plan file, or a runs/*.json model reply")
		pins = flag.String("pins", "", "the calibration pins file: one reviewed error per line, week<TAB>check<TAB>where<TAB>why")
		pin  = flag.Bool("pin", false, "with -all: write what is found now to the -pins file")
	)
	flag.Parse()
	if *all && *pins == "" {
		fmt.Fprintln(os.Stderr, "validate: -all needs -pins <file>")
		os.Exit(1)
	}
	code, err := run(*all, *pin, *week, *file, *pins)
	if err != nil {
		fmt.Fprintln(os.Stderr, "validate:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(all, pin bool, week int, file, pinsPath string) (int, error) {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return 0, err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return 0, fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`",
			config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	db := store.New(conn)

	plans, _, err := db.Weeks(ctx)
	if err != nil {
		return 0, err
	}

	// judge validates one plan as the plan for week `target`, against the facts
	// the agent uses -- the same store read, as of that week -- so the two
	// cannot judge a week differently.
	src := dayctx.Source{DB: db}
	var found []string
	judge := func(label string, p model.Plan, target int) (int, error) {
		c, err := src.Load(ctx, personID, target)
		if err != nil {
			return 0, err
		}
		n, keys := report(label, p, target, c.Facts())
		found = append(found, keys...)
		return n, nil
	}

	worst := 0
	switch {
	case file != "":
		p, err := loadPlanFile(file)
		if err != nil {
			return 0, err
		}
		label := fmt.Sprintf("%s (asked for week %d)", file, week)
		if week <= 0 {
			label = fmt.Sprintf("%s (asked-for week not given)", file)
		}
		if worst, err = judge(label, p, week); err != nil {
			return 0, err
		}
	case week > 0:
		p, ok := plans[week]
		if !ok {
			return 0, fmt.Errorf("no plan for week %d in the store", week)
		}
		if worst, err = judge(fmt.Sprintf("stored week %d", week), p, week); err != nil {
			return 0, err
		}
	case all:
		pinned, err := os.ReadFile(pinsPath)
		if err != nil && !(pin && errors.Is(err, os.ErrNotExist)) {
			return 0, err
		}
		weeks := make([]int, 0, len(plans))
		for w := range plans {
			weeks = append(weeks, w)
		}
		sort.Ints(weeks)
		fmt.Println("CALIBRATION — every stored plan is a week that was actually trained.")
		fmt.Println("Each error must be one pinned in " + pinsPath + ", and every pinned one must appear.")
		fmt.Println()
		for _, w := range weeks {
			if _, err := judge(fmt.Sprintf("stored week %d", w), plans[w], w); err != nil {
				return 0, err
			}
		}
		if pin {
			return 0, writePins(pinsPath, string(pinned), found)
		}
		return compare(found, parsePins(string(pinned))), nil
	default:
		flag.Usage()
		return 0, nil
	}
	if worst > 0 {
		return 1, nil
	}
	return 0, nil
}

func report(label string, p model.Plan, target int, f validate.Facts) (int, []string) {
	fs := validate.Plan(p, target, f)
	var keys []string
	for _, v := range fs {
		if v.Severity == validate.Error {
			keys = append(keys, pinKey(target, v))
		}
	}
	errs := validate.Errors(fs)
	fmt.Printf("%-22s %d days  %2d errors  %2d warnings\n", label, len(p.Days), errs, len(fs)-errs)
	for _, v := range fs {
		fmt.Println("   ", v)
	}
	if len(fs) > 0 {
		fmt.Println()
	}
	return errs, keys
}
