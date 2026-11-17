// Package dayctx builds what the agent is told about one training day: it reads
// the store once per target week (Source.Load), loads the rules, and renders
// the day's facts compactly. Every token here is re-sent on every turn of a
// day's conversation, so the renderers keep only what the agent can act on.
package dayctx

import (
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
)

// ProjectLibrary drops everything the agent cannot act on.
//
// Cues, "how to spot it" and the YouTube link are most of what the full library
// costs, and the app already renders all three from the library it fetches. The
// model needs to know a movement exists, what it trains, and how it can be
// loaded here. Loading comes from the gym profile, folded in below, so a
// projected entry is the whole of what the agent needs to choose a movement.
// excluded is applied here rather than sent as a rule: a movement the model
// cannot see is a guarantee; "do not prescribe these" is a hope.
//
// No display name: the id is what the model writes and the app shows the name
// from its own copy. A movement with no history is marked NEW in the last
// column.
func ProjectLibrary(lib model.Library, gym model.GymProfile, excluded, never map[string]bool) string {
	var b strings.Builder
	// The store does not carry a library version: a movement's id, muscle and
	// implements never change, so "which version" is answered by what is in the
	// table. A library read from a file has one, and it is printed when it
	// exists.
	b.WriteString("MOVEMENTS")
	if lib.Version > 0 {
		fmt.Fprintf(&b, " (library v%d)", lib.Version)
	}
	b.WriteString(" — id | muscle | implements")
	if len(never) > 0 {
		b.WriteString(" | NEW = never trained")
	}
	b.WriteString("\n")
	for _, p := range lib.Patterns {
		if excluded[p.ID] {
			continue
		}
		impls := gym.Movements[p.ID]
		fmt.Fprintf(&b, "%s | %s | %s", p.ID, p.Muscle, strings.Join(impls, ","))
		if never[p.ID] {
			b.WriteString(" | NEW")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Ladders renders the rungs. Every prescribed load must land on one, so this is
// the one part of the gym profile the agent cannot work without.
//
// Each implement keeps the first sentence of its basis, which says what the
// number counts ("both sides added together", "the bar is not counted"). A
// never-trained movement has no history line to read that from, and a first
// load read the wrong way is off by half or double. The justification after it
// goes. An inverted ladder keeps its second sentence, which says so.
func Ladders(gym model.GymProfile) string {
	return "LOADING — every prescribed weight must land on a rung of the implement it uses\n" + ladderLines(gym)
}

// ladderLines is Ladders without its heading: one line per implement.
func ladderLines(gym model.GymProfile) string {
	var b strings.Builder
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
			fmt.Fprintf(&b, "%s: %s\n", name, shortBasis(im.Basis, 2))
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
		n := 1
		if im.Inverted {
			n = 2
		}
		if basis := shortBasis(im.Basis, n); basis != "" {
			fmt.Fprintf(&b, "  (%s)", basis)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// shortBasis keeps the first n sentences of an implement's basis.
//
// The basis prose is most of the ladders block, but it cannot simply go. "The
// weight of one dumbbell, not the pair" and "it goes DOWN as you get stronger"
// are the difference between a legal load and an absurd one.
//
// The basis strings are written definition-first and justification-second, so
// two sentences keep every semantic clause and drop the argument for it. This
// is prose surgery on the data file; a `basisShort` authored where the data
// lives would be the honest form.
func shortBasis(s string, max int) string {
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
		if n == max {
			return strings.TrimSpace(s[:kept])
		}
	}
	return strings.TrimSpace(s)
}

func trimFloat(f float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", f), "0"), ".")
}
