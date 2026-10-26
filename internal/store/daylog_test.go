package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestPutDayLog(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	day1 := `{"dayNumber": 1, "exercises": [{"patternId": "leg_press", "setsLogged": [{"reps": 10, "weightKg": 100}]}]}`

	if _, _, err := db.DayLog(ctx, 8, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty week: got err %v, want ErrNotFound", err)
	}
	if _, _, err := db.PutDayLog(ctx, 8, 1, []byte(day1), `"x"`); !errors.Is(err, ErrStale) {
		t.Errorf("If-Match on a day not stored: got err %v, want ErrStale", err)
	}
	tag, changed, err := db.PutDayLog(ctx, 8, 1, []byte(day1), "")
	if err != nil || !changed {
		t.Fatalf("first put: got changed=%v err=%v, want changed=true err=nil", changed, err)
	}
	if _, got, _ := db.DayLog(ctx, 8, 1); got != tag {
		t.Errorf("GET tag %s, want the PUT tag %s", got, tag)
	}

	// The same day again is a retry: no ETag needed, nothing changes.
	again, changed, err := db.PutDayLog(ctx, 8, 1, []byte(day1), "")
	if err != nil || changed || again != tag {
		t.Errorf("retry: got tag %s changed=%v err=%v, want tag %s changed=false err=nil", again, changed, err, tag)
	}

	day1b := `{"dayNumber": 1, "exercises": [{"patternId": "leg_press", "setsLogged": [{"reps": 10, "weightKg": 100}, {"reps": 9, "weightKg": 100}]}]}`
	if _, _, err := db.PutDayLog(ctx, 8, 1, []byte(day1b), ""); !errors.Is(err, ErrNoPrecondition) {
		t.Errorf("blind replace: got err %v, want ErrNoPrecondition", err)
	}
	if _, _, err := db.PutDayLog(ctx, 8, 1, []byte(day1b), `"stale"`); !errors.Is(err, ErrStale) {
		t.Errorf("stale replace: got err %v, want ErrStale", err)
	}
	tag2, changed, err := db.PutDayLog(ctx, 8, 1, []byte(day1b), tag)
	if err != nil || !changed || tag2 == tag {
		t.Fatalf("replace: got tag %s changed=%v err=%v, want a new tag, changed=true, err=nil", tag2, changed, err)
	}

	// Another day leaves day 1 alone; days stay in order.
	day3 := `{"dayNumber": 3, "exercises": []}`
	if _, _, err := db.PutDayLog(ctx, 8, 3, []byte(day3), ""); err != nil {
		t.Fatal(err)
	}
	day2 := `{"dayNumber": 2, "exercises": []}`
	if _, _, err := db.PutDayLog(ctx, 8, 2, []byte(day2), ""); err != nil {
		t.Fatal(err)
	}
	if _, got, _ := db.DayLog(ctx, 8, 1); got != tag2 {
		t.Errorf("day 1 changed when day 3 was stored: got tag %s, want %s", got, tag2)
	}
	raw, source, err := db.WeekDoc(ctx, 8, "log")
	if err != nil || source != "app" {
		t.Fatalf("week doc: got source %q err %v, want source app, err nil", source, err)
	}
	var doc struct {
		Week int `json:"week"`
		Days []struct {
			DayNumber int `json:"dayNumber"`
		} `json:"days"`
	}
	json.Unmarshal(raw, &doc)
	if doc.Week != 8 || len(doc.Days) != 3 || doc.Days[0].DayNumber != 1 || doc.Days[1].DayNumber != 2 || doc.Days[2].DayNumber != 3 {
		t.Errorf("week doc: got %s, want week 8 and days 1, 2, 3 in order", raw)
	}

	// Only the replaced version of day 1 was archived.
	var n int
	db.Conn.QueryRow(ctx, `SELECT count(*) FROM day_log_history WHERE week = 8 AND day = 1`).Scan(&n)
	if n != 1 {
		t.Errorf("%d archived versions of day 1, want 1", n)
	}
}

func TestPutDayLogKeepsAnExportedWeek(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	// A whole week from the app's export, with a field the store knows
	// nothing about.
	week := `{"week": 8, "exportedBy": "app 1.4", "days": [{"dayNumber": 1, "exercises": [], "mood": "ok"}, {"dayNumber": 2, "exercises": []}]}`
	if _, err := db.Conn.Exec(ctx, `INSERT INTO weeks (week, kind, source, doc) VALUES (8, 'log', 'app', $1::jsonb)`, week); err != nil {
		t.Fatal(err)
	}
	_, tag, err := db.DayLog(ctx, 8, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.PutDayLog(ctx, 8, 2, []byte(`{"dayNumber": 2, "exercises": [{"patternId": "a", "setsLogged": []}]}`), tag); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := db.WeekDoc(ctx, 8, "log")
	var doc map[string]any
	json.Unmarshal(raw, &doc)
	days := doc["days"].([]any)
	if doc["exportedBy"] != "app 1.4" || days[0].(map[string]any)["mood"] != "ok" {
		t.Errorf("the rest of the week changed: want exportedBy %q and day 1 mood %q in %s", "app 1.4", "ok", raw)
	}
}

func TestDaysOfANewWeekSentAtOnce(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for d := 1; d <= 6; d++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := db.PutDayLog(ctx, 9, d, []byte(fmt.Sprintf(`{"dayNumber": %d, "exercises": []}`, d)), "")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("got err %v, want nil", err)
		}
	}
	for d := 1; d <= 6; d++ {
		if _, _, err := db.DayLog(ctx, 9, d); err != nil {
			t.Errorf("day %d: got err %v, want nil", d, err)
		}
	}
}
