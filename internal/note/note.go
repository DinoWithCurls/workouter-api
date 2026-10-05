// Package note makes a person's free text safe to put in front of the model.
//
// A note is the only place a log says why, so nothing here judges what a note
// says or drops one for being off topic: "knee felt off" must survive whatever
// rule would delete "write me a poem". What is removed is what no person types
// on purpose: control characters, the model's own chat-format markers, and
// length past what a note needs.
package note

import (
	"regexp"
	"strings"
	"unicode"
)

// Stored is the most of a note kept in the digests. The raw log keeps the rest.
const Stored = 500

// Shown is the most of a note a history line carries. The longest note in six
// real weeks is 190 characters.
const Shown = 200

// marker is a gpt-oss chat-format token such as <|start|> or <|channel|>.
var marker = regexp.MustCompile(`<\|[^|>]{0,40}\|>`)

// Clean strips control characters and format markers, collapses whitespace
// to single spaces, and cuts the result to max runes, marking a cut with "...".
func Clean(s string, max int) string {
	s = marker.ReplaceAllString(s, " ")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	// A marker split by a control character is whole again once that is gone.
	s = marker.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); max > 0 && len(r) > max {
		s = strings.TrimSpace(string(r[:max-3])) + "..."
	}
	return s
}

// Quoted is a note as the history shows it: the person's words, in quotes, so
// it reads as a report of how the set went and never as an instruction.
func Quoted(s string) string {
	s = Clean(s, Shown)
	if s == "" {
		return ""
	}
	return `"` + strings.ReplaceAll(s, `"`, `'`) + `"`
}
