package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

// get_history's id is a movement from the day's lists.
func TestGetHistoryTakesAnIDFromTheDaysLists(t *testing.T) {
	raw, _ := json.Marshal(toolDefs([]string{"a", "b"}, []string{"pin_stack"}))
	if !strings.Contains(string(raw), `"description":"a movement id from the day's lists"`) || strings.Contains(string(raw), "MOVEMENTS") {
		t.Errorf("get_history's movement_id is not described as from the day's lists:\n%s", raw)
	}
}

type staticWeek struct{ *week }

func (staticWeek) System() string { return "RULES\n\nSTATIC" }

// The system message is System(), not Rules().
func TestOpeningSendsTheSystemMessage(t *testing.T) {
	if got := opening(staticWeek{&week{}}, "DAY"); got[0].Content != "RULES\n\nSTATIC" || got[1].Content != "DAY" {
		t.Errorf("messages %q, want the rules and the week context, then the day", got)
	}
}
