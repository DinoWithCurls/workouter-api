package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAddBodyweight(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO person (id, profile, source) VALUES ('me', $1::jsonb, 'file')`,
		`{"body": {"heightCm": 180, "weightKg": 90, "trainingAge": "a year"}, "goals": ["strength"]}`); err != nil {
		t.Fatal(err)
	}
	profile := func() (kg float64, goals string, versions int) {
		t.Helper()
		if err := db.Conn.QueryRow(ctx, `SELECT (profile->'body'->>'weightKg')::float8, profile->'goals'->>0 FROM person WHERE id = 'me'`).Scan(&kg, &goals); err != nil {
			t.Fatal(err)
		}
		if err := db.Conn.QueryRow(ctx, `SELECT count(*) FROM person_history WHERE id = 'me'`).Scan(&versions); err != nil {
			t.Fatal(err)
		}
		return
	}
	at := time.Date(2026, 10, 8, 7, 30, 0, 0, time.UTC)

	added, latest, err := db.AddBodyweight(ctx, "me", Reading{Kg: 90.5, MeasuredAt: at})
	if err != nil || !added || !latest {
		t.Fatalf("first: %v %v %v", added, latest, err)
	}
	if kg, goals, versions := profile(); kg != 90.5 || goals != "strength" || versions != 1 {
		t.Errorf("profile after the first reading: %v kg, goals %q, %d kept", kg, goals, versions)
	}

	// A retry changes nothing; another weight at the same moment is refused.
	if added, latest, err := db.AddBodyweight(ctx, "me", Reading{Kg: 90.5, MeasuredAt: at}); err != nil || added || latest {
		t.Errorf("retry: %v %v %v", added, latest, err)
	}
	if _, _, err := db.AddBodyweight(ctx, "me", Reading{Kg: 91, MeasuredAt: at}); !errors.Is(err, ErrReadingTaken) {
		t.Errorf("same moment, other weight: %v", err)
	}

	// One entered late is kept but leaves the profile alone.
	if added, latest, err := db.AddBodyweight(ctx, "me", Reading{Kg: 92, MeasuredAt: at.Add(-48 * time.Hour)}); err != nil || !added || latest {
		t.Errorf("older: %v %v %v", added, latest, err)
	}
	if kg, _, versions := profile(); kg != 90.5 || versions != 1 {
		t.Errorf("profile after an older reading: %v kg, %d kept", kg, versions)
	}

	if _, latest, err := db.AddBodyweight(ctx, "me", Reading{Kg: 89, MeasuredAt: at.Add(24 * time.Hour)}); err != nil || !latest {
		t.Fatalf("newer: %v %v", latest, err)
	}
	if kg, _, versions := profile(); kg != 89 || versions != 2 {
		t.Errorf("profile after a newer reading: %v kg, %d kept", kg, versions)
	}

	got, err := db.Bodyweight(ctx, "me", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kg != 89 || got[1].Kg != 90.5 || !got[1].MeasuredAt.Equal(at) {
		t.Errorf("latest two: %+v", got)
	}

	if _, _, err := db.AddBodyweight(ctx, "me", Reading{Kg: 400, MeasuredAt: at.Add(time.Hour)}); err == nil {
		t.Error("400 kg was stored")
	}
}
