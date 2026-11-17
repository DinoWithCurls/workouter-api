package agent

import (
	"encoding/json"

	"workouter-api/internal/dayctx"
	"workouter-api/internal/groq"
)

// toolDefs builds the tools for one day. The movement and implement
// enums are this day's candidates, read from the store on every run: a
// movement appended to the library is offered with no code change. Groq
// documents no constrained decoding for tool arguments on gpt-oss, so the enums
// steer and submit_day is still the gate. get_history takes no enum: the ids are
// in MOVEMENTS already, and the list would be re-sent on every turn; an id it
// does not know is answered, not fatal.
//
// Under prompt v2 the day has no MOVEMENTS table, so get_history's id is "from
// the day's lists"; nothing else in the tools differs.
func toolDefs(movements, implements []string, prompt string) []groq.Tool {
	idFrom := "an id from MOVEMENTS"
	if prompt == dayctx.PromptV2 {
		idFrom = "a movement id from the day's lists"
	}
	mv, _ := json.Marshal(movements)
	im, _ := json.Marshal(implements)
	fn := func(name, desc, params string) groq.Tool {
		return groq.Tool{Type: "function", Function: groq.ToolFunction{Name: name, Description: desc, Parameters: json.RawMessage(params)}}
	}
	return []groq.Tool{
		fn("get_history", "One movement's older exposures, when three are not enough. A NEW movement has none.",
			`{"type":"object","properties":{"movement_id":{"type":"string","description":"`+idFrom+`"},"weeks":{"type":"integer","minimum":1,"maximum":12}},"required":["movement_id"]}`),
		fn("submit_day", "Submit the whole day. Checked; refused with findings that say what would pass.",
			`{"type":"object","properties":{"exercises":{"type":"array","items":{"type":"object","properties":{`+
				`"patternId":{"type":"string","enum":`+string(mv)+`},`+
				`"targetSets":{"type":"integer","minimum":1},`+
				`"targetReps":{"type":"string","description":"one target for every set: \"10\" or \"8-10\""},`+
				`"targetWeightKg":{"type":["number","null"],"description":"a rung on this implement's ladder; null only where the movement has no ladder"},`+
				`"implement":{"type":"string","enum":`+string(im)+`}},`+
				`"required":["patternId","targetSets","targetReps","targetWeightKg","implement"]}}},"required":["exercises"]}`),
	}
}
