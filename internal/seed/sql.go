package seed

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/workout"
)

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// numericArray renders a Postgres array literal. The value is cast to
// numeric[] in the statement rather than encoded by the driver, because an
// exact weight that round-trips through a float is the one bug this column
// type exists to prevent.
func numericArray(xs []float64) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, strconv.FormatFloat(x, 'f', -1, 64))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func textArray(xs []string) string {
	if len(xs) == 0 {
		return "{}"
	}
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, `"`+strings.ReplaceAll(x, `"`, `\"`)+`"`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// cuesJSON is a movement's cues as the jsonb column holds them: an array, never
// null.
func cuesJSON(cues []string) (string, error) {
	if cues == nil {
		return "[]", nil
	}
	b, err := json.Marshal(cues)
	return string(b), err
}

// romVariantsJSON is a movement's variants as the jsonb column holds them, or
// nil (NULL) when it has none.
func romVariantsJSON(v map[string]workout.ROMVariant) (*string, error) {
	if len(v) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nilIfZero(x float64) *float64 {
	if x == 0 {
		return nil
	}
	return &x
}
