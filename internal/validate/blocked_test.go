package validate

import "testing"

func TestBlocked(t *testing.T) {
	block := func(id string, from int, ms ...string) Constraint {
		c := Constraint{ID: id, Level: LevelBlock, FromWeek: from, Movements: map[string]bool{}}
		for _, m := range ms {
			c.Movements[m] = true
		}
		return c
	}
	all := Constraint{ID: "everything", Level: LevelBlock, All: true, FromWeek: 5}
	for _, c := range []struct {
		name string
		cs   []Constraint
		id   string
		week int
		want bool
	}{
		{"the week before it starts", []Constraint{block("knee", 5, "squat")}, "squat", 4, false},
		{"the week it starts", []Constraint{block("knee", 5, "squat")}, "squat", 5, true},
		{"a later week", []Constraint{block("knee", 5, "squat")}, "squat", 6, true},
		{"an unknown week fails closed", []Constraint{block("knee", 5, "squat")}, "squat", 0, true},
		{"another movement", []Constraint{block("knee", 5, "squat")}, "row", 6, false},
		{"another movement in an unknown week", []Constraint{block("knee", 5, "squat")}, "row", 0, false},
		{"everything, before it starts", []Constraint{all}, "row", 4, false},
		{"everything, the week it starts", []Constraint{all}, "row", 5, true},
		{"everything, an unknown week", []Constraint{all}, "row", 0, true},
		{"a hold that applies", []Constraint{{ID: "h", Level: LevelHold, All: true, FromWeek: 5}}, "squat", 6, false},
		{"a hold on the movement", []Constraint{{ID: "h", Level: LevelHold, Movements: map[string]bool{"squat": true}, FromWeek: 5}}, "squat", 6, false},
		{"a light constraint that applies", []Constraint{{ID: "l", Level: LevelLight, Movements: map[string]bool{"squat": true}, FromWeek: 5}}, "squat", 6, false},
		{"a block naming nothing", []Constraint{block("knee", 5)}, "squat", 6, false},
		{"none", nil, "squat", 6, false},
		{"the second of two", []Constraint{block("a", 5, "row"), block("b", 5, "squat")}, "squat", 5, true},
		{"the first starts later than the second", []Constraint{block("a", 6, "squat"), block("b", 5, "squat")}, "squat", 5, true},
	} {
		f := gym()
		f.Constraints = c.cs
		if got := blocked(c.id, c.week, f); got != c.want {
			t.Errorf("%s: blocked(%s, week %d) = %v, want %v", c.name, c.id, c.week, got, c.want)
		}
	}
}

// NextLoad keeps its own copy of the rule: a movement under a block has no
// load choices, and an unknown week fails closed.
func TestNextLoadUnderABlockFromWeekFive(t *testing.T) {
	for _, c := range []struct {
		week int
		want bool
	}{{4, true}, {5, false}, {6, false}, {0, false}} {
		f := gym()
		f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30}}
		f.Constraints = []Constraint{{ID: "knee", Level: LevelBlock, Movements: map[string]bool{"lat_pulldown": true}, FromWeek: 5}}
		if _, ok := NextLoad("lat_pulldown", c.week, f); ok != c.want {
			t.Errorf("NextLoad(lat_pulldown, week %d) under a block from week 5: ok = %v, want %v", c.week, ok, c.want)
		}
	}
	f := gym()
	f.LastCarried = map[string]Carried{"lat_pulldown": {LoadKg: 30}}
	f.Constraints = []Constraint{{ID: "all", Level: LevelBlock, All: true, FromWeek: 5}}
	if _, ok := NextLoad("lat_pulldown", 4, f); !ok {
		t.Error("NextLoad before an everything block starts: ok = false, want true")
	}
	if _, ok := NextLoad("lat_pulldown", 5, f); ok {
		t.Error("NextLoad under an everything block: ok = true, want false")
	}
}
