package validate

import "testing"

func TestNotesCatchesAMissingSlotAWrongWeightAndAStrayKey(t *testing.T) {
	f := NoteFacts{
		Slots: []string{"d1s1", "d1s2"},
		Kg:    map[string][]float64{"d1s1": {20, 25, 30}, "d1s2": {5}},
	}
	fs := Notes("Order as listed. Pressing holds this week.", map[string]string{
		"d1s1": "Up from 20 to 25kg: 12/12/12 and you called it easy.",
		"d1s9": "stray",
	}, f)
	want := map[string]bool{"d1s2": false, "d1s9": false}
	for _, x := range fs {
		if _, ok := want[x.Where]; ok {
			want[x.Where] = true
		}
		if x.Where == "d1s1" {
			t.Errorf("d1s1 is a good note, got %v", x)
		}
	}
	for k, seen := range want {
		if !seen {
			t.Errorf("no finding for %s", k)
		}
	}

	fs = Notes("Order as listed.", map[string]string{
		"d1s1": "Go to 35kg today.",
		"d1s2": "A 5kg dumbbell in each hand.",
	}, f)
	if Errors(fs) != 1 || fs[0].Where != "d1s1" {
		t.Errorf("want exactly the invented 35kg flagged, got %v", fs)
	}
}

func TestNotesCapsLength(t *testing.T) {
	long := ""
	for i := 0; i < MaxNoteWords+1; i++ {
		long += "word "
	}
	fs := Notes("", map[string]string{"d1s1": long}, NoteFacts{Slots: []string{"d1s1"}})
	if Errors(fs) != 2 {
		t.Errorf("want an empty coachNotes and a long note, got %v", fs)
	}
}
