package daycontext

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/store"
	"workouter-api/internal/workout"
)

// HistoryCap is how many weeks of each movement a day's line carries.
//
// Three is not a token-saving compromise: two exposures is what L1 needs to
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
}

// Parked is a movement that looks taken out for pain: its last logged week
// carries a note that mentions pain, and no plan has prescribed it since.
type Parked struct {
	MovementID string
	WeeksAway  int
	// PainFreeKg is the last load carried with no pain, which it comes back at;
	// 0 when the history shows none.
	PainFreeKg float64
}

// OutForPain is the evidence for P4, the return rule.
//
// P3's pain hold ends only on a clean exposure, and an exercise that is no
// longer prescribed never gets one, so without this nothing brings it back. A
// rule whose evidence is not in the prompt cannot be followed, so the
// candidates are listed rather than left for the model to notice.
//
// It is an index, not a ruling. pain_flag is a keyword match on the note, and
// the note itself sits on the movement's line for the model to read. A plan for targetWeek does not
// count as prescribing it since: that is the week being decided.
func OutForPain(hist map[string][]store.Digest, plans map[int]workout.Plan, targetWeek int) []Parked {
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
			p := Parked{MovementID: id, WeeksAway: targetWeek - last - 1}
			for i := len(rows) - 1; i >= 0; i-- {
				if !rows[i].PainFlag && rows[i].CarriedLoadKg != nil {
					p.PainFreeKg = *rows[i].CarriedLoadKg
					break
				}
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MovementID < out[j].MovementID })
	return out
}

func prescribes(p workout.Plan, id string) bool {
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
