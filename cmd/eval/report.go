package main

import (
	"fmt"
	"math"
	"strings"

	"workouter-api/internal/eval"
)

func printReport(r report) {
	printSamples(r)
	printRepeatability(r.Repeatability)
	printBacktest(r)
	printDepartures(r)
	printLog(r)
}

func printSamples(r report) {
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
		days := fmt.Sprint(len(s.Days))
		if s.Attempted > 0 {
			days = fmt.Sprintf("%d/%d", len(s.Days), s.Attempted)
		}
		fmt.Printf("  %-52s %-10s days=%s turns=%d errors=%d tokens=%s  [%s]\n", trim(s.Label, 52), state, days, s.Turns, s.Errors, thousands(s.Tokens), s.Provenance)
		spent += s.Tokens
	}
	if spent > 0 {
		fmt.Printf("  spent %s tokens\n", thousands(spent))
	}
}

func printRepeatability(rp eval.Repeatability) {
	fmt.Printf("\nREPEATABILITY — %d samples, %d complete, %d clean\n", rp.Samples, rp.Complete, rp.Clean)
	if rp.Samples < 2 {
		fmt.Println("  one sample: nothing to compare")
		return
	}
	fmt.Printf("  movements shared, days both reached   %s\n", pct(float64(rp.WeekOverlap)))
	fmt.Printf("  same load where both chose it         %s  (%d of %d)\n", pct(rp.LoadAgreement()), rp.SameLoad, rp.SharedSlots)
	fmt.Println("  day  samples  shared  distinct movements")
	for _, d := range rp.Days {
		fmt.Printf("  %3d  %7d  %6s  %d\n", d.Day, d.Samples, pct(float64(d.Overlap)), d.Distinct)
	}
}

func printBacktest(r report) {
	if len(r.Backtests) == 0 {
		return
	}
	fmt.Printf("\nBACKTEST — beside the real plan for week %d; only the days a sample reached count\n", r.Backtests[0].Week)
	fmt.Println("  sample                                               real movements kept week overlap  same load  same direction  load of real")
	var recall, overlap, load, move, ofReal []float64
	for i, b := range r.Backtests {
		fmt.Println(backRow(r.Samples[i].Label, b))
		recall, overlap = append(recall, b.Recall()), append(overlap, float64(b.WeekOverlap))
		load, move, ofReal = append(load, b.LoadMatch()), append(move, b.MoveMatch()), append(ofReal, b.SameLoadOfReal())
	}
	if len(r.Backtests) > 1 {
		fmt.Printf("  %-52s %18s  %12s  %9s  %14s  %12s\n", "mean", pct(mean(recall)), pct(mean(overlap)), pct(mean(load)), pct(mean(move)), pct(mean(ofReal)))
	}
	if bl := r.Baseline; bl != nil {
		fmt.Println(backRow(fmt.Sprintf("baseline: week %d repeated unchanged", bl.Week-1), *bl))
	}
	if y := r.RulesBaseline; y != nil {
		fmt.Println(backRow(fmt.Sprintf("rules baseline: week %d + allowed loads, no model", y.Week-1), *y))
		fmt.Printf("  margin over the rules baseline on the days each sample reached, mean of %d samples: load of real %s, direction %s\n",
			len(r.Backtests), signed(float64(r.Margins[eval.MetricLoad])), signed(float64(r.Margins[eval.MetricDirection])))
	}
	for i, b := range r.Backtests {
		if len(b.NotReached) > 0 {
			fmt.Printf("  %s did not reach day(s) %s: left out of the scores above\n", trim(r.Samples[i].Label, 52), joinInts(b.NotReached))
		}
	}
	first := true
	for _, row := range r.Backtests[0].Rows {
		if row.RealMove == row.GenMove && sameKg(row.Real, row.Gen) {
			continue
		}
		if first {
			fmt.Printf("\n  where the loads differ from the real plan, %s:\n", r.Samples[0].Label)
			first = false
		}
		fmt.Printf("    day %d %-28s last %-6s real %-6s %-5s  generated %-6s %s\n", row.Day, row.Movement,
			kg(row.Last), kg(row.Real), row.RealMove, kg(row.Gen), row.GenMove)
	}
}

func backRow(label string, b eval.Backtest) string {
	return fmt.Sprintf("  %-52s %18s  %12s  %9s  %14s  %12s", trim(label, 52),
		fmt.Sprintf("%s (%d/%d)", pct(b.Recall()), b.Recalled, b.RealSlots), pct(float64(b.WeekOverlap)),
		fmt.Sprintf("%s (%d/%d)", pct(b.LoadMatch()), b.SameLoad, len(b.Rows)),
		fmt.Sprintf("%s (%d/%d)", pct(b.MoveMatch()), b.SameMove, b.MoveCompared),
		fmt.Sprintf("%s (%d/%d)", pct(b.SameLoadOfReal()), b.SameLoad, b.RealSlots))
}

// printDepartures is where a sample's judgement shows: the slots where it left
// the load the rules baseline takes from the allowed-load column.
func printDepartures(r report) {
	if len(r.Departures) == 0 {
		return
	}
	fmt.Println("\nDEPARTURES — slots a sample shares with the rules baseline, and who matched the real plan where they differ")
	fmt.Println("  sample                                               shared  same as rules  departed  departure matched real  rules matched real")
	for i, d := range r.Departures {
		fmt.Printf("  %-52s %6d  %13d  %8d  %22d  %18d\n", trim(r.Samples[i].Label, 52), d.Shared, d.SameAsHint, d.Departed, d.DepartureMatched, d.HintMatched)
	}
	if len(r.Departures) > 3 {
		fmt.Println("  (the slots of each sample are in the report file)")
		return
	}
	for i, d := range r.Departures {
		if len(d.Rows) == 0 {
			continue
		}
		fmt.Printf("\n  %s\n    day movement                      last   rules  real   generated  lifted\n", r.Samples[i].Label)
		for _, row := range d.Rows {
			fmt.Printf("    %3d %-28s %-6s %-6s %-6s %-9s  %s\n", row.Day, row.Movement, kg(row.Last), kg(row.Hint), kg(row.Real), kg(row.Gen), row.Lifted)
		}
	}
}

// printLog grades every sample's loads, and the two weeks with no model, against
// what was lifted.
func printLog(r report) {
	week := r.Settings.Week
	if len(r.Lifted) == 0 {
		fmt.Printf("\nAGAINST THE LOG — week %d has no log in the store: loads are scored against the real plan only\n", week)
		return
	}
	fmt.Printf("\nAGAINST THE LOG — week %d: %d movements logged; each load graded against what was lifted on the same implement\n", week, len(r.Lifted))
	fmt.Printf("  %-52s", "")
	for _, k := range eval.LoadClasses {
		fmt.Printf("  %s", k)
	}
	fmt.Println("  loads")
	for _, c := range r.Classes {
		fmt.Printf("  %-52s", trim(c.Label, 52))
		total := 0
		for _, k := range eval.LoadClasses {
			fmt.Printf("  %*d", len(k), c.Counts[k])
			total += c.Counts[k]
		}
		fmt.Printf("  %5d\n", total)
	}
	fmt.Println("  (the repeat baseline and the rules baseline are whole weeks; a sample is the days it reached)")
}

func pct(f float64) string {
	if math.IsNaN(f) {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", f*100)
}

// signed is a margin as a fraction of a point: "+0.05", "-0.12".
func signed(f float64) string {
	if math.IsNaN(f) {
		return "-"
	}
	return fmt.Sprintf("%+.2f", f)
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = fmt.Sprint(n)
	}
	return strings.Join(parts, ", ")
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
