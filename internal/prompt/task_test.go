package prompt

import (
	"regexp"
	"strings"
	"testing"
)

// The output shape must not carry a prescription. A concrete movement or load
// in it is one the model can copy, and a copied slot cannot be told apart from
// one it read out of the history -- which is what the example did until
// 2026-09-15, with his real week 6 day 1 slot.
func TestTaskShapeCarriesNoPrescription(t *testing.T) {
	task := Task(7)
	if regexp.MustCompile(`"targetWeightKg":\s*[0-9]`).MatchString(task) {
		t.Errorf("the task's shape prescribes a load:\n%s", task)
	}
	if regexp.MustCompile(`"patternId":\s*"[a-z_]+"`).MatchString(task) {
		t.Errorf("the task's shape names a real movement:\n%s", task)
	}
	if !strings.Contains(task, `"week":7`) {
		t.Errorf("the task's shape lost the week it asks for:\n%s", task)
	}
}
