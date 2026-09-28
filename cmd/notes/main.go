// Command notes compares ways of writing a week's notes on the same decided
// week: agent 2 (the model, run N times), the code templates, and -- when the
// decisions file is one of his real weeks -- the notes he actually trained with.
//
//	go run ./cmd/notes -week 6 -decisions "../plans and logs/week-6-plan.json" -runs 2
//
// Each is checked (validate.Notes), measured, and written to runs/ with a blind
// page: every slot's notes in shuffled order, a pick per slot, and a reveal.
// Agent 2 spends real calls, about 5k tokens a run. The templates spend none.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/config"
	"workouter-api/internal/generate"
	"workouter-api/internal/groq"
	"workouter-api/internal/load"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

const personID = "default"

// Candidate is one way of writing the week's notes.
type Candidate struct {
	Source   string             `json:"source"`
	Notes    generate.Notes     `json:"notes"`
	Tokens   int                `json:"tokens"`
	Calls    int                `json:"calls"`
	Findings []validate.Finding `json:"findings"`
	// RepGoalConflicts counts notes that set a rep goal above the slot's own
	// target, the failure seen in the first agent 2 week. A heuristic: it reads
	// "N reps", "hit N", "get to N" and "to N".
	RepGoalConflicts int     `json:"repGoalConflicts"`
	MeanWords        float64 `json:"meanWords"`
	MaxWords         int     `json:"maxWords"`
	Err              string  `json:"error,omitempty"`
}

func main() {
	var (
		week    = flag.Int("week", 0, "the week the decisions are for (required)")
		decided = flag.String("decisions", "", "a plan or decisions file (required)")
		runs    = flag.Int("runs", 2, "agent 2 runs; 0 compares the templates and his notes only")
		effort  = flag.String("effort", "low", "reasoning_effort for agent 2")
	)
	flag.Parse()
	if *week <= 0 || *decided == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*week, *decided, *runs, *effort); err != nil {
		fmt.Fprintln(os.Stderr, "notes:", err)
		os.Exit(1)
	}
}

func run(week int, decided string, runs int, effort string) error {
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`", config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	rules, err := os.ReadFile("RULES_OF_CREATION.md")
	if err != nil {
		return err
	}
	notesRules, err := os.ReadFile(prompt.NotesRulesPath)
	if err != nil {
		return err
	}
	c, err := prompt.Source{Rules: rules, NotesRules: notesRules, DB: store.New(conn)}.Load(ctx, personID, week)
	if err != nil {
		return err
	}
	days, err := load.Days(decided)
	if err != nil {
		return err
	}
	req, facts, err := c.Notes(days)
	if err != nil {
		return err
	}
	slots := c.SlotFacts(days)
	fmt.Printf("week %d, %d slots, from %s; agent 2's prompt is %d tokens\n", week, len(slots), decided, req.Tokens())

	var cands []Candidate
	if real, ok := realNotes(decided); ok {
		cands = append(cands, measure(Candidate{Source: "his real notes", Notes: real}, slots, facts))
	}
	cands = append(cands, measure(Candidate{Source: "code templates", Notes: generate.TemplateNotes(slots, c.HoldsAll())}, slots, facts))

	if runs > 0 {
		key, err := config.APIKey()
		if err != nil {
			return err
		}
		llm := groq.Retrying{C: groq.New(key), Log: func(s string) { fmt.Println(s) }}
		wait := generate.Pace(62 * time.Second)
		for i := 1; i <= runs; i++ {
			w := &generate.Writer{Week: c, LLM: llm, Effort: effort, Repairs: 2, Wait: wait, Log: func(s string) { fmt.Println("  " + s) }}
			fmt.Printf("\nagent 2, run %d of %d\n", i, runs)
			res, err := w.Run(ctx, days)
			cand := Candidate{Source: fmt.Sprintf("agent 2, run %d", i), Notes: res.Notes, Calls: len(res.Calls)}
			for _, call := range res.Calls {
				cand.Tokens += call.Usage.TotalTokens
			}
			if err != nil {
				cand.Err = err.Error()
			}
			cands = append(cands, measure(cand, slots, facts))
		}
	}

	fmt.Printf("\n%-18s %6s %5s %7s %9s %10s %9s\n", "source", "tokens", "calls", "errors", "rep-goal", "mean words", "max words")
	for _, cd := range cands {
		fmt.Printf("%-18s %6d %5d %7d %9d %10.1f %9d", cd.Source, cd.Tokens, cd.Calls, validate.Errors(cd.Findings), cd.RepGoalConflicts, cd.MeanWords, cd.MaxWords)
		if cd.Err != "" {
			fmt.Printf("  (%s)", cd.Err)
		}
		fmt.Println()
	}

	stamp := time.Now().Format("20060102-150405")
	base := filepath.Join("runs", fmt.Sprintf("%s-notes-w%d", stamp, week))
	b, _ := json.MarshalIndent(map[string]any{"week": week, "decisions": decided, "candidates": cands}, "", "  ")
	if err := os.WriteFile(base+"-compare.json", b, 0o644); err != nil {
		return err
	}
	if err := writeBlind(base+"-blind.html", week, slots, cands); err != nil {
		return err
	}
	fmt.Printf("\ncomparison: %s-compare.json\nblind page: %s-blind.html\n", base, base)
	return nil
}

// realNotes reads the notes a real plan file carries, keyed like agent 2's.
func realNotes(path string) (generate.Notes, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return generate.Notes{}, false
	}
	var p model.Plan
	if json.Unmarshal(b, &p) != nil {
		return generate.Notes{}, false
	}
	n := generate.Notes{Coach: p.CoachNotes, BySlot: map[string]string{}}
	for _, d := range p.Days {
		for i, e := range d.Exercises {
			if e.Notes != "" {
				n.BySlot[model.SlotKey(d.DayNumber, i+1)] = e.Notes
			}
		}
	}
	return n, len(n.BySlot) > 0
}

var repGoal = regexp.MustCompile(`(?i)(?:(\d+)\s+reps|hit\s+(\d+)|get to\s+(\d+)|to\s+(\d+)\s+on)`)

func measure(cd Candidate, slots []prompt.SlotFacts, facts validate.NoteFacts) Candidate {
	cd.Findings = validate.Notes(cd.Notes.Coach, cd.Notes.BySlot, facts)
	total := 0
	for _, sf := range slots {
		note := cd.Notes.BySlot[sf.Key]
		n := len(strings.Fields(note))
		total += n
		if n > cd.MaxWords {
			cd.MaxWords = n
		}
		top := 0
		if all := regexp.MustCompile(`\d+`).FindAllString(sf.Reps, -1); len(all) > 0 {
			top, _ = strconv.Atoi(all[len(all)-1])
		}
		for _, m := range repGoal.FindAllStringSubmatch(note, -1) {
			for _, g := range m[1:] {
				if v, err := strconv.Atoi(g); err == nil && top > 0 && v > top {
					cd.RepGoalConflicts++
				}
			}
		}
	}
	if len(slots) > 0 {
		cd.MeanWords = float64(total) / float64(len(slots))
	}
	return cd
}

type blindOption struct {
	Label  string
	Source int
	Text   string
}

type blindRow struct {
	Key, Title, Facts string
	Options           []blindOption
}

func writeBlind(path string, week int, slots []prompt.SlotFacts, cands []Candidate) error {
	rng := rand.New(rand.NewSource(int64(week)))
	sources := make([]string, len(cands))
	for i, cd := range cands {
		sources[i] = cd.Source
	}
	shuffle := func(texts []string) []blindOption {
		order := rng.Perm(len(texts))
		var out []blindOption
		for j, i := range order {
			out = append(out, blindOption{Label: string(rune('A' + j)), Source: i, Text: texts[i]})
		}
		return out
	}
	var rows []blindRow
	coach := make([]string, len(cands))
	for i, cd := range cands {
		coach[i] = cd.Notes.Coach
	}
	rows = append(rows, blindRow{Key: "coach", Title: "The week's note (coachNotes)", Options: shuffle(coach)})
	for _, sf := range slots {
		texts := make([]string, len(cands))
		for i, cd := range cands {
			texts[i] = cd.Notes.BySlot[sf.Key]
		}
		w := "bodyweight"
		if sf.Kg != nil {
			w = strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", *sf.Kg), "0"), ".") + "kg"
		}
		rows = append(rows, blindRow{
			Key:     sf.Key,
			Title:   fmt.Sprintf("Day %d · %s", sf.Day, sf.Name),
			Facts:   fmt.Sprintf("%d x %s @ %s (%s)", sf.Sets, sf.Reps, w, sf.Implement),
			Options: shuffle(texts),
		})
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	srcJSON, _ := json.Marshal(sources)
	return blindPage.Execute(f, map[string]any{"Week": week, "Rows": rows, "Sources": template.JS(srcJSON)})
}

var blindPage = template.Must(template.New("blind").Parse(`<!doctype html>
<meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Week {{.Week}} notes, blind</title>
<style>
:root{--bg:#f4f5f3;--card:#fff;--ink:#1b2023;--muted:#5d676d;--line:#d6dad6;--pick:#1e5a86;--pick-soft:#dde9f3}
@media (prefers-color-scheme:dark){:root{--bg:#121517;--card:#1a1e21;--ink:#e4e7e8;--muted:#9aa4aa;--line:#2e363b;--pick:#82b6de;--pick-soft:#1c3345}}
body{background:var(--bg);color:var(--ink);font:15px/1.55 system-ui,sans-serif;margin:0;padding:24px 16px 80px}
main{max-width:760px;margin:0 auto}
h1{font-size:24px;margin:0 0 4px}.lede{color:var(--muted);margin:0 0 20px}
.row{background:var(--card);border:1px solid var(--line);border-radius:8px;padding:14px 16px;margin-bottom:12px}
.row h2{font-size:15px;margin:0}.facts{color:var(--muted);font-size:13px;margin:2px 0 10px;font-family:ui-monospace,monospace}
label{display:grid;grid-template-columns:22px 18px 1fr;gap:8px;align-items:start;padding:8px;border-radius:6px;cursor:pointer}
label:hover{background:var(--bg)}input:checked+b{color:var(--pick)}label:has(input:checked){background:var(--pick-soft)}
.src{display:none;font-size:12px;color:var(--pick);grid-column:3}.revealed .src{display:block}
button{font:inherit;padding:10px 16px;border-radius:6px;border:1px solid var(--pick);background:var(--pick);color:#fff;cursor:pointer}
#tally{margin-top:14px;white-space:pre-line}
</style>
<main>
<h1>Week {{.Week}} notes, blind</h1>
<p class="lede">For each exercise, pick the note you would rather read between sets. The sources are hidden and shuffled per row. When done, press Reveal.</p>
{{range .Rows}}<section class="row"><h2>{{.Title}}</h2>{{if .Facts}}<div class="facts">{{.Facts}}</div>{{end}}
{{$k := .Key}}{{range .Options}}<label><input type="radio" name="{{$k}}" value="{{.Source}}"><b>{{.Label}}</b><span>{{if .Text}}{{.Text}}{{else}}<i>(no note)</i>{{end}}</span><span class="src" data-src="{{.Source}}"></span></label>
{{end}}</section>
{{end}}
<button id="reveal">Reveal and count</button>
<div id="tally"></div>
</main>
<script>
const sources = {{.Sources}};
document.getElementById('reveal').onclick = () => {
  document.body.classList.add('revealed');
  document.querySelectorAll('.src').forEach(s => s.textContent = sources[+s.dataset.src]);
  const counts = sources.map(() => 0); let n = 0;
  document.querySelectorAll('input:checked').forEach(i => { counts[+i.value]++; n++; });
  document.getElementById('tally').textContent = n + ' picks\n' + sources.map((s, i) => s + ': ' + counts[i]).join('\n');
};
</script>
`))
