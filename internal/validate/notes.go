package validate

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// NoteFacts is what agent 2's notes are checked against.
//
// Agent 2 writes prose about a week that has already passed every check above,
// and the one thing it must not be able to do is change a number (design §4).
// It cannot change the slot -- code merges its text -- but a note that says
// "up to 35kg" on a slot prescribed at 30 changes the number the person reads,
// which is the same failure arriving by another door. So every weight a note
// names has to be one the slot's facts already contain.
type NoteFacts struct {
	// Slots is every slot key the week has, in order.
	Slots []string
	// Kg is the weights each slot's note may name: the prescription, what the
	// history shows, and a rung either side of the prescription.
	Kg map[string][]float64
}

// Note limits. His week 6 averaged 29 words a note, at most 62, and a 36-word
// coachNotes; SKILL.md caps coachNotes at ~40.
const (
	MaxNoteWords  = 70
	MaxCoachWords = 60
)

var kgMention = regexp.MustCompile(`(\d+(?:\.\d+)?)\s?kg\b`)

// Notes checks agent 2's reply. coach is coachNotes; notes is keyed by slot.
func Notes(coach string, notes map[string]string, f NoteFacts) []Finding {
	var out []Finding
	add := adder(&out)

	all := map[float64]bool{}
	for _, ks := range f.Kg {
		for _, k := range ks {
			all[k] = true
		}
	}

	switch n := words(coach); {
	case n == 0:
		add(Error, "notes", "coachNotes", "is empty; write two or three short sentences for the top of the week")
	case n > MaxCoachWords:
		add(Error, "notes", "coachNotes", "is %d words; keep it under %d", n, MaxCoachWords)
	}
	if bad := unknownKg(coach, all); len(bad) > 0 {
		add(Error, "notes", "coachNotes", "names %s, which no slot this week carries", strings.Join(bad, ", "))
	}

	want := map[string]bool{}
	for _, k := range f.Slots {
		want[k] = true
		note, ok := notes[k]
		switch n := words(note); {
		case !ok || n == 0:
			add(Error, "notes", k, "has no note; every slot gets one")
			continue
		case n > MaxNoteWords:
			add(Error, "notes", k, "is %d words; keep it under %d", n, MaxNoteWords)
		}
		allowed := map[float64]bool{}
		for _, v := range f.Kg[k] {
			allowed[v] = true
		}
		if bad := unknownKg(note, allowed); len(bad) > 0 {
			add(Error, "notes", k, "names %s, which is neither the prescribed weight nor one its history shows; "+
				"a note may only name weights from that slot's facts line", strings.Join(bad, ", "))
		}
	}
	var extra []string
	for k := range notes {
		if !want[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		add(Error, "notes", k, "is not a slot of this week")
	}
	sortFindings(out)
	return out
}

func words(s string) int { return len(strings.Fields(s)) }

// unknownKg is every "N kg" in s that is not in allowed.
func unknownKg(s string, allowed map[float64]bool) []string {
	var out []string
	for _, m := range kgMention.FindAllStringSubmatch(s, -1) {
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		ok := false
		for a := range allowed {
			if math.Abs(a-v) < 0.01 {
				ok = true
				break
			}
		}
		if !ok {
			out = append(out, fmt.Sprintf("%skg", m[1]))
		}
	}
	return out
}
