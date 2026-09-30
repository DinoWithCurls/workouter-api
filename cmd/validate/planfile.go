package main

import (
	"encoding/json"
	"fmt"
	"os"

	"workouter-api/internal/model"
)

// loadPlanFile reads a plan in the app's schema.
func loadPlanFile(path string) (model.Plan, error) {
	var p model.Plan
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}
