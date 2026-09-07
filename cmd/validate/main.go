// Command validate checks a week against the store.
//
//	go run ./cmd/validate -all          every stored plan — this is the calibration
//	go run ./cmd/validate -week 4       one stored plan
//	go run ./cmd/validate -file p.json  a plan file, or a runs/*.json reply
//
// **Run -all before trusting a single finding.** Ruled 2026-08-30: real week 4
// is known-good, so a check that fails it is a wrong check, not a wrong week.
// Six weeks he actually trained are in the store for exactly this purpose.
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
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

func main() {
	var (
		all  = flag.Bool("all", false, "validate every stored plan — the calibration run")
		week = flag.Int("week", 0, "validate one stored plan")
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

	facts, err := buildFacts(ctx, db)
	if err != nil {
		return 0, err
	}
	plans, _, err := db.Weeks(ctx)
	if err != nil {
		return 0, err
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
		worst = report(fmt.Sprintf("%s (week %d)", file, p.Week), p, facts, len(notes))
	case week > 0:
		p, ok := plans[week]
		if !ok {
			return 0, fmt.Errorf("no plan for week %d in the store", week)
		}
		worst = report(fmt.Sprintf("stored week %d", week), p, facts, 0)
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
			if n := report(fmt.Sprintf("stored week %d", w), plans[w], facts, 0); n > worst {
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

func report(label string, p model.Plan, f validate.Facts, shapeNotes int) int {
	fs := validate.Plan(p, f)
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

func buildFacts(ctx context.Context, db *store.DB) (validate.Facts, error) {
	var f validate.Facts

	lib, err := db.Library(ctx)
	if err != nil {
		return f, err
	}
	f.Movements = map[string]bool{}
	for _, p := range lib.Patterns {
		f.Movements[p.ID] = true
	}

	gym, err := db.GymProfile(ctx)
	if err != nil {
		return f, err
	}
	f.Implements = gym.Implements
	f.MovementImplements = gym.Movements

	raw, err := db.Person(ctx, personID)
	if err != nil {
		return f, err
	}
	var person struct {
		Schedule struct {
			DaysPerWeek   int `json:"daysPerWeek"`
			SessionBudget struct {
				Weekday  struct{ Exercises int } `json:"weekday"`
				Saturday struct{ Exercises int } `json:"saturday"`
			} `json:"sessionBudget"`
		} `json:"schedule"`
		Excluded []struct {
			PatternID string `json:"patternId"`
		} `json:"excludedMovements"`
		Deferred struct {
			PatternIDs []string `json:"patternIds"`
		} `json:"deferredInPractice"`
		OpenIssues []struct {
			Week       int      `json:"week"`
			ObservedOn []string `json:"observedOn"`
		} `json:"openIssues"`
	}
	if err := json.Unmarshal(raw, &person); err != nil {
		return f, fmt.Errorf("person: %w", err)
	}

	f.Days = person.Schedule.DaysPerWeek
	f.ExercisesPerDay = map[int]int{}
	for d := 1; d <= f.Days; d++ {
		n := person.Schedule.SessionBudget.Weekday.Exercises
		// Saturday is the last training day of the six and is the long one.
		if d == f.Days {
			n = person.Schedule.SessionBudget.Saturday.Exercises
		}
		if n > 0 {
			f.ExercisesPerDay[d] = n
		}
	}

	f.Excluded = map[string]bool{}
	for _, e := range person.Excluded {
		f.Excluded[e.PatternID] = true
	}
	f.NeverFirst = map[string]bool{}
	for _, id := range person.Deferred.PatternIDs {
		f.NeverFirst[id] = true
	}

	// Rule 4: for a movement he reported an open issue on, the load is held.
	// `observedOn` and nothing wider -- it is explicitly not a risk list, and
	// inventing one from body parts is the mistake `classify.Site` already
	// made. The ceiling is the last load actually carried.
	f.HeldAt = map[string]validate.Hold{}
	hist, err := db.History(ctx, 1, 0)
	if err != nil {
		return f, err
	}
	for _, is := range person.OpenIssues {
		for _, id := range is.ObservedOn {
			rows := hist[id]
			if len(rows) == 0 {
				continue
			}
			last := rows[len(rows)-1]
			if last.CarriedLoadKg != nil {
				f.HeldAt[id] = validate.Hold{LoadKg: *last.CarriedLoadKg, SinceWeek: is.Week}
			}
		}
	}
	return f, nil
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
