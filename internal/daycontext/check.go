package daycontext

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"workouter-api/internal/note"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
	"workouter-api/internal/workout"
)

// Check is the nothing-dropped assertions for one day: it builds the day,
// renders it, and checks both against what the store's own functions say of
// the same facts, which work them out separately from the day's builder. It
// returns one line per miss, none when nothing is dropped. The tests run it on
// fixtures; `cmd/agent -dry -check` runs it on the store's weeks.
//
// What it compares:
//
//	every candidate is on exactly one list, in the facts and in the text;
//	every session of its history is on its line, field by field;
//	its allowed load is what its AllowedLoad says (Last, Up, Down, "or lower",
//	earned, held), or the limit an earlier day fixed;
//	its tags are the constraints and pins that apply to it;
//	its carried sets, last range and implements are on its line;
//	each movement parked for pain is out at away 1+ and tagged at away 0;
//	the header facts: swaps, free drops, new movements, the opener, the first
//	assist, the same-type days, the first week's or lighter week's line and the
//	excluded movements.
func (wk *Week) Check(day int, decided []workout.PlanDay) []string {
	var out []string
	miss := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	f, err := wk.dayFacts(day, decided)
	if err != nil {
		return []string{err.Error()}
	}
	text, err := wk.DayContext(day, decided)
	if err != nil {
		return []string{err.Error()}
	}
	if text != f.render() {
		miss("the message is not the facts rendered")
	}
	return append(out, wk.checkFacts(day, decided, f, text)...)
}

// checkFacts is Check on a given set of facts and the text said to render
// them, which is how the tests hand it a day with something taken out.
func (wk *Week) checkFacts(day int, decided []workout.PlanDay, f DayFacts, text string) []string {
	var out []string
	miss := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }

	// Where each movement is, in the facts and in the text.
	cands, _ := wk.Candidates(day)
	want := map[string]bool{}
	for _, id := range cands {
		want[id] = true
	}
	for _, e := range wk.lastWeekExercises(day) {
		want[e.PatternID] = true
	}
	inFacts := map[string][]string{}
	add := func(list, id string) { inFacts[id] = append(inFacts[id], list) }
	lines := map[string]string{}
	for _, l := range f.Keep {
		add("KEEP", l.ID)
	}
	for _, l := range f.Could {
		add("COULD COME IN", l.ID)
	}
	for _, l := range f.Out {
		add("OUT FOR PAIN", l.ID)
	}
	for _, n := range f.New {
		add("NEW", n.ID)
	}
	for _, k := range f.Blocked {
		add("BLOCKED", k.ID)
	}
	for _, id := range f.Excluded {
		add("EXCLUDED", id)
	}
	for _, l := range strings.Split(text, "\n") {
		if i := strings.Index(l, " | "); i > 0 {
			if _, dup := lines[l[:i]]; !dup {
				lines[l[:i]] = l
			}
		}
	}
	for id := range want {
		n := len(inFacts[id])
		if n != 1 {
			miss("%s is on %d lists %v, want exactly one", id, n, inFacts[id])
		}
		if k := textCount(text, id); k != 1 {
			miss("%s is on %d lines of the text, want exactly one", id, k)
		}
	}

	// The independent facts.
	facts := wk.Facts()
	byID := wk.lib.ByID()
	parked := map[string]Parked{}
	for _, p := range OutForPain(wk.hist, wk.plans, wk.target) {
		parked[p.MovementID] = p
	}
	sets := wk.carriedSets(day)
	for _, id := range cands {
		if wk.excluded[id] {
			continue
		}
		list := ""
		if l := inFacts[id]; len(l) == 1 {
			list = l[0]
		}
		if len(validate.BlockedBy(id, wk.target, wk.Constraints())) > 0 {
			if list != "BLOCKED" {
				miss("%s is blocked and is on %q", id, list)
			}
			continue
		}
		if p, ok := parked[id]; ok && p.WeeksAway >= 1 && list != "OUT FOR PAIN" {
			miss("%s is out for pain (away %d) and is on %q", id, p.WeeksAway, list)
		}
		if p, ok := parked[id]; ok && p.WeeksAway == 0 && list == "OUT FOR PAIN" {
			miss("%s had pain last session (away 0) and is listed out for pain", id)
		}
		if list == "NEW" {
			if len(wk.hist[id]) > 0 {
				miss("%s has history and is listed NEW", id)
			}
			if v, ok := validate.FirstAssist(id, facts); ok {
				if !strings.Contains(text, fmt.Sprintf("a first session starts at %s assist or more, below bodyweight %s", trimFloat(v), trimFloat(facts.BodyweightKg))) {
					miss("%s: the first assist (%s) is not stated", id, trimFloat(v))
				}
			}
			if fx := fixedFor(wk, day, decided, id); fx != nil {
				w := "at most "
				if fx.Inverted {
					w = "assist at least "
				}
				if want := fmt.Sprintf("%s%s, set by day %d", w, trimFloat(fx.Kg), fx.Day); !strings.Contains(newEntry(text, id), want) {
					miss("%s: the load fixed by day %d (%s) is not on its NEW entry", id, fx.Day, want)
				}
			}
			continue
		}
		line, ok := lines[id]
		if !ok {
			continue
		}
		cols := splitQuoted(line, " | ")
		// movement | muscle | implement | [sets |] last range | sessions | [away |] load
		minCols := 6
		if list == "KEEP" {
			minCols++
		}
		if list == "OUT FOR PAIN" {
			minCols++
		}
		if len(cols) < minCols {
			miss("%s: %d columns, want %d", id, len(cols), minCols)
			continue
		}
		if cols[1] != byID[id].Muscle {
			miss("%s: muscle %q, want %q", id, cols[1], byID[id].Muscle)
		}
		for _, im := range wk.gym.Movements[id] {
			if !strings.Contains(cols[2], im) {
				miss("%s: implement %s is not on its line", id, im)
			}
		}
		k := 3
		if list == "KEEP" {
			wantSets := "-"
			if n, ok := sets[id]; ok && !wk.Lighter() {
				wantSets = fmt.Sprintf("x%d", n)
			}
			if cols[3] != wantSets {
				miss("%s: sets %q, want %q", id, cols[3], wantSets)
			}
			k = 4
		}
		rows := wk.hist[id]
		wantRange := "-"
		if n := len(rows); n > 0 && rows[n-1].PrescribedReps != nil && *rows[n-1].PrescribedReps != "" {
			wantRange = *rows[n-1].PrescribedReps
		}
		if cols[k] != wantRange {
			miss("%s: last range %q, want %q", id, cols[k], wantRange)
		}
		if len(rows) > HistoryCap {
			rows = rows[len(rows)-HistoryCap:]
		}
		sess := cols[k+1]
		if len(rows) == 0 && sess != "-" {
			miss("%s: sessions %q, want none", id, sess)
		}
		if got := len(splitQuoted(sess, " · ")); len(rows) > 0 && got != len(rows) {
			miss("%s: %d sessions on its line, want %d", id, got, len(rows))
		}
		for i, g := range rows {
			parts := splitQuoted(sess, " · ")
			if i >= len(parts) {
				break
			}
			for _, m := range sessionMisses(id, g, parts[i], wk.gym.Movements[id]) {
				miss("%s", m)
			}
		}
		loadCol := cols[len(cols)-1]
		if v, ok := validate.FirstAssist(id, facts); ok && fixedFor(wk, day, decided, id) == nil {
			if want := "assist at least " + trimFloat(v) + " (a first session)"; !strings.HasPrefix(loadCol, want) {
				miss("%s: the first assist is not %q in %q", id, want, loadCol)
			}
		}
		if list == "OUT FOR PAIN" {
			p := parked[id]
			wantAway := fmt.Sprintf("away %d week", p.WeeksAway)
			if p.WeeksAway != 1 {
				wantAway += "s"
			}
			if p.PainFreeKg > 0 {
				wantAway += ", last pain-free " + trimFloat(p.PainFreeKg)
			} else {
				wantAway += ", never without pain"
			}
			if cols[k+2] != wantAway {
				miss("%s: %q, want %q", id, cols[k+2], wantAway)
			}
		}
		if want := wk.wantReturn(id, cols[2], parked[id], list == "OUT FOR PAIN", facts); want == "" && strings.Contains(loadCol, "return at") {
			miss("%s: says where it returns and should not: %q", id, loadCol)
		} else if want != "" && !strings.HasPrefix(loadCol, want) {
			miss("%s: the return (%s) is not at the start of %q", id, want, loadCol)
		}
		if p, ok := parked[id]; ok && p.WeeksAway == 0 && !strings.Contains(loadCol, painHoldTag) {
			miss("%s: pain last session is not said in %q", id, loadCol)
		}
		if _, ok := parked[id]; !ok && strings.Contains(loadCol, painHoldTag) {
			miss("%s: says pain last session with none parked", id)
		}
		// The allowed load, against the fixed limit or the allowed load.
		fixed := fixedFor(wk, day, decided, id)
		if fixed != nil {
			w := "at most " + trimFloat(fixed.Kg)
			if fixed.Inverted {
				w = "assist at least " + trimFloat(fixed.Kg)
			}
			if !strings.HasPrefix(loadCol, w+" (") || !strings.Contains(loadCol, "set by day "+strconv.Itoa(fixed.Day)) {
				miss("%s: the load fixed by day %d (%s) is not %q", id, fixed.Day, w, loadCol)
			}
		} else if h, ok := wk.allowedLoad(id, facts); ok {
			if !strings.HasPrefix(cols[2], h.Implement) {
				miss("%s: the implement column %q does not lead with %s", id, cols[2], h.Implement)
			}
			for _, m := range allowedLoadMisses(h, loadCol) {
				miss("%s: %s (load %q)", id, m, loadCol)
			}
		} else {
			_, first := validate.FirstAssist(id, facts)
			switch {
			case wk.bodyweightAtZero(id) && !first:
				if wk.wantReturn(id, cols[2], parked[id], list == "OUT FOR PAIN", facts) == "" && !strings.HasPrefix(loadCol, "0") {
					miss("%s: bodyweight at 0 last session, and the load column says %q", id, loadCol)
				}
			case !strings.HasPrefix(loadCol, "-") && !strings.HasPrefix(loadCol, "assist at least"):
				miss("%s: no allowed load, and the load column says %q", id, loadCol)
			}
		}
		// The light option: on the listed movements' second day, one rung under the
		// fixed load, and nowhere else.
		wantLight := ""
		if p, ok := parked[id]; fixed != nil && !(ok && p.WeeksAway == 0) {
			var allowed *AllowedLoad
			if h, ok := wk.allowedLoad(id, facts); ok {
				allowed = &h
			}
			if kg := wk.lightLoad(day, id, LoadFact{Fixed: fixed, AllowedLoad: allowed}); kg > 0 {
				wantLight = "; " + lightText(kg)
				if kg >= fixed.Kg {
					miss("%s: the light load %s is not under the fixed %s", id, trimFloat(kg), trimFloat(fixed.Kg))
				}
			}
		}
		if hasLight := lightOption.MatchString(loadCol); wantLight != "" && !strings.HasSuffix(loadCol, wantLight) {
			miss("%s: the light option %q is not at the end of %q", id, wantLight, loadCol)
		} else if wantLight == "" && hasLight {
			miss("%s: offers a light load it should not: %q", id, loadCol)
		}
		if n := strings.Count(strings.TrimPrefix(loadCol, wantRet(wk, id, cols[2], parked[id], list == "OUT FOR PAIN", facts)), "("); n > 1 {
			miss("%s: %d parenthesised groups in %q, want at most one", id, n, loadCol)
		}
		for _, tag := range wk.expectedTags(id, facts) {
			if !strings.Contains(loadCol, tag) {
				miss("%s: tag %q is not in %q", id, tag, loadCol)
			}
		}
	}

	// Header facts, against the functions that count them.
	if len(wk.lastWeekExercises(day)) > 0 {
		if k := MaxSwapsPerWeek - wk.swapsMade(day, decided); k > 0 {
			if !strings.Contains(text, fmt.Sprintf("Swaps left today: %d (the week has used %d of %d)", k, MaxSwapsPerWeek-k, MaxSwapsPerWeek)) {
				miss("swaps left %d is not said", k)
			}
		} else if !strings.Contains(text, "Swaps left today: none") {
			miss("swaps left none is not said")
		}
		if free := wk.freeDrops(day, wk.forcedOut()); free > 0 {
			if !strings.Contains(text, fmt.Sprintf("%d of KEEP may go without counting if the day goes down to its budget of %d.", free, wk.budget[day])) {
				miss("free drops %d is not said", free)
			}
		} else if strings.Contains(text, "may go without counting") {
			miss("free drops are stated and there are none")
		}
	} else if strings.Contains(text, "Swaps left") {
		miss("swaps are stated and last week has no plan for day %d", day)
	}
	lib, _, _, ids := wk.filter(DayMuscles[wk.split[day]])
	if len(wk.neverTrained(lib)) > 0 {
		used := map[string]bool{}
		for _, d := range decided {
			for _, e := range d.Exercises {
				if len(wk.hist[e.PatternID]) == 0 {
					used[e.PatternID] = true
				}
			}
		}
		if left := validate.MaxNewPerWeek - len(used); left > 0 {
			if !strings.Contains(text, fmt.Sprintf("New movements: at most %d today (the week has used %d of %d).", left, len(used), validate.MaxNewPerWeek)) {
				miss("the new-movement count %d is not said", left)
			}
		} else if !strings.Contains(text, "New movements: none today") {
			miss("no new movement today is not said")
		}
	} else if strings.Contains(text, "New movements:") {
		miss("a new-movement count is stated and nothing is new")
	}
	if a, ok := validate.OpenWith(day, wk.target, facts); ok && (ids == nil || ids[a.ID]) {
		if !strings.Contains(text, fmt.Sprintf("Open with %s (M2: it has opened every %s day for %s", a.ID, wk.split[day], plural(a.Weeks, "week"))) {
			miss("the opener %s is not said", a.ID)
		}
	} else if strings.Contains(text, "Open with") {
		miss("an opener is named and there is none")
	}
	for _, d := range decided {
		if d.DayNumber != day && d.DayNumber > 0 && d.DayNumber < len(wk.split) && wk.split[d.DayNumber] == wk.split[day] &&
			!strings.Contains(text, fmt.Sprintf(", same day type, day %d: ", d.DayNumber)) {
			miss("day %d, of the same type, is not in WEEK SO FAR", d.DayNumber)
		}
	}
	switch {
	case wk.FirstWeek():
		if !strings.Contains(text, firstWeekLine) {
			miss("the first week's line is not said")
		}
		if slots, ok := firstWeekSlots[wk.split[day]]; ok && !strings.Contains(text, "SLOTS: one movement per job, jobs in this order until the day is full: "+slots+".") {
			miss("the first week's slots are not said")
		}
	case wk.Lighter():
		if !strings.Contains(text, easeLine) {
			miss("the lighter week's line is not said")
		}
	}
	var gone []string
	for _, e := range wk.lastWeekExercises(day) {
		if wk.excluded[e.PatternID] {
			gone = append(gone, e.PatternID)
		}
	}
	if len(gone) > 0 && !strings.Contains(text, "EXCLUDED now (drop; not a swap): "+strings.Join(gone, ", ")+"\n") {
		miss("the excluded %v are not in the EXCLUDED list", gone)
	}
	if (len(f.Same) > 0) != strings.Contains(text, "never copies it (M3)") {
		miss("the variation line (M3) and the same-type days disagree")
	}
	if !strings.Contains(text, fmt.Sprintf("Plan day %d of week %d: %s, %d exercises%s. Then call submit_day.", day, wk.target, wk.DayLabel(day), wk.ExerciseCount(day), wk.exerciseCountNote(day))) {
		miss("the task line is wrong")
	}
	return out
}

// textCount is how many lines or entries of the text name a movement as one of
// the day's: a column-lines start, or an entry of NEW, BLOCKED or EXCLUDED.
func textCount(text, id string) int {
	q := regexp.QuoteMeta(id)
	n := len(regexp.MustCompile(`(?m)^`+q+` \| `).FindAllString(text, -1))
	n += len(regexp.MustCompile(`(?m)^(?:NEW, never trained \(M5\)|MOVEMENTS \(first week: all new\)|BLOCKED \(do not prescribe; not a swap\)): (?:.*, )?`+q+` \(`).FindAllString(text, -1))
	n += len(regexp.MustCompile(`(?m)^EXCLUDED now \(drop; not a swap\): (?:.*, )?`+q+`(?:,|$)`).FindAllString(text, -1))
	return n
}

// newEntry is a movement's entry on the NEW line, or "".
func newEntry(text, id string) string {
	re := regexp.MustCompile(`(?m)^(?:NEW, never trained \(M5\)|MOVEMENTS \(first week: all new\)): (?:.*, )?(` + regexp.QuoteMeta(id) + ` \(.*)$`)
	if m := re.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// sessionMisses is what a session text lacks of its digest row, field by field,
// and what it says that the row does not.
func sessionMisses(id string, g store.Digest, s string, impls []string) []string {
	var out []string
	bad := func(format string, a ...any) { out = append(out, id+": session "+s+": "+fmt.Sprintf(format, a...)) }
	q := ""
	if g.Note != nil {
		q = note.Quoted(*g.Note)
	}
	rest := s
	if q != "" {
		if !strings.HasSuffix(s, " "+q) {
			bad("the note %s is not at its end", q)
		}
		rest = strings.TrimSuffix(s, " "+q)
	}
	toks := strings.Split(rest, " ")
	if len(toks) < 3 {
		return append(out, id+": session "+s+": too short")
	}
	head := "w" + strconv.Itoa(g.Week)
	if g.Day != nil {
		head += "d" + strconv.Itoa(*g.Day)
	}
	if toks[0] != head {
		bad("starts %q, want %q", toks[0], head)
	}
	load, impl, _ := strings.Cut(toks[1], "@")
	switch {
	case g.CarriedLoadKg == nil && load != "bw":
		bad("load %q, want bw", load)
	case g.CarriedLoadKg != nil:
		if v, err := strconv.ParseFloat(load, 64); err != nil || v < *g.CarriedLoadKg-0.05 || v > *g.CarriedLoadKg+0.05 {
			bad("load %q, want %v", load, *g.CarriedLoadKg)
		}
	}
	wantImpl := ""
	if g.Implement != nil && (len(impls) == 0 || *g.Implement != impls[0]) {
		wantImpl = *g.Implement
	}
	if impl != wantImpl {
		bad("implement %q, want %q", impl, wantImpl)
	}
	reps := make([]string, len(g.Reps))
	for i, r := range g.Reps {
		reps[i] = strconv.Itoa(r)
	}
	if toks[2] != strings.Join(reps, "/") {
		bad("reps %q, want %s", toks[2], strings.Join(reps, "/"))
	}
	flags := " " + strings.Join(toks[3:], " ") + " "
	has := func(w string) bool { return strings.Contains(flags, " "+w+" ") }
	if (g.Exposures > 1) != has("x"+strconv.Itoa(g.Exposures)) {
		bad("exposures %d, flags %q", g.Exposures, flags)
	}
	if g.Difficulty != nil && *g.Difficulty != "" && !has(*g.Difficulty) {
		bad("difficulty %q missing", *g.Difficulty)
	}
	for _, f := range []struct {
		on   bool
		word string
	}{{g.Incomplete, "couldn't complete"}, {g.OffPlan, "off-plan"}, {g.Dropped, "dropped"}, {g.Later, "later"}} {
		if f.on != has(f.word) {
			bad("%q is %v in the row and %v on the line", f.word, f.on, has(f.word))
		}
	}
	if asked := g.PrescribedWeightKg != nil && !sameLoad(g.PrescribedWeightKg, g.CarriedLoadKg); asked != strings.Contains(flags, "(asked ") {
		bad("(asked N) is %v in the row and %v on the line", asked, !asked)
	}
	return out
}

// allowedLoadMisses is what the allowed-load column lacks of h, said from h's
// own fields and not from the renderer.
func allowedLoadMisses(h AllowedLoad, col string) []string {
	var out []string
	need := func(s string) {
		if !strings.Contains(col, s) {
			out = append(out, fmt.Sprintf("lacks %q", s))
		}
	}
	forbid := func(s string) {
		if strings.Contains(col, s) {
			out = append(out, fmt.Sprintf("has %q", s))
		}
	}
	assist := ""
	if h.Inverted {
		assist = "assist "
	}
	if h.Lighter {
		if h.Down > 0 {
			need("take " + assist + trimFloat(h.Down))
			need("a rung below " + assist + trimFloat(h.Last))
		} else {
			need("hold " + assist + trimFloat(h.Last))
			need("no rung below")
		}
		forbid("or lower")
		return out
	}
	need(assist + trimFloat(h.Last))
	switch {
	case h.Up == 0:
		forbid(", or 0")
	case h.HoldBack:
		need(", or " + trimFloat(h.Up))
	case h.Earned:
		need("; " + trimFloat(h.Up) + " earned: step up")
		forbid(", or " + trimFloat(h.Up))
	default:
		need("; " + trimFloat(h.Up) + " not earned")
		forbid(", or " + trimFloat(h.Up))
	}
	if h.HoldBack {
		need("allowed back under the hold, not earned")
	} else {
		forbid("allowed back")
	}
	if h.Floor {
		forbid("or lower")
	} else {
		need(", or lower")
	}
	return out
}

// expectedTags is what limits a movement, read straight off the constraints and
// the issues' pins: the tags its allowed load must carry.
func (wk *Week) expectedTags(id string, f validate.Facts) []string {
	var out []string
	asked := map[string]bool{}
	for _, h := range wk.holds {
		asked[h.ID] = true
	}
	for _, k := range wk.Constraints() {
		if k.Level == validate.LevelBlock || !k.InForce(wk.target) || !k.Applies(id) {
			continue
		}
		name := k.ID
		if asked[k.ID] {
			name = "ASKED"
		}
		if k.Level == validate.LevelLight {
			name = "light: " + name
		}
		out = append(out, name)
	}
	if h, ok := f.HeldAt[id]; ok && h.SinceWeek < wk.target {
		for _, is := range wk.issues {
			for _, m := range is.ObservedOn {
				if m == id {
					out = append(out, is.ID)
				}
			}
		}
	}
	return out
}

// RuleTextWarnings is any "rule N" in the week context, which is the person's
// data and is not edited by the code: the rules document names its rules by
// letter and number (L1, P4), so a "rule N" names none of them.
func (wk *Week) RuleTextWarnings() []string {
	re := regexp.MustCompile(`(?i)rule [0-9]`)
	var out []string
	for name, s := range map[string]string{"person": wk.sections.head, "asked": wk.sections.asked, "pain": wk.sections.pain} {
		for _, l := range strings.Split(s, "\n") {
			if re.MatchString(l) {
				out = append(out, fmt.Sprintf("the %s block says %q", name, strings.TrimSpace(l)))
			}
		}
	}
	return out
}

// splitQuoted splits s at sep, except inside double quotes: a note is quoted
// and may hold the separators (the digest joins a week's notes with " | ").
// note.Quoted turns a note's own quotes into apostrophes, so they balance.
func splitQuoted(s, sep string) []string {
	var out []string
	in, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			in = !in
		case !in && strings.HasPrefix(s[i:], sep):
			out = append(out, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	return append(out, s[start:])
}

// lightOption matches the light option of an allowed-load column; the `light:`
// tag of a constraint has an id after it, not a load.
var lightOption = regexp.MustCompile(`; light: [0-9.]+ x 12-15$`)

// fixedFor is the load an earlier day of the week fixed for a movement, or nil.
func fixedFor(c *Week, day int, decided []workout.PlanDay, id string) *fixedLoad {
	for _, fl := range c.weekInfo(day, nil, decided).Fixed {
		if fl.ID == id {
			return &fl
		}
	}
	return nil
}

// wantReturn is what an out-for-pain line's allowed load has to start with, from
// the gate's own facts: the ReturnKg it takes, or for a movement never without
// pain the lightest rung of its implement where the gate accepts it ("" where it
// does not, or the movement is not out).
func (wk *Week) wantReturn(id, implCol string, p Parked, out bool, f validate.Facts) string {
	if !out {
		return ""
	}
	impl, _, _ := strings.Cut(implCol, " (")
	im := wk.gym.Implements[impl]
	assist := ""
	if im.Inverted {
		assist = "assist "
	}
	if rk := f.LastCarried[id].ReturnKg; rk > 0 {
		return "return at " + assist + trimFloat(rk) + " (P4)"
	}
	if p.PainFreeKg > 0 || len(im.Rungs) == 0 {
		return ""
	}
	kg := im.Rungs[0]
	if im.Inverted {
		kg = im.Rungs[len(im.Rungs)-1]
	}
	day := workout.PlanDay{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: id, TargetSets: 3, TargetReps: "10-12", TargetWeightKg: &kg, Implement: impl}}}
	for _, fd := range validate.Days([]workout.PlanDay{day}, wk.target, f) {
		if fd.Severity == validate.Error {
			return ""
		}
	}
	return "return at " + assist + trimFloat(kg) + " (P4, never without pain)"
}

// wantRet is the return prefix of a load column, with its "; " ("" if none), so
// the one-group rule is counted on what follows it.
func wantRet(c *Week, id, implCol string, p Parked, out bool, f validate.Facts) string {
	if w := c.wantReturn(id, implCol, p, out, f); w != "" {
		return w + "; "
	}
	return ""
}
