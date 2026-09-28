package prompt

import (
	"fmt"
	"sort"
	"strings"
)

// The budget is a checked-in artefact, and the builder asserts against it.
//
// The failure this exists to prevent is not "the prompt is big". It is "the
// prompt grew and nobody noticed". A block that outgrows its ceiling is a
// design decision owed, and it should surface at the moment it happens rather
// than as a 413 six weeks later.
//
// # These ceilings were reset on 2026-09-07, and here is why
//
// The §5 ledger was built on bytes/4 × 1.177, which overstates by 15-21% (see
// internal/tokens). Worse, three of its six "measured today" figures were
// measurements of blocks that had never been written: `person` was carried as
// "350 distilled (from 2,389)" while the builder sent the file whole, and
// `ladders` as "~150 rungs only" while the renderer sent the basis prose. §5's
// ~4,900 agent 1 total was therefore not a measurement of anything that
// existed. The real number, the first time it was assembled, was 7,776.
//
// # The ceilings do not sum to Agent1Prompt, on purpose
//
// §5's did, exactly, which reads as design and was arithmetic: every block at
// its ceiling at once is not a state this system has to survive. A per-block
// ceiling is an alarm about THAT block's growth term; the total is a separate
// assertion, and Check makes both.
//
// # What each number is
//
//	rules     UNCHANGED at 1,400. It is the one figure in §5 that was a target
//	          rather than a measurement -- what RULES_OF_CREATION.md must hit --
//	          and a target does not move because the measurement was wrong.
//	          Phase 4 hit it on 2026-09-07: 1,087, written fresh, against
//	          SKILL.md's 2,385. The 313 of headroom is not spare -- the ceiling
//	          is what the other five blocks leave, and rulings accrete here.
//	person    400 -> 800. Measured 722 after the projection in person.go. 400
//	          was a plan for a distillation nobody had built.
//	library   UNCHANGED at 1,300. Measured 1,064, and the one block whose §5
//	          figure was close, because it was the one thing already built.
//	ladders   200 -> 400. Measured 373. The rungs alone are ~90; the rest is
//	          the basis clause, and "the weight of one dumbbell, not the pair"
//	          is the difference between a legal load and an absurd one.
//	history   1,700 -> 2,100. Measured 1,872 at cap 3.
//	task      UNCHANGED at 500. 138 today: 68 of brief plus the output shape,
//	          which Phase 4 put here rather than in `rules` because the first
//	          generated week reasoned "Use schema unknown but likely like..."
//	          and emitted targetSets: 0 on all thirty slots. The skeleton lands
//	          here at Phase 5.
//
// # history is a growth term, and §5 says it is not
//
// "capped -- not a growth term" is wrong, and it is the kind of wrong that
// only shows up on a real measurement. The cap bounds weeks PER MOVEMENT; the
// block is (movements ever logged) x cap. Measured today: 30 movements, 71
// rows, 1,872 tokens. Every movement reaching three weeks is ~2,370 at today's
// catalogue, and the catalogue grows. The lever when this fires is cap 2,
// which costs 1,499 -- priced, not yet spent, because the argument for cap 3
// (two exposures to confirm, a third to tell "held once" from "stuck") is
// about what the rules need and not about tokens.
const (
	// Agent1Prompt is the ceiling for everything agent 1 carries, content
	// only. Admission adds tokens.AdmissionOverhead and max_completion_tokens
	// on top, and the gate is 8,000 TPM. Unchanged from §5: with the reserve
	// at 2,000 and 74 of overhead, 5,500 leaves 426 tokens of slack against
	// the gate, which is the right amount of room for a number nobody wants to
	// re-argue every week.
	Agent1Prompt = 5500

	// Agent1Reserve is reasoning plus the ~255 tokens of decisions, and it
	// STAYS at 2,000 — the 2026-09-06 finding that it could be cut to ~100 is
	// now known to be an artefact of a 140-token toy prompt.
	//
	// Measured 2026-09-07 at agent 1's real prompt (6,484 tokens):
	//
	//	reasoning_effort=low     103 tokens of reasoning, finished on `stop`
	//	reasoning_effort=medium  1,439+ and STILL THINKING, finished on `length`
	//
	// So reasoning does scale with task difficulty, sharply, and the 09-06
	// decision's own "what would change this" condition has fired. At low
	// effort ~400 would do. At medium the number is not yet bounded at all:
	// measuring it needs a prompt small enough to leave room for the answer,
	// which is Phase 4. Cutting the reserve now would be reading a floor as a
	// ceiling in the one direction that costs a real week of training.
	Agent1Reserve = 2000

	// Agent2Prompt is agent 2's ceiling: its rules, the decided week with a
	// facts line per slot, and the task. Design §5 guessed 2,000 for a week
	// with no facts in it; set on 2026-09-28 from the first measurement of a
	// real 33-slot week, and a week at this size still leaves ~3,900 for the
	// ~1,300 tokens of prose his own week 6 carries plus reasoning.
	Agent2Prompt = 4000
)

// ceilingTotal is the prompt ceiling for the agent a request belongs to.
func ceilingTotal(agent int) int {
	if agent == 2 {
		return Agent2Prompt
	}
	return Agent1Prompt
}

// Ceiling is one line of the ledger.
type Ceiling struct {
	Block  string
	Agent  int
	Max    int
	Growth string
}

// Ledger is §5, in the only form that can be enforced. Order is the order the
// blocks are assembled in, stable-first: the ordering costs nothing and Phase
// 0 established it buys nothing measurable either, since Groq does not report
// prompt_tokens_details at all.
var Ledger = []Ceiling{
	// Raised from 1,400 to 1,600 on 2026-09-16, deliberately and not to make a
	// change fit. The five progression rules added that day cost ~420 tokens
	// net after the superseded quarter-of-the-load paragraph in `## Loads` was
	// deleted, and an A/B against the unchanged rules cut loads prescribed
	// outside the step cap from 11 of 33 slots to 1, and validator errors from
	// 13 to 3. The ceiling is an allocation, not a physical limit: the TOTAL
	// ceiling is what the 8,000 TPM gate actually constrains, and at 4,644 of
	// 5,500 it has 856 tokens of slack, leaving ~3,280 for a completion that
	// has never used more than ~1,930. A ceiling raised to admit a measured
	// improvement is budgeting; one raised to admit an unmeasured one is how a
	// budget stops meaning anything.
	{"rules", 1, 1600, "accretes with every ruling — 1,507 after the progression rules, 2026-09-16"},
	{"person", 1, 800, "~230 tokens per live open issue — three of them breaks this"},
	{"library", 1, 1300, "new movements, slow; excluded ones are filtered out here"},
	{"ladders", 1, 400, "new implements, rare — 75% of it is the basis clause"},
	{"history", 1, 2100, "(movements ever logged) x cap — the cap bounds the row, not the block"},
	// Raised from 500 to 650 on 2026-09-16. The 500 was measured with no other
	// day decided; a real week's later pairs also list what the decided days
	// use, and days 3/6 was refused at 504 after two pairs had been paid for.
	// Measured with the other days decided (the worst case, now what `budget`
	// reports): 556 / 505 / 497, and TOTAL at most 4,811 of 5,500, so the gate
	// still leaves ~3,100 for a completion that has never used more than ~1,650.
	{"task", 1, 650, "the output shape, plus what the other days of the week already use"},

	// Agent 2, 2026-09-28. The week block is the decided week with one facts
	// line per slot: it grows with slots and with how long his notes are.
	{"notes-rules", 2, 900, "the note discipline; grows only when a rule is added"},
	// 3,000 was a guess; the first measurement (a real 33-slot week) was 2,877
	// after trimming issue text to two sentences, so 3,300 keeps a margin for
	// longer notes in history without letting the block double unnoticed.
	{"week", 2, 3300, "slots x (prescription, move, two history rows, limits); long notes in history grow it"},
	{"notes-task", 2, 300, "the output shape and the list of slot keys"},
}

func ceilingFor(block string) (Ceiling, bool) {
	for _, c := range Ledger {
		if c.Block == block {
			return c, true
		}
	}
	return Ceiling{}, false
}

// Overage is one block that broke its ceiling.
type Overage struct {
	Block  string
	Tokens int
	Max    int
}

func (o Overage) String() string {
	return fmt.Sprintf("%s is %d tokens, ceiling %d (over by %d)", o.Block, o.Tokens, o.Max, o.Tokens-o.Max)
}

// BudgetError names every block that is over, and the total if the total is
// over. It never says "the prompt is too big" without saying which part.
type BudgetError struct {
	Over  []Overage
	Total int
	Max   int
}

func (e *BudgetError) Error() string {
	var b strings.Builder
	b.WriteString("prompt over budget:")
	for _, o := range e.Over {
		b.WriteString("\n  " + o.String())
	}
	if e.Total > e.Max {
		fmt.Fprintf(&b, "\n  TOTAL is %d tokens, ceiling %d (over by %d)", e.Total, e.Max, e.Total-e.Max)
	}
	b.WriteString("\n\nThe builder does not trim. A block over its ceiling is a design" +
		"\ndecision owed — cut the block, raise the ceiling in prompt.Ledger and" +
		"\nsay why in decisions.md, or change what goes in it.")
	return b.String()
}

// Check asserts every block against the ledger and the total against the
// agent's prompt ceiling. It returns an error and it does not trim: silently
// dropping the tail of the history to fit is precisely how a request stops
// meaning what the design says it means.
//
// A block with no ledger entry is an error too. An unbudgeted block is how a
// prompt grows without anybody noticing, which is the thing being prevented.
func (r Request) Check() error {
	var over []Overage
	var unbudgeted []string
	total := 0

	for _, b := range r.Blocks {
		n := b.Tokens()
		total += n
		c, ok := ceilingFor(b.Name)
		if !ok {
			unbudgeted = append(unbudgeted, b.Name)
			continue
		}
		if n > c.Max {
			over = append(over, Overage{Block: b.Name, Tokens: n, Max: c.Max})
		}
	}

	if len(unbudgeted) > 0 {
		sort.Strings(unbudgeted)
		return fmt.Errorf("prompt: block(s) %s have no entry in prompt.Ledger. "+
			"Every block is budgeted or the budget is decoration; add a Ceiling with its growth term",
			strings.Join(unbudgeted, ", "))
	}
	// The total asserted is what is sent, not the sum of the blocks.
	if sent, max := r.Tokens(), ceilingTotal(r.Agent); len(over) > 0 || sent > max {
		return &BudgetError{Over: over, Total: sent, Max: max}
	}
	return nil
}

// Report is the ledger with today's numbers beside it, for the human reading
// the output of cmd/budget. Headroom is the thing to read: a block at 95% of
// its ceiling with a growth term is a fortnight from failing.
func (r Request) Report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-10s %7s %8s %8s %7s  %s\n", "block", "bytes", "tokens", "ceiling", "head", "growth term")
	total := 0
	for _, bl := range r.Blocks {
		n := bl.Tokens()
		total += n
		c, ok := ceilingFor(bl.Name)
		if !ok {
			fmt.Fprintf(&b, "%-10s %7d %8d %8s %7s  NOT IN LEDGER\n", bl.Name, bl.Bytes(), n, "-", "-")
			continue
		}
		mark := ""
		if n > c.Max {
			mark = "  ** OVER **"
		}
		fmt.Fprintf(&b, "%-10s %7d %8d %8d %6d%%  %s%s\n",
			bl.Name, bl.Bytes(), n, c.Max, 100*n/c.Max, c.Growth, mark)
	}
	sent := r.Tokens()
	fmt.Fprintf(&b, "%-10s %7d %8d %8d %6d%%  (blocks sum to %d; +%d for the separators)\n",
		"TOTAL", len(r.Text()), sent, ceilingTotal(r.Agent), 100*sent/ceilingTotal(r.Agent), total, sent-total)
	return b.String()
}
