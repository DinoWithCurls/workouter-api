package dayctx

import (
	"strings"
	"testing"
)

// A plan for week 5 must not be sent a hold set in week 7 or an issue reported
// during week 5: the model would obey instructions that did not exist yet.
func TestPersonIsAsOfTheTargetWeek(t *testing.T) {
	raw := []byte(`{
		"holds": [{"id": "hold-all", "week": 7, "level": "hold", "scope": "everything", "text": "no increases"}],
		"openIssues": [
			{"id": "knee", "week": 5, "text": "knee", "handling": "h", "clearsWhen": "c"},
			{"id": "shoulder", "week": 3, "text": "shoulder", "handling": "h", "clearsWhen": "c"}
		]
	}`)
	cases := []struct {
		week int
		want []string
		not  []string
	}{
		{5, []string{"shoulder"}, []string{"hold-all", "knee"}},
		{6, []string{"shoulder", "knee"}, []string{"hold-all"}},
		{7, []string{"shoulder", "knee", "hold-all"}, nil},
		{0, []string{"shoulder", "knee", "hold-all"}, nil},
	}
	for _, c := range cases {
		got, err := Person(raw, c.week)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range c.want {
			if !strings.Contains(got, "- "+id+" ") {
				t.Errorf("week %d: %s missing", c.week, id)
			}
		}
		for _, id := range c.not {
			if strings.Contains(got, "- "+id+" ") {
				t.Errorf("week %d: %s sent before it existed", c.week, id)
			}
		}
	}
}

// A bodyweight reading from the app has a decimal; a whole one reads as before.
func TestPersonBodyweight(t *testing.T) {
	for kg, want := range map[string]string{"90": "180cm 90kg.", "90.5": "180cm 90.5kg."} {
		out, err := Person([]byte(`{"body": {"heightCm": 180, "weightKg": `+kg+`, "trainingAge": "a year"}}`), 1)
		if err != nil {
			t.Fatalf("%s: %v", kg, err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("%s kg: no %q in\n%s", kg, want, out)
		}
	}
}
