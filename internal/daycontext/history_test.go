package daycontext

import (
	"testing"

	"workouter-api/internal/store"
)

// A session says what its load was lifted on wherever that is not the
// movement's first listed implement, and says nothing where it is.
func TestSessionLineShowsTheImplementOnlyWhereItIsNotTheFirst(t *testing.T) {
	impls := []string{"dumbbell", "barbell", "pin_stack"}
	for _, c := range []struct {
		row  rowOpt
		want string
	}{
		{onImpl("dumbbell"), "w4d1 7.5 10"},
		{onImpl("pin_stack"), "w4d1 7.5@pin_stack 10"},
		{func(*store.Digest) {}, "w4d1 7.5 10"},
	} {
		if got := SessionLine(row("incline_chest_press", 4, 1, 7.5, []int{10}, "10-12", c.row), impls); got != c.want {
			t.Errorf("Session = %q, want %q", got, c.want)
		}
	}
}
