package validate

import (
	"regexp"
	"strconv"
)

// repShape is every targetReps shape his real weeks use, and nothing the app
// would misread.
var repShape = regexp.MustCompile(`^\d+(\s*-\s*\d+)?(\s*(s|sec|secs|seconds|min|mins|minutes)|\s+each side)?$`)

var numbers = regexp.MustCompile(`\d+`)

// lastNumber is what the app's parseTargetReps prefills from a targetReps.
func lastNumber(r string) string {
	ns := numbers.FindAllString(r, -1)
	if len(ns) == 0 {
		return "no number at all"
	}
	return ns[len(ns)-1]
}

// downhill reports a range written high-low, which the app would prefill at
// its low end.
func downhill(r string) bool {
	ns := numbers.FindAllString(r, -1)
	if len(ns) != 2 {
		return false
	}
	lo, _ := strconv.Atoi(ns[0])
	hi, _ := strconv.Atoi(ns[1])
	return lo > hi
}
