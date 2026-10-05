package api

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
)

type fakeMovements struct{ asked []string }

func (f *fakeMovements) Options(_ context.Context, week int, dayType string) ([]Option, error) {
	f.asked = append(f.asked, dayType)
	return []Option{{PatternID: "elliptical", Implements: []string{"cardio"}},
		{PatternID: "leg_press", Implements: []string{"plate_loaded"}, Last: &Last{WeightKg: 100, Implement: "plate_loaded", Week: week}}}, nil
}

func TestAMovementsListIsForTheDayType(t *testing.T) {
	f := &fakeMovements{}
	s := &Server{Store: newMem(), Movements: f, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	c, body, _ := call(t, srv, "GET", "/v1/weeks/8/days/3/movements", "", "")
	if c != 200 || body["type"] != "legs" || body["day"] != float64(3) {
		t.Fatalf("%d %v", c, body)
	}
	ms := body["movements"].([]any)
	if last := ms[1].(map[string]any)["last"].(map[string]any); last["weightKg"] != float64(100) || last["week"] != float64(8) {
		t.Errorf("last: %v", last)
	}
	if _, ok := ms[0].(map[string]any)["last"]; ok {
		t.Errorf("a movement never logged has a last: %v", ms[0])
	}
	if c, body, _ := call(t, srv, "GET", "/v1/weeks/8/days/7/movements", "", ""); c != 200 || body["type"] != "rest" {
		t.Errorf("rest day: %d %v", c, body)
	}
	if len(f.asked) != 2 || f.asked[0] != "legs" || f.asked[1] != "rest" {
		t.Errorf("asked for %v", f.asked)
	}
}
