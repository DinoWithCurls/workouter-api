// Command sections prints the o200k_base token cost of a markdown document,
// broken down by `##` section.
//
//	go run ./cmd/sections RULES_OF_CREATION.md
//	go run ./cmd/sections ../skill-v2/SKILL.md
//
// It exists because the retired one-shot design doc (git history, before 2026-09-28) §11 carried a per-section table
// of what SKILL.md costs and where each section goes, and every figure in it
// was bytes/4 × 1.177 — 15-21% high, and quoted for a week as though measured.
// Phase 4 was sized against the real numbers this prints. A command that
// prints the number beats a sentence that remembers it.
package main

import (
	"fmt"
	"os"
	"strings"

	"workouter-api/internal/tokens"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: sections <file.md>")
		os.Exit(2)
	}
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sections:", err)
		os.Exit(1)
	}

	name := "(preamble)"
	var buf []string
	total := 0
	flush := func() {
		if len(buf) == 0 {
			return
		}
		n := tokens.Count(strings.Join(buf, "\n"))
		total += n
		fmt.Printf("%-40s %6d\n", name, n)
		buf = nil
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "## ") {
			flush()
			name = strings.TrimPrefix(l, "## ")
		}
		buf = append(buf, l)
	}
	flush()

	// The whole file is what the block actually costs; the sum of the sections
	// is the attribution. They agree here, and the line is kept so that the
	// day they stop agreeing it is visible rather than assumed.
	fmt.Printf("%-40s %6d\n", "sum of sections", total)
	fmt.Printf("%-40s %6d\n", "whole file (trimmed, as sent)", tokens.Count(strings.TrimSpace(string(b))))
}
