package dayctx

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
	"workouter-api/internal/note"
	"workouter-api/internal/store"
	"workouter-api/internal/validate"
)

// Prompt versions: how a day is shown to the agent. The facts are the same;
// v2 says them with numbered rules (RULES_V2.md), a static block in the system
// message and one line per movement in the day message.
const (
	PromptV1 = "v1"
	PromptV2 = "v2"
)

// PromptVersion is a prompt flag's value as a version: "" is v1, anything but
// v1 and v2 is an error naming it.
func PromptVersion(p string) (string, error) {
	switch p {
	case "", PromptV1:
		return PromptV1, nil
	case PromptV2:
		return PromptV2, nil
	}
	return "", fmt.Errorf("prompt %q: want v1 or v2", p)
}

// StaticBlock is the part of the v2 system message that is the same for every
// day of the target week (so it can be a cached prefix later): the person, what
// they asked, their open issues, the movements never first, and every ladder of
// the gym. It is made of the same lines v1's Person and Ladders are.
func (c *Context) StaticBlock() string {
	var b strings.Builder
	b.WriteString(c.sections.head)
	if c.sections.asked != "" {
		b.WriteString("\nASKED (authority 1): the person's own instructions for this plan week.\n")
		b.WriteString(c.sections.asked)
	}
	if c.sections.pain != "" {
		b.WriteString("\nPAIN (authority 2): open issues. \"do\" is this week's instruction; P3 says when one ends.\n")
		b.WriteString(c.sections.pain)
	}
	if len(c.sections.neverFirst) > 0 {
		fmt.Fprintf(&b, "\nNever first in a session: %s\n", strings.Join(c.sections.neverFirst, ", "))
	}
	b.WriteString("\nLOADING: every load lands on a rung of the implement it uses.\n")
	b.WriteString(ladderLines(c.gym))
	return strings.TrimRight(b.String(), "\n")
}

// DayFacts is one day's v2 message as data. It is built once from the store's
// read and rendered from; the checks (CheckV2, the tests) compare it with the
// functions v1 works the same facts out with, and the text with it.
type DayFacts struct {
	Day, Week, Budget int
	// Size is what the task line asks for; SizeNote says it is last week's, not the budget.
	Size        int
	SizeNote    string
	Label, Type string

	FirstWeek  bool
	FirstSlots string
	Ease       bool

	// The week so far: the decided days of this day's type, the movements the
	// others use. Decided is whether any other day is.
	Decided   bool
	Same      []sameDay
	Others    []string
	HasLast   bool // last week has a plan for this day number
	SwapsMade int
	FreeDrops int
	// NewShown says the day has never-trained movements, so the count is stated.
	NewShown bool
	NewUsed  int
	Open     *validate.Anchor

	// The lists; each candidate is in exactly one.
	Keep     []DayLine
	KeepSets bool
	Could    []DayLine
	Out      []DayLine
	New      []NewLine
	Blocked  []BlockedLine
	Excluded []string
}

// DayLine is one movement with history: the columns of KEEP, COULD COME IN and
// OUT FOR PAIN.
type DayLine struct {
	ID, Muscle string
	// Implements is the implement shown first, then the others in gym order.
	Implements []string
	// Gym is the movement's implements in the gym profile's order; a session
	// names its implement only when it is not the first of these.
	Gym []string
	// Sets is the carried-over sets (KEEP), 0 for none.
	Sets  int
	Range string
	Rows  []store.Digest
	Load  LoadFact
	// Away is set for OUT FOR PAIN.
	Away *Parked
}

// LoadFact is the allowed-load column as its parts.
type LoadFact struct {
	// Hint is what v1's LOADS line says; nil where it has none.
	Hint *Hint
	// Fixed is a load an earlier day of the week fixed; it replaces the hint.
	Fixed *fixedLoad
	// FirstAssist is where a first assist session starts, when the movement is
	// an assist stack and has no load to step from; 0 otherwise.
	FirstAssist float64
	// Bodyweight says the last session was bodyweight alone, at 0, and nothing
	// above gives a load: the column says 0 where it would say "-".
	Bodyweight bool
	// Tags is ASKED, then ids sorted: the constraints and pins that apply.
	Tags []string
	// Return is where a movement out for pain comes back (P4), when the gate
	// takes that load; nil otherwise.
	Return *ReturnFact
	// PainHold says the last session had pain and the movement is not out yet.
	PainHold bool
	// Light is the load a second day of the type may take instead, one rung
	// below Fixed, at 12-15; 0 for none.
	Light float64
}

// ReturnFact is the load P4 returns a movement at: its last pain-free load, or
// the lightest rung of its implement where it never had one.
type ReturnFact struct {
	Kg       float64
	Inverted bool
	// NeverPainFree says there was no pain-free load, so this is the lightest rung.
	NeverPainFree bool
}

func (r ReturnFact) text() string {
	assist := ""
	if r.Inverted {
		assist = "assist "
	}
	why := "P4"
	if r.NeverPainFree {
		why = "P4, never without pain"
	}
	return fmt.Sprintf("return at %s%s (%s)", assist, trimFloat(r.Kg), why)
}

// returnFact is where the movement comes back. With a pain-free load that is
// the load (the gate's ReturnKg). With none it is the lightest rung of the
// implement -- but only if the gate takes it, which the gate itself is asked:
// a lighter load than the last is refused as a reduction wherever the two
// loads are comparable (a movement with one ladder, or the same implement
// recorded), and a line must not send the model to a load the gate refuses.
func (c *Context) returnFact(id, impl string, p Parked, f validate.Facts) *ReturnFact {
	im, ok := c.gym.Implements[impl]
	if !ok || len(im.Rungs) == 0 {
		return nil
	}
	if lc, ok := f.LastCarried[id]; ok && lc.ReturnKg > 0 {
		return &ReturnFact{Kg: lc.ReturnKg, Inverted: im.Inverted}
	}
	if p.PainFreeKg > 0 {
		return nil
	}
	kg := im.Rungs[0]
	if im.Inverted {
		kg = im.Rungs[len(im.Rungs)-1] // the most assist is the lightest load
	}
	day := model.PlanDay{DayNumber: 1, Exercises: []model.PlanExercise{{PatternID: id, TargetSets: 3, TargetReps: "10-12", TargetWeightKg: &kg, Implement: impl}}}
	for _, fd := range validate.Days([]model.PlanDay{day}, c.target, f) {
		if fd.Severity == validate.Error && strings.Contains(fd.Where, "slot 1") {
			return nil
		}
	}
	return &ReturnFact{Kg: kg, Inverted: im.Inverted, NeverPainFree: true}
}

// NewLine is a never-trained movement.
type NewLine struct {
	ID, Muscle  string
	Implements  []string
	FirstAssist float64
	Bodyweight  float64
	Fixed       *fixedLoad
}

// BlockedLine is a movement an open issue or hold rules out, with its ids.
type BlockedLine struct {
	ID string
	By []string
}

const painHoldTag = "pain last session: hold, or swap it, not counted"

// muscleOrder is the order COULD COME IN lists muscles in.
var muscleOrder = []string{"chest", "shoulders", "back", "arms", "forearms", "legs", "core", "cardio"}

func muscleRank(m string) int {
	for i, x := range muscleOrder {
		if x == m {
			return i
		}
	}
	return len(muscleOrder)
}

// dayFacts gathers the day's facts for v2.
func (c *Context) dayFacts(day int, decided []model.PlanDay) (DayFacts, error) {
	if day <= 0 || day >= len(c.split) {
		return DayFacts{}, fmt.Errorf("day %d is not in the schedule (days 1-%d)", day, len(c.split)-1)
	}
	lib, _, hist, ids := c.filter(DayMuscles[c.split[day]])
	kept := map[string][]store.Digest{}
	for id, rows := range hist {
		if !c.excluded[id] {
			kept[id] = rows
		}
	}
	hist = kept
	f := c.Facts()
	cs := c.Constraints()
	byID := c.lib.ByID()

	d := DayFacts{Day: day, Week: c.target, Budget: c.budget[day], Size: c.Size(day), SizeNote: c.sizeNote(day), Label: c.Label(day), Type: c.split[day],
		FirstWeek: c.FirstWeek(), Ease: c.Ease()}
	if d.FirstWeek {
		d.FirstSlots = firstWeekSlots[c.split[day]]
	}
	w := c.weekInfo(day, ids, decided)
	d.Decided, d.Same, d.Others = w.Decided, w.Same, w.Others
	fixed := map[string]*fixedLoad{}
	for i := range w.Fixed {
		fixed[w.Fixed[i].ID] = &w.Fixed[i]
	}

	last := c.lastWeekExercises(day)
	d.HasLast = len(last) > 0
	d.SwapsMade = c.swapsMade(day, decided)
	d.FreeDrops = c.freeDrops(day, c.forcedOut())
	never := c.neverTrained(lib)
	if len(never) > 0 {
		d.NewShown = true
		used := map[string]bool{}
		for _, dd := range decided {
			for _, e := range dd.Exercises {
				if len(c.hist[e.PatternID]) == 0 {
					used[e.PatternID] = true
				}
			}
		}
		d.NewUsed = len(used)
	}
	if a, ok := validate.OpenWith(day, c.target, f); ok && (ids == nil || ids[a.ID]) {
		d.Open = &a
	}

	cands, _ := c.Candidates(day)
	parked := map[string]Parked{}
	for _, p := range c.outForPain(hist, ids) {
		parked[p.MovementID] = p
	}
	sets := c.carriedSets(day)
	lastSet := map[string]bool{}
	var members []string
	seen := map[string]bool{}
	for _, e := range last {
		lastSet[e.PatternID] = true
		if !seen[e.PatternID] {
			seen[e.PatternID] = true
			members = append(members, e.PatternID)
		}
	}
	for _, id := range cands {
		if !seen[id] {
			seen[id] = true
			members = append(members, id)
		}
	}
	line := func(id string) DayLine {
		rows := c.hist[id]
		if len(rows) > HistoryCap {
			rows = rows[len(rows)-HistoryCap:]
		}
		l := DayLine{ID: id, Muscle: byID[id].Muscle, Rows: rows, Range: "-", Gym: c.gym.Movements[id]}
		if n := len(c.hist[id]); n > 0 {
			if r := c.hist[id][n-1].PrescribedReps; r != nil && *r != "" {
				l.Range = *r
			}
		}
		first := ""
		if h, ok := c.hint(id, f); ok {
			l.Load.Hint = &h
			first = h.Implement
		}
		l.Implements = shownImplements(c.gym.Movements[id], first)
		l.Load.Fixed = fixed[id]
		if l.Load.Hint == nil && l.Load.Fixed == nil {
			if v, ok := validate.FirstAssist(id, f); ok {
				l.Load.FirstAssist = v
			}
		}
		l.Load.Bodyweight = l.Load.Hint == nil && l.Load.Fixed == nil && l.Load.FirstAssist == 0 && c.bodyweightAtZero(id)
		l.Load.Tags = c.loadTags(id, f, cs)
		if p, ok := parked[id]; ok && p.WeeksAway == 0 {
			l.Load.PainHold = true
		}
		// Pain last session holds the load, and a lighter one is not offered on
		// top of it (P2).
		if !l.Load.PainHold {
			l.Load.Light = c.lightLoad(day, id, l.Load)
		}
		return l
	}
	for _, id := range members {
		switch by := validate.BlockedBy(id, c.target, cs); {
		case c.excluded[id]:
			if lastSet[id] {
				d.Excluded = append(d.Excluded, id)
			}
		case len(by) > 0:
			d.Blocked = append(d.Blocked, BlockedLine{ID: id, By: by})
		case parked[id].MovementID != "" && parked[id].WeeksAway >= 1:
			p := parked[id]
			l := line(id)
			l.Away = &p
			impl := ""
			if len(l.Implements) > 0 {
				impl = l.Implements[0]
			}
			l.Load.Return = c.returnFact(id, impl, p, f)
			d.Out = append(d.Out, l)
		case lastSet[id]:
			l := line(id)
			if n, ok := sets[id]; ok && !c.Ease() {
				l.Sets = n
				d.KeepSets = true
			}
			d.Keep = append(d.Keep, l)
		case len(c.hist[id]) > 0:
			d.Could = append(d.Could, line(id))
		default:
			n := NewLine{ID: id, Muscle: byID[id].Muscle, Implements: c.gym.Movements[id], Fixed: fixed[id]}
			if v, ok := validate.FirstAssist(id, f); ok {
				n.FirstAssist, n.Bodyweight = v, f.BodyweightKg
			}
			d.New = append(d.New, n)
		}
	}
	sort.SliceStable(d.Could, func(i, j int) bool {
		a, b := d.Could[i], d.Could[j]
		if ra, rb := muscleRank(a.Muscle), muscleRank(b.Muscle); ra != rb {
			return ra < rb
		}
		return a.ID < b.ID
	})
	sort.Slice(d.Out, func(i, j int) bool { return d.Out[i].ID < d.Out[j].ID })
	sort.Slice(d.New, func(i, j int) bool { return d.New[i].ID < d.New[j].ID })
	return d, nil
}

// Loads is the load the day's lines give each movement, worded as the
// allowed-load column words it. A movement whose column is "-" is not in it.
func (c *Context) Loads(day int, decided []model.PlanDay) map[string]string {
	d, err := c.dayFacts(day, decided)
	if err != nil {
		return nil
	}
	loads := map[string]string{}
	add := func(id string, l LoadFact) {
		if s, _ := l.load(); s != "-" {
			loads[id] = s
		}
	}
	for _, lines := range [][]DayLine{d.Keep, d.Could, d.Out} {
		for _, l := range lines {
			add(l.ID, l.Load)
		}
	}
	for _, n := range d.New {
		add(n.ID, LoadFact{Fixed: n.Fixed, FirstAssist: n.FirstAssist})
	}
	return loads
}

// lightLoad is the load a movement on the profile's second-day list may take on
// its second day of a type: the rung below what the first day fixed, on the
// implement the first day was on. 0 where the movement is not listed, the day
// that fixed its load is not of this day's type (so this is not its second day),
// the load is bodyweight or assist (an assist stack runs backwards), or there
// is no rung below.
func (c *Context) lightLoad(day int, id string, l LoadFact) float64 {
	fx := l.Fixed
	if !c.secondDayLight[id] || fx == nil || fx.Inverted || fx.Kg <= 0 || fx.Day <= 0 || c.split[fx.Day] != c.split[day] {
		return 0
	}
	name := fx.Implement
	if name == "" && l.Hint != nil {
		name = l.Hint.Implement
	}
	return c.gym.Implements[name].Below(fx.Kg)
}

// shownImplements is the implement a line shows first (the one the hint names,
// else the movement's first), then the others in gym-profile order.
func shownImplements(all []string, first string) []string {
	if len(all) == 0 {
		return nil
	}
	if first == "" {
		first = all[0]
	}
	out := []string{first}
	for _, im := range all {
		if im != first {
			out = append(out, im)
		}
	}
	return out
}

// bodyweightAtZero is whether the movement's last session was bodyweight alone
// at 0: a recorded load of 0, on the bodyweight implement (the row's, else the
// movement's only one). Cardio at 0 is not this.
func (c *Context) bodyweightAtZero(id string) bool {
	n := len(c.hist[id])
	if n == 0 {
		return false
	}
	last := c.hist[id][n-1]
	if last.CarriedLoadKg == nil || *last.CarriedLoadKg != 0 {
		return false
	}
	if last.Implement != nil {
		return *last.Implement == "bodyweight"
	}
	im := c.gym.Movements[id]
	return len(im) == 1 && im[0] == "bodyweight"
}

// loadTags is what limits a movement, for its allowed-load column: ASKED where
// a hold of the person's applies, then the ids of the issue constraints that
// apply, and of the issue whose pin (HeldAt) holds it. A `light` level says so
// before the id. A block is not a tag: the movement is in BLOCKED.
func (c *Context) loadTags(id string, f validate.Facts, cs []validate.Constraint) []string {
	asked := map[string]bool{}
	for _, h := range c.holds {
		asked[h.ID] = true
	}
	var plain, light bool
	idSet := map[string]string{}
	for _, k := range cs {
		if k.Level == validate.LevelBlock || !k.InForce(c.target) || !k.Applies(id) {
			continue
		}
		switch {
		case asked[k.ID] && k.Level == validate.LevelLight:
			light = true
		case asked[k.ID]:
			plain = true
		case k.Level == validate.LevelLight:
			idSet[k.ID] = "light: " + k.ID
		default:
			if idSet[k.ID] == "" {
				idSet[k.ID] = k.ID
			}
		}
	}
	if h, ok := f.HeldAt[id]; ok && (c.target <= 0 || h.SinceWeek < c.target) {
		for _, is := range c.issues {
			for _, m := range is.ObservedOn {
				if m == id && idSet[is.ID] == "" {
					idSet[is.ID] = is.ID
				}
			}
		}
	}
	var tags []string
	if plain {
		tags = append(tags, "ASKED")
	}
	if light {
		tags = append(tags, "light: ASKED")
	}
	keys := make([]string, 0, len(idSet))
	for k := range idSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		tags = append(tags, idSet[k])
	}
	return tags
}

// Session is one digest row in the v2 format, used in a line's last sessions
// and in get_history:
//
//	w6d4 20 15/12/12 x2 moderate dropped later (asked 25) "note"
//
// Load without "kg", `bw` where there is none; @implement only where it is not
// the movement's first, as v1's History prints it.
func Session(g store.Digest, implements []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "w%d", g.Week)
	if g.Day != nil {
		fmt.Fprintf(&b, "d%d", *g.Day)
	}
	b.WriteString(" " + strings.TrimSuffix(kg(g.CarriedLoadKg), "kg"))
	if g.Implement != nil && (len(implements) == 0 || *g.Implement != implements[0]) {
		b.WriteString("@" + *g.Implement)
	}
	b.WriteString(" " + repList(g.Reps))
	if g.Exposures > 1 {
		fmt.Fprintf(&b, " x%d", g.Exposures)
	}
	if g.Difficulty != nil && *g.Difficulty != "" {
		b.WriteString(" " + *g.Difficulty)
	}
	if g.Incomplete {
		b.WriteString(" couldn't complete")
	}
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
		fmt.Fprintf(&b, " (asked %s)", strings.TrimSuffix(kg(g.PrescribedWeightKg), "kg"))
	}
	if g.Note != nil {
		if q := note.Quoted(*g.Note); q != "" {
			b.WriteString(" " + q)
		}
	}
	return b.String()
}

func sessions(rows []store.Digest, implements []string) string {
	if len(rows) == 0 {
		return "-"
	}
	parts := make([]string, len(rows))
	for i, g := range rows {
		parts[i] = Session(g, implements)
	}
	return strings.Join(parts, " · ")
}

// historyV2 is get_history under v2: the movement's sessions in the day's
// format, oldest first.
func (c *Context) historyV2(id string, rows []store.Digest) string {
	rng := "-"
	if n := len(rows); n > 0 && rows[n-1].PrescribedReps != nil && *rows[n-1].PrescribedReps != "" {
		rng = *rows[n-1].PrescribedReps
	}
	return fmt.Sprintf("%s | last range %s | %s", id, rng, sessions(rows, c.gym.Movements[id]))
}

// Text is the allowed-load column: the load, then at most one parenthesised
// group: the tags, comma-separated, then "; " and the explanatory phrases.
func (l LoadFact) Text() string {
	s, notes := l.load()
	group := strings.Join(l.Tags, ", ")
	if len(notes) > 0 {
		if group != "" {
			group += "; "
		}
		group += strings.Join(notes, "; ")
	}
	if group != "" {
		s += " (" + group + ")"
	}
	if l.Light > 0 {
		s += "; " + lightText(l.Light)
	}
	return s
}

// lightText is the second day's option as the allowed-load column words it.
func lightText(kg float64) string { return "light: " + trimFloat(kg) + " x 12-15" }

// load is the column's load, without its group, and the phrases the group
// carries: "-" where the column gives none.
func (l LoadFact) load() (s string, notes []string) {
	bare := false // no load of its own: a return replaces it
	switch {
	case l.Fixed != nil:
		w := "at most "
		if l.Fixed.Inverted {
			w = "assist at least "
		}
		s = w + trimFloat(l.Fixed.Kg)
		notes = append(notes, fmt.Sprintf("set by day %d", l.Fixed.Day))
	case l.Hint != nil:
		var note string
		s, note = l.Hint.text()
		if note != "" {
			notes = append(notes, note)
		}
	case l.FirstAssist > 0:
		s = "assist at least " + trimFloat(l.FirstAssist)
		notes = append(notes, "a first session")
	case l.Bodyweight:
		s, bare = "0", true
	default:
		s, bare = "-", true
	}
	if l.Return != nil {
		if bare {
			s = l.Return.text()
		} else {
			s = l.Return.text() + "; " + s
		}
	}
	if l.PainHold {
		notes = append(notes, painHoldTag)
	}
	return s, notes
}

// text is the hint as the allowed-load column words it, and the phrase that
// explains it, which the column puts in its one group.
func (h Hint) text() (load, note string) {
	assist := ""
	if h.Inverted {
		assist = "assist "
	}
	if h.Ease {
		if h.Down > 0 {
			return fmt.Sprintf("take %s%s", assist, trimFloat(h.Down)), fmt.Sprintf("a rung below %s%s", assist, trimFloat(h.Last))
		}
		return fmt.Sprintf("hold %s%s", assist, trimFloat(h.Last)), "no rung below"
	}
	s := assist + trimFloat(h.Last)
	if h.Up > 0 {
		// "or" reads as an offer: only the way back under a hold is one. An
		// earned step is an instruction, worded like the not-earned mark.
		switch {
		case h.HoldBack:
			s += ", or " + trimFloat(h.Up)
			note = "allowed back under the hold, not earned"
		case h.Earned:
			s += "; " + trimFloat(h.Up) + " earned: step up"
		default:
			s += "; " + trimFloat(h.Up) + " not earned"
		}
	}
	if !h.Floor {
		s += ", or lower"
	}
	return s, note
}

func implementsText(im []string) string {
	switch len(im) {
	case 0:
		return "-"
	case 1:
		return im[0]
	}
	return im[0] + " (or " + strings.Join(im[1:], ", ") + ")"
}

func (l DayLine) text(withSets bool) string {
	cols := []string{l.ID, l.Muscle, implementsText(l.Implements)}
	if withSets {
		sets := "-"
		if l.Sets > 0 {
			sets = fmt.Sprintf("x%d", l.Sets)
		}
		cols = append(cols, sets)
	}
	cols = append(cols, l.Range, sessions(l.Rows, l.Gym))
	if l.Away != nil {
		cols = append(cols, l.Away.text())
	}
	cols = append(cols, l.Load.Text())
	return strings.Join(cols, " | ")
}

// text is how long a movement has been out and what it returns at.
func (p Parked) text() string {
	s := fmt.Sprintf("away %d week", p.WeeksAway)
	if p.WeeksAway != 1 {
		s += "s"
	}
	if p.PainFreeKg > 0 {
		return s + ", last pain-free " + trimFloat(p.PainFreeKg)
	}
	return s + ", never without pain"
}

func (n NewLine) text() string {
	parts := []string{n.Muscle, strings.Join(n.Implements, ", ")}
	if n.FirstAssist > 0 {
		parts = append(parts, fmt.Sprintf("a first session starts at %s assist or more, below bodyweight %s", trimFloat(n.FirstAssist), trimFloat(n.Bodyweight)))
	}
	if n.Fixed != nil {
		if n.Fixed.Inverted {
			parts = append(parts, fmt.Sprintf("assist at least %s, set by day %d", trimFloat(n.Fixed.Kg), n.Fixed.Day))
		} else {
			parts = append(parts, fmt.Sprintf("at most %s, set by day %d", trimFloat(n.Fixed.Kg), n.Fixed.Day))
		}
	}
	return n.ID + " (" + strings.Join(parts, "; ") + ")"
}

func plural(n int, one string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %ss", n, one)
}

// render is the v2 day message.
func (d DayFacts) render() string {
	var b strings.Builder
	if d.FirstWeek {
		b.WriteString(firstWeekLine)
		if d.FirstSlots != "" {
			fmt.Fprintf(&b, "SLOTS: one movement per job, jobs in this order until the day is full: %s. A job gets a second movement only once every job has one.\n", d.FirstSlots)
		}
	} else if d.Ease {
		b.WriteString(easeLine)
	}
	lines := d.weekLines()
	if len(lines) == 0 {
		b.WriteString("WEEK SO FAR: no other day decided.\n")
	} else {
		b.WriteString("WEEK SO FAR:\n" + strings.Join(lines, "\n") + "\n")
	}
	if d.HasLast {
		if k := MaxSwapsPerWeek - d.SwapsMade; k > 0 {
			fmt.Fprintf(&b, "Swaps left today: %d (the week has used %d of %d).", k, d.SwapsMade, MaxSwapsPerWeek)
		} else {
			b.WriteString("Swaps left today: none (the week has used both).")
		}
		if d.FreeDrops > 0 {
			fmt.Fprintf(&b, " %d of KEEP may go without counting if the day goes down to its budget of %d.", d.FreeDrops, d.Budget)
		}
		b.WriteString("\n")
	}
	if d.NewShown {
		if left := validate.MaxNewPerWeek - d.NewUsed; left > 0 {
			fmt.Fprintf(&b, "New movements: at most %d today (the week has used %d of %d).\n", left, d.NewUsed, validate.MaxNewPerWeek)
		} else {
			b.WriteString("New movements: none today; every movement must have history.\n")
		}
	}
	if d.Open != nil {
		fmt.Fprintf(&b, "Open with %s (M2: it has opened every %s day for %s).\n", d.Open.ID, d.Type, plural(d.Open.Weeks, "week"))
	}

	list := func(heading string, lines []DayLine, withSets bool, cols string) {
		if len(lines) == 0 {
			return
		}
		b.WriteString("\n" + heading + "\n")
		if cols != "" {
			b.WriteString(cols + "\n")
		}
		for _, l := range lines {
			b.WriteString(l.text(withSets) + "\n")
		}
	}
	keep := "KEEP: last week's day " + fmt.Sprint(d.Day) + ", in its order"
	if d.KeepSets {
		keep += "; sets carry over"
	}
	list(keep, d.Keep, true, "movement | muscle | implement | sets | last range | last sessions, oldest first | allowed load")
	list("COULD COME IN: a swap each", d.Could, false, "")
	if len(d.New) > 0 {
		parts := make([]string, len(d.New))
		for i, n := range d.New {
			parts[i] = n.text()
		}
		heading := "NEW, never trained (M5): "
		if d.FirstWeek {
			heading = "MOVEMENTS (first week: all new): "
		}
		b.WriteString("\n" + heading + strings.Join(parts, ", ") + "\n")
	}
	list("OUT FOR PAIN (P4)", d.Out, false, "")
	if len(d.Blocked) > 0 {
		parts := make([]string, len(d.Blocked))
		for i, k := range d.Blocked {
			parts[i] = k.ID + " (" + strings.Join(k.By, ", ") + ")"
		}
		b.WriteString("\nBLOCKED (do not prescribe; not a swap): " + strings.Join(parts, ", ") + "\n")
	}
	if len(d.Excluded) > 0 {
		b.WriteString("\nEXCLUDED now (drop; not a swap): " + strings.Join(d.Excluded, ", ") + "\n")
	}
	fmt.Fprintf(&b, "\nPlan day %d of week %d: %s, %d exercises%s. Then call submit_day.\n", d.Day, d.Week, d.Label, d.Size, d.SizeNote)
	return b.String()
}

// weekLines is the WEEK SO FAR lines after the heading: the decided days of the
// same type, the variation line, and the movements the other days use.
func (d DayFacts) weekLines() []string {
	var out []string
	for _, s := range d.Same {
		state := "Already decided"
		if s.Trained {
			state = "Trained"
		}
		out = append(out, fmt.Sprintf("%s, same day type, day %d: %s", state, s.Day, strings.Join(s.Parts, " | ")))
	}
	if len(d.Same) > 0 {
		out = append(out, "This day varies it, never copies it (M3): swap one or two accessories; a load does not rise to make it differ.")
	}
	if len(d.Others) > 0 {
		out = append(out, "Other days this week use: "+strings.Join(d.Others, ", "))
	}
	return out
}
