package validate

import (
	"strings"
	"testing"

	"workouter-api/internal/workout"
)

// The refusals below compare effective loads (bodyweight less the assist). The
// model wrote assist numbers and reads "more" of them as lighter, so on an
// assist stack each message must carry the numbers as written and flip its
// direction words; on a plain implement the wording is the old one, exactly.

// messageOf is the message of the one finding for check, or fails.
func messageOf(t *testing.T, fs []Finding, check string) string {
	t.Helper()
	var msgs []string
	for _, x := range fs {
		if x.Check == check {
			msgs = append(msgs, x.Message)
		}
	}
	if len(msgs) != 1 {
		t.Fatalf("%d %s findings, want 1: %v", len(msgs), check, fs)
	}
	return msgs[0]
}

// wordedAs asserts the whole message, and that none of the effective numbers
// (80kg bodyweight less the assist) leaked into it.
func wordedAs(t *testing.T, got, want string, effective ...string) {
	t.Helper()
	if got != want {
		t.Errorf("message:\n got %q\nwant %q", got, want)
	}
	for _, e := range effective {
		if strings.Contains(got, e) {
			t.Errorf("message carries the effective load %q: %q", e, got)
		}
	}
}

func assistFacts() Facts {
	f := holdFacts(nil)
	f.Constraints = nil
	return f
}

func TestTheHoldRefusalOnAnAssistStackSpeaksInAssist(t *testing.T) {
	f := assistFacts()
	f.Constraints = []Constraint{{ID: "hold-all", Level: LevelHold, All: true, FromWeek: 7}}
	f.LastCarried = map[string]Carried{"assisted_pullup": {LoadKg: 20, HoldKg: 15, Implement: "assist_stack"}}
	// 10kg of assist is a 70kg load against a 65kg ceiling.
	p := slot(7, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(10), Implement: "assist_stack"})
	wordedAs(t, messageOf(t, Plan(p, 7, f), "constraint"),
		"assisted_pullup at 10kg of assist is less assist than the 15kg of assist it is held at (less assist is heavier); hold-all holds it",
		"70kg", "65kg")
}

func TestTheLightRefusalOnAnAssistStackSpeaksInAssist(t *testing.T) {
	light := func(id string) []Constraint {
		return []Constraint{{ID: "shoulder", Level: LevelLight, FromWeek: 6, Movements: map[string]bool{id: true}}}
	}
	t.Run("assist stack", func(t *testing.T) {
		f := assistFacts()
		f.Constraints = light("assisted_pullup")
		f.LastCarried = map[string]Carried{"assisted_pullup": {LoadKg: 20, Implement: "assist_stack"}}
		// 15kg of assist is a 65kg load, heavier than the 60kg last carried.
		p := slot(7, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(15), Implement: "assist_stack"})
		wordedAs(t, messageOf(t, Plan(p, 7, f), "constraint"),
			"assisted_pullup at 15kg of assist is not more assist than the 20kg of assist last carried; shoulder asks for lighter (more assist)",
			"65kg", "60kg")
	})
	t.Run("plain", func(t *testing.T) {
		f := assistFacts()
		f.Constraints = light("lat_pulldown")
		f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30, Implement: "pin_stack"}}
		p := slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(30), Implement: "pin_stack"})
		wordedAs(t, messageOf(t, Plan(p, 7, f), "constraint"),
			"lat_pulldown at 30kg is not lighter than the 30kg last carried; shoulder asks for lighter")
	})
}

func TestThePainOverrideRefusalOnAnAssistStackSpeaksInAssist(t *testing.T) {
	t.Run("assist stack", func(t *testing.T) {
		f := assistFacts()
		f.HeldAt = map[string]Hold{"assisted_pullup": {LoadKg: 20, SinceWeek: 5}}
		// 10kg of assist is a 70kg load against the 60kg carried under the issue.
		p := slot(7, workout.PlanExercise{PatternID: "assisted_pullup", TargetWeightKg: kgp(10), Implement: "assist_stack"})
		wordedAs(t, messageOf(t, Plan(p, 7, f), "pain-override"),
			"assisted_pullup at 10kg of assist is less assist than the 20kg of assist last carried (heavier), under an open issue reported in week 5",
			"70kg", "60kg")
	})
	t.Run("plain", func(t *testing.T) {
		f := assistFacts()
		f.HeldAt = map[string]Hold{"lat_pulldown": {LoadKg: 20, SinceWeek: 5}}
		p := slot(7, workout.PlanExercise{PatternID: "lat_pulldown", TargetWeightKg: kgp(25), Implement: "pin_stack"})
		wordedAs(t, messageOf(t, Plan(p, 7, f), "pain-override"),
			"lat_pulldown at 25kg is above the 20kg last carried, under an open issue reported in week 5")
	})
}

func TestTheMidWeekRiseRefusalOnAnAssistStackSpeaksInAssist(t *testing.T) {
	twoDays := func(id, impl string, first, second float64) workout.Plan {
		day := func(n int, w float64) workout.PlanDay {
			return workout.PlanDay{DayNumber: n, Exercises: []workout.PlanExercise{{
				PatternID: id, TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kgp(w), Implement: impl,
			}}}
		}
		return workout.Plan{Week: 7, Days: []workout.PlanDay{day(2, first), day(5, second)}}
	}
	t.Run("assist stack", func(t *testing.T) {
		// 30kg then 20kg of assist is a 50kg load rising to 60kg.
		p := twoDays("assisted_pullup", "assist_stack", 30, 20)
		wordedAs(t, messageOf(t, Plan(p, 7, assistFacts()), "mid-week-rise"),
			"assisted_pullup is 20kg of assist here and 30kg of assist on day 2; less assist is a rise, and a load rises between weeks, not inside one",
			"50kg", "60kg")
	})
	t.Run("plain", func(t *testing.T) {
		p := twoDays("lat_pulldown", "pin_stack", 25, 30)
		wordedAs(t, messageOf(t, Plan(p, 7, assistFacts()), "mid-week-rise"),
			"lat_pulldown is 30kg here and 25kg on day 2; a load rises between weeks, not inside one")
	})
}
