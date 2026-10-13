package validate

import (
	"math"
	"strings"

	"workouter-api/internal/model"
)

// LoadChoice is a logged movement's loads as the checks read them: the last
// load, one step on from it, and whether going below the last load is refused.
// The model given only the history steps off the ladder and drops loads with
// no reason, and each refusal costs a whole repair turn.
type LoadChoice struct {
	Implement string
	Inverted  bool
	Last      float64
	// Up is one rung on from the week's top load, up a ladder and down an
	// assist stack. 0 when a constraint or rule 4 holds the load, or the ladder
	// has no next rung.
	Up float64
	// Down is one rung below Last: down a ladder, up an assist stack. 0 when
	// the ladder has none below. A lighter week takes it.
	Down float64
	// Floor says the reduction check refuses a load below Last (on an assist
	// stack, more assist than Last).
	Floor bool
}

// NextLoad is LoadChoice for one movement in week. ok is false for a movement
// with no comparable history, or one that is blocked.
func NextLoad(id string, week int, f Facts) (LoadChoice, bool) {
	last, known := f.LastCarried[id]
	if !known || last.Outgrown {
		return LoadChoice{}, false
	}
	// An unrecorded implement is the movement's first, as the history legend
	// reads it.
	named := last.Implement
	if names := f.MovementImplements[id]; named == "" && len(names) > 0 {
		named = names[0]
	}
	im, name := resolveImplement(named, id, f)
	if name == "" || !usable(id, name, f) {
		return LoadChoice{}, false
	}
	lc := LoadChoice{Implement: name, Inverted: im.Inverted, Last: last.LoadKg, Down: rungBelow(last.LoadKg, im)}

	limited, light := false, false
	if h, ok := f.HeldAt[id]; ok && (week <= 0 || h.SinceWeek < week) {
		limited = true
	}
	for _, c := range f.Constraints {
		if !c.Applies(id) || (week > 0 && c.FromWeek > week) {
			continue
		}
		if c.Level == LevelBlock {
			return LoadChoice{}, false
		}
		limited = true
		light = light || c.Level == LevelLight
	}
	if !limited {
		base := last.LoadKg
		if !im.Inverted && last.TopKg > base {
			base = last.TopKg
		}
		lc.Up = nextRung(base, im)
	}
	lc.Floor = !light && !last.Pain && !last.Incomplete && !strings.EqualFold(last.Difficulty, "hard")
	return lc, true
}

// nextRung is the rung one step on from w: the next one up, or on an inverted
// ladder the next one down. 0 when there is none.
func nextRung(w float64, im model.Implement) float64 {
	const eps = 1e-9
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

// rungBelow is the rung one step lighter than w: the next one down, or on an
// inverted ladder the next one up. 0 when there is none.
func rungBelow(w float64, im model.Implement) float64 {
	const eps = 1e-9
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
		// Past the top the ladder goes on in BeyondStep.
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
	// Past the top the ladder goes on in BeyondStep.
	if im.BeyondStep > 0 && len(im.Rungs) > 0 && w-im.BeyondStep > top+eps {
		return w - im.BeyondStep
	}
	return best
}
