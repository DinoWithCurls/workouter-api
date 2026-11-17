package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

// Under v2 the day has no MOVEMENTS table, so get_history's id is "from the
// day's lists"; v1's tools are what they were, and nothing else differs.
func TestToolDefsUnderV2ChangeOnlyTheHistoryIDDescription(t *testing.T) {
	mv, im := []string{"a", "b"}, []string{"pin_stack"}
	v1, _ := json.Marshal(toolDefs(mv, im, "v1"))
	empty, _ := json.Marshal(toolDefs(mv, im, ""))
	v2, _ := json.Marshal(toolDefs(mv, im, "v2"))
	if string(v1) != string(empty) {
		t.Errorf("an empty prompt is not v1: the tools differ")
	}
	const old, now = `"description":"an id from MOVEMENTS"`, `"description":"a movement id from the day's lists"`
	if !strings.Contains(string(v1), old) || strings.Contains(string(v1), "the day's lists") {
		t.Errorf("v1's tools lost %s:\n%s", old, v1)
	}
	if got := strings.Replace(string(v1), old, now, 1); got != string(v2) {
		t.Errorf("v2's tools differ from v1's by more than get_history's movement_id description:\n%s\n%s", v1, v2)
	}
}

type v2Week struct{ *week }

func (v2Week) System() string { return "RULES\n\nSTATIC" }
func (v2Week) Prompt() string { return "v2" }

// The system message is System(), not Rules(), and the tools follow the
// week's prompt.
func TestOpeningSendsTheSystemMessage(t *testing.T) {
	w := &week{}
	if got := opening(w, "DAY")[0].Content; got != "RULES" {
		t.Errorf("v1 system message %q, want the rules", got)
	}
	if got := opening(v2Week{w}, "DAY"); got[0].Content != "RULES\n\nSTATIC" || got[1].Content != "DAY" {
		t.Errorf("v2 messages %q, want the rules and the static block, then the day", got)
	}
	if promptOf(w) != "v1" || promptOf(v2Week{w}) != "v2" {
		t.Errorf("promptOf: %q and %q, want v1 and v2", promptOf(w), promptOf(v2Week{w}))
	}
}
