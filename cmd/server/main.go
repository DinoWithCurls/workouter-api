// Command server puts the existing prompt assembly behind HTTP so a real
// generation can be triggered from Postman.
//
// This is milestone 1 step 2 and nothing more: one call, no database, no
// context builder. It reads the same four files measure reads, assembles the
// same request measure prints, and sends it. What comes back -- a week, a 413,
// or a 429 -- answers a question that no amount of further design can.
//
//	go run ./cmd/server                    # :8080, reading ../ for data
//	go run ./cmd/server -addr :9090 -root /path/to/workout
//
// Routes:
//
//	GET  /healthz          what it loaded, whether a key is present
//	GET  /v1/prompt        assemble and cost a week, send nothing, no key needed
//	POST /v1/generate      assemble, send to Groq, return the week and the usage
//	POST /v1/probe         measure the real prompt size using rejections, free
//
// Data is re-read on every request on purpose: editing a log and re-running
// should not need a restart.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"workouter-api/internal/config"
	"workouter-api/internal/digest"
	"workouter-api/internal/groq"
	"workouter-api/internal/load"
	"workouter-api/internal/model"
	"workouter-api/internal/prompt"
)

type server struct {
	root    string
	model   string
	key     string
	baseURL string
}

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	root := flag.String("root", "..", "the workout folder holding skill-v2 and 'plans and logs'")
	envPath := flag.String("env", ".env", "file to read GROQ_API_KEY from when it is not already exported")
	defaultModel := flag.String("model", groq.DefaultModel, "model id used when a request does not name one")
	baseURL := flag.String("base-url", groq.DefaultBaseURL, "OpenAI-compatible base URL; point it at a stub to exercise the error paths offline")
	flag.Parse()

	if err := config.LoadEnvFile(*envPath); err != nil {
		log.Fatalf("server: reading %s: %v", *envPath, err)
	}
	key, err := config.APIKey()
	if err != nil {
		// Not fatal. /v1/prompt and /healthz work without a key, and being
		// able to start and inspect is worth more than a hard stop.
		log.Printf("server: %v (only /healthz and /v1/prompt will work)", err)
	}

	s := &server{root: *root, model: *defaultModel, key: key, baseURL: *baseURL}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /v1/prompt", s.handlePrompt)
	mux.HandleFunc("POST /v1/generate", s.handleGenerate)
	mux.HandleFunc("POST /v1/probe", s.handleProbe)

	log.Printf("server: listening on %s", *addr)
	log.Printf("server: data root %s", *root)
	log.Printf("server: default model %s, key %s", *defaultModel, config.Redact(key))
	log.Printf("server: upstream %s", *baseURL)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           logging(mux),
		ReadHeaderTimeout: 10 * time.Second,
		// Longer than the Groq client's own timeout, so a slow generation is
		// reported by the client rather than cut off by the server.
		WriteTimeout: 240 * time.Second,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("server: %v", err)
	}
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.RequestURI(), time.Since(start).Round(time.Millisecond))
	})
}

// ---------- shared assembly ----------

// inputs is everything the four files and the week folder yield, re-read per
// request.
type inputs struct {
	lib    model.Library
	gym    model.GymProfile
	rules  []byte
	person []byte
	ms     []digest.Movement
	week   int
	plans  int
	logs   int
}

func (s *server) assemble(week int) (inputs, error) {
	var in inputs
	p := load.Paths{Root: s.root}

	lib, err := load.Library(p)
	if err != nil {
		return in, err
	}
	gym, err := load.GymProfile(p)
	if err != nil {
		return in, err
	}
	rules, err := load.SkillRules(p)
	if err != nil {
		return in, err
	}
	person, err := load.UserProfile(p)
	if err != nil {
		return in, err
	}
	plans, logs, err := load.Weeks(p)
	if err != nil {
		return in, err
	}

	weeks := load.SortedWeeks(plans)
	if len(weeks) == 0 {
		return in, fmt.Errorf("no plans found under %s", p.Root)
	}
	if week == 0 {
		week = weeks[len(weeks)-1] + 1
	}

	in = inputs{
		lib:    lib,
		gym:    gym,
		rules:  rules,
		person: person,
		ms:     digest.Build(plans, logs, week-1),
		week:   week,
		plans:  len(plans),
		logs:   len(logs),
	}
	return in, nil
}

type blockCost struct {
	Name      string `json:"name"`
	Bytes     int    `json:"bytes"`
	EstTokens int    `json:"estTokens"`
}

func costs(req prompt.Request) []blockCost {
	out := make([]blockCost, 0, len(req.Blocks))
	for _, b := range req.Blocks {
		out = append(out, blockCost{Name: b.Name, Bytes: b.Bytes(), EstTokens: b.Tokens()})
	}
	return out
}

// messages turns the assembled blocks into a chat payload.
//
// split=false sends one user message containing exactly what measure prints,
// so usage.prompt_tokens is directly comparable to the estimate. split=true
// moves rules and person into a system message, which is the more idiomatic
// shape and a separate experiment: it changes the artefact being measured, so
// it is a flag rather than the default.
func messages(req prompt.Request, split bool) []groq.Message {
	if !split {
		return []groq.Message{{Role: "user", Content: req.Text()}}
	}
	var system, user strings.Builder
	for _, b := range req.Blocks {
		target := &user
		if b.Name == "rules" || b.Name == "person" {
			target = &system
		}
		target.WriteString(b.Text)
		target.WriteString("\n\n")
	}
	return []groq.Message{
		{Role: "system", Content: strings.TrimSpace(system.String())},
		{Role: "user", Content: strings.TrimSpace(user.String())},
	}
}

// newDecoder returns a body decoder that treats an empty body as an empty
// object, so every POST here works with no body at all.
func newDecoder(r *http.Request) func(any) error {
	return func(v any) error {
		if err := json.NewDecoder(r.Body).Decode(v); err != nil && err.Error() != "EOF" {
			return fmt.Errorf("body: %w", err)
		}
		return nil
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Printf("server: writing response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{"error": err.Error()})
}

// ---------- GET /healthz ----------

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	p := load.Paths{Root: s.root}
	body := map[string]any{
		"ok":           true,
		"root":         s.root,
		"defaultModel": s.model,
		"key":          config.Redact(s.key),
	}
	if abs, err := os.Getwd(); err == nil {
		body["cwd"] = abs
	}
	plans, logs, err := load.Weeks(p)
	if err != nil {
		body["ok"] = false
		body["error"] = err.Error()
		writeJSON(w, http.StatusInternalServerError, body)
		return
	}
	weeks := load.SortedWeeks(plans)
	body["plansOnDisk"] = len(plans)
	body["logsOnDisk"] = len(logs)
	body["weeks"] = weeks
	if len(weeks) > 0 {
		body["nextWeek"] = weeks[len(weeks)-1] + 1
	}
	writeJSON(w, http.StatusOK, body)
}

// ---------- GET /v1/prompt ----------

// handlePrompt is measure over HTTP. It needs no key and sends nothing, so it
// is the safe way to confirm the data root is right before spending a call.
func (s *server) handlePrompt(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	week, err := intParam(q.Get("week"), 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("week: %w", err))
		return
	}
	raw := boolParam(q.Get("raw"))
	split := boolParam(q.Get("split"))

	in, err := s.assemble(week)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	req := prompt.Build(in.rules, in.person, in.lib, in.gym, in.ms, in.week, !raw)

	body := map[string]any{
		"week":         in.week,
		"mode":         modeName(raw),
		"split":        split,
		"plansOnDisk":  in.plans,
		"logsOnDisk":   in.logs,
		"movements":    len(in.ms),
		"libraryCount": len(in.lib.Patterns),
		"blocks":       costs(req),
		"totalBytes":   len(req.Text()),
		"estTokens":    req.Tokens(),
		"note":         "tokens are exact (o200k_base), calibrated to the token against Groq on 2026-09-07; add 71 chat overhead for admission.",
	}
	if boolParam(q.Get("text")) {
		body["messages"] = messages(req, split)
	}
	writeJSON(w, http.StatusOK, body)
}

// ---------- POST /v1/generate ----------

type generateRequest struct {
	// Week to generate. 0 or absent means one past the last plan on disk.
	Week int `json:"week"`
	// Raw sends the full movement library instead of the projection. Roughly
	// doubles the request; here to reproduce the comparison, not to be used.
	Raw bool `json:"raw"`
	// Split puts rules and person in a system message. See messages().
	Split bool `json:"split"`
	// Model overrides the server default.
	Model string `json:"model"`
	// Temperature and MaxTokens are passed through when set.
	Temperature *float64 `json:"temperature"`
	MaxTokens   int      `json:"maxTokens"`
	// ReasoningEffort is "low" | "medium" | "high" for gpt-oss models. Empty
	// leaves the provider default. Reasoning tokens are billed as completion
	// tokens, so this is a rate-limit lever as well as a quality one.
	ReasoningEffort string `json:"reasoningEffort"`
	// Format is "" for plain text or "json_object" to constrain the reply to
	// syntactically valid JSON. Schema-constrained output is unverified on
	// this model and deliberately not wired up yet.
	Format string `json:"format"`
	// DryRun assembles and reports without sending. Same as GET /v1/prompt,
	// kept so one saved Postman request covers both.
	DryRun bool `json:"dryRun"`
	// IncludeReasoning returns the model's reasoning trace when it sends one.
	IncludeReasoning bool `json:"includeReasoning"`
}

func (s *server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	var in generateRequest
	// An empty body is a valid request: generate the next week with defaults.
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&in); err != nil && err.Error() != "EOF" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("body: %w", err))
		return
	}

	data, err := s.assemble(in.Week)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	req := prompt.Build(data.rules, data.person, data.lib, data.gym, data.ms, data.week, !in.Raw)
	msgs := messages(req, in.Split)

	modelID := in.Model
	if modelID == "" {
		modelID = s.model
	}

	body := map[string]any{
		"week":        data.week,
		"model":       modelID,
		"mode":        modeName(in.Raw),
		"split":       in.Split,
		"blocks":      costs(req),
		"estTokens":   req.Tokens(),
		"plansOnDisk": data.plans,
		"logsOnDisk":  data.logs,
	}

	if in.DryRun {
		body["dryRun"] = true
		body["messages"] = msgs
		writeJSON(w, http.StatusOK, body)
		return
	}
	if s.key == "" {
		writeErr(w, http.StatusPreconditionFailed,
			fmt.Errorf("no %s: export it or put it in .env, then restart", config.KeyName))
		return
	}

	chat := groq.Chat{
		Model:           modelID,
		Messages:        msgs,
		Temperature:     in.Temperature,
		MaxTokens:       in.MaxTokens,
		ReasoningEffort: in.ReasoningEffort,
	}
	if in.Format == "json_object" {
		chat.ResponseFormat = groq.JSONObjectFormat()
	}

	client := groq.New(s.key)
	if s.baseURL != "" {
		client.BaseURL = s.baseURL
	}
	start := time.Now()
	out, limits, err := client.Complete(r.Context(), chat)
	body["elapsed"] = time.Since(start).Round(time.Millisecond).String()
	body["rateLimits"] = limits

	if err != nil {
		var apiErr *groq.APIError
		if ok := asAPIError(err, &apiErr); ok {
			// The upstream status is passed straight through. A 413 or a 429
			// here is the answer to the token question, not an incident.
			body["error"] = "groq rejected the request"
			body["upstreamStatus"] = apiErr.Status
			body["upstreamBody"] = apiErr.Body
			writeJSON(w, apiErr.Status, body)
			return
		}
		body["error"] = err.Error()
		writeJSON(w, http.StatusBadGateway, body)
		return
	}

	body["usage"] = out.Usage
	body["finishReason"] = out.FinishReason
	body["responseId"] = out.ID
	body["content"] = out.Content
	if in.IncludeReasoning && out.Reasoning != "" {
		body["reasoning"] = out.Reasoning
	}
	if est := req.Tokens(); est > 0 && out.Usage.PromptTokens > 0 {
		body["estimateRatio"] = fmt.Sprintf("%.3f", float64(out.Usage.PromptTokens)/float64(est))
	}

	// Parsing is reported, never enforced. The validator is its own milestone;
	// this only says whether what came back was a JSON object at all.
	if plan, jsonText, perr := extractPlan(out.Content); perr != nil {
		body["planParsed"] = false
		body["planParseError"] = perr.Error()
	} else {
		body["planParsed"] = true
		body["plan"] = plan
		body["planJSON"] = jsonText
	}

	writeJSON(w, http.StatusOK, body)
}

// ---------- helpers ----------

func asAPIError(err error, target **groq.APIError) bool {
	if e, ok := err.(*groq.APIError); ok {
		*target = e
		return true
	}
	return false
}

func modeName(raw bool) string {
	if raw {
		return "raw"
	}
	return "trimmed"
}

func intParam(s string, fallback int) (int, error) {
	if strings.TrimSpace(s) == "" {
		return fallback, nil
	}
	return strconv.Atoi(s)
}

func boolParam(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "y":
		return true
	}
	return false
}

// extractPlan pulls a JSON object out of a reply that may be prose plus a
// fenced block. SKILL.md asks for a summary followed by a fenced json block,
// so the fence is the expected shape and a bare object is the fallback.
func extractPlan(content string) (model.Plan, string, error) {
	var plan model.Plan

	text := strings.TrimSpace(content)
	if text == "" {
		return plan, "", fmt.Errorf("empty content")
	}

	candidate := text
	if i := strings.Index(text, "```"); i >= 0 {
		rest := text[i+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if j := strings.Index(rest, "```"); j >= 0 {
			candidate = strings.TrimSpace(rest[:j])
		}
	} else if start := strings.IndexByte(text, '{'); start >= 0 {
		if end := strings.LastIndexByte(text, '}'); end > start {
			candidate = text[start : end+1]
		}
	}

	if err := json.Unmarshal([]byte(candidate), &plan); err != nil {
		return plan, candidate, err
	}
	return plan, candidate, nil
}
