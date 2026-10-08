package api

import (
	"fmt"
	"testing"
	"time"
)

func TestBodyweight(t *testing.T) {
	_, _, srv, _ := setup(t, "")
	at := time.Now().UTC().Truncate(time.Second)
	reading := func(kg string, when time.Time) string {
		return fmt.Sprintf(`{"kg": %s, "measuredAt": %q}`, kg, when.Format(time.RFC3339))
	}

	if c, body, _ := call(t, srv, "GET", "/v1/bodyweight", "", ""); c != 200 || fmt.Sprint(body["readings"]) != "[]" {
		t.Fatalf("no readings: %d %v", c, body)
	}

	for name, bad := range map[string]string{
		"not JSON":      `{`,
		"no kg":         fmt.Sprintf(`{"measuredAt": %q}`, at.Format(time.RFC3339)),
		"no time":       `{"kg": 90}`,
		"too light":     reading("19.9", at),
		"too heavy":     reading("300.1", at),
		"two decimals":  reading("90.55", at),
		"in the future": reading("90", at.Add(time.Hour)),
		"unknown field": `{"kg": 90, "measuredAt": "2026-10-08T07:00:00Z", "note": "x"}`,
	} {
		if c, body, _ := call(t, srv, "POST", "/v1/bodyweight", "", bad); c != 400 || body["code"] != "invalid" {
			t.Errorf("%s: %d %v", name, c, body)
		}
	}

	c, body, _ := call(t, srv, "POST", "/v1/bodyweight", "", reading("90.5", at))
	if c != 201 || body["changed"] != true || body["latest"] != true {
		t.Fatalf("first reading: %d %v", c, body)
	}
	// The same reading again is a retry.
	if c, body, _ := call(t, srv, "POST", "/v1/bodyweight", "", reading("90.5", at)); c != 200 || body["changed"] != false {
		t.Errorf("retry: %d %v", c, body)
	}
	if c, body, _ := call(t, srv, "POST", "/v1/bodyweight", "", reading("91", at)); c != 409 || body["code"] != "reading_taken" {
		t.Errorf("another weight at the same moment: %d %v", c, body)
	}
	// One entered late, for yesterday, is stored but is not the latest.
	if c, body, _ := call(t, srv, "POST", "/v1/bodyweight", "", reading("91.2", at.Add(-24*time.Hour))); c != 201 || body["latest"] != false {
		t.Errorf("older reading: %d %v", c, body)
	}

	_, body, _ = call(t, srv, "GET", "/v1/bodyweight", "", "")
	got := fmt.Sprint(body["readings"])
	want := fmt.Sprintf("[map[kg:90.5 measuredAt:%s] map[kg:91.2 measuredAt:%s]]", at.Format(time.RFC3339), at.Add(-24*time.Hour).Format(time.RFC3339))
	if got != want {
		t.Errorf("readings:\n got %s\nwant %s", got, want)
	}
}
