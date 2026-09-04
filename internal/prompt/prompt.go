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
	"strings"

	"workouter-api/internal/digest"
	"workouter-api/internal/model"
)

// Block is one labelled part of the prompt, kept separate so the cost report
// can attribute bytes to a decision rather than to "the prompt".
type Block struct {
	Name string
	Text string
}

func (b Block) Bytes() int { return len(b.Text) }

// EstTokens is a byte-count heuristic, not a tokenizer. English prose runs
// ~3.6-4 bytes per token and dense JSON runs lower, so this reads a little
// optimistic on structured text. It is here to rank the blocks against each
// other and to catch an order-of-magnitude mistake; the number that decides
// whether a request is legal comes back from the server as usage.prompt_tokens.
func (b Block) EstTokens() int { return (len(b.Text) + 3) / 4 }

// ProjectLibrary drops everything the generator cannot act on.
//
// Cues, "how to spot it" and the YouTube link are ~8.7k tokens of the ~9.9k the
// full library costs, and the app already renders all three from its own bundled
// copy. The model needs to know a movement exists, what it trains, and how it
// can be loaded here. Loading comes from the gym profile, folded in below, so a
// projected entry is the whole of what a generator needs to choose a movement.
func ProjectLibrary(lib model.Library, gym model.GymProfile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "MOVEMENTS (library v%d) — id | muscle | name | implements\n", lib.Version)
	for _, p := range lib.Patterns {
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
	for name, im := range gym.Implements {
		if len(im.Rungs) == 0 {
			fmt.Fprintf(&b, "%s: %s\n", name, im.Basis)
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
		fmt.Fprintf(&b, "  (%s)\n", im.Basis)
	}
	return b.String()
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

func (r Request) EstTokens() int {
	n := 0
	for _, b := range r.Blocks {
		n += b.EstTokens()
	}
	return n
}

// Build assembles a request for one week. Trimmed selects the projected library
// over the raw one, which is the whole experiment: same inputs, one decision
// changed, and the cost report says what that decision bought.
func Build(rules []byte, userProfile []byte, lib model.Library, gym model.GymProfile, ms []digest.Movement, targetWeek int, trimmed bool) Request {
	libText := ProjectLibrary(lib, gym)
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
