// Package tokens counts tokens exactly, and is the reason every bytes/4
// figure in the design docs is now retired.
//
// The history: from 2026-08-31 until today every number in
// the retired one-shot design doc (git history, before 2026-09-28) was bytes/4 multiplied by 1.177, a ratio measured
// once and then applied to prose, to JSON and to rendered tables alike. It
// runs high — SKILL.md was carried as 2,893 tokens in §2 and §5 and is
// actually 2,385, an overstatement of 21%. A ledger that overstates is not
// conservatively safe: it is a budget nobody can trust in either direction,
// and it is what made "the reserve is 2,000" and "the reserve is 100"
// arguable at the same time.
//
// gpt-oss-120b tokenises with o200k_harmony, which is o200k_base plus special
// tokens that never appear in our payloads. So o200k_base counts our content
// exactly.
//
// # Calibrated 2026-09-07 against api.groq.com, openai/gpt-oss-120b
//
//	payload      local o200k   groq prompt_tokens   delta
//	empty                  0                   71     +71
//	"hi"                   1                   72     +71
//	SKILL.md           2,385                2,456     +71
//
// The delta is constant to the token across four orders of magnitude, so the
// local count is exact and ChatOverhead is a fixed per-request cost, not a
// rate. Reproduce with `go run ./cmd/budget -meter`.
package tokens

import (
	"sync"

	"github.com/tiktoken-go/tokenizer"
)

// ChatOverhead is what the chat template adds to a single-user-message
// request, over and above the content. Measured, not assumed; see the package
// comment. It is charged once per request regardless of size, so admission for
// a request is Count(content) + ChatOverhead + max_completion_tokens.
const ChatOverhead = 71

// AdmissionOverhead is what the TPM gate counts, which is three tokens MORE
// than what comes back as prompt_tokens. Measured 2026-09-07: a request of
// 6,484 content asking for 1,445 completion was refused at "Requested 8003",
// and the same request billed 6,555 of prompt. The gate evidently counts the
// assistant turn prefix that the prompt count does not.
//
// Three tokens is nothing until it is the three that turn a legal request into
// a free 413, which is exactly what happened while measuring this.
const AdmissionOverhead = 74

// ResponseFormatObjectOverhead is what `response_format: {"type":"json_object"}`
// adds to the prompt. Measured 2026-09-07 by difference on a real generation
// call. Strict `json_schema` costs the serialised schema instead and is
// unmeasured until agent 1's schema exists at Phase 5 -- do not assume it is
// this number.
const ResponseFormatObjectOverhead = 27

var (
	once sync.Once
	enc  tokenizer.Codec
	err  error
)

func codec() (tokenizer.Codec, error) {
	once.Do(func() { enc, err = tokenizer.Get(tokenizer.O200kBase) })
	return enc, err
}

// Count is the exact token count of s under o200k_base.
//
// It panics if the codec cannot be loaded, and that is deliberate: the
// encoder is compiled into the binary, so the only way this fails is a build
// that cannot count tokens at all. Every caller here is a budget assertion,
// and a budget assertion that silently degrades to an estimate is the exact
// failure this package exists to end.
func Count(s string) int {
	c, e := codec()
	if e != nil {
		panic("tokens: o200k_base codec unavailable: " + e.Error())
	}
	ids, _, e := c.Encode(s)
	if e != nil {
		panic("tokens: encoding failed: " + e.Error())
	}
	return len(ids)
}

// Admission is what Groq checks a request against BEFORE the model runs:
// prompt plus the completion ceiling asked for, against the 8,000 TPM limit.
// A rejection is free, but it is still a rejection.
func Admission(promptContent string, maxCompletion int) int {
	return Count(promptContent) + AdmissionOverhead + maxCompletion
}
