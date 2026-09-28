package prompt

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Person is the selection §5 budgets 400 tokens for and nothing had ever
// built. The raw profile is 1,892 tokens; this is the part a generator can
// act on.
//
// The ledger has carried "350 distilled (from 2,389)" since it was written,
// which read as a measurement and was a plan. Until 2026-09-07 the builder
// sent the file whole.
//
// # What is sent, and what is dropped, and why
//
// The test is not "is this true about him". It is "can agent 1 do anything
// different because of it". Everything here is one of three things:
//
//	SENT      it changes a load, a movement choice or a rep target
//	DROPPED   code owns it (§6), so the model must not be asked to remember it
//	DROPPED   it is addressed to whoever edits the file, not to a generator
//
// The third category is the surprise and it is a third of the block:
// `openIssuesNote` alone is ~230 tokens of instructions about how to write an
// openIssues entry, sent every week to a reader that will never write one.
//
// An unknown top-level key is an ERROR, not a silent drop. This is the one
// place where "pass it through raw" was protecting us — a field the app starts
// sending would have arrived at the model on its own. Selecting means that
// stops being true, so a new key has to be ruled on rather than discovered
// missing at Phase 5.
//
// # As of the target week
//
// targetWeek dates the holds and open issues the same way Constraints does: a
// hold from the week it was set, an issue from the week after it was reported.
// On 2026-09-28 the first week-5 backtest sent the hold he set in week 7 --
// "no increases" -- and the knee issue reported during week 5, and the model
// obeyed both: it held nearly every load he had raised. 0 means the week is
// unknown and everything is sent, which fails closed.
func Person(raw []byte, targetWeek int) (string, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return "", fmt.Errorf("person: %w", err)
	}

	// Ruled on 2026-09-07. Adding a key to the profile means adding it here,
	// on one side or the other, with a reason.
	drop := map[string]string{
		"note":            "the file's own docstring, addressed to whoever edits it",
		"openIssuesNote":  "how to WRITE an openIssues entry. The generator never writes one",
		"holdsNote":       "how to WRITE a hold, and who may set `block`. Addressed to the editor",
		"inventoryStatus": "probe policy — code counts probes (§6)",
		"ruledOutEquipment": "unreachable by construction: an implement not in the store " +
			"cannot be prescribed, so 'do not suggest' is a rule with nothing to bind to",
		"excludedMovements": "code owns it (§6) — excluded movements are filtered out of the " +
			"library block, so the model never sees one to prescribe",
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
		return "", fmt.Errorf("person: unruled key(s) %s in the profile. "+
			"Every key is either sent or dropped with a reason — see prompt.Person. "+
			"A key nobody has ruled on must not reach the model by accident",
			strings.Join(unknown, ", "))
	}

	var p struct {
		Body struct {
			HeightCm    int    `json:"heightCm"`
			WeightKg    int    `json:"weightKg"`
			TrainingAge string `json:"trainingAge"`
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
		} `json:"holds"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("person: %w", err)
	}

	var b strings.Builder
	b.WriteString("PERSON\n")
	fmt.Fprintf(&b, "%dcm %dkg. %s\n", p.Body.HeightCm, p.Body.WeightKg, p.Body.TrainingAge)
	fmt.Fprintf(&b, "Goals: %s\n", strings.Join(p.Goals, "; "))
	fmt.Fprintf(&b, "Split: %s (%d days)\n", strings.Join(p.Schedule.Split, "/"), p.Schedule.DaysPerWeek)
	for _, k := range sortedKeys(p.Schedule.SessionBudget) {
		s := p.Schedule.SessionBudget[k]
		fmt.Fprintf(&b, "  %s: %d exercises, %d sets, %d min\n", k, s.Exercises, s.Sets, s.Minutes)
	}
	if p.Availability.AwayUntil != "" {
		fmt.Fprintf(&b, "Away until %s. A gap in the calendar is not a training signal.\n", p.Availability.AwayUntil)
	}

	// What he has ASKED for, above the issues, because it outranks them: an
	// issue is evidence the model weighs, a hold is an instruction it follows.
	// One line each -- the resolved movements go in the task block, filtered to
	// the day type, where they cost a fraction of what they cost here.
	holds := p.Holds[:0]
	for _, h := range p.Holds {
		if targetWeek <= 0 || h.Week <= targetWeek {
			holds = append(holds, h)
		}
	}
	issues := p.OpenIssues[:0]
	for _, is := range p.OpenIssues {
		if targetWeek <= 0 || is.Week+1 <= targetWeek {
			issues = append(issues, is)
		}
	}
	p.Holds, p.OpenIssues = holds, issues

	if len(p.Holds) > 0 {
		b.WriteString("\nTHE PERSON HAS ASKED FOR — their instruction, not an inference. Follow it.\n")
		for _, h := range p.Holds {
			verb := map[string]string{
				"hold":  "keep prescribing these, add no weight",
				"light": "keep prescribing these, one rung lighter",
				"block": "do not prescribe these at all",
			}[h.Level]
			fmt.Fprintf(&b, "- %s (said %s, %s): %s — %s\n",
				h.ID, h.Said, h.Scope, oneLine(h.Text), verb)
		}
	}

	// The openIssues entries are the reason this block exists at all. `text`,
	// `handling` and `clearsWhen` are sent whole and are not summarised: they
	// are what holds his loads this week, and rule 4 is an override that the
	// model has to be able to read. `illness`, `history`, `observedOnNote` and
	// the rest are the argument for the entry rather than the entry — written
	// for him, and ~180 tokens of it.
	if len(p.OpenIssues) > 0 {
		b.WriteString("\nOPEN ISSUES — live pain overrides. Hold, do not increase, prefer a gentler variant.\n")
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
	}
	// Retired issues are one line each. They hold nothing, but the
	// front-shoulder entry cleared and came back at a higher load, which is
	// the whole reason retired entries are kept rather than deleted.
	if len(p.RetiredIssues) > 0 {
		b.WriteString("\nRETIRED (not holding anything; listed so a recurrence is recognisable)\n")
		for _, is := range p.RetiredIssues {
			fmt.Fprintf(&b, "- %s (retired %s): %s\n", is.ID, is.Retired, oneLine(is.Text))
		}
	}
	if len(p.DeferredInPractice.PatternIDs) > 0 {
		fmt.Fprintf(&b, "\nNever first in a session: %s\n", strings.Join(p.DeferredInPractice.PatternIDs, ", "))
	}
	return b.String(), nil
}

// ExcludedMovements is the patternIds that must never be prescribed. It is
// read out of the profile by the builder and applied to the LIBRARY, not sent
// as a rule: §6's "these four are not to be prescribed" becomes a filter, and
// a movement the model cannot see is a guarantee where an instruction was a
// hope.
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
