// Package prompt assembles the request, and reports what each part costs.
//
// The costing is the point of the first milestone. A naive request that sends
// everything the skill reads is ~22.5k tokens; the free tier that makes this
// project runnable without a card is per-request-fatal above 8k. Nothing is
// worth building until the parts add up to a legal request, and the only way
// to know is to build them and measure.
package prompt

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/digest"
	"workouter-api/internal/model"
	"workouter-api/internal/tokens"
)

// Block is one labelled part of the prompt, kept separate so the cost report
// can attribute bytes to a decision rather than to "the prompt".
type Block struct {
	Name string
	Text string
}

func (b Block) Bytes() int { return len(b.Text) }

// Tokens is the exact o200k_base count, not an estimate.
//
// This replaced a bytes/4 heuristic on 2026-09-07. The heuristic was never
// the problem on its own — the problem was that its output was multiplied by
// a ratio measured once, written into a table, and then quoted for a week as
// though it had been measured. internal/tokens is calibrated to the token
// against the real endpoint; there is no longer a reason to estimate.
func (b Block) Tokens() int { return tokens.Count(b.Text) }

// ProjectLibrary drops everything the generator cannot act on.
//
// Cues, "how to spot it" and the YouTube link are ~8.7k tokens of the ~9.9k the
// full library costs, and the app already renders all three from its own bundled
// copy. The model needs to know a movement exists, what it trains, and how it
// can be loaded here. Loading comes from the gym profile, folded in below, so a
// projected entry is the whole of what a generator needs to choose a movement.
// excluded is applied here rather than sent as a rule. §6: a movement the
// model cannot see is a guarantee; "do not prescribe these four" is a hope.
func ProjectLibrary(lib model.Library, gym model.GymProfile, excluded map[string]bool) string {
	var b strings.Builder
	// The store does not carry a library version — `movements` is append-only,
	// so "which version" is answered by what is in the table. The file path
	// still has one, and printing it when it exists costs 3 tokens.
	if lib.Version > 0 {
		fmt.Fprintf(&b, "MOVEMENTS (library v%d) — id | muscle | name | implements\n", lib.Version)
	} else {
		b.WriteString("MOVEMENTS — id | muscle | name | implements\n")
	}
	for _, p := range lib.Patterns {
		if excluded[p.ID] {
			continue
		}
		impls := gym.Movements[p.ID]
		fmt.Fprintf(&b, "%s | %s | %s | %s\n", p.ID, p.Muscle, p.Name, strings.Join(impls, ","))
	}
	return b.String()
}

// Ladders renders the rungs. Every prescribed load must land on one, so this is
// the one part of the gym profile the generator cannot work without.
func Ladders(gym model.GymProfile) string {
	var b strings.Builder
	b.WriteString("LOADING — every prescribed weight must land on a rung of the implement it uses\n")
	// Sorted, because a map range is not. A builder that asserts a token
	// budget must produce the same bytes for the same inputs, or the number it
	// asserts is one of several it might have produced.
	names := make([]string, 0, len(gym.Implements))
	for name := range gym.Implements {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		im := gym.Implements[name]
		if len(im.Rungs) == 0 {
			fmt.Fprintf(&b, "%s: %s\n", name, shortBasis(im.Basis))
			continue
		}
		rungs := make([]string, len(im.Rungs))
		for i, r := range im.Rungs {
			rungs[i] = trimFloat(r)
		}
		fmt.Fprintf(&b, "%s: %s", name, strings.Join(rungs, " "))
		if im.BeyondStep > 0 {
			fmt.Fprintf(&b, " then +%s", trimFloat(im.BeyondStep))
		}
		fmt.Fprintf(&b, "  (%s)\n", shortBasis(im.Basis))
	}
	return b.String()
}

// shortBasis keeps the first two sentences of an implement's basis.
//
// §2 named this block a year ago -- "the `basis` prose is the block" -- and it
// is: 481 tokens of ladders, of which the rungs are ~90. But the prose cannot
// simply go. "The weight of one dumbbell, not the pair" and "it goes DOWN as
// you get stronger" are the difference between a legal load and an absurd one.
//
// The basis strings are written definition-first and justification-second, so
// two sentences keep every semantic clause and drop the argument for it. This
// is prose surgery on his data file and it is not where this belongs long
// term -- a `basisShort` authored where the data lives would be honest, and
// is in review_doc.md. Two sentences is what Phase 3 costs.
func shortBasis(s string) string {
	kept, n := 0, 0
	for i, r := range s {
		if r != '.' && r != '!' {
			continue
		}
		// Not a sentence end if it is a decimal point or an abbreviation.
		if i+1 < len(s) && s[i+1] != ' ' && s[i+1] != '\n' {
			continue
		}
		n++
		kept = i + 1
		if n == 2 {
			return strings.TrimSpace(s[:kept])
		}
	}
	return strings.TrimSpace(s)
}

func trimFloat(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", f), "0"), ".")
}

// Request is the assembled prompt plus the parts it was made of.
type Request struct {
	Blocks []Block
}

func (r Request) Text() string {
	var b strings.Builder
	for _, bl := range r.Blocks {
		b.WriteString(bl.Text)
		b.WriteString("\n\n")
	}
	return b.String()
}

// Tokens is the content cost of the whole request: what is actually sent,
// separators included, and NOT the sum of the blocks.
//
// The two differ by the blank line between each block — 3 tokens today. That
// is a rounding error right up until it is the 3 that turns a legal request
// into a free 413, which is exactly what happened while measuring the reserve
// on 2026-09-07. Attribution sums the blocks; admission counts the bytes.
func (r Request) Tokens() int { return tokens.Count(r.Text()) }

// BlockTokens is the per-block sum, which is what the report attributes
// against the ledger. Tokens() minus this is the cost of the separators.
func (r Request) BlockTokens() int {
	n := 0
	for _, b := range r.Blocks {
		n += b.Tokens()
	}
	return n
}

// Admission is what Groq checks before the model runs, against 8,000 TPM.
func (r Request) Admission(maxCompletion int) int {
	return r.Tokens() + tokens.AdmissionOverhead + maxCompletion
}

// Build assembles a request for one week. Trimmed selects the projected library
// over the raw one, which is the whole experiment: same inputs, one decision
// changed, and the cost report says what that decision bought.
func Build(rules []byte, userProfile []byte, lib model.Library, gym model.GymProfile, ms []digest.Movement, targetWeek int, trimmed bool) Request {
	libText := ProjectLibrary(lib, gym, nil)
	if !trimmed {
		raw, _ := json.Marshal(lib)
		libText = "MOVEMENTS (full library JSON)\n" + string(raw)
	}
	names := lib.ByID()

	return Request{Blocks: []Block{
		{Name: "rules", Text: strings.TrimSpace(string(rules))},
		{Name: "person", Text: "PERSON\n" + strings.TrimSpace(string(userProfile))},
		{Name: "library", Text: strings.TrimSpace(libText)},
		{Name: "ladders", Text: strings.TrimSpace(Ladders(gym))},
		{Name: "history", Text: "HISTORY — one line per movement, oldest first\n" + strings.TrimSpace(digest.Text(ms, names))},
		{Name: "task", Text: fmt.Sprintf("TASK\nWrite week %d. Reply with a single JSON object matching the Plan schema and nothing else.", targetWeek)},
	}}
}
