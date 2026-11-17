package dayctx

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/note"
	"workouter-api/internal/store"
)

// HistoryCap is how many weeks of each movement the history block carries.
//
// Three is not a token-saving compromise: two exposures is what rule 3 needs to
// see a consolidation, and the third is what distinguishes "held once" from
// "stuck". A fourth adds weeks that no rule reads.
const HistoryCap = 3

// Source is everything the context builder needs, and the only thing it is
// allowed to read.
//
// Rules are a []byte rather than a store read: they come from a file, and
// naming that one file-shaped input here keeps it visible instead of burying an
// os.ReadFile inside the builder.
type Source struct {
	Rules []byte
	DB    *store.DB
	// Profile, when set, is read in place of the stored one: a profile being
	// checked before it is stored.
	Profile []byte
	// Prompt is how the day is shown to the agent: "" or "v1" is the original
	// layout, "v2" the numbered rules, a static block and one line per
	// movement. Any other value is an error from Load.
	Prompt string
}

// History renders the digest: one line per movement, oldest exposure first.
//
// Compact on purpose — this is the block that would grow every week if it were
// not capped, and prose here is paid for on every turn. Of the digest's stored
// columns, some are rendered and some are not:
//
//	dropped    RENDERED. It is computed exposure-to-exposure, across exposures
//	           that collapsed into one row, so a reader comparing the loads on
//	           these lines cannot recover it. 5kg on Monday and 2.5kg on
//	           Thursday is a drop the week-grain line cannot show.
//	later      RENDERED. The order within a session is not on the line, and a
//	           collapse in reps late in a session is not the same fact as one
//	           early in it.
//	note       RENDERED, cleaned and in quotes (internal/note). It is the only
//	           thing that says why, and the model is the only reader in this
//	           system that can read it. The quotes make it the person's words, not an
//	           instruction; the cap keeps one long note from blocking a day.
//	pain_flag  NOT rendered as a flag. The note it points at is right there and
//	           says it better; a "PAIN" token beside a sentence that already
//	           reports pain is the keyword matcher leaking back into the prompt.
//	           The flag earns its place in the store, where it is an index.
//	rep_slope  NOT rendered. It is a fit over the reps, and the reps are on the
//	           line. Sending both is sending the same fact twice.
//	implement  RENDERED as @implement, only where it is not the movement's
//	           first listed implement. The rules tell the agent to keep the
//	           implement the history shows. The first listed one is what the
//	           app falls back to when nothing was recorded, so leaving it off
//	           costs no information and most lines nothing.
//
// implementsOf is each movement's implements in the order MOVEMENTS lists
// them.
func History(byMovement map[string][]store.Digest, names map[string]model.Pattern, implementsOf map[string][]string) string {
	if len(byMovement) == 0 {
		return ""
	}
	ids := make([]string, 0, len(byMovement))
	for id := range byMovement {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var b strings.Builder
	fmt.Fprintf(&b, "HISTORY — one line per movement, oldest first, last %d weeks of each\n", HistoryCap)
	// A legend, because the compaction is not self-evident and the model
	// guesses at shapes nobody has given it. Facts belong in the block; the
	// rules stay judgment.
	b.WriteString("w5d2 = week 5 day 2 | xN = N exposures that week on one line | " +
		"of R = the rep target, latest week | dropped = lighter than the exposure before it | later = done later in the session than the exposure before it | (asked N) = N was prescribed, something else was carried | " +
		"Nkg@x = lifted on implement x; no @ = on the first implement MOVEMENTS lists for it\n")
	for _, id := range ids {
		rows := byMovement[id]
		// The id alone: a name would repeat it.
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
			// measured against it, and without it 15/15/15 cannot be read as the
			// top of 12-15.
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
			// Off-plan is plain words, so the legend (sent on every request) needs no
			// entry for it.
			if g.OffPlan {
				b.WriteString(" off-plan")
			}
			if g.Dropped {
				b.WriteString(" dropped")
			}
			if g.Later {
				b.WriteString(" later")
			}
			if g.PrescribedWeightKg != nil && !sameLoad(g.PrescribedWeightKg, g.CarriedLoadKg) {
				fmt.Fprintf(&b, " (asked %s)", kg(g.PrescribedWeightKg))
			}
			if g.Note != nil {
				if q := note.Quoted(*g.Note); q != "" {
					fmt.Fprintf(&b, " note: %s", q)
				}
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
	// Note is what the user wrote that week, which says what hurt.
	Note string
	// PainFreeKg is the last load carried with no pain, which it comes back at;
	// 0 when the history shows none.
	PainFreeKg float64
}

// OutForPain is the evidence for the return rule.
//
// Rule 4's override ends only on a clean exposure, and an exercise that is no
// longer prescribed never gets one, so without this nothing brings it back. A
// rule whose evidence is not in the prompt cannot be followed, so the
// candidates are listed rather than left for the model to notice.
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
			for i := len(rows) - 1; i >= 0; i-- {
				if !rows[i].PainFlag && rows[i].CarriedLoadKg != nil {
					p.PainFreeKg = *rows[i].CarriedLoadKg
					break
				}
			}
			if n := rows[len(rows)-1].Note; n != nil {
				p.Note = note.Clean(*n, 100)
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MovementID < out[j].MovementID })
	return out
}

// OutForPainText renders the list, or "" when nothing is out.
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
		// The load it comes back at, for one actually out; one done last week holds.
		if p.WeeksAway >= 1 && p.PainFreeKg > 0 {
			fmt.Fprintf(&b, ", last without pain %skg", trimFloat(p.PainFreeKg))
		} else if p.WeeksAway >= 1 {
			b.WriteString(", never without pain")
		}
		if p.Note != "" {
			fmt.Fprintf(&b, `, note %s`, note.Quoted(p.Note))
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
