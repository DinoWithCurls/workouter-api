package dayctx

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"workouter-api/internal/model"
)

// Person renders the part of the profile a generator can act on; the raw
// profile is several times larger.
//
// # What is sent, and what is dropped, and why
//
// The test is not "is this true about the user". It is "can the agent do
// anything different because of it". Everything here is one of three things:
//
//	SENT      it changes a load, a movement choice or a rep target
//	DROPPED   code owns it, so the model must not be asked to remember it
//	DROPPED   it is addressed to whoever edits the file, not to a generator
//
// The third category is a large share of the block: `openIssuesNote` alone is
// instructions about how to write an openIssues entry, which a reader that
// never writes one does not need.
//
// An unknown top-level key is an ERROR, not a silent drop. Selecting keys means
// a new one no longer reaches the model on its own, so it has to be ruled on
// rather than discovered missing.
//
// # As of the target week
//
// targetWeek dates the holds and open issues the same way Constraints does: a
// hold from the week it was set, an issue from the week after it was reported.
// A hold set in week 7 or an issue reported during week 5 must not be sent for
// a week-5 plan, or the model obeys an instruction that did not exist yet. 0
// means the week is unknown and everything is sent, which fails closed.
func Person(raw []byte, targetWeek int) (string, error) {
	p, err := personSections(raw, targetWeek)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(p.head)
	if p.asked != "" {
		b.WriteString("\nTHE PERSON HAS ASKED FOR — their instruction, not an inference. Follow it.\n")
		b.WriteString(p.asked)
	}
	if p.pain != "" {
		b.WriteString("\nOPEN ISSUES — live pain overrides. Hold, do not increase, prefer a gentler variant.\n")
		b.WriteString(p.pain)
	}
	if p.retired != "" {
		b.WriteString("\nRETIRED (not holding anything; listed so a recurrence is recognisable)\n")
		b.WriteString(p.retired)
	}
	if len(p.neverFirst) > 0 {
		fmt.Fprintf(&b, "\nNever first in a session: %s\n", strings.Join(p.neverFirst, ", "))
	}
	return b.String(), nil
}

// personParts is the person block's sections without their headings, so the
// v1 block (Person) and the v2 static block (StaticBlock) are made of the same
// lines and cannot say different things.
type personParts struct {
	// head is "PERSON" down to the away line.
	head string
	// asked, pain and retired are the lines under each heading, "" when none.
	asked, pain, retired string
	neverFirst           []string
}

func personSections(raw []byte, targetWeek int) (personParts, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return personParts{}, fmt.Errorf("person: %w", err)
	}

	// Adding a key to the profile means adding it here, on one side or the
	// other, with a reason.
	drop := map[string]string{
		"note":            "the file's own docstring, addressed to whoever edits it",
		"openIssuesNote":  "how to WRITE an openIssues entry. The generator never writes one",
		"holdsNote":       "how to WRITE a hold, and who may set `block`. Addressed to the editor",
		"inventoryStatus": "probe policy — code counts probes",
		"ruledOutEquipment": "unreachable by construction: an implement not in the store " +
			"cannot be prescribed, so 'do not suggest' is a rule with nothing to bind to",
		"excludedMovements": "code owns it — excluded movements are filtered out of the " +
			"library block, so the model never sees one to prescribe",
		"secondDayLight": "code owns it — which movements may go a rung lighter on the second " +
			"day of a type. The day's line offers the light load on those and no other, so " +
			"the model is told per line and never given the list to apply",
	}
	known := map[string]bool{
		"body": true, "goals": true, "schedule": true, "availability": true,
		"openIssues": true, "retiredIssues": true, "deferredInPractice": true,
		"holds": true,
	}
	var unknown []string
	for k := range top {
		if !known[k] && drop[k] == "" {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return personParts{}, fmt.Errorf("person: unruled key(s) %s in the profile. "+
			"Every key is either sent or dropped with a reason — see dayctx.Person. "+
			"A key nobody has ruled on must not reach the model by accident",
			strings.Join(unknown, ", "))
	}

	var p struct {
		Body struct {
			HeightCm    int     `json:"heightCm"`
			WeightKg    float64 `json:"weightKg"`
			TrainingAge string  `json:"trainingAge"`
		} `json:"body"`
		Goals    []string `json:"goals"`
		Schedule struct {
			Split         []string `json:"split"`
			DaysPerWeek   int      `json:"daysPerWeek"`
			SessionBudget map[string]struct {
				Sets      int `json:"sets"`
				Minutes   int `json:"minutes"`
				Exercises int `json:"exercises"`
			} `json:"sessionBudget"`
		} `json:"schedule"`
		Availability struct {
			AwayUntil string `json:"awayUntil"`
		} `json:"availability"`
		OpenIssues []struct {
			ID         string   `json:"id"`
			Text       string   `json:"text"`
			Handling   string   `json:"handling"`
			ClearsWhen string   `json:"clearsWhen"`
			Reported   string   `json:"reported"`
			Week       int      `json:"week"`
			FromWeek   int      `json:"fromWeek"`
			ObservedOn []string `json:"observedOn"`
		} `json:"openIssues"`
		RetiredIssues []struct {
			ID      string `json:"id"`
			Text    string `json:"text"`
			Retired string `json:"retired"`
		} `json:"retiredIssues"`
		DeferredInPractice struct {
			PatternIDs []string `json:"patternIds"`
			Handling   string   `json:"handling"`
		} `json:"deferredInPractice"`
		Holds []struct {
			ID    string `json:"id"`
			Said  string `json:"said"`
			Level string `json:"level"`
			Scope string `json:"scope"`
			Text  string `json:"text"`
			Week  int    `json:"week"`
			// Movements is what a hold on some movements names; the submit gate
			// enforces it, so the prompt must say it too.
			Movements []string `json:"movements"`
		} `json:"holds"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return personParts{}, fmt.Errorf("person: %w", err)
	}

	var out personParts
	var b strings.Builder
	b.WriteString("PERSON\n")
	fmt.Fprintf(&b, "%dcm %skg. %s\n", p.Body.HeightCm, trimFloat(p.Body.WeightKg), p.Body.TrainingAge)
	fmt.Fprintf(&b, "Goals: %s\n", strings.Join(p.Goals, "; "))
	fmt.Fprintf(&b, "Split: %s (%d days)\n", strings.Join(p.Schedule.Split, "/"), p.Schedule.DaysPerWeek)
	for _, k := range sortedKeys(p.Schedule.SessionBudget) {
		s := p.Schedule.SessionBudget[k]
		fmt.Fprintf(&b, "  %s: %d exercises, %d sets, %d min\n", k, s.Exercises, s.Sets, s.Minutes)
	}
	if p.Availability.AwayUntil != "" {
		fmt.Fprintf(&b, "Away until %s. A gap in the calendar is not a training signal.\n", p.Availability.AwayUntil)
	}
	out.head = b.String()

	// What the user has ASKED for, above the issues, because it outranks them: an
	// issue is evidence the model weighs, a hold is an instruction it follows.
	// One line each -- the resolved movements go in the day's facts, filtered to
	// the day type, where they cost a fraction of what they cost here.
	holds := p.Holds[:0]
	for _, h := range p.Holds {
		if targetWeek <= 0 || h.Week == targetWeek {
			holds = append(holds, h)
		}
	}
	issues := p.OpenIssues[:0]
	for _, is := range p.OpenIssues {
		if targetWeek <= 0 || issueFrom(is.Week, is.FromWeek) <= targetWeek {
			issues = append(issues, is)
		}
	}
	p.Holds, p.OpenIssues = holds, issues

	b.Reset()
	for _, h := range p.Holds {
		verb := map[string]string{
			"hold":  "keep prescribing these, add no weight",
			"light": "keep prescribing these, one rung lighter",
			"block": "do not prescribe these at all",
		}[h.Level]
		scope := h.Scope
		if len(h.Movements) > 0 {
			scope = "on " + strings.Join(h.Movements, ", ")
		}
		fmt.Fprintf(&b, "- %s (said %s, %s): %s — %s\n",
			h.ID, h.Said, scope, oneLine(h.Text), verb)
	}
	out.asked = b.String()

	// The openIssues entries are the reason this block exists at all. `text`,
	// `handling` and `clearsWhen` are sent whole and are not summarised: they
	// are what holds loads this week, and rule 4 is an override that the model
	// has to be able to read. `illness`, `history`, `observedOnNote` and the
	// rest are the argument for the entry rather than the entry — written for
	// the user.
	b.Reset()
	for _, is := range p.OpenIssues {
		fmt.Fprintf(&b, "- %s (reported %s, week %d", is.ID, is.Reported, is.Week)
		if len(is.ObservedOn) > 0 {
			fmt.Fprintf(&b, ", observed on %s", strings.Join(is.ObservedOn, ", "))
		}
		b.WriteString(")\n")
		fmt.Fprintf(&b, "  what: %s\n", oneLine(is.Text))
		fmt.Fprintf(&b, "  do: %s\n", oneLine(is.Handling))
		fmt.Fprintf(&b, "  clears when: %s\n", oneLine(is.ClearsWhen))
	}
	out.pain = b.String()
	// Retired issues are one line each. They hold nothing, but an entry can
	// clear and come back at a higher load, which is why retired entries are
	// kept rather than deleted.
	b.Reset()
	for _, is := range p.RetiredIssues {
		fmt.Fprintf(&b, "- %s (retired %s): %s\n", is.ID, is.Retired, oneLine(is.Text))
	}
	out.retired = b.String()
	out.neverFirst = p.DeferredInPractice.PatternIDs
	return out, nil
}

// ExcludedMovements is the patternIds that must never be prescribed. It is
// read out of the profile by the builder and applied to the LIBRARY, not sent
// as a rule: an exclusion becomes a filter, and a movement the model cannot see
// is a guarantee where an instruction is a hope.
func ExcludedMovements(raw []byte) (map[string]bool, error) {
	var p struct {
		Excluded []struct {
			PatternID string `json:"patternId"`
		} `json:"excludedMovements"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("person: %w", err)
	}
	out := map[string]bool{}
	for _, e := range p.Excluded {
		out[e.PatternID] = true
	}
	return out, nil
}

// SecondDayLight is the patternIds that may go one rung lighter, at 12-15, on
// the second day of a type. Like ExcludedMovements it is read out of the profile
// by the builder and applied to the day's lines, not sent: the line carries the
// light load on these movements only, and the rule says to take it where a line
// gives it. An id that is not a movement is an error, so a typo cannot leave a
// movement quietly level.
func SecondDayLight(raw []byte, byID map[string]model.Pattern) (map[string]bool, error) {
	var p struct {
		Light struct {
			PatternIDs []string `json:"patternIds"`
		} `json:"secondDayLight"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("person: %w", err)
	}
	out := map[string]bool{}
	var unknown []string
	for _, id := range p.Light.PatternIDs {
		if _, ok := byID[id]; !ok {
			unknown = append(unknown, id)
		}
		out[id] = true
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("person: secondDayLight names %s, not in the library", strings.Join(unknown, ", "))
	}
	return out, nil
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// issueFrom is the first week an issue applies to. One reported in the app says
// so: it is told mid-week, and the days still to be planned must see it. One
// without was written into the profile after its week was planned, so it
// applies from the week after.
func issueFrom(week, fromWeek int) int {
	if fromWeek > 0 {
		return fromWeek
	}
	return week + 1
}
