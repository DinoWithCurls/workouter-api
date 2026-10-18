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
		got, _ := view(t, `{"a":`+quote(in)+`}`)
		if g := got.(map[string]any)["a"]; g != want {
			t.Errorf("%q: got %q, want %q", in, g, want)
		}
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestNameMovementsKeepsAnExactIdAndKeys(t *testing.T) {
	got, names := view(t, `{"leg_press":"leg_press","list":["rear_delt_fly","x rear_delt_fly"]}`)
	want := map[string]any{"leg_press": "leg_press", "list": []any{"rear_delt_fly", "x Rear Delt Fly"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if !reflect.DeepEqual(names, map[string]string{"leg_press": "Leg Press", "rear_delt_fly": "Rear Delt Fly"}) {
		t.Errorf("an exact id was not named: %v", names)
	}
}

func TestNameMovementsKeepsTheShapeAndOtherValues(t *testing.T) {
	doc := `{"n":1.5,"b":false,"z":null,"unknown":{"deeper":[{"k":[1,"s",true,null]}]},"e":{},"l":[]}`
	got, names := view(t, doc)
	var want any
	json.Unmarshal([]byte(doc), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if names == nil || len(names) != 0 {
		t.Errorf("no ids should give an empty map, got %#v", names)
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
	if v.(map[string]any)["a"].([]any)[0] != "leg_press today" {
		t.Error("the input was modified")
	}
}

func TestNameMovementsKeepsIdFields(t *testing.T) {
	doc := `{"holds":[{"id":"hold-leg_press-2026-10-14","note":"no leg_press"}],` +
		`"patternId":"x-rear_delt_fly","patternIds":["a-leg_press","rear_delt_fly"],"said":"leg_press hurt"}`
	got, names := view(t, doc)
	want := map[string]any{
		"holds":      []any{map[string]any{"id": "hold-leg_press-2026-10-14", "note": "no Leg Press"}},
		"patternId":  "x-rear_delt_fly",
		"patternIds": []any{"a-leg_press", "rear_delt_fly"},
		"said":       "Leg Press hurt",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if !reflect.DeepEqual(names, map[string]string{"leg_press": "Leg Press", "rear_delt_fly": "Rear Delt Fly"}) {
		t.Errorf("names: %v", names)
	}
}
