package main

import (
	"testing"

	"workouter-api/internal/eval"
	"workouter-api/internal/store"
)

func TestLoggedLoadFromGradesAnExposureCleanOrMissed(t *testing.T) {
	str := func(s string) *string { return &s }
	kg := func(x float64) *float64 { return &x }
	row := func(mod func(*store.Digest)) store.Digest {
		d := store.Digest{CarriedLoadKg: kg(20), PrescribedReps: str("8-10"), Reps: []int{10, 9, 8}, Implement: str("pin_stack")}
		mod(&d)
		return d
	}
	for _, c := range []struct {
		name   string
		row    store.Digest
		want   eval.LoggedLoad
		wantOK bool
	}{
		{"every set at or above the bottom", row(func(*store.Digest) {}), eval.LoggedLoad{Kg: 20, Implement: "pin_stack", Clean: true}, true},
		{"a set below the bottom", row(func(d *store.Digest) { d.Reps = []int{10, 8, 7} }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack"}, true},
		{"pain flagged", row(func(d *store.Digest) { d.PainFlag = true }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack"}, true},
		{"could not complete", row(func(d *store.Digest) { d.Incomplete = true }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack"}, true},
		{"called hard", row(func(d *store.Digest) { d.Difficulty = str("Hard") }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack"}, true},
		{"called moderate", row(func(d *store.Digest) { d.Difficulty = str("moderate") }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack", Clean: true}, true},
		{"implement not recorded", row(func(d *store.Digest) { d.Implement = nil }), eval.LoggedLoad{Kg: 20, Clean: true}, true},
		{"a single number is its own bottom", row(func(d *store.Digest) { d.PrescribedReps = str("12"); d.Reps = []int{12, 11, 12} }), eval.LoggedLoad{Kg: 20, Implement: "pin_stack"}, true},
		{"no range prescribed: cannot tell", row(func(d *store.Digest) { d.PrescribedReps = nil }), eval.LoggedLoad{}, false},
		{"no number in the range", row(func(d *store.Digest) { d.PrescribedReps = str("AMRAP") }), eval.LoggedLoad{}, false},
		{"no load carried", row(func(d *store.Digest) { d.CarriedLoadKg = nil }), eval.LoggedLoad{}, false},
		{"no sets", row(func(d *store.Digest) { d.Reps = nil }), eval.LoggedLoad{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := loggedLoadFrom(c.row)
			if got != c.want || ok != c.wantOK {
				t.Errorf("liftedFrom = %+v, %v; want %+v, %v", got, ok, c.want, c.wantOK)
			}
		})
	}
}
