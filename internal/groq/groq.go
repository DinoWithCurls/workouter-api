// Package groq is a minimal client for Groq's OpenAI-compatible chat API.
//
// No SDK. The whole surface this project needs is one POST to
// /chat/completions, and an SDK would be the first dependency in a module
// that currently has none.
//
// Two decisions worth knowing:
//
// The error body is returned verbatim. A 413 or a 429 from this endpoint is
// not a failure to be wrapped and hidden -- it carries the real token count
// and the real limit, which is the number milestone 1 is waiting on. Every
// estimate in docs/prompt-composition.md is bytes/4 until one of these
// replies lands.
//
// Usage is always returned, including on the paths that do not care about it,
// for the same reason.
package groq

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultBaseURL = "https://api.groq.com/openai/v1"
	DefaultModel   = "openai/gpt-oss-120b"
)

// Client talks to one Groq-compatible endpoint.
type Client struct {
	Key     string
	BaseURL string
	HTTP    *http.Client
}

func New(key string) *Client {
	return &Client{
		Key:     key,
		BaseURL: DefaultBaseURL,
		// Generous: a 120B model assembling a six-day week is not fast, and a
		// timeout that fires mid-generation looks exactly like a bad model.
		HTTP: &http.Client{Timeout: 180 * time.Second},
	}
}

// Message is one turn. Content is the whole payload; nothing here streams.
//
// An assistant turn that calls a tool carries ToolCalls and may have empty
// Content; the reply to it is a "tool" turn naming the call it answers.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Tool is one function the model may call. Parameters is a JSON schema.
// Groq documents no constrained decoding for tool arguments on gpt-oss, so an
// enum here steers the model and the check behind the tool is still the gate.
type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

// ToolCall is the model asking for one function. Arguments is a JSON string,
// as the model wrote it, and may not parse.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Chat is a request. Anything left at its zero value is omitted, so the
// provider default applies rather than a default invented here.
type Chat struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature *float64  `json:"temperature,omitempty"`
	// Seed asks for the same sample twice. Groq calls it best effort.
	Seed            *int            `json:"seed,omitempty"`
	MaxTokens       int             `json:"max_completion_tokens,omitempty"`
	ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	ResponseFormat  json.RawMessage `json:"response_format,omitempty"`
	Stop            []string        `json:"stop,omitempty"`
	Tools           []Tool          `json:"tools,omitempty"`
	// ToolChoice is "auto", "none" or "required"; empty leaves the default.
	ToolChoice string `json:"tool_choice,omitempty"`
}

// Usage is the point of the exercise. PromptTokens is the number that retires
// every bytes/4 estimate in the design docs.
type Usage struct {
	PromptTokens int `json:"prompt_tokens"`
	// PromptTokensDetails carries cached_tokens when the provider reports it.
	// Phase 0.2 exists to find out whether it is ever non-zero on the second
	// call of a run -- prefix caching buys cost, and this is the only evidence
	// it is happening at all. A nil pointer means the field was absent, which
	// is a different finding from a present zero.
	PromptTokensDetails *TokenDetails `json:"prompt_tokens_details,omitempty"`
	CompletionTokens    int           `json:"completion_tokens"`
	TotalTokens         int           `json:"total_tokens"`
	QueueTime           float64       `json:"queue_time,omitempty"`
	PromptTime          float64       `json:"prompt_time,omitempty"`
	CompletionTime      float64       `json:"completion_time,omitempty"`
	TotalTime           float64       `json:"total_time,omitempty"`
}

// TokenDetails is the prompt_tokens_details sub-object. Only cached_tokens
// matters here; anything else the provider adds is ignored on purpose.
type TokenDetails struct {
	CachedTokens int `json:"cached_tokens"`
}

// Completion is the flattened reply: one choice, because n is never set.
type Completion struct {
	ID           string     `json:"id"`
	Model        string     `json:"model"`
	Content      string     `json:"content"`
	Reasoning    string     `json:"reasoning,omitempty"`
	ToolCalls    []ToolCall `json:"toolCalls,omitempty"`
	FinishReason string     `json:"finishReason"`
	Usage        Usage      `json:"usage"`
}

// APIError is a non-2xx reply, carrying the upstream body untouched.
type APIError struct {
	Status int
	Body   string
	Limits RateLimits
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 600 {
		body = body[:600] + "..."
	}
	return fmt.Sprintf("groq: %d: %s", e.Status, body)
}

// RateLimits mirrors the x-ratelimit-* headers. Groq reports them on success
// as well as on a 429, so a single successful call tells us how much headroom
// the free tier actually leaves.
type RateLimits struct {
	LimitRequests     string `json:"limitRequests,omitempty"`
	RemainingRequests string `json:"remainingRequests,omitempty"`
	ResetRequests     string `json:"resetRequests,omitempty"`
	LimitTokens       string `json:"limitTokens,omitempty"`
	RemainingTokens   string `json:"remainingTokens,omitempty"`
	ResetTokens       string `json:"resetTokens,omitempty"`
	RetryAfter        string `json:"retryAfter,omitempty"`
}

func limitsFrom(h http.Header) RateLimits {
	return RateLimits{
		LimitRequests:     h.Get("x-ratelimit-limit-requests"),
		RemainingRequests: h.Get("x-ratelimit-remaining-requests"),
		ResetRequests:     h.Get("x-ratelimit-reset-requests"),
		LimitTokens:       h.Get("x-ratelimit-limit-tokens"),
		RemainingTokens:   h.Get("x-ratelimit-remaining-tokens"),
		ResetTokens:       h.Get("x-ratelimit-reset-tokens"),
		RetryAfter:        h.Get("retry-after"),
	}
}

type chatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string     `json:"content"`
			Reasoning string     `json:"reasoning"`
			ToolCalls []ToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage Usage `json:"usage"`
}

// Complete sends one request and waits. Returns *APIError for any non-2xx so
// the caller can pass the status and body through rather than flattening them
// into a string.
func (c *Client) Complete(ctx context.Context, chat Chat) (Completion, RateLimits, error) {
	var zero Completion

	if c.Key == "" {
		return zero, RateLimits{}, fmt.Errorf("groq: no API key")
	}
	if chat.Model == "" {
		chat.Model = DefaultModel
	}

	body, err := json.Marshal(chat)
	if err != nil {
		return zero, RateLimits{}, err
	}

	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return zero, RateLimits{}, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return zero, RateLimits{}, fmt.Errorf("groq: %w", err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return zero, RateLimits{}, fmt.Errorf("groq: reading response: %w", err)
	}
	limits := limitsFrom(res.Header)

	if res.StatusCode < 200 || res.StatusCode > 299 {
		return zero, limits, &APIError{Status: res.StatusCode, Body: string(raw), Limits: limits}
	}

	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return zero, limits, fmt.Errorf("groq: decoding 200 reply: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return zero, limits, fmt.Errorf("groq: 200 with no choices: %s", truncate(string(raw), 400))
	}

	return Completion{
		ID:           parsed.ID,
		Model:        parsed.Model,
		Content:      parsed.Choices[0].Message.Content,
		Reasoning:    parsed.Choices[0].Message.Reasoning,
		ToolCalls:    parsed.Choices[0].Message.ToolCalls,
		FinishReason: parsed.Choices[0].FinishReason,
		Usage:        parsed.Usage,
	}, limits, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// JSONObjectFormat asks for syntactically valid JSON without naming a schema.
// Widely supported; the weaker of the two guarantees.
func JSONObjectFormat() json.RawMessage {
	return json.RawMessage(`{"type":"json_object"}`)
}

// JSONSchemaFormat asks for a schema-constrained reply. Whether gpt-oss-120b
// on Groq honours this is listed as unverified in the architecture review; a
// 400 here is a real answer, not a bug.
func JSONSchemaFormat(name string, schema json.RawMessage) json.RawMessage {
	wrapper := struct {
		Type       string `json:"type"`
		JSONSchema struct {
			Name   string          `json:"name"`
			Strict bool            `json:"strict"`
			Schema json.RawMessage `json:"schema"`
		} `json:"json_schema"`
	}{Type: "json_schema"}
	wrapper.JSONSchema.Name = name
	wrapper.JSONSchema.Strict = true
	wrapper.JSONSchema.Schema = schema
	out, err := json.Marshal(wrapper)
	if err != nil {
		return nil
	}
	return out
}
