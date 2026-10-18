package api

import (
	"regexp"
	"strings"
)

// word is a run of the characters a movement id is made of. A movement id
// inside prose is a whole word: "leg_press" is one in "no leg_press today",
// and none in "xleg_press" or "leg_press2".
var word = regexp.MustCompile(`[A-Za-z0-9_]+`)

// nameMovements walks a decoded JSON document and returns a copy in which the
// movement ids inside strings are replaced by names, and the names it met,
// by id. A string that is exactly an id is a reference the app keys on and is
// kept, though its name is still returned. Keys and non-strings are kept, and
// so is everything under an id key ("id", "…Id", "…Ids"): an id is matched
// against the stored profile, so naming inside it breaks the match. An exact
// id under such a key is still returned with its name.
func nameMovements(v any, all map[string]string) (any, map[string]string) {
	used := map[string]string{}
	var note func(v any)
	note = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				note(e)
			}
		case string:
			if name, ok := all[x]; ok {
				used[x] = name
			}
		}
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, e := range x {
				if isIDKey(k) {
					note(e)
					out[k] = e
					continue
				}
				out[k] = walk(e)
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = walk(e)
			}
			return out
		case string:
			if name, ok := all[x]; ok {
				used[x] = name
				return x
			}
			return word.ReplaceAllStringFunc(x, func(w string) string {
				if name, ok := all[w]; ok {
					used[w] = name
					return name
				}
				return w
			})
		}
		return v
	}
	return walk(v), used
}

func isIDKey(k string) bool {
	return k == "id" || strings.HasSuffix(k, "Id") || strings.HasSuffix(k, "Ids")
}
