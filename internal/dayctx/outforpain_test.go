package dayctx

import (
	"strings"
	"testing"

	"workouter-api/internal/model"
	"workouter-api/internal/store"
)

// The return rule needs to know what is out for pain: an exercise no longer
// prescribed after a pain note never gets the clean exposure that would end its
// override.
func TestOutForPainListsWhatPainTookOutAndNothingElse(t *testing.T) {
	note := "Wrists started hurting"
	row := func(week int, pain bool) store.Digest { return store.Digest{Week: week, PainFlag: pain, Note: &note} }
	plan := func(ids ...string) model.Plan {
		var ex []model.PlanExercise
		for _, id := range ids {
			ex = append(ex, model.PlanExercise{PatternID: id})
		}
		return model.Plan{Days: []model.PlanDay{{DayNumber: 1, Exercises: ex}}}
	}

	hist := map[string][]store.Digest{
		"lying_triceps_extension":    {row(4, true)},                // out since week 4
		"overhead_triceps_extension": {row(1, false), row(3, true)}, // brought back in week 6
		"incline_chest_press":        {row(4, true), row(5, false)}, // the pain was earlier; the last week was clean
		"lat_pulldown":               {row(5, false)},
		"leg_press":                  {row(5, true)}, // only the week being decided prescribes it
	}
	plans := map[int]model.Plan{
		5: plan("lat_pulldown"),
		6: plan("overhead_triceps_extension"),
		7: plan("leg_press"),
	}

	got := OutForPain(hist, plans, 7)
	want := []Parked{
		{MovementID: "leg_press", LastWeek: 5, WeeksAway: 1, Note: note},
		{MovementID: "lying_triceps_extension", LastWeek: 4, WeeksAway: 2, Note: note},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %+v, want %+v", got[i], want[i])
		}
	}

	text := OutForPainText(got)
	for _, line := range []string{`leg_press: last done w5, away 1 week, note "Wrists started hurting"` + "\n", `lying_triceps_extension: last done w4, away 2 weeks, note "Wrists started hurting"` + "\n"} {
		if !strings.Contains(text, line) {
			t.Errorf("rendered list: want %q in:\n%s", line, text)
		}
	}
	if empty := OutForPainText(nil); empty != "" {
		t.Errorf("an empty list should render as nothing, not an empty heading: got %q, want nothing", empty)
	}
}
