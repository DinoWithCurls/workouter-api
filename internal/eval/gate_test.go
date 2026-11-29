package eval

import (
	"math"
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

func TestParseFloorsReadsLinesAndSkipsComments(t *testing.T) {
	got, err := ParseFloors(strings.NewReader("# floors move by hand\n\nw5 load -0.10  # the regression week\nw5 direction -0.05\nw6 load 0\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Floor{{5, MetricLoad, -0.10}, {5, MetricDirection, -0.05}, {6, MetricLoad, 0}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("floor %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseFloorsNamesTheBadLine(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"unknown metric", "w5 recall -0.1", "line 1"},
		{"no week", "load -0.1 x", "line 1"},
		{"week not a number", "wx load -0.1", `"wx" is not a week`},
		{"week zero", "w0 load -0.1", `"w0" is not a week`},
		{"floor not a number", "# c\nw5 load low", `line 2: "low" is not a number`},
		{"too few fields", "w5 load", "line 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseFloors(strings.NewReader(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error containing %q", err, c.want)
			}
		})
	}
}

func TestMarginsAreTheMeanOverSamplesOfSampleMinusRulesBaseline(t *testing.T) {
	real := []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 30, ""), ex("d", 40, ""))}
	yard := Compare(5, []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 30, ""), ex("d", 41, ""))}, real, facts())   // 3/4
	better := Compare(5, []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 20, ""), ex("c", 30, ""), ex("d", 40, ""))}, real, facts()) // 4/4
	worse := Compare(5, []workout.PlanDay{day(1, ex("a", 10, ""), ex("b", 21, ""))}, real, facts())                                    // 1/4: two dropped
	got := Margins([]Backtest{better, worse}, []Backtest{yard, yard})
	// (1 - .75) and (.25 - .75), averaged.
	if want := -0.125; math.Abs(got[MetricLoad]-want) > 1e-9 {
		t.Errorf("load margin %v, want %v", got[MetricLoad], want)
	}
}

// Each sample is held to the rules baseline's same days, so a run that stopped early
// is not marked down for the days it never planned; direction is margined too.
func TestMarginsPairEachSampleWithItsOwnRulesBaselineAndCoverDirection(t *testing.T) {
	real := []workout.PlanDay{
		day(1, ex("lat_pulldown", 40, "")),    // 35 top -> 40: up
		day(2, ex("assisted_pullup", 45, "")), // less assist: up
	}
	full := []workout.PlanDay{day(1, ex("lat_pulldown", 40, "")), day(2, ex("assisted_pullup", 50, ""))} // second day holds
	oneDay := OnDaysOf(full, real[:1])
	sample := Compare(5, []workout.PlanDay{day(1, ex("lat_pulldown", 40, ""))}, real, facts()) // stopped after day 1
	got := Margins([]Backtest{sample}, []Backtest{Compare(5, oneDay, real, facts())})
	if got[MetricLoad] != 0 || got[MetricDirection] != 0 {
		t.Errorf("a run that planned day 1 as the rules baseline did: margins %v, want 0 and 0", got)
	}
	// Against the whole rules baseline week the same run would be flattered by the
	// rules baseline's miss on a day the run never planned.
	against := Margins([]Backtest{sample}, []Backtest{Compare(5, full, real, facts())})
	if against[MetricLoad] != 0.5 {
		t.Errorf("load margin against the whole rules baseline week = %v, want +0.5 (the rules baseline's day-2 miss)", against[MetricLoad])
	}
	better := Compare(5, []workout.PlanDay{day(1, ex("lat_pulldown", 40, "")), day(2, ex("assisted_pullup", 45, ""))}, real, facts())
	yard := Compare(5, full, real, facts()) // day 2 held: direction 1 of 2, load 1 of 2
	if m := Margins([]Backtest{better}, []Backtest{yard}); m[MetricDirection] != 0.5 || m[MetricLoad] != 0.5 {
		t.Errorf("margins %v, want +0.5 on both", m)
	}
}

func TestMarginsLeaveOutASampleWithNothingToScore(t *testing.T) {
	real := []workout.PlanDay{day(1, ex("a", 10, ""))}
	yard := Compare(5, []workout.PlanDay{day(1, ex("a", 10, ""))}, real, facts())
	empty := Compare(5, nil, real, facts()) // reached no day: nothing to score
	got := Margins([]Backtest{empty}, []Backtest{yard})
	if !math.IsNaN(got[MetricLoad]) {
		t.Errorf("load margin of a sample that reached no day = %v, want NaN", got[MetricLoad])
	}
}

func TestGateFailsBelowTheFloorAndNamesMetricValueAndFloor(t *testing.T) {
	floors := []Floor{{5, MetricLoad, -0.10}, {5, MetricDirection, -0.10}, {6, MetricLoad, 0.5}}
	for _, c := range []struct {
		name    string
		week    int
		margins map[string]float64
		failed  bool
		want    []string
	}{
		{"above both", 5, map[string]float64{MetricLoad: -0.04, MetricDirection: 0.02}, false, []string{"w5 load: -0.04, floor -0.10", "w5 direction: +0.02, floor -0.10"}},
		{"on the floor", 5, map[string]float64{MetricLoad: -0.10, MetricDirection: -0.10}, false, nil},
		{"below one", 5, map[string]float64{MetricLoad: -0.21, MetricDirection: 0}, true, []string{"w5 load: -0.21 is below the floor -0.10"}},
		{"nothing to score", 5, map[string]float64{MetricLoad: math.NaN(), MetricDirection: 0}, true, []string{"w5 load: nothing to score"}},
		{"another week's floor is not this week's", 6, map[string]float64{MetricLoad: 0.6}, false, []string{"w6 load: +0.60, floor +0.50"}},
		{"a week with no floor", 7, map[string]float64{MetricLoad: 1}, true, []string{"no floor for week 7"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			lines, failed := Gate(c.week, floors, c.margins)
			if failed != c.failed {
				t.Errorf("failed = %v, want %v (%q)", failed, c.failed, lines)
			}
			for _, w := range c.want {
				found := false
				for _, l := range lines {
					found = found || strings.Contains(l, w)
				}
				if !found {
					t.Errorf("no line contains %q: %q", w, lines)
				}
			}
		})
	}
}
