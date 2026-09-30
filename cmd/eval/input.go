package main

import (
	"encoding/json"
	"fmt"
	"os"

	"workouter-api/internal/agent"
	"workouter-api/internal/model"
)

// loadDays reads an agent run (the days it got accepted), a plan file, or a
// bare array of days.
func loadDays(path string) ([]model.PlanDay, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// An agent run (runs/*-agent-*.json): the days it got accepted.
	var run []agent.Day
	if err := json.Unmarshal(b, &run); err == nil && len(run) > 0 && len(run[0].Turns) > 0 {
		var out []model.PlanDay
		for _, d := range run {
			if d.Accepted {
				out = append(out, d.Day)
			}
		}
		return out, nil
	}
	var p model.Plan
	if err := json.Unmarshal(b, &p); err == nil && len(p.Days) > 0 {
		return p.Days, nil
	}
	var days []model.PlanDay
	if err := json.Unmarshal(b, &days); err == nil && len(days) > 0 {
		return days, nil
	}
	return nil, fmt.Errorf("%s: neither a plan nor a list of days", path)
}
