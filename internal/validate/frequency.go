package validate

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"workouter-api/internal/workout"
)

// maxDaysPerMovement is how many days of a week one movement may be on. The
// trained weeks never put one on a third day, and a plan that does is a week of
// one movement and not enough of the others.
const maxDaysPerMovement = 2

// movementFrequency finds a movement prescribed on a third day of the week.
// Days are counted in day order, and the error sits at the slot on the day
// that goes past the limit, so the day being planned is the one told. A
// movement twice in one day is the duplicate check's and counts as one day.
func movementFrequency(ds []workout.PlanDay) []Finding {
	var out []Finding
	add := adder(&out)

	order := make([]int, len(ds))
	for i := range ds {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return ds[order[i]].DayNumber < ds[order[j]].DayNumber })

	onDays := map[string][]string{}
	for _, di := range order {
		d := ds[di]
		inDay := map[string]bool{}
		for ei, e := range d.Exercises {
			if e.PatternID == "" || inDay[e.PatternID] {
				continue
			}
			inDay[e.PatternID] = true
			days := append(onDays[e.PatternID], strconv.Itoa(d.DayNumber))
			onDays[e.PatternID] = days
			if len(days) > maxDaysPerMovement {
				add(Error, "frequency", fmt.Sprintf("day %d slot %d", d.DayNumber, ei+1),
					"%s is on %d days this week (days %s); a movement is trained at most twice a week",
					e.PatternID, len(days), strings.Join(days, ", "))
			}
		}
	}
	return out
}
