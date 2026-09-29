package agent

import (
	"fmt"

	"workouter-api/internal/model"
	"workouter-api/internal/validate"
)

// Fill sets the implement on every slot whose movement loads only one way.
//
// That field carries no decision -- a seated leg curl is a pin stack whatever a
// reply says -- and what is mechanical is code's (§6). Both pair-built weeks on
// 2026-09-15 named plate_loaded for seated_leg_curl, which loads only on a pin
// stack; it was four of their five errors. A movement with a real choice of
// implement is left to the model and to the validator.
func Fill(days []model.PlanDay, f validate.Facts) []string {
	var changed []string
	for di := range days {
		for ei := range days[di].Exercises {
			e := &days[di].Exercises[ei]
			if legal := f.MovementImplements[e.PatternID]; len(legal) == 1 && e.Implement != legal[0] {
				changed = append(changed, fmt.Sprintf("day %d slot %d %s: %q -> %s",
					days[di].DayNumber, ei+1, e.PatternID, e.Implement, legal[0]))
				e.Implement = legal[0]
			}
		}
	}
	return changed
}
