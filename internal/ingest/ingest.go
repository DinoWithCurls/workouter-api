// Package ingest distils the stored weeks into week_digests. It runs after a
// log arrives, from cmd/dbingest or from the API, and is safe to run again at
// any time: every digest is derivable from `weeks`, and a digest is keyed by
// (week, movement), so a rerun replaces rather than duplicates.
//
// The judgement it makes and stores is the drop classification: when a load
// came down, was that pain, a deliberate hold, or silence. See internal/classify.
package ingest

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"workouter-api/internal/classify"
	"workouter-api/internal/digest"
	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// Counts is what a rebuild did, for a report.
type Counts struct {
	Written   int
	Skipped   int
	Orphans   map[string]int
	Dropped   int
	Collapsed int
	// Pains is every pain_override, in the order found, so the run can be read
	// against what he remembers happening.
	Pains []string
	// OutcomeInDifficulty counts rows whose difficulty said "couldn't complete",
	// which is an outcome and not a difficulty. Stored as NULL here; the raw
	// value is still in the document.
	OutcomeInDifficulty int
	// WithImplement counts rows that say what their load was lifted on.
	// UnknownImplements is names a week recorded that the store does not have;
	// Outgrown is movement@implement pairs recorded under an older library that
	// today's no longer allows. Both are stored with no implement rather than
	// failing the run.
	WithImplement     int
	UnknownImplements map[string]int
	Outgrown          map[string]int
}

// Rebuild distils every stored week up to upTo (0 is all) into digests.
// dryRun computes and counts but writes nothing.
func Rebuild(ctx context.Context, db *store.DB, upTo int, dryRun bool) (Counts, error) {
	plans, logs, err := db.Weeks(ctx)
	if err != nil {
		return Counts{}, fmt.Errorf("reading weeks: %w", err)
	}
	if len(plans) == 0 {
		return Counts{}, fmt.Errorf("no weeks in the store: run `go run ./cmd/dbseed` first")
	}
	known, err := db.MovementIDs(ctx)
	if err != nil {
		return Counts{}, err
	}
	gym, err := db.GymProfile(ctx)
	if err != nil {
		return Counts{}, err
	}
	c := Counts{Orphans: map[string]int{}, UnknownImplements: map[string]int{}, Outgrown: map[string]int{}}
	movements := digest.Build(plans, logs, upTo)

	for _, m := range movements {
		if !known[m.PatternID] {
			// A retired patternId, sitting inside a stored document. The
			// document keeps it; the digest cannot reference it.
			c.Orphans[m.PatternID]++
			continue
		}

		// One flat list, oldest first. The comparison that classifies a drop
		// is exposure-to-exposure, not week-to-week: 5kg on Monday and 2.5kg
		// on Thursday is a drop, and the week-to-week version of this could
		// not see it. That is exactly how the week 2 lateral_raise flare was
		// missed on the first run.
		var all []digest.Exposure
		for _, e := range m.Exposures {
			if e.Skipped || len(e.Reps) == 0 {
				c.Skipped++
				continue
			}
			all = append(all, e)
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].Week != all[j].Week {
				return all[i].Week < all[j].Week
			}
			return all[i].Day < all[j].Day
		})

		byWeek := map[int][]digest.Exposure{}
		droppedAt := map[int]bool{} // week -> did the load come down at any point in it
		var prev *float64
		for _, e := range all {
			if classify.Dropped(prev, e.WeightKg) {
				droppedAt[e.Week] = true
			}
			byWeek[e.Week] = append(byWeek[e.Week], e)
			if e.WeightKg != nil {
				prev = e.WeightKg
			}
		}

		weeks := make([]int, 0, len(byWeek))
		for w := range byWeek {
			weeks = append(weeks, w)
		}
		sort.Ints(weeks)

		for _, w := range weeks {
			exs := byWeek[w]
			last := exs[len(exs)-1]
			if len(exs) > 1 {
				c.Collapsed++
			}

			note := joinNotes(exs)
			// ANY exposure in the week, not just the last one. incline_chest_press
			// week 2 fell 10 to 5 on day 1 and held at 5 on day 4; reading only
			// the final exposure called that week "no change".
			dropped := droppedAt[w]
			if dropped {
				c.Dropped++
			}

			// Pain is asked of the whole week's notes and asked regardless of
			// what the load did. It is a flag for a human read, not a ruling.
			painFlag, site := classify.Pain(note)
			if painFlag {
				where := site
				if where == "" {
					where = "site not named"
				}
				c.Pains = append(c.Pains,
					fmt.Sprintf("week %d d%d  %-26s %-14s %s", w, last.Day, m.PatternID, where, firstLine(note)))
			}

			diff := last.Difficulty
			incomplete := false
			if diff == "couldn't complete" {
				// An outcome wearing a difficulty. The CHECK on this column
				// only knows easy/moderate/hard, and reconciling the two
				// channels is the app's job, not this command's. The outcome
				// itself is kept in `incomplete` (0010): dropped, it hid two
				// failed weeks from the reduction check.
				c.OutcomeInDifficulty++
				diff = ""
				incomplete = true
			}

			// The implement of the LAST exposure, because that is the exposure
			// whose load the row carries -- an earlier session's implement would
			// describe a different number.
			//
			// History is read in today's library, not the one the week was
			// logged under. The library evolves -- on 2026-07-26 the Smith machine
			// got its own implement, and week 3 still calls a Smith squat "barbell"
			// -- and a line naming an implement the movement can no longer use
			// would tell agent 1 to keep something the validator refuses. Weeks
			// logged against the current library never hit this.
			impl := last.Implement
			outgrown := false
			if impl != "" {
				if _, ok := gym.Implements[impl]; !ok {
					c.UnknownImplements[impl]++
					impl = ""
				} else if legal := gym.Movements[m.PatternID]; len(legal) > 0 && !slices.Contains(legal, impl) {
					c.Outgrown[fmt.Sprintf("w%d %s@%s", w, m.PatternID, impl)]++
					impl = ""
					outgrown = true
				}
			}
			if impl != "" {
				c.WithImplement++
			}

			day := last.Day
			g := store.Digest{
				Week:               w,
				MovementID:         m.PatternID,
				Day:                &day,
				CarriedLoadKg:      last.WeightKg,
				Implement:          nilIfEmpty(impl),
				TopLoadKg:          topLoad(exs, last.Implement),
				ImplementOutgrown:  outgrown,
				Incomplete:         incomplete,
				Reps:               last.Reps,
				Difficulty:         nilIfEmpty(diff),
				Note:               nilIfEmpty(note),
				PrescribedWeightKg: last.Prescribed,
				PrescribedReps:     nilIfEmpty(prescribedReps(plans, w, last.Day, m.PatternID)),
				Dropped:            dropped,
				PainFlag:           painFlag,
				PainSite:           nilIfEmpty(site),
				RepSlope:           classify.Slope(last.Reps),
				Exposures:          len(exs),
				// 3: rows carry the implement (0005). 4: and the outcome (0010).
				DigestVersion: 4,
			}
			if !dryRun {
				if err := db.PutDigest(ctx, g); err != nil {
					return c, err
				}
			}
			c.Written++
		}
	}

	return c, nil
}

func joinNotes(exs []digest.Exposure) string {
	var parts []string
	for _, e := range exs {
		if s := strings.TrimSpace(e.Notes); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " | ")
}

func prescribedReps(plans map[int]model.Plan, week, day int, id string) string {
	p, ok := plans[week]
	if !ok {
		return ""
	}
	for _, d := range p.Days {
		if d.DayNumber != day {
			continue
		}
		for _, e := range d.Exercises {
			if e.PatternID == id {
				return e.TargetReps
			}
		}
	}
	return ""
}

// firstLine keeps the report readable when a week's notes were joined.
func firstLine(s string) string {
	if i := strings.Index(s, " | "); i >= 0 {
		s = s[:i] + " …"
	}
	if len(s) > 64 {
		s = s[:61] + "..."
	}
	return s
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// topLoad is the heaviest load carried in a week's exposures on the implement
// the last one was lifted on. A heavy day and a light day of one movement are
// both real; a step is measured from the heavy one (0007).
func topLoad(exs []digest.Exposure, implement string) *float64 {
	var top *float64
	for _, e := range exs {
		if e.WeightKg == nil || e.Implement != implement {
			continue
		}
		if top == nil || *e.WeightKg > *top {
			w := *e.WeightKg
			top = &w
		}
	}
	return top
}
