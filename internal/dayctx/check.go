package dayctx

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/note"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// CheckV2 is the nothing-dropped assertions for one v2 day: it builds the day,
// renders it, and checks both against what v1 and the store's own functions
// say of the same facts, which work them out separately from the v2 builder.
// It returns one line per miss, none when nothing is dropped. The tests run it
// on fixtures; `cmd/agent -dry -prompt v2 -check` runs it on the store's weeks.
//
// What it compares:
//
//	every candidate is on exactly one list, in the facts and in the text;
//	every session of its history is on its line, field by field;
//	its allowed load is what v1's LOADS line says (Last, Up, Down, "or lower",
//	earned, held), or the limit an earlier day fixed;
//	its tags are the constraints and pins that apply to it;
//	its carried sets, last range and implements are on its line;
//	each movement parked for pain is out at away 1+ and tagged at away 0;
//	the header facts are v1's: swaps, free drops, new movements, the opener,
//	the first assist, the same-type days and the other days' movements.
func (c *Context) CheckV2(day int, decided []model.PlanDay) []string {
	var out []string
	miss := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	if c.prompt != PromptV2 {
		return []string{"CheckV2 needs a context loaded with prompt v2"}
	}
	f, err := c.dayFacts(day, decided)
	if err != nil {
		return []string{err.Error()}
	}
	text, err := c.DayContext(day, decided)
	if err != nil {
		return []string{err.Error()}
	}
	if text != f.render() {
		miss("the message is not the facts rendered")
	}
	return append(out, c.checkFacts(day, decided, f, text)...)
}

// checkFacts is CheckV2 on a given set of facts and the text said to render
// them, which is how the tests hand it a day with something taken out.
func (c *Context) checkFacts(day int, decided []model.PlanDay, f DayFacts, text string) []string {
	var out []string
	miss := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	v1c := *c
	v1c.prompt = PromptV1
	v1, err := v1c.DayContext(day, decided)
	if err != nil {
		return []string{err.Error()}
	}

	// Where each movement is, in the facts and in the text.
	cands, _ := c.Candidates(day)
	want := map[string]bool{}
	for _, id := range cands {
		want[id] = true
	}
	for _, e := range c.lastWeekExercises(day) {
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
	facts := c.Facts()
	byID := c.lib.ByID()
	parked := map[string]Parked{}
	for _, p := range OutForPain(c.hist, c.plans, c.target) {
		parked[p.MovementID] = p
	}
	loads := parseLoads(v1)
	sets := c.carriedSets(day)
	earlier := map[string]bool{}
	for _, d := range decided {
		if d.DayNumber < day {
			for _, e := range d.Exercises {
				earlier[e.PatternID] = true
			}
		}
	}
	for _, id := range cands {
		if c.excluded[id] {
			continue
		}
		list := ""
		if l := inFacts[id]; len(l) == 1 {
			list = l[0]
		}
		if len(validate.BlockedBy(id, c.target, c.Constraints())) > 0 {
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
			if len(c.hist[id]) > 0 {
				miss("%s has history and is listed NEW", id)
			}
			if v, ok := validate.FirstAssist(id, facts); ok {
				if !strings.Contains(text, fmt.Sprintf("a first session starts at %s assist or more, below bodyweight %s", trimFloat(v), trimFloat(facts.BodyweightKg))) {
					miss("%s: the first assist (%s) is not stated", id, trimFloat(v))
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
		for _, im := range c.gym.Movements[id] {
			if !strings.Contains(cols[2], im) {
				miss("%s: implement %s is not on its line", id, im)
			}
		}
		k := 3
		if list == "KEEP" {
			wantSets := "-"
			if n, ok := sets[id]; ok && !c.Ease() {
				wantSets = fmt.Sprintf("x%d", n)
			}
			if cols[3] != wantSets {
				miss("%s: sets %q, want %q", id, cols[3], wantSets)
			}
			k = 4
		}
		rows := c.hist[id]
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
			for _, m := range sessionMisses(id, g, parts[i], c.gym.Movements[id]) {
				miss("%s", m)
			}
		}
		loadCol := cols[len(cols)-1]
		if v, ok := validate.FirstAssist(id, facts); ok && fixedFor(c, day, decided, id) == nil {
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
		if want := c.wantReturn(id, cols[2], parked[id], list == "OUT FOR PAIN", facts); want == "" && strings.Contains(loadCol, "return at") {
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
		// The allowed load, against what v1 says of the same movement.
		fixed := fixedFor(c, day, decided, id)
		if fixed != nil {
			w := "at most " + trimFloat(fixed.Kg)
			if fixed.Inverted {
				w = "assist at least " + trimFloat(fixed.Kg)
			}
			if !strings.HasPrefix(loadCol, w+" (") || !strings.Contains(loadCol, "set by day "+strconv.Itoa(fixed.Day)) {
				miss("%s: the load fixed by day %d (%s) is not %q", id, fixed.Day, w, loadCol)
			}
			if !strings.Contains(v1, id+" "+w) {
				miss("%s: v1 does not state the fixed limit %q", id, w)
			}
		} else if h, ok := c.hint(id, facts); ok {
			if !strings.HasPrefix(cols[2], h.Implement) {
				miss("%s: the implement column %q does not lead with %s", id, cols[2], h.Implement)
			}
			for _, m := range hintMisses(h, loadCol) {
				miss("%s: %s (load %q)", id, m, loadCol)
			}
			if e, ok := loads[id]; ok {
				for _, m := range e.misses(h, len(c.gym.Movements[id]) > 1) {
					miss("%s: v1's LOADS line says otherwise: %s", id, m)
				}
			} else if !earlier[id] {
				miss("%s: v2 has a load and v1's LOADS line has none", id)
			}
		} else {
			_, first := validate.FirstAssist(id, facts)
			switch {
			case c.bodyweightAtZero(id) && !first:
				if c.wantReturn(id, cols[2], parked[id], list == "OUT FOR PAIN", facts) == "" && !strings.HasPrefix(loadCol, "0") {
					miss("%s: bodyweight at 0 last session, and the load column says %q", id, loadCol)
				}
			case !strings.HasPrefix(loadCol, "-") && !strings.HasPrefix(loadCol, "assist at least"):
				miss("%s: no hint, and the load column says %q", id, loadCol)
			}
			if _, ok := loads[id]; ok {
				miss("%s: v1's LOADS line has a load and v2 has none", id)
			}
		}
		// The light option: on the listed movements' second day, one rung under the
		// fixed load, and nowhere else.
		wantLight := ""
		if p, ok := parked[id]; fixed != nil && !(ok && p.WeeksAway == 0) {
			var hint *Hint
			if h, ok := c.hint(id, facts); ok {
				hint = &h
			}
			if kg := c.lightLoad(day, id, LoadFact{Fixed: fixed, Hint: hint}); kg > 0 {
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
		if n := strings.Count(strings.TrimPrefix(loadCol, wantRet(c, id, cols[2], parked[id], list == "OUT FOR PAIN", facts)), "("); n > 1 {
			miss("%s: %d parenthesised groups in %q, want at most one", id, n, loadCol)
		}
		for _, tag := range c.expectedTags(id, facts) {
			if !strings.Contains(loadCol, tag) {
				miss("%s: tag %q is not in %q", id, tag, loadCol)
			}
		}
	}

	// Header facts, against v1's words for the same.
	if f.HasLast {
		k := MaxSwapsPerWeek - c.swapsMade(day, decided)
		if k > 0 {
			if !strings.Contains(v1, fmt.Sprintf("may swap at most %d of them (the week has used %d of %d", k, MaxSwapsPerWeek-k, MaxSwapsPerWeek)) ||
				!strings.Contains(text, fmt.Sprintf("Swaps left today: %d (the week has used %d of %d)", k, MaxSwapsPerWeek-k, MaxSwapsPerWeek)) {
				miss("swaps left %d is not said the same in v1 and v2", k)
			}
		} else if !strings.Contains(v1, "may swap none of them") || !strings.Contains(text, "Swaps left today: none") {
			miss("swaps left none is not said the same in v1 and v2")
		}
		if free := c.freeDrops(day, c.forcedOut()); free > 0 {
			if !strings.Contains(v1, fmt.Sprintf("if this day goes down to its budget of %d, %d of them may go without counting", c.budget[day], free)) ||
				!strings.Contains(text, fmt.Sprintf("%d of KEEP may go without counting if the day goes down to its budget of %d.", free, c.budget[day])) {
				miss("free drops %d is not said the same in v1 and v2", free)
			}
		} else if strings.Contains(text, "may go without counting") || strings.Contains(v1, "may go without counting") {
			miss("free drops are stated and there are none")
		}
	} else if strings.Contains(text, "Swaps left") {
		miss("swaps are stated and last week has no plan for day %d", day)
	}
	switch {
	case strings.Contains(v1, "NEW movements: none on this day"):
		if !strings.Contains(text, "New movements: none today") {
			miss("v1 says no new movement today and v2 does not")
		}
	case strings.Contains(v1, "NEW movements: this day may use at most"):
		m := regexp.MustCompile(`at most (\d+) \(the week has used (\d+) of (\d+)\)`).FindStringSubmatch(v1)
		if m == nil || !strings.Contains(text, fmt.Sprintf("New movements: at most %s today (the week has used %s of %s).", m[1], m[2], m[3])) {
			miss("the new-movement count is not said the same in v1 and v2")
		}
	default:
		if strings.Contains(text, "New movements:") {
			miss("v2 states a new-movement count and v1 has none")
		}
	}
	if m := regexp.MustCompile(`Open the day with (\S+): it has opened every (\S+) day for (\d+) week`).FindStringSubmatch(v1); m != nil {
		n, _ := strconv.Atoi(m[3])
		if !strings.Contains(text, fmt.Sprintf("Open with %s (M2: it has opened every %s day for %s", m[1], m[2], plural(n, "week"))) {
			miss("the opener %s is not said in v2", m[1])
		}
	} else if strings.Contains(text, "Open with") {
		miss("v2 names an opener and v1 does not")
	}
	for _, l := range strings.Split(v1, "\n") {
		switch {
		case strings.Contains(l, ", same day type, day "), strings.HasPrefix(l, "Other days this week use: "):
			if !strings.Contains(text, l+"\n") {
				miss("v1's line is not in v2: %q", l)
			}
		case strings.HasPrefix(l, "FIRST WEEK:"), strings.HasPrefix(l, "SLOTS:"), strings.HasPrefix(l, "LIGHTER WEEK"):
			if !strings.Contains(text, l+"\n") {
				miss("v1's line is not in v2: %q", l)
			}
		case strings.HasPrefix(l, "Loads fixed by earlier days"):
			for _, e := range strings.Split(l[strings.LastIndex(l, ": ")+2:], ", ") {
				id, rest, _ := strings.Cut(e, " ")
				if !strings.Contains(lines[id]+newEntry(text, id), rest) {
					miss("v1's fixed load %q is not on %s's line", e, id)
				}
			}
		case strings.HasPrefix(l, "LAST WEEK, day"):
			if i := strings.Index(l, "excluded now, drop them (not a swap): "); i >= 0 {
				rest := l[i+len("excluded now, drop them (not a swap): "):]
				if j := strings.Index(rest, ";"); j >= 0 {
					rest = rest[:j]
				}
				if !strings.Contains(text, "EXCLUDED now (drop; not a swap): "+rest+"\n") {
					miss("v1's excluded %q are not in v2's EXCLUDED list", rest)
				}
			}
		}
	}
	if (len(f.Same) > 0) != strings.Contains(text, "never copies it (M3)") {
		miss("the variation line (M3) and the same-type days disagree")
	}
	if !strings.Contains(text, fmt.Sprintf("Plan day %d of week %d: %s, %d exercises%s. Then call submit_day.", day, c.target, c.Label(day), c.Size(day), c.sizeNote(day))) {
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

// loadEntry is one movement's entry on v1's LOADS line.
type loadEntry struct {
	assist, hasDown, hasUp, lower bool
	last, down, up                float64
	impl, tag                     string
}

var loadRe = regexp.MustCompile(`^(\S+) (assist )?([0-9.]+)(?:→([0-9.]+))?(?: or ([0-9.]+))?(?:@(\S+))?(?: (held|earned))?( \(may go lower\))?$`)

// parseLoads reads v1's LOADS line back into its entries.
func parseLoads(v1 string) map[string]loadEntry {
	out := map[string]loadEntry{}
	for _, l := range strings.Split(v1, "\n") {
		if !strings.HasPrefix(l, "LOADS: ") {
			continue
		}
		i := strings.Index(l, "(more assist is lower): ")
		if i < 0 {
			continue
		}
		for _, e := range strings.Split(l[i+len("(more assist is lower): "):], ", ") {
			m := loadRe.FindStringSubmatch(e)
			if m == nil {
				continue
			}
			le := loadEntry{assist: m[2] != "", impl: m[6], tag: m[7], lower: m[8] != ""}
			le.last, _ = strconv.ParseFloat(m[3], 64)
			if m[4] != "" {
				le.hasDown = true
				le.down, _ = strconv.ParseFloat(m[4], 64)
			}
			if m[5] != "" {
				le.hasUp = true
				le.up, _ = strconv.ParseFloat(m[5], 64)
			}
			out[m[1]] = le
		}
	}
	return out
}

// misses is how a hint differs from what v1's LOADS line says of it.
func (e loadEntry) misses(h Hint, multi bool) []string {
	var out []string
	if e.assist != h.Inverted {
		out = append(out, "assist differs")
	}
	if e.last != h.Last {
		out = append(out, fmt.Sprintf("last %v, hint %v", e.last, h.Last))
	}
	if wantDown := h.Ease && h.Down > 0; e.hasDown != wantDown || (wantDown && e.down != h.Down) {
		out = append(out, fmt.Sprintf("down %v/%v, hint %v", e.hasDown, e.down, h.Down))
	}
	if wantUp := h.Up > 0 && !h.Ease; e.hasUp != wantUp || (wantUp && e.up != h.Up) {
		out = append(out, fmt.Sprintf("up %v/%v, hint %v", e.hasUp, e.up, h.Up))
	}
	if multi && e.impl != h.Implement {
		out = append(out, fmt.Sprintf("implement %q, hint %q", e.impl, h.Implement))
	}
	wantTag := ""
	switch {
	case h.HoldBack && !h.Ease:
		wantTag = "held"
	case h.Earned:
		wantTag = "earned"
	}
	if e.tag != wantTag {
		out = append(out, fmt.Sprintf("tag %q, hint %q", e.tag, wantTag))
	}
	if e.lower != (!h.Floor && !h.Ease) {
		out = append(out, "may-go-lower differs")
	}
	return out
}

// hintMisses is what the allowed-load column lacks of the hint, said from the
// hint's own fields and not from the renderer.
func hintMisses(h Hint, col string) []string {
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
	if h.Ease {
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
func (c *Context) expectedTags(id string, f validate.Facts) []string {
	var out []string
	asked := map[string]bool{}
	for _, h := range c.holds {
		asked[h.ID] = true
	}
	for _, k := range c.Constraints() {
		if k.Level == validate.LevelBlock || !k.InForce(c.target) || !k.Applies(id) {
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
	if h, ok := f.HeldAt[id]; ok && h.SinceWeek < c.target {
		for _, is := range c.issues {
			for _, m := range is.ObservedOn {
				if m == id {
					out = append(out, is.ID)
				}
			}
		}
	}
	return out
}

// RuleTextWarnings is any "rule N" in the person block, which is the person's
// data and is not edited by the code: it names a rule of the v1 document that v2
// numbers differently.
func (c *Context) RuleTextWarnings() []string {
	re := regexp.MustCompile(`(?i)rule [0-9]`)
	var out []string
	for name, s := range map[string]string{"person": c.sections.head, "asked": c.sections.asked, "pain": c.sections.pain} {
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
func fixedFor(c *Context, day int, decided []model.PlanDay, id string) *fixedLoad {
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
func (c *Context) wantReturn(id, implCol string, p Parked, out bool, f validate.Facts) string {
	if !out {
		return ""
	}
	impl, _, _ := strings.Cut(implCol, " (")
	im := c.gym.Implements[impl]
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
	day := model.PlanDay{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: id, TargetSets: 3, TargetReps: "10-12", TargetWeightKg: &kg, Implement: impl}}}
	for _, fd := range validate.Days([]model.PlanDay{day}, c.target, f) {
		if fd.Severity == validate.Error {
			return ""
		}
	}
	return "return at " + assist + trimFloat(kg) + " (P4, never without pain)"
}

// wantRet is the return prefix of a load column, with its "; " ("" if none), so
// the one-group rule is counted on what follows it.
func wantRet(c *Context, id, implCol string, p Parked, out bool, f validate.Facts) string {
	if w := c.wantReturn(id, implCol, p, out, f); w != "" {
		return w + "; "
	}
	return ""
}
