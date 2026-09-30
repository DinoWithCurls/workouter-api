package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"workouter-api/internal/validate"
)

func pinKey(week int, v validate.Finding) string {
	return fmt.Sprintf("%d\t%s\t%s", week, v.Check, v.Where)
}

// parsePins reads the pins file: blank lines and # comments are ignored, and
// a pin may appear more than once when one slot raises the same check twice.
func parsePins(text string) map[string]int {
	out := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		out[strings.Join(f[:3], "\t")]++
	}
	return out
}

func compare(found []string, pinned map[string]int) int {
	got := map[string]int{}
	for _, k := range found {
		got[k]++
	}
	var added, gone []string
	for k, n := range got {
		for i := pinned[k]; i < n; i++ {
			added = append(added, k)
		}
	}
	for k, n := range pinned {
		for i := got[k]; i < n; i++ {
			gone = append(gone, k)
		}
	}
	sort.Strings(added)
	sort.Strings(gone)
	fmt.Printf("CALIBRATION: %d errors found, %d pinned, %d new, %d gone\n", len(found), sum(pinned), len(added), len(gone))
	for _, k := range added {
		fmt.Println("  NEW  (a check got stricter or broke):", strings.ReplaceAll(k, "\t", "  "))
	}
	for _, k := range gone {
		fmt.Println("  GONE (a check got looser):           ", strings.ReplaceAll(k, "\t", "  "))
	}
	if len(added)+len(gone) > 0 {
		fmt.Println("  Read each one. Fix the check, or rule on the week, then `-all -pins <file> -pin`.")
		return 1
	}
	return 0
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

// writePins keeps the comments already in the file and replaces the pins.
// A newly pinned line arrives without a reason; add one before committing.
func writePins(path, existing string, found []string) error {
	var head []string
	for _, line := range strings.Split(existing, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			head = append(head, line)
		}
	}
	reasons := map[string]string{}
	for _, line := range strings.Split(existing, "\n") {
		f := strings.Split(line, "\t")
		if len(f) >= 4 {
			reasons[strings.Join(f[:3], "\t")] = f[3]
		}
	}
	sort.Strings(found)
	var b strings.Builder
	for _, h := range head {
		b.WriteString(h + "\n")
	}
	b.WriteString("\n")
	for _, k := range found {
		b.WriteString(k + "\t" + reasons[k] + "\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("pinned %d errors to %s. A pin with no reason is unreviewed: give it one.\n", len(found), path)
	return nil
}
