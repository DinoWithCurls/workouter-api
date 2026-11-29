package eval

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// The gate keeps a change from making the agent worse than the rules baseline. A
// floor is the lowest margin over the rules baseline a week may show, recorded the
// way calibration pins are: moved only by hand, and with a reason.

// The metrics a floor can name.
const (
	MetricLoad      = "load"
	MetricDirection = "direction"
)

// Floor is the lowest mean margin (sample minus rules baseline, as a fraction) a
// metric may have on a week.
type Floor struct {
	Week   int
	Metric string
	Min    float64
}

// ParseFloors reads a floors file: lines of "w5 load -0.10", blank lines and
// '#' comments ignored.
func ParseFloors(r io.Reader) ([]Floor, error) {
	var out []Floor
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line, _, _ := strings.Cut(sc.Text(), "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 3 || !strings.HasPrefix(f[0], "w") || (f[1] != MetricLoad && f[1] != MetricDirection) {
			return nil, fmt.Errorf("line %d: want \"w<week> load|direction <floor>\", got %q", n, strings.TrimSpace(line))
		}
		week, err := strconv.Atoi(f[0][1:])
		if err != nil || week <= 0 {
			return nil, fmt.Errorf("line %d: %q is not a week", n, f[0])
		}
		floor, err := strconv.ParseFloat(f[2], 64)
		if err != nil || math.IsNaN(floor) {
			return nil, fmt.Errorf("line %d: %q is not a number", n, f[2])
		}
		out = append(out, Floor{Week: week, Metric: f[1], Min: floor})
	}
	return out, sc.Err()
}

// Margins is, per metric, the mean over samples of (sample - rules baseline),
// where rulesWeeks[i] is the rules baseline scored on the days samples[i]
// reached (see OnDaysOf). Load is the share of the real plan's slots kept at
// its load, so a sample that drops a movement loses by it; direction is the
// share of compared rows that moved as the real plan did. A sample with nothing to score is left out of its metric's mean.
func Margins(samples, rulesWeeks []Backtest) map[string]float64 {
	mean := func(score func(Backtest) float64) float64 {
		sum, n := 0.0, 0
		for i, b := range samples {
			if d := score(b) - score(rulesWeeks[i]); !math.IsNaN(d) {
				sum += d
				n++
			}
		}
		return ratioF(sum, n)
	}
	return map[string]float64{
		MetricLoad:      mean(Backtest.SameLoadOfReal),
		MetricDirection: mean(Backtest.MoveMatch),
	}
}

// Gate checks the margins against the floors of one week and says, per floor,
// how it stands; failed is true when any floor is not met. A week with no floor
// fails: asking for a gate that checks nothing is a mistake.
func Gate(week int, floors []Floor, margins map[string]float64) (lines []string, failed bool) {
	for _, f := range floors {
		if f.Week != week {
			continue
		}
		got := margins[f.Metric]
		switch {
		case math.IsNaN(got):
			lines = append(lines, fmt.Sprintf("w%d %s: nothing to score, floor %+.2f", week, f.Metric, f.Min))
			failed = true
		case got < f.Min:
			lines = append(lines, fmt.Sprintf("w%d %s: %+.2f is below the floor %+.2f", week, f.Metric, got, f.Min))
			failed = true
		default:
			lines = append(lines, fmt.Sprintf("w%d %s: %+.2f, floor %+.2f", week, f.Metric, got, f.Min))
		}
	}
	if len(lines) == 0 {
		return []string{fmt.Sprintf("no floor for week %d", week)}, true
	}
	return lines, failed
}
