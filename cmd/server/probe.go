// Probe measures the real prompt size without needing a request that fits.
//
// The 8,000 TPM free tier rejects a full week before running it, so
// usage.prompt_tokens -- the only authoritative count -- is unreachable by the
// obvious route. But the rejection itself carries a number:
//
//	Limit 8000, Requested 9592
//
// What "Requested" counts is the question. If it is the prompt alone it does
// not move when max_completion_tokens changes; if it reserves the completion
// it moves by exactly the delta. Two rejections settle it, and rejections are
// free -- a 413 leaves x-ratelimit-remaining-tokens untouched.
//
// This exists because the measurement gets repeated after every block that
// gets cut, and doing it by hand is how a sweep turns into an anecdote.
package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"workouter-api/internal/config"
	"workouter-api/internal/groq"
	"workouter-api/internal/prompt"
)

var (
	reRequested = regexp.MustCompile(`Requested (\d+)`)
	reLimit     = regexp.MustCompile(`Limit (\d+)`)
)

type probeRequest struct {
	Week  int    `json:"week"`
	Raw   bool   `json:"raw"`
	Split bool   `json:"split"`
	Model string `json:"model"`
	// MaxTokens is the sweep. Two distinct values are enough; the default pair
	// is far enough apart that a reservation cannot hide in rounding.
	MaxTokens []int `json:"maxTokens"`
	// DelayMs spaces the attempts. Zero is correct while every attempt is
	// rejected; raise it if a probe ever starts succeeding.
	DelayMs int `json:"delayMs"`
}

type probeAttempt struct {
	MaxTokens    int    `json:"maxTokens"`
	Status       int    `json:"status"`
	Requested    int    `json:"requested,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	PromptTokens int    `json:"promptTokens,omitempty"`
	Error        string `json:"error,omitempty"`
}

func (s *server) handleProbe(w http.ResponseWriter, r *http.Request) {
	var in probeRequest
	dec := newDecoder(r)
	if err := dec(&in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(in.MaxTokens) == 0 {
		in.MaxTokens = []int{500, 3000}
	}
	if s.key == "" {
		writeErr(w, http.StatusPreconditionFailed,
			fmt.Errorf("no %s: export it or put it in .env, then restart", config.KeyName))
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

	client := groq.New(s.key)
	if s.baseURL != "" {
		client.BaseURL = s.baseURL
	}

	attempts := make([]probeAttempt, 0, len(in.MaxTokens))
	for i, m := range in.MaxTokens {
		if i > 0 && in.DelayMs > 0 {
			time.Sleep(time.Duration(in.DelayMs) * time.Millisecond)
		}
		a := probeAttempt{MaxTokens: m}
		out, _, err := client.Complete(r.Context(), groq.Chat{
			Model: modelID, Messages: msgs, MaxTokens: m,
		})
		switch {
		case err == nil:
			// It fit. Then the estimate was wrong in the useful direction and
			// the authoritative number is right here.
			a.Status = http.StatusOK
			a.PromptTokens = out.Usage.PromptTokens
		default:
			var apiErr *groq.APIError
			if asAPIError(err, &apiErr) {
				a.Status = apiErr.Status
				a.Requested = firstInt(reRequested, apiErr.Body)
				a.Limit = firstInt(reLimit, apiErr.Body)
				if a.Requested == 0 {
					a.Error = apiErr.Body
				}
			} else {
				a.Error = err.Error()
			}
		}
		attempts = append(attempts, a)
	}

	body := map[string]any{
		"week":      data.week,
		"model":     modelID,
		"mode":      modeName(in.Raw),
		"split":     in.Split,
		"estTokens": req.EstTokens(),
		"attempts":  attempts,
	}
	body["verdict"], body["promptTokens"], body["limit"] = verdict(attempts)

	if pt, ok := body["promptTokens"].(int); ok && pt > 0 {
		body["estimateRatio"] = fmt.Sprintf("%.3f", float64(pt)/float64(req.EstTokens()))
		if lim, ok := body["limit"].(int); ok && lim > 0 {
			body["completionHeadroom"] = lim - pt
			body["note"] = "completionHeadroom is what the reply may cost. TPM counts prompt and completion together, so a negative or small number is the real constraint, not the prompt on its own."
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// verdict reads the sweep. Returns the plain-language finding, the prompt size
// it implies, and the limit the tier reported.
func verdict(as []probeAttempt) (string, int, int) {
	limit := 0
	for _, a := range as {
		if a.Limit > limit {
			limit = a.Limit
		}
	}

	// A success outranks every inference.
	for _, a := range as {
		if a.PromptTokens > 0 {
			return "the request fit; promptTokens is Groq's own count", a.PromptTokens, limit
		}
	}

	var sized []probeAttempt
	for _, a := range as {
		if a.Requested > 0 {
			sized = append(sized, a)
		}
	}
	if len(sized) == 0 {
		return "no attempt returned a token count; read attempts[].error", 0, limit
	}
	if len(sized) == 1 {
		return "only one attempt returned a count, so what it includes is still unknown; sweep at least two maxTokens values", 0, limit
	}

	first, last := sized[0], sized[len(sized)-1]
	deltaReq := last.Requested - first.Requested
	deltaMax := last.MaxTokens - first.MaxTokens

	switch {
	case deltaReq == 0:
		return "Requested does not move with max_completion_tokens, so it is the prompt alone. The completion is charged on top of this, against the same per-minute budget.",
			first.Requested, limit
	case deltaMax != 0 && deltaReq == deltaMax:
		return "Requested moves exactly with max_completion_tokens, so it reserves the completion. The prompt is Requested minus maxTokens, and maxTokens is a lever we control.",
			first.Requested - first.MaxTokens, limit
	default:
		return fmt.Sprintf("inconclusive: Requested moved %d while maxTokens moved %d; read attempts", deltaReq, deltaMax),
			0, limit
	}
}

func firstInt(re *regexp.Regexp, s string) int {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return n
}
