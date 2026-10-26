package groq

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The wire shape is Groq's OpenAI-compatible one. A field misnamed here fails
// silently: the model simply never sees the tool, or the reply's call is lost.
func TestToolsGoOutAndToolCallsComeBack(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &sent)
		w.Write([]byte(`{"choices":[{"finish_reason":"tool_calls","message":{"content":"","reasoning":"r",
			"tool_calls":[{"id":"call_1","type":"function","function":{"name":"submit_day","arguments":"{\"exercises\":[]}"}}]}}],
			"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`))
	}))
	defer srv.Close()
	c := &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}

	call := ToolCall{ID: "call_0", Type: "function"}
	call.Function.Name, call.Function.Arguments = "get_history", `{"movement_id":"x"}`
	comp, _, err := c.Complete(context.Background(), Chat{
		Messages: []Message{
			{Role: "user", Content: "u"},
			{Role: "assistant", ToolCalls: []ToolCall{call}},
			{Role: "tool", ToolCallID: "call_0", Content: "result"},
		},
		Tools:      []Tool{{Type: "function", Function: ToolFunction{Name: "submit_day", Parameters: json.RawMessage(`{"type":"object"}`)}}},
		ToolChoice: "required",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(comp.ToolCalls) != 1 || comp.ToolCalls[0].ID != "call_1" || comp.ToolCalls[0].Function.Name != "submit_day" ||
		comp.ToolCalls[0].Function.Arguments != `{"exercises":[]}` || comp.FinishReason != "tool_calls" {
		t.Errorf("reply's tool call lost: got %+v, want one call_1 submit_day with arguments {\"exercises\":[]} and finish_reason tool_calls", comp)
	}
	if sent["tool_choice"] != "required" {
		t.Errorf("tool_choice = %v, want required", sent["tool_choice"])
	}
	tools, _ := sent["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["function"].(map[string]any)["name"] != "submit_day" {
		t.Errorf("tools sent as %v, want one tool named submit_day", sent["tools"])
	}
	msgs := sent["messages"].([]any)
	if _, ok := msgs[0].(map[string]any)["tool_calls"]; ok {
		t.Error("a plain message carries tool_calls; want it omitted")
	}
	if _, ok := msgs[0].(map[string]any)["tool_call_id"]; ok {
		t.Error("a plain message carries tool_call_id; want it omitted")
	}
	asst := msgs[1].(map[string]any)
	tc := asst["tool_calls"].([]any)[0].(map[string]any)
	if tc["id"] != "call_0" || tc["function"].(map[string]any)["arguments"] != `{"movement_id":"x"}` {
		t.Errorf("assistant tool call sent as %v, want id call_0 and arguments {\"movement_id\":\"x\"}", tc)
	}
	if msgs[2].(map[string]any)["tool_call_id"] != "call_0" || msgs[2].(map[string]any)["role"] != "tool" {
		t.Errorf("tool result sent as %v, want role tool and tool_call_id call_0", msgs[2])
	}
}

func TestNoToolsMeansNoToolFields(t *testing.T) {
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		raw = string(b)
		w.Write([]byte(okReply))
	}))
	defer srv.Close()
	c := &Client{Key: "k", BaseURL: srv.URL, HTTP: srv.Client()}
	if _, _, err := c.Complete(context.Background(), Chat{Messages: []Message{{Role: "user", Content: "u"}}}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{`"tools"`, `"tool_choice"`, `"tool_calls"`} {
		if strings.Contains(raw, f) {
			t.Errorf("%s sent on a request without tools: want none in:\n%s", f, raw)
		}
	}
}
