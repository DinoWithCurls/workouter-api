package validate

import (
	"reflect"
	"testing"
)

func TestBlockedByForbidsOutright(t *testing.T) {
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
		if got := len(BlockedBy(c.id, c.week, c.cs)) > 0; got != c.want {
			t.Errorf("%s: BlockedBy(%s, week %d) non-empty = %v, want %v", c.name, c.id, c.week, got, c.want)
		}
	}
}

func TestBlockedByNamesTheIDsInOrder(t *testing.T) {
	ms := map[string]bool{"squat": true}
	cs := []Constraint{
		{ID: "zeta", Level: LevelBlock, Movements: ms, FromWeek: 5},
		{ID: "held", Level: LevelHold, Movements: ms, FromWeek: 5},
		{ID: "other", Level: LevelBlock, Movements: map[string]bool{"row": true}, FromWeek: 5},
		{ID: "later", Level: LevelBlock, Movements: ms, FromWeek: 7},
		{ID: "all", Level: LevelBlock, All: true, FromWeek: 6},
		{ID: "alpha", Level: LevelBlock, Movements: ms, FromWeek: 5},
	}
	for _, c := range []struct {
		id   string
		week int
		want []string
	}{
		{"squat", 5, []string{"zeta", "alpha"}},
		{"squat", 6, []string{"zeta", "all", "alpha"}},
		{"squat", 7, []string{"zeta", "later", "all", "alpha"}},
		{"squat", 0, []string{"zeta", "later", "all", "alpha"}},
		{"squat", 4, nil},
		{"row", 5, []string{"other"}},
		{"curl", 5, nil},
	} {
		if got := BlockedBy(c.id, c.week, cs); !reflect.DeepEqual(got, c.want) {
			t.Errorf("BlockedBy(%s, week %d) = %v, want %v", c.id, c.week, got, c.want)
		}
	}
	if got := BlockedBy("squat", 5, nil); got != nil {
		t.Errorf("BlockedBy with no constraints = %#v, want nil", got)
	}
}

// NextLoad answers through the same rule as the checks: a movement under a
// block has no load choices, and an unknown week fails closed.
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
