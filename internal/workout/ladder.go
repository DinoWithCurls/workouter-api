package workout

import "math"

// A ladder is the loads an implement can be set to: Rungs, ascending, and past
// the top one every BeyondStep when that is set. Heavier and lighter follow
// Inverted, since on an assist stack a smaller number is the heavier set.

// eps is how far apart two loads can be and still be the same one.
const eps = 1e-9

// On says whether w is a load the implement can be set to. A load past the top
// counts when it sits on the BeyondStep grid.
func (im Implement) On(w float64) bool {
	for _, r := range im.Rungs {
		if math.Abs(r-w) < eps {
			return true
		}
	}
	if im.BeyondStep > 0 && len(im.Rungs) > 0 {
		top := math.Inf(-1)
		for _, r := range im.Rungs {
			top = math.Max(top, r)
		}
		if w > top {
			steps := (w - top) / im.BeyondStep
			return math.Abs(steps-math.Round(steps)) < eps
		}
	}
	return false
}

// Next is the rung one step on from w: the next one up, or on an inverted
// ladder the next one down. Up past the top it lands on the BeyondStep grid.
// 0 when there is none.
func (im Implement) Next(w float64) float64 {
	if im.Inverted {
		best := 0.0
		for _, r := range im.Rungs {
			if r < w-eps && r > best {
				best = r
			}
		}
		return best
	}
	top := math.Inf(-1)
	for _, r := range im.Rungs {
		if r > w+eps {
			return r
		}
		top = math.Max(top, r)
	}
	if im.BeyondStep <= 0 || len(im.Rungs) == 0 {
		return 0
	}
	n := math.Floor((w-top)/im.BeyondStep+eps) + 1
	return top + n*im.BeyondStep
}

// Below is the rung one step lighter than w: the next one down, or on an
// inverted ladder the next one up. Past the top it is one BeyondStep from w. 0
// when there is none.
func (im Implement) Below(w float64) float64 {
	if im.Inverted {
		best := math.Inf(1)
		for _, r := range im.Rungs {
			if r > w+eps && r < best {
				best = r
			}
		}
		if !math.IsInf(best, 1) {
			return best
		}
		if im.BeyondStep > 0 && len(im.Rungs) > 0 {
			return w + im.BeyondStep
		}
		return 0
	}
	best, top := 0.0, math.Inf(-1)
	for _, r := range im.Rungs {
		if r < w-eps && r > best {
			best = r
		}
		top = math.Max(top, r)
	}
	if im.BeyondStep > 0 && len(im.Rungs) > 0 && w-im.BeyondStep > top+eps {
		return w - im.BeyondStep
	}
	return best
}

// AtLeast is the smallest load on the ladder that is at least min. Past the top
// it is the next BeyondStep from the top, or min itself when there is no step.
func (im Implement) AtLeast(min float64) float64 {
	top := 0.0
	for _, r := range im.Rungs {
		if r >= min-eps {
			return r
		}
		top = math.Max(top, r)
	}
	if im.BeyondStep <= 0 {
		return min
	}
	return top + math.Ceil((min-top)/im.BeyondStep-eps)*im.BeyondStep
}

// Steps is how many rungs heavier to is than from. A load that is not itself
// on the ladder still counts the rungs it passes. 0 when to is not heavier.
func (im Implement) Steps(from, to float64) int {
	if im.Inverted {
		from, to = to, from
	}
	if to <= from+eps || len(im.Rungs) == 0 {
		return 0
	}
	n := 0
	top := math.Inf(-1)
	for _, r := range im.Rungs {
		if r > from+eps && r <= to+eps {
			n++
		}
		top = math.Max(top, r)
	}
	if to > top+eps {
		if im.BeyondStep <= 0 {
			return n + 1
		}
		for v := top + im.BeyondStep; v <= to+eps; v += im.BeyondStep {
			if v > from+eps {
				n++
			}
		}
	}
	return n
}
