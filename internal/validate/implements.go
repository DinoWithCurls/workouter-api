package validate

import (
	"slices"

	"workouter-api/internal/workout"
)

// comparable says whether a prescribed load and a historical one are on the same
// ladder, and so whether the difference between them means anything.
//
// Skipping whenever the history's implement is unknown would switch every load
// comparison off almost everywhere, because most logged rows never recorded
// one. But a movement this gym can load only ONE way has no ambiguity -- an
// unrecorded implement on lat_pulldown can only have been the pin stack. So
// only a multi-ladder movement whose two sides cannot be confirmed to match is
// skipped.
func comparable(e workout.PlanExercise, last Carried, f Facts) bool {
	if last.Outgrown {
		return false
	}
	if len(f.MovementImplements[e.PatternID]) <= 1 {
		return true
	}
	return e.Implement != "" && last.Implement != "" && e.Implement == last.Implement
}

// effective turns a prescribed or logged number into the load it actually
// represents, which for an assist stack is not the number at all.
//
// The gym profile states it -- `inverted: true`, basis "Counterweight that
// makes the movement EASIER. It goes DOWN as you get stronger. This is not a
// load: the real load is bodyweight minus this number." A comparison that
// ignores it is backwards on the movements that use an assist stack: the step
// cap would flag 20 -> 25 assist, which is getting EASIER, and wave through
// 30 -> 20, which is a 16% jump in real load. `light` would demand LESS
// assistance under a pain issue, which is the movement getting harder.
//
// Converting here rather than branching inside every check is the whole point:
// there is one place that knows the stack is a counterweight, and every check
// downstream compares two numbers that mean the same thing.
//
// Deliberately NOT generalised to bodyweight-relative loads. A dumbbell calf
// raise is really bodyweight plus the dumbbell, and a push-up is some fraction
// of bodyweight that nobody here can name; going down that road means inventing
// numbers. The assist stack is different because the profile states the
// arithmetic exactly. ok is false when the conversion is needed and cannot be
// made, and a comparison that cannot be made is skipped, never guessed.
func effective(load float64, implement, patternID string, f Facts) (float64, bool) {
	im, name := resolveImplement(implement, patternID, f)
	if name == "" || !im.Inverted {
		return load, true
	}
	if f.BodyweightKg <= 0 {
		return 0, false
	}
	return f.BodyweightKg - load, true
}

// onAssistStack says whether a slot is on an inverted ladder. A refusal that
// compares effective loads must then print the numbers as the machine shows
// them and flip its direction words, since the model wrote assist, and "more"
// of it is lighter.
func onAssistStack(implement, patternID string, f Facts) bool {
	im, name := resolveImplement(implement, patternID, f)
	return name != "" && im.Inverted
}

// resolveImplement is the ladder a slot is on: the one it names, or the only one
// the movement has. A movement with several and no name is genuinely unknown.
func resolveImplement(implement, patternID string, f Facts) (workout.Implement, string) {
	if implement != "" {
		if im, ok := f.Implements[implement]; ok {
			return im, implement
		}
	}
	if names := f.MovementImplements[patternID]; len(names) == 1 {
		if im, ok := f.Implements[names[0]]; ok {
			return im, names[0]
		}
	}
	return workout.Implement{}, ""
}

// usable says whether an implement exists in this gym and this movement can be
// loaded on it. A movement the gym profile maps to nothing can take any
// implement that exists: there is no list for it to be off.
func usable(patternID, implement string, f Facts) bool {
	if _, ok := f.Implements[implement]; !ok {
		return false
	}
	legal := f.MovementImplements[patternID]
	return len(legal) == 0 || slices.Contains(legal, implement)
}
