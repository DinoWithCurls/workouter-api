package main

import (
	"fmt"
	"math"
	"strings"
)

func printReport(r report) {
	fmt.Printf("\nSAMPLES\n")
	spent := 0
	for _, s := range r.Samples {
		state := "clean"
		switch {
		case !s.Complete:
			state = "incomplete"
		case s.Errors > 0:
			state = "errors"
		}
		fmt.Printf("  %-52s %-10s days=%d errors=%d tokens=%s\n", trim(s.Label, 52), state, len(s.Days), s.Errors, thousands(s.Tokens))
		spent += s.Tokens
	}
	if spent > 0 {
		fmt.Printf("  spent %s tokens\n", thousands(spent))
	}

	rp := r.Repeatability
	fmt.Printf("\nREPEATABILITY — %d samples, %d complete, %d clean\n", rp.Samples, rp.Complete, rp.Clean)
	if rp.Samples < 2 {
		fmt.Println("  one sample: nothing to compare")
	} else {
		fmt.Printf("  movements shared, days both reached   %s\n", pct(float64(rp.WeekOverlap)))
		fmt.Printf("  same load where both chose it         %s  (%d of %d)\n", pct(rp.LoadAgreement()), rp.SameLoad, rp.SharedSlots)
		fmt.Println("  day  samples  shared  distinct movements")
		for _, d := range rp.Days {
			fmt.Printf("  %3d  %7d  %6s  %d\n", d.Day, d.Samples, pct(float64(d.Overlap)), d.Distinct)
		}
	}

	if len(r.Backtests) == 0 {
		return
	}
	fmt.Printf("\nBACKTEST — beside the real plan for week %d\n", r.Backtests[0].Week)
	fmt.Println("  sample                                               real movements kept week overlap  same load  same direction")
	var recall, overlap, load, move []float64
	for i, b := range r.Backtests {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", trim(r.Samples[i].Label, 52),
			fmt.Sprintf("%s (%d/%d)", pct(b.Recall()), b.Recalled, b.RealSlots), pct(float64(b.WeekOverlap)),
			fmt.Sprintf("%s (%d/%d)", pct(b.LoadMatch()), b.SameLoad, len(b.Rows)),
			fmt.Sprintf("%s (%d/%d)", pct(b.MoveMatch()), b.SameMove, b.MoveCompared))
		recall, overlap = append(recall, b.Recall()), append(overlap, float64(b.WeekOverlap))
		load, move = append(load, b.LoadMatch()), append(move, b.MoveMatch())
	}
	if len(r.Backtests) > 1 {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", "mean", pct(mean(recall)), pct(mean(overlap)), pct(mean(load)), pct(mean(move)))
	}
	if bl := r.Baseline; bl != nil {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s\n", fmt.Sprintf("baseline: week %d repeated unchanged", bl.Week-1),
			fmt.Sprintf("%s (%d/%d)", pct(bl.Recall()), bl.Recalled, bl.RealSlots), pct(float64(bl.WeekOverlap)),
			fmt.Sprintf("%s (%d/%d)", pct(bl.LoadMatch()), bl.SameLoad, len(bl.Rows)),
			fmt.Sprintf("%s (%d/%d)", pct(bl.MoveMatch()), bl.SameMove, bl.MoveCompared))
	}
	b := r.Backtests[0]
	fmt.Printf("\n  where the loads differ, %s:\n", r.Samples[0].Label)
	for _, row := range b.Rows {
		if row.RealMove == row.GenMove && sameKg(row.Real, row.Gen) {
			continue
		}
		fmt.Printf("    day %d %-28s last %-6s real %-6s %-5s  generated %-6s %s\n", row.Day, row.Movement,
			kg(row.Last), kg(row.Real), row.RealMove, kg(row.Gen), row.GenMove)
	}
}

func pct(f float64) string {
	if math.IsNaN(f) {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

func mean(xs []float64) float64 {
	sum, n := 0.0, 0
	for _, x := range xs {
		if !math.IsNaN(x) {
			sum += x
			n++
		}
	}
	if n == 0 {
		return math.NaN()
	}
	return sum / float64(n)
}

func kg(w *float64) string {
	if w == nil {
		return "-"
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", *w), "0"), ".")
}

func sameKg(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Abs(*a-*b) < 0.01
}

func thousands(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func trim(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n+1:]
}
