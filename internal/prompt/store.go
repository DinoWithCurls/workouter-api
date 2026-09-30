package prompt

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// HistoryCap is how many weeks of each movement the history block carries.
//
// Three is the number the ledger is sized on. It is not a token-saving
// compromise: two exposures is what rule 3 needs to see a consolidation, and
// the third is what distinguishes "held once" from "stuck". A fourth adds
// weeks that no rule reads.
//
// A var and not a const solely so `go run ./cmd/budget -cap N` can price the
// alternatives -- cap 2 costs 1,499 and cap 1 costs 892, measured 2026-09-07.
// Nothing else writes it and nothing else should: the cap is a design decision,
// not a runtime knob.
var HistoryCap = 3

// Source is everything the context builder needs, and the only thing it is
// allowed to read.
//
// Rules are a []byte rather than a store read, and that is the honest state of
// affairs: nothing has ever written a row to the `rules` table, and nothing
// will until RULES_OF_CREATION.md exists at Phase 4. Naming it here as the one
// file-shaped input keeps that visible instead of burying a os.ReadFile inside
// the builder.
type Source struct {
	Rules []byte
	DB    *store.DB
}

// History renders the digest: one line per movement, oldest exposure first.
//
// Compact on purpose — this is the block that would grow every week if it were
// not capped, and prose here is paid for forever. Two of the digest's stored
// columns are rendered and two are not, and the split is the whole argument of
// the 2026-09-07 ingest rewrite:
//
//	dropped    RENDERED. It is computed exposure-to-exposure, across exposures
//	           that collapsed into one row, so a reader comparing the loads on
//	           these lines cannot recover it. 5kg on Monday and 2.5kg on
//	           Thursday is a drop the week-grain line cannot show.
//	note       RENDERED, verbatim. It is the only thing that says why, and the
//	           model is the only reader in this system that can read it.
//	pain_flag  NOT rendered as a flag. The note it points at is right there and
//	           says it better; a "PAIN" token beside a sentence that already
//	           reports pain is the keyword matcher leaking back into the prompt.
//	           The flag earns its place in the store, where it is an index.
//	rep_slope  NOT rendered. It is a fit over the reps, and the reps are on the
//	           line. Sending both is sending the same fact twice.
//	implement  RENDERED as @implement, only where it is not the movement's
//	           first listed implement. The rules tell agent 1 to keep the
//	           implement his history shows, and until 0005 no line showed one.
//	           The first listed one is what the app falls back to when nothing
//	           was recorded, so leaving it off costs no information and most
//	           lines nothing.
//
// implementsOf is each movement's implements in the order MOVEMENTS lists
// them.
func History(byMovement map[string][]store.Digest, names map[string]model.Pattern, implementsOf map[string][]string) string {
	ids := make([]string, 0, len(byMovement))
	for id := range byMovement {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var b strings.Builder
	fmt.Fprintf(&b, "HISTORY — one line per movement, oldest first, last %d weeks of each\n", HistoryCap)
	// A legend, because the compaction is not self-evident and the first real
	// generation guessed at shapes nobody had given it. Facts belong in the
	// block; the rules stay judgment.
	b.WriteString("w5d2 = week 5 day 2 | xN = N exposures that week on one line | " +
		"of R = the rep target, latest week | dropped = the load fell within the week | (asked N) = N was prescribed, something else was carried | " +
		"Nkg@x = lifted on implement x; no @ = on the first implement MOVEMENTS lists for it\n")
	for _, id := range ids {
		rows := byMovement[id]
		// The id alone: the name repeated it, ~3 tokens a line.
		fmt.Fprintf(&b, "%s:", id)
		for ri, g := range rows {
			b.WriteString(" | ")
			fmt.Fprintf(&b, "w%d", g.Week)
			if g.Day != nil {
				fmt.Fprintf(&b, "d%d", *g.Day)
			}
			fmt.Fprintf(&b, " %s", kg(g.CarriedLoadKg))
			if g.Implement != nil {
				if impls := implementsOf[id]; len(impls) == 0 || *g.Implement != impls[0] {
					fmt.Fprintf(&b, "@%s", *g.Implement)
				}
			}
			fmt.Fprintf(&b, " %s", repList(g.Reps))
			// The target, on the latest exposure only: rule 3 steps on reps
			// measured against it, and until 2026-09-30 it was not here, so
			// 15/15/15 could not be read as the top of 12-15. His weeks 1-6 took
			// the step after every set reached the top 17 times of 27.
			if ri == len(rows)-1 && g.PrescribedReps != nil && *g.PrescribedReps != "" {
				fmt.Fprintf(&b, " of %s", *g.PrescribedReps)
			}
			if g.Exposures > 1 {
				fmt.Fprintf(&b, " x%d", g.Exposures)
			}
			if g.Difficulty != nil && *g.Difficulty != "" {
				fmt.Fprintf(&b, " %s", *g.Difficulty)
			}
			if g.Incomplete {
				b.WriteString(" couldn't complete")
			}
			if g.Dropped {
				b.WriteString(" dropped")
			}
			if g.PrescribedWeightKg != nil && !sameLoad(g.PrescribedWeightKg, g.CarriedLoadKg) {
				fmt.Fprintf(&b, " (asked %s)", kg(g.PrescribedWeightKg))
			}
			if g.Note != nil && strings.TrimSpace(*g.Note) != "" {
				fmt.Fprintf(&b, " note: %s", strings.TrimSpace(*g.Note))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Parked is a movement that looks taken out for pain: its last logged week
// carries a note that mentions pain, and no plan has prescribed it since.
type Parked struct {
	MovementID string
	LastWeek   int
	WeeksAway  int
	// Note is what he wrote that week, which says what hurt.
	Note string
}

// OutForPain is the evidence for the return rule, ruled 2026-09-15.
//
// Until then nothing brought such an exercise back. Rule 4's override ends only
// on a clean exposure, and an exercise that is no longer prescribed never gets
// one: lying_triceps_extension had been out since week 4, with no entry anywhere
// saying why or when it would return. A rule whose evidence is not in the prompt
// cannot be followed, so the candidates are listed rather than left for the
// model to notice.
//
// It is an index, not a ruling. pain_flag is a keyword match on the note, which
// is why the heading says "mentions pain", and the note itself sits on the
// movement's history line for the model to read. A plan for targetWeek does not
// count as prescribing it since: that is the week being decided.
func OutForPain(hist map[string][]store.Digest, plans map[int]model.Plan, targetWeek int) []Parked {
	var out []Parked
	for id, rows := range hist {
		if len(rows) == 0 || !rows[len(rows)-1].PainFlag {
			continue
		}
		last := rows[len(rows)-1].Week
		since := false
		for w, p := range plans {
			if w > last && w < targetWeek && prescribes(p, id) {
				since = true
				break
			}
		}
		if !since {
			p := Parked{MovementID: id, LastWeek: last, WeeksAway: targetWeek - last - 1}
			if n := rows[len(rows)-1].Note; n != nil {
				p.Note = strings.Join(strings.Fields(*n), " ")
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MovementID < out[j].MovementID })
	return out
}

// OutForPainText renders the list for a task, or "" when nothing is out.
func OutForPainText(parked []Parked) string {
	if len(parked) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("OUT FOR PAIN -- not prescribed since a note that mentions pain; the return rule decides which are due back:\n")
	for _, p := range parked {
		s := "s"
		if p.WeeksAway == 1 {
			s = ""
		}
		fmt.Fprintf(&b, "%s: last done w%d, away %d week%s", p.MovementID, p.LastWeek, p.WeeksAway, s)
		if p.Note != "" {
			note := p.Note
			if r := []rune(note); len(r) > 100 {
				note = string(r[:100]) + "..."
			}
			fmt.Fprintf(&b, `, note "%s"`, note)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func prescribes(p model.Plan, id string) bool {
	for _, d := range p.Days {
		for _, e := range d.Exercises {
			if e.PatternID == id {
				return true
			}
		}
	}
	return false
}

func kg(w *float64) string {
	if w == nil {
		return "bw"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", *w), "0"), ".") + "kg"
}

func repList(r []int) string {
	parts := make([]string, len(r))
	for i, n := range r {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, "/")
}

func sameLoad(a, b *float64) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	default:
		return *a == *b
	}
}
