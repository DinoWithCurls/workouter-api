package validate

import (
	"fmt"
	"sort"
	"strings"
)

// Severity separates "this week is illegal" from "this week is odd".
//
// The split matters because only one of them may block. A rung violation is
// arithmetic and an off-rung load cannot be lifted; a repeated day is a
// judgement call that happens to be almost always wrong. Blocking on the
// second kind is how a validator starts rejecting weeks a human would accept.
type Severity string

const (
	// Error means the week cannot be trained as written.
	Error Severity = "error"
	// Warn means it can be trained and probably should not be.
	Warn Severity = "warn"
)

// Finding is one thing wrong, located precisely enough to fix.
type Finding struct {
	Severity Severity
	Check    string
	Where    string
	Message  string
	// Key is what, beyond Check and Where, makes two findings the same fault.
	// Empty when those two say it all.
	Key string
}

func (f Finding) String() string {
	return fmt.Sprintf("%-5s %-16s %-22s %s", f.Severity, f.Check, f.Where, f.Message)
}

// Facts is everything the checks query. Assembled from the store and the
// person by the caller, so this package has no database and no filesystem and

func adder(out *[]Finding) func(s Severity, check, where, msg string, args ...any) {
	return func(s Severity, check, where, msg string, args ...any) {
		*out = append(*out, Finding{Severity: s, Check: check, Where: where, Message: fmt.Sprintf(msg, args...)})
	}
}

func sortFindings(out []Finding) {
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Severity == Error && out[j].Severity == Warn
	})
}

// Errors counts the findings that mean the week cannot be trained.
func Errors(fs []Finding) int {
	n := 0
	for _, f := range fs {
		if f.Severity == Error {
			n++
		}
	}
	return n
}

func kg(w float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", w), "0"), ".") + "kg"
}
