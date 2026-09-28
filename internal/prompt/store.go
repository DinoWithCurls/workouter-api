package prompt

import (
	"context"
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
	// NotesRules is agent 2's rules document, RULES_FOR_NOTES.md. Empty is
	// fine for anything that only asks agent 1.
	NotesRules []byte
	DB         *store.DB
}

// BuildWeek assembles agent 1's request for one week, from the store, and
// asserts the budget before returning it.
//
// It returns the Request alongside the error when the budget fails, on
// purpose: the caller almost always wants to print the report and see WHICH
// block broke, and an error that forces the request to be discarded makes the
// diagnosis harder than the failure.
//
// The whole week stopped being the unit on 2026-09-15; see Context.Pairs.
func (s Source) BuildWeek(ctx context.Context, personID string, targetWeek int) (Request, error) {
	c, err := s.Load(ctx, personID, targetWeek)
	if err != nil {
		return Request{}, err
	}
	return c.Whole()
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
		"dropped = the load fell within the week | (asked N) = N was prescribed, something else was carried | " +
		"Nkg@x = lifted on implement x; no @ = on the first implement MOVEMENTS lists for it\n")
	for _, id := range ids {
		rows := byMovement[id]
		name := id
		if p, ok := names[id]; ok {
			name = p.Name
		}
		fmt.Fprintf(&b, "%s (%s):", id, name)
		for _, g := range rows {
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
			if g.Exposures > 1 {
				fmt.Fprintf(&b, " x%d", g.Exposures)
			}
			if g.Difficulty != nil && *g.Difficulty != "" {
				fmt.Fprintf(&b, " %s", *g.Difficulty)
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

// Task is agent 1's brief: decisions, not prose.
//
// It used to read "write week N ... matching the Plan schema", which is the
// SINGLE-agent task and is why the first real call at this prompt size ran out
// of completion budget writing coachNotes. §4 splits on judgment versus voice:
// agent 1 emits ~255 tokens of movement, load and reps, the validator runs on
// those, and agent 2 writes the sentences with none of this context.
//
// Phase 4 added the output shape here rather than to `rules`: the first
// generated week reasoned "Use schema unknown but likely like..." and emitted
// targetSets: 0 on all thirty slots, so the shape is a real gap and it is a
// fact, which is what this block is for.
//
// The shape is placeholders, not an example. Until 2026-09-15 it was a filled-in
// slot -- incline_chest_press, 3 x 8-10 at 7.5 on a dumbbell -- which is his
// real week 6 day 1, on the movement under the live shoulder issue, at its held
// load. A model that copied the example and a model that read the history
// wrote the same slot, so "it held the pressing load" stopped being evidence of
// reading anything. A placeholder cannot be copied into a legal week.
//
// The skeleton -- six days, slot count, slot intent and its rep band, ordering
// -- is built by code and lands here at Phase 5 (§6), against a ceiling sized
// for the ~400 it will cost.
func Task(targetWeek int) string {
	return fmt.Sprintf(`TASK
Decide week %d. Reply with one JSON object and nothing else. Its shape, where every <...> is yours to fill:
{"week":%d,"days":[{"dayNumber":<n>,"label":"<split day>","exercises":[{"patternId":"<id from MOVEMENTS>","targetSets":<n>,"targetReps":"<n or low-high>","targetWeightKg":<rung or null>,"implement":"<one of that movement's implements>"}]}]}
Every slot carries all five fields. targetReps is one target for every set
-- "10" or "8-10" -- never a number per set. targetWeightKg is null only where the
movement has no ladder above. Emit it compact -- no line breaks, no spaces
between tokens. Decisions only: no notes, no coachNotes, no prose. A second
pass writes those and it must not be able to change a number.`, targetWeek, targetWeek)
}
