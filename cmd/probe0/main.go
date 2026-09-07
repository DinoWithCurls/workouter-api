// Command probe0 runs the three Phase 0 measurements from
// docs/generation-design.md §13. All three gate the rest of the design and
// none of them need a database.
//
//  1. What does reasoning actually cost?      -> sets the reserve in §5
//  2. Are prompt tokens ever reported cached? -> confirms or kills §1.2
//  3. Does strict json_schema behave?         -> confirms §6's constrained decoding
//
// Why this is a separate command and not a route: it spends real calls against
// a 1,000-requests-a-day budget, and a route is something you click twice by
// accident. Every run writes a timestamped JSON file under runs/ because "what
// did reasoning cost before we changed the effort" has to stay answerable.
//
// Rate limits are the reason for the sleeps. TPM is 8,000 and admission counts
// prompt + max_completion_tokens BEFORE the model runs, so two 4,000-token
// reservations inside one minute is a 429 even though the model wrote almost
// nothing. -sleep is the gap between calls; do not set it to zero unless you
// want to measure the rate limiter instead of the model.
//
// Usage:
//
//	go run ./cmd/probe0                 # all three, ~4 minutes with default sleeps
//	go run ./cmd/probe0 -only reasoning
//	go run ./cmd/probe0 -only cache -root ..
//	go run ./cmd/probe0 -dry-run        # print what would be sent, send nothing
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"workouter-api/internal/config"
	"workouter-api/internal/groq"
	"workouter-api/internal/load"
)

func main() {
	var (
		root    = flag.String("root", "..", "the workout folder: the parent of this repo")
		model   = flag.String("model", groq.DefaultModel, "model id")
		only    = flag.String("only", "", "run one probe: reasoning | cache | schema")
		sleep   = flag.Duration("sleep", 65*time.Second, "gap between calls; TPM is per minute")
		maxTok  = flag.Int("max-tokens", 3000, "max_completion_tokens for the reasoning probe")
		outDir  = flag.String("out", "runs", "directory for the result file")
		label   = flag.String("label", "phase0", "appended to the filename; say what changed")
		dryRun  = flag.Bool("dry-run", false, "assemble and print, send nothing")
		baseURL = flag.String("base-url", "", "override the API base URL (for a stub)")
		efforts = flag.String("efforts", "low,medium", "reasoning_effort values to measure, in order")
	)
	flag.Parse()

	if err := run(*root, *model, *only, *efforts, *sleep, *maxTok, *outDir, *label, *dryRun, *baseURL); err != nil {
		fmt.Fprintln(os.Stderr, "probe0:", err)
		os.Exit(1)
	}
}

// Result is the whole run, written to disk and printed as a summary. Errors are
// values here, not exits: a 413 on probe 3 is a finding, and losing probes 1
// and 2 to it would be silly.
type Result struct {
	StartedAt string          `json:"startedAt"`
	Model     string          `json:"model"`
	Reasoning []ReasoningCall `json:"reasoning,omitempty"`
	Cache     *CacheProbe     `json:"cache,omitempty"`
	Schema    *SchemaProbe    `json:"schema,omitempty"`
	Findings  []string        `json:"findings"`
}

type ReasoningCall struct {
	Effort           string `json:"effort"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	VisibleChars     int    `json:"visibleChars"`
	ReasoningChars   int    `json:"reasoningChars"`
	// ReasoningTokens is the number the whole budget hangs on: completion
	// tokens minus what a tokenizer would charge for the visible answer. It is
	// an estimate of a real quantity the API does not break out, and it is
	// deliberately conservative -- visible text is charged at bytes/4, which
	// runs ~18% low, so this figure errs high. Erring high on a reserve is the
	// safe direction.
	ReasoningTokensEst int    `json:"reasoningTokensEst"`
	FinishReason       string `json:"finishReason"`
	// Ran is set only after a call returned. Without it, "absent" and "a
	// measurement of zero" are the same value, and a zero reads as a pass.
	Ran   bool   `json:"ran"`
	Error string `json:"error,omitempty"`
}

type CacheProbe struct {
	PrefixSource  string `json:"prefixSource"`
	PrefixBytes   int    `json:"prefixBytes"`
	Call1Prompt   int    `json:"call1PromptTokens"`
	Call1Cached   int    `json:"call1CachedTokens"`
	Call2Prompt   int    `json:"call2PromptTokens"`
	Call2Cached   int    `json:"call2CachedTokens"`
	FieldReported bool   `json:"fieldReported"`
	Ran           bool   `json:"ran"`
	Error         string `json:"error,omitempty"`
}

type SchemaProbe struct {
	Sent         json.RawMessage `json:"sent"`
	Content      string          `json:"content"`
	Parsed       bool            `json:"parsed"`
	Conforms     bool            `json:"conforms"`
	Violations   []string        `json:"violations,omitempty"`
	PromptTokens int             `json:"promptTokens"`
	Ran          bool            `json:"ran"`
	Error        string          `json:"error,omitempty"`
}

func run(root, model, only, efforts string, sleep time.Duration, maxTok int, outDir, label string, dryRun bool, baseURL string) error {
	want := func(name string) bool { return only == "" || only == name }
	if only != "" && only != "reasoning" && only != "cache" && only != "schema" {
		return fmt.Errorf("-only must be reasoning, cache or schema, not %q", only)
	}

	_ = config.LoadEnvFile(".env")
	key, err := config.APIKey()
	if err != nil && !dryRun {
		return err
	}
	client := groq.New(key)
	if baseURL != "" {
		client.BaseURL = baseURL
	}

	res := Result{StartedAt: time.Now().Format(time.RFC3339), Model: model}
	ctx := context.Background()
	first := true
	pace := func() {
		if first {
			first = false
			return
		}
		if !dryRun && sleep > 0 {
			fmt.Printf("   ... sleeping %s (TPM is per minute)\n", sleep)
			time.Sleep(sleep)
		}
	}

	// ---- Probe 1: what does reasoning cost? --------------------------------
	//
	// The prompt is deliberately trivial and the answer is deliberately short,
	// so almost every completion token spent is a thinking token. The question
	// is not "how long is the answer" -- it is "how much does this model think
	// before it says anything", because that number is reserved at admission
	// and is currently the largest unpriced term in the design.
	if want("reasoning") {
		const task = "A machine's weight stack has rungs at 5, 10, 15, 20, 25 and 30 kg. " +
			"He logged 3 sets of 12 at 20 kg and rated it easy, for the second week running. " +
			"What load should he be given next, and why? Answer in at most two sentences."
		for _, effort := range splitCSV(efforts) {
			pace()
			call := ReasoningCall{Effort: effort}
			fmt.Printf("probe 1/3  reasoning_effort=%s  max_completion_tokens=%d\n", effort, maxTok)
			if dryRun {
				fmt.Printf("   would send %d bytes\n", len(task))
				res.Reasoning = append(res.Reasoning, call)
				continue
			}
			comp, _, err := client.Complete(ctx, groq.Chat{
				Model:           model,
				Messages:        []groq.Message{{Role: "user", Content: task}},
				MaxTokens:       maxTok,
				ReasoningEffort: effort,
			})
			if err != nil {
				call.Error = err.Error()
				fmt.Println("   error:", err)
				res.Reasoning = append(res.Reasoning, call)
				continue
			}
			call.PromptTokens = comp.Usage.PromptTokens
			call.CompletionTokens = comp.Usage.CompletionTokens
			call.VisibleChars = len(comp.Content)
			call.ReasoningChars = len(comp.Reasoning)
			call.FinishReason = comp.FinishReason
			call.Ran = true
			call.ReasoningTokensEst = comp.Usage.CompletionTokens - (len(comp.Content) / 4)
			if call.ReasoningTokensEst < 0 {
				call.ReasoningTokensEst = 0
			}
			fmt.Printf("   prompt %d · completion %d · visible %d chars · reasoning est %d tok · finish %s\n",
				call.PromptTokens, call.CompletionTokens, call.VisibleChars, call.ReasoningTokensEst, call.FinishReason)
			if comp.FinishReason == "length" {
				fmt.Println("   NOTE: hit max_completion_tokens. The real cost is higher than this. Raise -max-tokens and rerun.")
			}
			res.Reasoning = append(res.Reasoning, call)
		}
	}

	// ---- Probe 2: is anything ever reported cached? ------------------------
	//
	// §1.2 says a cache hit does not lower the admission number, and that is
	// settled by the 08-31 rejection. This probe asks the weaker, still-open
	// question: does the provider report cached tokens at all, on the second
	// call of a run, with a byte-identical prefix. If the field never appears,
	// the block-ordering discipline is buying nothing measurable and should be
	// justified on other grounds or dropped.
	if want("cache") {
		probe := &CacheProbe{}
		rules, err := load.SkillRules(load.Paths{Root: root})
		if err != nil {
			probe.Error = fmt.Sprintf("reading rules for the prefix: %v", err)
			probe.PrefixSource = "unavailable"
		} else {
			prefix := string(rules)
			probe.PrefixSource = "skill-v2/SKILL.md"
			probe.PrefixBytes = len(prefix)
			// Groq caches a prefix only above a minimum length. SKILL.md is
			// ~2,900 tokens, comfortably past it, and is what a real request
			// would actually carry -- a synthetic filler string would measure
			// the cache rather than this project's use of it.
			ask := func(n int) (groq.Completion, error) {
				comp, _, err := client.Complete(ctx, groq.Chat{
					Model: model,
					Messages: []groq.Message{
						{Role: "user", Content: prefix + fmt.Sprintf("\n\nReply with the single word OK. (call %d)", n)},
					},
					MaxTokens:       32,
					ReasoningEffort: "low",
				})
				return comp, err
			}
			if dryRun {
				fmt.Printf("probe 2/3  would send the %d-byte prefix twice\n", len(prefix))
			} else {
				pace()
				fmt.Println("probe 2/3  cache, call 1 of 2")
				c1, err1 := ask(1)
				if err1 != nil {
					probe.Error = err1.Error()
					fmt.Println("   error:", err1)
				} else {
					probe.Call1Prompt = c1.Usage.PromptTokens
					if d := c1.Usage.PromptTokensDetails; d != nil {
						probe.FieldReported = true
						probe.Call1Cached = d.CachedTokens
					}
					// Second call goes immediately: the cache TTL is 2h but the
					// point is the common case, and the prompt is small enough
					// that two of them fit inside one minute of TPM.
					fmt.Println("probe 2/3  cache, call 2 of 2 (immediately, same prefix)")
					c2, err2 := ask(2)
					if err2 != nil {
						probe.Error = err2.Error()
						fmt.Println("   error:", err2)
					} else {
						probe.Call2Prompt = c2.Usage.PromptTokens
						if d := c2.Usage.PromptTokensDetails; d != nil {
							probe.FieldReported = true
							probe.Call2Cached = d.CachedTokens
						}
						probe.Ran = true
						fmt.Printf("   call1 prompt %d cached %d · call2 prompt %d cached %d · field reported: %v\n",
							probe.Call1Prompt, probe.Call1Cached, probe.Call2Prompt, probe.Call2Cached, probe.FieldReported)
					}
				}
			}
		}
		res.Cache = probe
	}

	// ---- Probe 3: does strict json_schema behave? --------------------------
	//
	// The schema below is a miniature of the real thing and carries the two
	// features §6 wants to move out of the prompt and into the decoder: an enum
	// over legal patternIds, and a closed object with no additional properties.
	// If constrained decoding holds here, "never invent a patternId" stops
	// being an instruction and becomes a guarantee.
	if want("schema") {
		probe := &SchemaProbe{}
		format := json.RawMessage(`{
  "type": "json_schema",
  "json_schema": {
    "name": "day_decisions",
    "strict": true,
    "schema": {
      "type": "object",
      "additionalProperties": false,
      "required": ["dayNumber", "slots"],
      "properties": {
        "dayNumber": {"type": "integer"},
        "slots": {
          "type": "array",
          "items": {
            "type": "object",
            "additionalProperties": false,
            "required": ["patternId", "targetWeightKg", "targetReps"],
            "properties": {
              "patternId": {"type": "string", "enum": ["seated_chest_press", "incline_chest_press", "rear_delt_fly", "triceps_pushdown", "lateral_raise"]},
              "targetWeightKg": {"type": "number"},
              "targetReps": {"type": "string"}
            }
          }
        }
      }
    }
  }
}`)
		probe.Sent = format
		prompt := "Write day 1 of a push session: three slots, chosen from the movements the schema allows. " +
			"Loads must be multiples of 2.5. Reps as a range like \"8-10\". Return only the object."
		if dryRun {
			fmt.Println("probe 3/3  would send a strict json_schema request")
		} else {
			pace()
			fmt.Println("probe 3/3  strict json_schema")
			comp, _, err := client.Complete(ctx, groq.Chat{
				Model:           model,
				Messages:        []groq.Message{{Role: "user", Content: prompt}},
				MaxTokens:       1200,
				ReasoningEffort: "low",
				ResponseFormat:  format,
			})
			if err != nil {
				probe.Error = err.Error()
				fmt.Println("   error:", err)
				// A 400 here is the finding: it means constrained decoding is
				// not available on this model and §6 loses its guarantee.
				var apiErr *groq.APIError
				if errors.As(err, &apiErr) && apiErr.Status == 400 {
					fmt.Println("   a 400 on a schema request is the answer, not a bug: strict decoding is unsupported.")
				}
			} else {
				probe.Content = comp.Content
				probe.PromptTokens = comp.Usage.PromptTokens
				probe.Ran = true
				probe.Parsed, probe.Conforms, probe.Violations = checkDay(comp.Content)
				fmt.Printf("   parsed %v · conforms %v · prompt %d tok\n", probe.Parsed, probe.Conforms, probe.PromptTokens)
				for _, v := range probe.Violations {
					fmt.Println("   violation:", v)
				}
			}
		}
		res.Schema = probe
	}

	// No findings on a dry run. findings() reads the probe structs, and on this
	// path they were never filled in -- a zero ReasoningCall reads as "0
	// completion tokens, fits the 2,000 reserve", which is a pass nothing
	// earned. Print what was assembled and stop.
	if dryRun {
		fmt.Println("\ndry run: nothing sent, nothing measured")
		return nil
	}

	res.Findings = findings(res)
	fmt.Println()
	fmt.Println("findings")
	for _, f := range res.Findings {
		fmt.Println("  ·", f)
	}

	path, err := write(outDir, label, res)
	if err != nil {
		return err
	}
	fmt.Println("\nwritten:", path)
	return nil
}

// checkDay validates the schema probe's reply the way the real validator will:
// against the constraints, not against a feeling that it looks right. The enum
// is the one that matters -- an invented patternId is the failure constrained
// decoding is supposed to make impossible.
func checkDay(content string) (parsed, conforms bool, violations []string) {
	legal := map[string]bool{
		"seated_chest_press": true, "incline_chest_press": true,
		"rear_delt_fly": true, "triceps_pushdown": true, "lateral_raise": true,
	}
	var day struct {
		DayNumber int `json:"dayNumber"`
		Slots     []struct {
			PatternID      string   `json:"patternId"`
			TargetWeightKg *float64 `json:"targetWeightKg"`
			TargetReps     string   `json:"targetReps"`
		} `json:"slots"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &day); err != nil {
		return false, false, []string{"not valid JSON: " + err.Error()}
	}
	parsed = true
	if len(day.Slots) == 0 {
		violations = append(violations, "no slots")
	}
	for i, s := range day.Slots {
		if !legal[s.PatternID] {
			violations = append(violations, fmt.Sprintf("slot %d: patternId %q is not in the enum", i, s.PatternID))
		}
		if s.TargetWeightKg == nil {
			violations = append(violations, fmt.Sprintf("slot %d: targetWeightKg missing", i))
		}
		if !strings.Contains(s.TargetReps, "-") {
			violations = append(violations, fmt.Sprintf("slot %d: targetReps %q is not a range", i, s.TargetReps))
		}
	}
	return parsed, len(violations) == 0, violations
}

// findings turns the numbers into the sentences the design doc is waiting for.
// The thresholds come from §5: the reserve is budgeted at 2,000 tokens, and
// agent 1's prompt ceiling is 5,500.
//
// Every branch here answers "did this probe run" before it answers "what did it
// say". A probe struct that exists but never ran is all zeroes, and a zero
// completion count would otherwise render as a pass against the reserve -- the
// one verdict in this file that must never be produced by accident, because it
// is what §5 and §15 are waiting on. Ran is the only thing trusted for that;
// a number is read only once its probe has admitted to having made a call.
func findings(r Result) []string {
	var out []string
	for _, c := range r.Reasoning {
		switch {
		case c.Error != "":
			out = append(out, fmt.Sprintf("reasoning at %s: FAILED -- %s", c.Effort, c.Error))
		case !c.Ran:
			out = append(out, fmt.Sprintf("reasoning at %s: NOT RUN -- no call was made, so there is no number here", c.Effort))
		case c.FinishReason == "length":
			// Truncated. CompletionTokens is max_completion_tokens, not the
			// cost -- the model was still going. Reporting this against the
			// reserve would compare the budget to the budget.
			out = append(out, fmt.Sprintf("reasoning at %s: TRUNCATED at %d completion tokens (finish_reason=length) -- the real cost is higher and is not measured. Raise -max-tokens and rerun; this run says nothing about the 2,000 reserve",
				c.Effort, c.CompletionTokens))
		default:
			verdict := "fits the 2,000 reserve in §5"
			switch {
			case c.CompletionTokens > 2000:
				verdict = "OVER the 2,000 reserve -- §5's budgets all move, and week-at-once is back in question"
			case c.CompletionTokens > 1500:
				verdict = "inside the 2,000 reserve but with little room; §15's first failure mode is close"
			case c.CompletionTokens == 0:
				// A call that returned and spent nothing is not a pass; it is a
				// result nobody should believe without looking at the raw file.
				verdict = "SUSPECT -- a call that returned zero completion tokens is not a measurement; check the run file before using this"
			}
			out = append(out, fmt.Sprintf("reasoning at %s costs %d completion tokens (~%d of it thinking): %s",
				c.Effort, c.CompletionTokens, c.ReasoningTokensEst, verdict))
		}
	}
	if c := r.Cache; c != nil {
		switch {
		case c.Error != "":
			out = append(out, "cache probe: FAILED -- "+c.Error)
		case !c.Ran:
			out = append(out, "cache probe: NOT RUN -- no calls were made, so nothing is known about prompt_tokens_details")
		case !c.FieldReported:
			out = append(out, "prompt_tokens_details is not reported at all -- caching is unobservable from here; do not claim it in the docs")
		case c.Call2Cached > 0:
			out = append(out, fmt.Sprintf("cached_tokens is real: %d of %d prompt tokens on the second call. Buys cost and post-hoc TPM, still not admission (§1.2)", c.Call2Cached, c.Call2Prompt))
		default:
			out = append(out, "cached_tokens reported but zero on an identical prefix -- the stable-first block order is currently buying nothing measurable")
		}
	}
	if s := r.Schema; s != nil {
		switch {
		case s.Error != "":
			out = append(out, "strict json_schema: FAILED -- "+s.Error+" (§6 loses constrained decoding; the enum goes back to being an instruction)")
		case !s.Ran:
			out = append(out, "strict json_schema: NOT RUN -- no call was made, so §6 is neither confirmed nor broken")
		case s.Conforms:
			out = append(out, "strict json_schema holds, enum included -- 'never invent a patternId' can leave the prompt and become a decoder guarantee")
		case !s.Parsed:
			out = append(out, "strict json_schema returned something that is not JSON at all -- §6 loses constrained decoding; keep the validator")
		default:
			out = append(out, fmt.Sprintf("strict json_schema returned a reply that violates its own schema (%d violations: %s) -- treat it as a hint, keep the validator",
				len(s.Violations), strings.Join(s.Violations, "; ")))
		}
	}
	if len(out) == 0 {
		out = append(out, "no probes produced a result")
	}
	return out
}

func write(dir, label string, res Result) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-probe0-%s.json", time.Now().Format("20060102-150405"), label)
	path := filepath.Join(dir, name)
	b, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return "", err
	}
	// One line per run, so the directory stays skimmable.
	f, err := os.OpenFile(filepath.Join(dir, "index.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		defer f.Close()
		fmt.Fprintf(f, "%s  probe0  %s\n", time.Now().Format(time.RFC3339), name)
	}
	return path, nil
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
