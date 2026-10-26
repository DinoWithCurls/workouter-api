package api

import (
	"encoding/json"
	"reflect"
	"testing"
)

var viewNames = map[string]string{
	"leg_press":        "Leg Press",
	"leg_press_single": "Single-Leg Press",
	"rear_delt_fly":    "Rear Delt Fly",
}

func view(t *testing.T, doc string) (any, map[string]string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatal(err)
	}
	return nameMovements(v, viewNames)
}

func TestNameMovementsReplacesWholeIdsInProse(t *testing.T) {
	for in, want := range map[string]string{
		"knee pain on leg_press":          "knee pain on Leg Press",
		"leg_press, then rear_delt_fly.":  "Leg Press, then Rear Delt Fly.",
		"(leg_press)":                     "(Leg Press)",
		"leg_press and leg_press":         "Leg Press and Leg Press",
		"leg_press_single, not leg_press": "Single-Leg Press, not Leg Press",
		"xleg_press":                      "xleg_press",
		"leg_press2":                      "leg_press2",
		"leg_press_":                      "leg_press_",
		"leg_press_double":                "leg_press_double",
		"unknown_id stays":                "unknown_id stays",
		"leg_press-ish":                   "Leg Press-ish",
	} {
		t.Run(in, func(t *testing.T) {
			got, _ := view(t, `{"a":`+quote(in)+`}`)
			if g := got.(map[string]any)["a"]; g != want {
				t.Errorf("got %q, want %q", g, want)
			}
		})
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// The ids of a document are named only in its prose, and nothing else about it moves.
func TestNameMovementsKeepsWhatIsNotProse(t *testing.T) {
	const plain = `{"n":1.5,"b":false,"z":null,"unknown":{"deeper":[{"k":[1,"s",true,null]}]},"e":{},"l":[]}`
	for _, c := range []struct {
		name, doc, want string
		names           map[string]string
	}{
		{"an exact id and keys", `{"leg_press":"leg_press","list":["rear_delt_fly","x rear_delt_fly"]}`,
			`{"leg_press":"leg_press","list":["rear_delt_fly","x Rear Delt Fly"]}`,
			map[string]string{"leg_press": "Leg Press", "rear_delt_fly": "Rear Delt Fly"}},
		{"the shape and other values", plain, plain, map[string]string{}},
		{"id fields",
			`{"holds":[{"id":"hold-leg_press-2026-10-14","note":"no leg_press"}],` +
				`"patternId":"x-rear_delt_fly","patternIds":["a-leg_press","rear_delt_fly"],"said":"leg_press hurt"}`,
			`{"holds":[{"id":"hold-leg_press-2026-10-14","note":"no Leg Press"}],` +
				`"patternId":"x-rear_delt_fly","patternIds":["a-leg_press","rear_delt_fly"],"said":"Leg Press hurt"}`,
			map[string]string{"leg_press": "Leg Press", "rear_delt_fly": "Rear Delt Fly"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, names := view(t, c.doc)
			var want any
			json.Unmarshal([]byte(c.want), &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
			if !reflect.DeepEqual(names, c.names) {
				t.Errorf("got names %v, want %v", names, c.names)
			}
		})
	}
}

func TestNameMovementsReturnsOnlyIdsThatAppear(t *testing.T) {
	_, names := view(t, `{"a":"hold leg_press","b":["rear_delt_fly"],"c":"leg_press_double"}`)
	want := map[string]string{"leg_press": "Leg Press", "rear_delt_fly": "Rear Delt Fly"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

func TestNameMovementsDoesNotChangeItsInput(t *testing.T) {
	var v any
	json.Unmarshal([]byte(`{"a":["leg_press today"]}`), &v)
	nameMovements(v, viewNames)
	if got := v.(map[string]any)["a"].([]any)[0]; got != "leg_press today" {
		t.Errorf("the input was modified: got %v, want %q", got, "leg_press today")
	}
}
