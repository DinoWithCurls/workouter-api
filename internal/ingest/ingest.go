// Package ingest distils the stored weeks into week_digests. It runs after a
// log arrives, from cmd/dbingest or from the API, and is safe to run again at
// any time: every digest is derivable from `weeks`, and a rerun replaces the
// digests it covers, deleting the ones no longer derived.
//
// What it stores are facts, not rulings: whether a load came down, whether the
// note mentions pain, and the rep slope. See internal/classify.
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
	"workouter-api/internal/note"
	"workouter-api/internal/store"
)

// Counts is what a rebuild did, for a report.
type Counts struct {
	Written   int
	Skipped   int
	Swapped   int
	Orphans   map[string]int
	Dropped   int
	Collapsed int
	// Pains is every pain flag, in the order found, so the run can be read
	// against what the user remembers happening.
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
	src, err := readSource(ctx, db)
	if err != nil {
		return Counts{}, err
	}
	c := Counts{Orphans: map[string]int{}, UnknownImplements: map[string]int{}, Outgrown: map[string]int{}}
	var out []store.Digest
	for _, m := range digest.Build(src.plans, src.logs, upTo) {
		if !src.known[m.PatternID] {
			// A movement id no longer in the store, sitting inside a stored
			// document. The document keeps it; the digest cannot reference it.
			c.Orphans[m.PatternID]++
			continue
		}
		out = append(out, movementRows(m, src, &c)...)
	}

	if !dryRun {
		if err := db.ReplaceDigests(ctx, upTo, out); err != nil {
			return c, err
		}
	}
	return c, nil
}

// source is what a rebuild reads from the store.
type source struct {
	plans map[int]model.Plan
	logs  map[int]model.Log
	known map[string]bool
	gym   model.GymProfile
}

func readSource(ctx context.Context, db *store.DB) (source, error) {
	plans, logs, err := db.Weeks(ctx)
	if err != nil {
		return source{}, fmt.Errorf("reading weeks: %w", err)
	}
	if len(plans) == 0 {
		return source{}, fmt.Errorf("no weeks in the store: run `go run ./cmd/dbseed` first")
	}
	known, err := db.MovementIDs(ctx)
	if err != nil {
		return source{}, err
	}
	gym, err := db.GymProfile(ctx)
	if err != nil {
		return source{}, err
	}
	return source{plans: plans, logs: logs, known: known, gym: gym}, nil
}

// movementRows is one row per week the movement was performed.
func movementRows(m digest.Movement, src source, c *Counts) []store.Digest {
	all := performed(m.Exposures, c)

	byWeek := map[int][]digest.Exposure{}
	for _, e := range all {
		byWeek[e.Week] = append(byWeek[e.Week], e)
	}
	flags := flagWeeks(m.PatternID, all, src.gym)

	weeks := make([]int, 0, len(byWeek))
	for w := range byWeek {
		weeks = append(weeks, w)
	}
	sort.Ints(weeks)

	var rows []store.Digest
	for _, w := range weeks {
		rows = append(rows, weekRow(m.PatternID, w, byWeek[w], flags[w], src, c))
		c.Written++
	}
	return rows
}

func performed(exs []digest.Exposure, c *Counts) []digest.Exposure {
	// One flat list, oldest first. A drop is judged exposure-to-exposure,
	// not week-to-week: 5kg on Monday and 2.5kg on Thursday is a drop, and
	// a week-to-week comparison cannot see it.
	var all []digest.Exposure
	for _, e := range exs {
		if e.Swapped {
			c.Swapped++
			continue
		}
		if e.Skipped || len(e.Reps) == 0 {
			c.Skipped++
			continue
		}
		all = append(all, e)
	}
	// Stable, so two exposures on one day keep the order they were logged in.
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Week != all[j].Week {
			return all[i].Week < all[j].Week
		}
		return all[i].Day < all[j].Day
	})
	return all
}

// weekRow is the digest row for one movement in one week. exs is that week's
// exposures, oldest first.
func weekRow(id string, w int, exs []digest.Exposure, f weekFlags, src source, c *Counts) store.Digest {
	last := exs[len(exs)-1]
	if len(exs) > 1 {
		c.Collapsed++
	}

	note := joinNotes(exs)
	// ANY exposure in the week, not just the last one: a load that fell
	// 10 to 5 on day 1 and held at 5 on day 4 still dropped.
	dropped := f.dropped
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
			fmt.Sprintf("week %d d%d  %-26s %-14s %s", w, last.Day, id, where, firstLine(note)))
	}

	diff, incomplete := outcome(last, c)
	impl, outgrown := storedImplement(id, w, last, src.gym, c)

	day := last.Day
	return store.Digest{
		Week:               w,
		MovementID:         id,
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
		PrescribedReps:     nilIfEmpty(prescribedReps(src.plans, w, last.Day, id)),
		Dropped:            dropped,
		Later:              f.later,
		PainFlag:           painFlag,
		PainSite:           nilIfEmpty(site),
		RepSlope:           classify.Slope(last.Reps),
		Exposures:          len(exs),
		// 3: rows carry the implement. 4: and the outcome. 5: and off-plan.
		// 6: and whether it came later in the session.
		DigestVersion: 6,
		// Marked when the exposure whose load the row carries was
		// off-plan. Off-plan work is history like any other: in week 2
		// an unplanned lateral raise carried the shoulder-pain note.
		OffPlan: last.OffPlan,
	}
}

func outcome(last digest.Exposure, c *Counts) (diff string, incomplete bool) {
	diff = last.Difficulty
	incomplete = last.Incomplete
	if diff == "couldn't complete" {
		// An outcome wearing a difficulty. The CHECK on this column
		// only knows easy/moderate/hard, so the outcome is kept in
		// `incomplete` instead, where the reduction check can see it.
		c.OutcomeInDifficulty++
		diff = ""
		incomplete = true
	}
	return diff, incomplete
}

func storedImplement(id string, w int, last digest.Exposure, gym model.GymProfile, c *Counts) (impl string, outgrown bool) {
	// The implement of the LAST exposure, because that is the exposure
	// whose load the row carries -- an earlier session's implement would
	// describe a different number.
	//
	// History is read in today's library, not the one the week was
	// logged under. The library evolves, and a line naming an implement
	// the movement can no longer use would tell the agent to keep
	// something the validator refuses.
	impl = last.Implement
	if impl != "" {
		if _, ok := gym.Implements[impl]; !ok {
			c.UnknownImplements[impl]++
			impl = ""
		} else if legal := gym.Movements[id]; len(legal) > 0 && !slices.Contains(legal, impl) {
			c.Outgrown[fmt.Sprintf("w%d %s@%s", w, id, impl)]++
			impl = ""
			outgrown = true
		}
	}
	if impl != "" {
		c.WithImplement++
	}
	return impl, outgrown
}

// weekFlags is what comparing a week's exposures to the ones before them found.
type weekFlags struct {
	// dropped: any exposure in the week was lighter than the one before it.
	dropped bool
	// later: the exposure the row shows (the week's last) was done later in its
	// session than the one before it. Not "any": the row carries that one's
	// load and reps, and a flag from another session would describe a number
	// the line does not show.
	later bool
}

// flagWeeks judges each exposure against the one before it, across weeks. all
// is one movement's exposures, oldest first.
//
// A drop needs the same implement on both sides: moving from the dumbbells to
// the pin stack is a different number, not a lighter load. Where either side
// names no implement and the movement has more than one, nothing says they
// differ and the numbers are compared as they stand. On an inverted implement
// (an assist stack) a bigger number is the lighter load.
//
// Later needs a recorded order on both sides; a missing one is not later.
func flagWeeks(id string, all []digest.Exposure, gym model.GymProfile) map[int]weekFlags {
	out := map[int]weekFlags{}
	var prev *float64
	var prevImpl string
	var prevOrder int
	for _, e := range all {
		impl := implementOf(id, e, gym)
		f := out[e.Week]
		if (prevImpl == "" || impl == "" || prevImpl == impl) &&
			classify.Dropped(prev, e.WeightKg, gym.Implements[impl].Inverted) {
			f.dropped = true
		}
		// Overwritten by each exposure in the week, so the last one decides.
		f.later = prevOrder > 0 && e.Order > prevOrder
		out[e.Week] = f
		if e.WeightKg != nil {
			prev, prevImpl = e.WeightKg, impl
		}
		prevOrder = e.Order
	}
	return out
}

// implementOf is what an exposure's load was lifted on: the one recorded, else
// the movement's only one, else "".
func implementOf(id string, e digest.Exposure, gym model.GymProfile) string {
	if e.Implement != "" {
		return e.Implement
	}
	if legal := gym.Movements[id]; len(legal) == 1 {
		return legal[0]
	}
	return ""
}

// joinNotes is the week's notes for a movement, cleaned and capped: the
// digest keeps note.Stored characters, and the raw log keeps the rest.
func joinNotes(exs []digest.Exposure) string {
	var parts []string
	for _, e := range exs {
		if s := note.Clean(e.Notes, note.Stored); s != "" {
			parts = append(parts, s)
		}
	}
	return note.Clean(strings.Join(parts, " | "), note.Stored)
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
