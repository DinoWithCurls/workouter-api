package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"workouter-api/internal/daycontext"
)

type fakeMovements struct{ asked []string }

func (f *fakeMovements) Options(_ context.Context, week int, dayType string) (OffPlanOffer, error) {
	f.asked = append(f.asked, dayType)
	if dayType == "rest" {
		return OffPlanOffer{}, nil
	}
	return OffPlanOffer{Movements: []OffPlanOption{{PatternID: "elliptical", Implements: []string{"cardio"}},
		{PatternID: "leg_press", Implements: []string{"plate_loaded"}, Last: &LastLoad{WeightKg: 100, Implement: "plate_loaded", Week: week}}},
		LeftOut: []LeftOut{{PatternID: "barbell_back_squat", Excluded: true}, {PatternID: "leg_extension", BlockedBy: []string{"knee"}}}}, nil
}

func TestAMovementsListIsForTheDayType(t *testing.T) {
	f := &fakeMovements{}
	s := &Server{Store: newMem(), Movements: f, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	c, body, _ := call(t, srv, "GET", "/v1/weeks/8/days/3/movements", "", "")
	if c != 200 || body["type"] != "legs" || body["day"] != float64(3) {
		t.Fatalf("got status %d, body %v, want 200, type legs and day 3", c, body)
	}
	ms := body["movements"].([]any)
	if last := ms[1].(map[string]any)["last"].(map[string]any); last["weightKg"] != float64(100) || last["week"] != float64(8) {
		t.Errorf("last: got %v, want weightKg 100 and week 8", last)
	}
	if _, ok := ms[0].(map[string]any)["last"]; ok {
		t.Errorf("a movement never logged has a last: got %v, want none", ms[0])
	}
	left := body["leftOut"].([]any)
	if l := left[0].(map[string]any); len(left) != 2 || l["excluded"] != true || l["blockedBy"] != nil {
		t.Errorf("left out: got %v, want 2 entries, the first excluded and with no blockedBy", left)
	}
	if l := left[1].(map[string]any); l["excluded"] != nil || len(l["blockedBy"].([]any)) != 1 {
		t.Errorf("left out by an issue: got %v, want excluded unset and one blockedBy", l)
	}
	// Nothing offered and nothing left out are empty lists, not nulls.
	c, body, _ = call(t, srv, "GET", "/v1/weeks/8/days/7/movements", "", "")
	if ms, ok := body["movements"].([]any); c != 200 || body["type"] != "rest" || !ok || len(ms) != 0 {
		t.Errorf("rest day: status %d, body %v, want 200, type rest and an empty movements list", c, body)
	}
	if l, ok := body["leftOut"].([]any); !ok || len(l) != 0 {
		t.Errorf("rest day left out: got %v, want an empty list", body["leftOut"])
	}
	if len(f.asked) != 2 || f.asked[0] != "legs" || f.asked[1] != "rest" {
		t.Errorf("asked for %v, want [legs rest]", f.asked)
	}
}

func TestLeftOutKeepsWhy(t *testing.T) {
	got := leftOut([]daycontext.LeftOut{{PatternID: "deadlift", Excluded: true}, {PatternID: "leg_extension", BlockedBy: []string{"knee"}}})
	if len(got) != 2 || got[0].PatternID != "deadlift" || !got[0].Excluded || got[1].PatternID != "leg_extension" || len(got[1].BlockedBy) != 1 || got[1].BlockedBy[0] != "knee" {
		t.Errorf("got %+v, want deadlift excluded, then leg_extension blocked by knee", got)
	}
	if got := leftOut(nil); got == nil || len(got) != 0 {
		t.Errorf("nothing left out: %#v, want an empty list", got)
	}
}
