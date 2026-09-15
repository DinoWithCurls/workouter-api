// Command validate checks a week against the store.
//
//	go run ./cmd/validate -all                  every stored plan — this is the calibration
//	go run ./cmd/validate -week 4               one stored plan
//	go run ./cmd/validate -file p.json -week 7  a plan file, or a runs/*.json reply, asked for week 7
//
// **Run -all before trusting a single finding.** Ruled 2026-08-30: real week 4
// is known-good, so a check that fails it is a wrong check, not a wrong week.
// Six weeks he actually trained are in the store for exactly this purpose.
//
// With -file, -week is the week the reply was asked for, and the reply is judged
// against it rather than against the week it claims. Leave -week off and the
// claimed week is used; a reply that claims none is judged as though every open
// issue applies.
//
// Exit code 1 if anything is an error; warnings do not fail.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

func main() {
	var (
		all  = flag.Bool("all", false, "validate every stored plan — the calibration run")
		week = flag.Int("week", 0, "the stored plan to validate; with -file, the week the file was asked for")
		file = flag.String("file", "", "validate a plan file, or a runs/*.json model reply")
	)
	flag.Parse()

	code, err := run(*all, *week, *file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "validate:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(all bool, week int, file string) (int, error) {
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
	// the generator uses -- the same store read, as of that week -- so the two
	// cannot judge a week differently.
	src := prompt.Source{DB: db}
	judge := func(label string, p model.Plan, target, shapeNotes int) (int, error) {
		c, err := src.Load(ctx, personID, target)
		if err != nil {
			return 0, err
		}
		return report(label, p, target, c.Facts(), shapeNotes), nil
	}

	worst := 0
	switch {
	case file != "":
		p, notes, err := loadPlanFile(file)
		if err != nil {
			return 0, err
		}
		for _, n := range notes {
			fmt.Printf("  shape: %s\n", n)
		}
		label := fmt.Sprintf("%s (asked for week %d)", file, week)
		if week <= 0 {
			label = fmt.Sprintf("%s (asked-for week not given)", file)
		}
		if worst, err = judge(label, p, week, len(notes)); err != nil {
			return 0, err
		}
	case week > 0:
		p, ok := plans[week]
		if !ok {
			return 0, fmt.Errorf("no plan for week %d in the store", week)
		}
		if worst, err = judge(fmt.Sprintf("stored week %d", week), p, week, 0); err != nil {
			return 0, err
		}
	case all:
		weeks := make([]int, 0, len(plans))
		for w := range plans {
			weeks = append(weeks, w)
		}
		sort.Ints(weeks)
		fmt.Println("CALIBRATION — every stored plan is a week he actually trained.")
		fmt.Println("A check that fails one of these is a wrong check, not a wrong week.")
		fmt.Println()
		for _, w := range weeks {
			n, err := judge(fmt.Sprintf("stored week %d", w), plans[w], w, 0)
			if err != nil {
				return 0, err
			}
			if n > worst {
				worst = n
			}
		}
	default:
		flag.Usage()
		return 0, nil
	}
	if worst > 0 {
		return 1, nil
	}
	return 0, nil
}

func report(label string, p model.Plan, target int, f validate.Facts, shapeNotes int) int {
	fs := validate.Plan(p, target, f)
	errs := validate.Errors(fs)
	fmt.Printf("%-22s %d days  %2d errors  %2d warnings\n", label, len(p.Days), errs, len(fs)-errs)
	for _, v := range fs {
		fmt.Println("   ", v)
	}
	if len(fs) > 0 {
		fmt.Println()
	}
	return errs + shapeNotes
}

// loadPlanFile reads a plan, and will also read a runs/*.json model reply so a
// generation can be checked without being copied out by hand.
//
// It returns "shape notes" alongside the plan: the first real generation
// invented its own field names (`day` for `dayNumber`, `repRange` for
// `targetReps`) because nothing gave it a schema. That is a finding about the
// reply and not a parse failure, so it is reported rather than swallowed --
// and it is exactly what strict `json_schema` removes at Phase 5.
func loadPlanFile(path string) (model.Plan, []string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return model.Plan{}, nil, err
	}
	body := string(b)

	// A runs/*.json reply wraps the plan in the completion envelope.
	var envelope struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(b, &envelope) == nil && envelope.Content != "" {
		body = envelope.Content
	}
	body = strings.TrimSpace(body)
	body = strings.TrimPrefix(body, "```json")
	body = strings.TrimPrefix(body, "```")
	body = strings.TrimSuffix(strings.TrimSpace(body), "```")

	var p model.Plan
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		return p, nil, fmt.Errorf("%s: %w", path, err)
	}

	// Now look for the shapes the model invented, and repair them so the real
	// checks can still run. Repairing is right here and would be wrong in the
	// server: this command exists to say what a reply got wrong.
	var loose struct {
		Days []struct {
			Day       any `json:"day"`
			Exercises []struct {
				RepRange string `json:"repRange"`
				Reps     string `json:"reps"`
			} `json:"exercises"`
		} `json:"days"`
	}
	_ = json.Unmarshal([]byte(body), &loose)

	notes := map[string]bool{}
	for i := range p.Days {
		if i < len(loose.Days) && p.Days[i].DayNumber == 0 && loose.Days[i].Day != nil {
			notes[`used "day" where the schema has "dayNumber"`] = true
			p.Days[i].DayNumber = i + 1
		}
		for j := range p.Days[i].Exercises {
			if p.Days[i].Exercises[j].TargetReps != "" {
				continue
			}
			if i >= len(loose.Days) || j >= len(loose.Days[i].Exercises) {
				continue
			}
			if r := loose.Days[i].Exercises[j].RepRange; r != "" {
				notes[`used "repRange" where the schema has "targetReps"`] = true
				p.Days[i].Exercises[j].TargetReps = r
			}
		}
	}
	out := make([]string, 0, len(notes))
	for n := range notes {
		out = append(out, n)
	}
	sort.Strings(out)
	return p, out, nil
}
