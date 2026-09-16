// Command validate checks a week against the store.
//
//	go run ./cmd/validate -all                  every stored plan — this is the calibration
//	go run ./cmd/validate -all -pin             rewrite calibration.txt from what -all finds now
//	go run ./cmd/validate -week 4               one stored plan
//	go run ./cmd/validate -file p.json -week 7  a plan file, or a runs/*.json reply, asked for week 7
//
// **Run -all before trusting a single finding.** The six weeks he trained are
// not clean -- he has ruled several of their loads his own mistakes -- so -all
// does not ask for zero errors. It asks for exactly the errors pinned in
// calibration.txt, each one reviewed: a NEW error is a check that got stricter
// or broke, a GONE one is a check that got looser. Either fails, and the answer
// is to read it, fix the check or rule on the week, and only then -pin.
// (Until 2026-09-16 -all demanded zero, failed every week, and so caught
// nothing.)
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
	_ "embed"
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

// calibration is the reviewed set of errors the stored weeks are expected to
// raise, one "week<TAB>check<TAB>where" per line, with a comment saying why.
//
//go:embed calibration.txt
var calibration string

const calibrationPath = "cmd/validate/calibration.txt"

var (
	maxSteps int
	jsonOut  bool
	jsonRows []jsonRow
)

type jsonRow struct {
	Label    string             `json:"label"`
	Week     int                `json:"week"`
	Findings []validate.Finding `json:"findings"`
}

func main() {
	var (
		all  = flag.Bool("all", false, "validate every stored plan — the calibration run")
		week = flag.Int("week", 0, "the stored plan to validate; with -file, the week the file was asked for")
		file = flag.String("file", "", "validate a plan file, or a runs/*.json model reply")
		pin  = flag.Bool("pin", false, "with -all: write what is found now to "+calibrationPath)
		// For trying a change without editing code (the run-explorer playground).
		steps  = flag.Int("max-steps", prompt.MaxSteps, "most ladder steps a load may climb in a week")
		assist = flag.Float64("assist-share", validate.FirstAssistShare, "first-session assist floor, as a share of bodyweight")
		asJSON = flag.Bool("json", false, "print findings as one JSON object instead of the report")
	)
	flag.Parse()
	maxSteps, validate.FirstAssistShare, jsonOut = *steps, *assist, *asJSON

	stdout := os.Stdout
	if jsonOut {
		os.Stdout, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	code, err := run(*all, *pin && !jsonOut, *week, *file)
	os.Stdout = stdout
	if jsonOut && err == nil {
		out, _ := json.Marshal(map[string]any{"results": jsonRows, "exit": code})
		fmt.Println(string(out))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "validate:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(all, pin bool, week int, file string) (int, error) {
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
	var found []string
	judge := func(label string, p model.Plan, target, shapeNotes int) (int, error) {
		c, err := src.Load(ctx, personID, target)
		if err != nil {
			return 0, err
		}
		f := c.Facts()
		f.MaxSteps = maxSteps
		n, keys := report(label, p, target, f, shapeNotes)
		found = append(found, keys...)
		return n, nil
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
		fmt.Println("Each error must be one pinned in " + calibrationPath + ", and every pinned one must appear.")
		fmt.Println()
		for _, w := range weeks {
			if _, err := judge(fmt.Sprintf("stored week %d", w), plans[w], w, 0); err != nil {
				return 0, err
			}
		}
		if pin {
			return 0, writePins(found)
		}
		return compare(found, parsePins(calibration)), nil
	default:
		flag.Usage()
		return 0, nil
	}
	if worst > 0 {
		return 1, nil
	}
	return 0, nil
}

func report(label string, p model.Plan, target int, f validate.Facts, shapeNotes int) (int, []string) {
	fs := validate.Plan(p, target, f)
	if jsonOut {
		if fs == nil {
			fs = []validate.Finding{}
		}
		jsonRows = append(jsonRows, jsonRow{label, target, fs})
	}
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
	return errs + shapeNotes, keys
}

func pinKey(week int, v validate.Finding) string {
	return fmt.Sprintf("%d\t%s\t%s", week, v.Check, v.Where)
}

// parsePins reads calibration.txt: blank lines and # comments are ignored, and
// a pin may appear more than once when one slot raises the same check twice.
func parsePins(text string) map[string]int {
	out := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		out[strings.Join(f[:3], "\t")]++
	}
	return out
}

func compare(found []string, pinned map[string]int) int {
	got := map[string]int{}
	for _, k := range found {
		got[k]++
	}
	var added, gone []string
	for k, n := range got {
		for i := pinned[k]; i < n; i++ {
			added = append(added, k)
		}
	}
	for k, n := range pinned {
		for i := got[k]; i < n; i++ {
			gone = append(gone, k)
		}
	}
	sort.Strings(added)
	sort.Strings(gone)
	fmt.Printf("CALIBRATION: %d errors found, %d pinned, %d new, %d gone\n", len(found), sum(pinned), len(added), len(gone))
	for _, k := range added {
		fmt.Println("  NEW  (a check got stricter or broke):", strings.ReplaceAll(k, "\t", "  "))
	}
	for _, k := range gone {
		fmt.Println("  GONE (a check got looser):           ", strings.ReplaceAll(k, "\t", "  "))
	}
	if len(added)+len(gone) > 0 {
		fmt.Println("  Read each one. Fix the check, or rule on the week, then `-all -pin`.")
		return 1
	}
	return 0
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

// writePins keeps the comments already in the file and replaces the pins.
// A newly pinned line arrives without a reason; add one before committing.
func writePins(found []string) error {
	var head []string
	for _, line := range strings.Split(calibration, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			head = append(head, line)
		}
	}
	reasons := map[string]string{}
	for _, line := range strings.Split(calibration, "\n") {
		f := strings.Split(line, "\t")
		if len(f) >= 4 {
			reasons[strings.Join(f[:3], "\t")] = f[3]
		}
	}
	sort.Strings(found)
	var b strings.Builder
	for _, h := range head {
		b.WriteString(h + "\n")
	}
	b.WriteString("\n")
	for _, k := range found {
		b.WriteString(k + "\t" + reasons[k] + "\n")
	}
	if err := os.WriteFile(calibrationPath, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("pinned %d errors to %s. A pin with no reason is unreviewed: give it one.\n", len(found), calibrationPath)
	return nil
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
