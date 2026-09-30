// Package tokens counts tokens exactly under o200k_base.
//
// gpt-oss-120b tokenises with o200k_harmony, which is o200k_base plus special
// tokens that never appear in our payloads, so the local count matches the
// model's. Measured against Groq's reported prompt_tokens, the difference is a
// constant 71 tokens of chat template per request, whatever the payload size
// (0, 1 and 2,385 content tokens all differ by exactly 71). The count is exact
// and the overhead is a fixed per-request cost, not a rate.
package tokens

import (
	"sync"

	"github.com/tiktoken-go/tokenizer"
)

// AdmissionOverhead is what the rate-limit gate adds to a request's content:
// the 71-token chat template plus the assistant-turn prefix the reported
// prompt count leaves out. A request is admitted on
// Count(content) + AdmissionOverhead + max_completion_tokens, before the model
// runs. Three tokens of error is enough to turn a legal request into a 413.
const AdmissionOverhead = 74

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
// It panics if the codec cannot be loaded: the encoder is compiled into the
// binary, and every caller is a budget assertion that must not silently
// degrade to an estimate.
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
