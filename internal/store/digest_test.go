package store

import (
	"context"
	"slices"
	"testing"
)

func TestDigestLaterRoundTrips(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name) VALUES ('leg_press', 'quads', 'Leg Press')`); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceDigests(ctx, 0, []Digest{
		{Week: 1, MovementID: "leg_press"},
		{Week: 2, MovementID: "leg_press", Later: true},
	}); err != nil {
		t.Fatal(err)
	}
	h, err := db.History(ctx, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := h["leg_press"]
	if len(rows) != 2 || rows[0].Later || !rows[1].Later {
		t.Errorf("later by week: got %+v, want only week 2", rows)
	}
}

func TestReplaceDigestsDeletesWhatIsNoLongerDerived(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name) VALUES
		('leg_press', 'quads', 'Leg Press'), ('face_pull', 'rear delts', 'Face Pull')`); err != nil {
		t.Fatal(err)
	}
	kg := func(f float64) *float64 { return &f }
	put := func(upTo int, gs ...Digest) {
		t.Helper()
		if err := db.ReplaceDigests(ctx, upTo, gs); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() []string {
		t.Helper()
		h, err := db.History(ctx, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for m, gs := range h {
			for _, g := range gs {
				out = append(out, m+"@"+string(rune('0'+g.Week)))
			}
		}
		slices.Sort(out)
		return out
	}

	put(0,
		Digest{Week: 1, MovementID: "leg_press", CarriedLoadKg: kg(100)},
		Digest{Week: 2, MovementID: "leg_press", CarriedLoadKg: kg(105)},
		Digest{Week: 2, MovementID: "face_pull", CarriedLoadKg: kg(20)},
		Digest{Week: 3, MovementID: "face_pull", CarriedLoadKg: kg(25)},
	)
	// Week 2's face pull was taken out of the log, week 3 removed.
	put(0,
		Digest{Week: 1, MovementID: "leg_press", CarriedLoadKg: kg(100)},
		Digest{Week: 2, MovementID: "leg_press", CarriedLoadKg: kg(107.5)},
	)
	if got, want := rows(), []string{"leg_press@1", "leg_press@2"}; !slices.Equal(got, want) {
		t.Fatalf("after a full rebuild: got %v, want %v", got, want)
	}
	h, _ := db.History(ctx, 10, 0)
	for _, g := range h["leg_press"] {
		if g.Week == 2 && (g.CarriedLoadKg == nil || *g.CarriedLoadKg != 107.5) {
			t.Errorf("week 2 leg press not replaced: got %v, want 107.5", g.CarriedLoadKg)
		}
	}

	// A rebuild up to week 1 leaves later weeks alone.
	put(1, Digest{Week: 1, MovementID: "face_pull", CarriedLoadKg: kg(20)})
	if got, want := rows(), []string{"face_pull@1", "leg_press@2"}; !slices.Equal(got, want) {
		t.Fatalf("after a rebuild up to week 1: got %v, want %v", got, want)
	}

	// A row past upTo is refused and nothing changes.
	if err := db.ReplaceDigests(ctx, 1, []Digest{{Week: 2, MovementID: "face_pull"}}); err == nil {
		t.Fatal("a week-2 row in a rebuild up to week 1 was accepted: got err nil, want an error")
	}
	if got, want := rows(), []string{"face_pull@1", "leg_press@2"}; !slices.Equal(got, want) {
		t.Fatalf("a refused rebuild changed the table: got %v, want %v", got, want)
	}
}
