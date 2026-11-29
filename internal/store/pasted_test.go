package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"workouter-api/internal/workout"
)

const pastedDoc = `{"week":4,"note":"from the skill","days":[
	{"dayNumber":1,"label":"Push","tag":"a","exercises":[
		{"slotId":"stale-1","patternId":"seated_chest_press","targetSets":3,"targetReps":"8-10","targetWeightKg":22.5,"cue":"slow"},
		{"patternId":"pec_deck_fly","targetSets":3,"targetReps":"10-12","targetWeightKg":30}]},
	{"dayNumber":2,"exercises":[{"slotId":"stale-2","patternId":"leg_press","targetSets":3,"targetReps":"8","targetWeightKg":100}]}]}`

// slots is every slot id of a stored plan, in order.
func slots(t *testing.T, db *DB, week int) (ids []string, source string) {
	t.Helper()
	raw, source, err := db.WeekDoc(context.Background(), week, "plan")
	if err != nil {
		t.Fatal(err)
	}
	var p workout.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	for _, d := range p.Days {
		for _, e := range d.Exercises {
			ids = append(ids, e.SlotID)
		}
	}
	return ids, source
}

func historyOf(t *testing.T, db *DB, week int) (n int, source string) {
	t.Helper()
	err := db.Conn.QueryRow(context.Background(),
		`SELECT count(*), COALESCE(max(source), '') FROM week_history WHERE week = $1 AND kind = 'plan'`, week).Scan(&n, &source)
	if err != nil {
		t.Fatal(err)
	}
	return n, source
}

func TestAPastePlanReplacesAGeneratedWeek(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	day := workout.PlanDay{DayNumber: 1, Exercises: []workout.PlanExercise{{PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10"}}}
	if err := db.PutPlanDay(ctx, 4, day, ""); err != nil {
		t.Fatal(err)
	}
	old, _ := slots(t, db, 4)

	if err := db.PutPastedPlan(ctx, 4, []byte(pastedDoc)); err != nil {
		t.Fatal(err)
	}
	ids, source := slots(t, db, 4)
	if source != "pasted" || len(ids) != 3 {
		t.Fatalf("source %q, slots %v, want source pasted and 3 slots", source, ids)
	}
	seen := map[string]bool{old[0]: true, "stale-1": true, "stale-2": true}
	for _, id := range ids {
		if id == "" || seen[id] {
			t.Errorf("slot id %q is empty, kept from the paste or reused (%v), want a new unique id", id, ids)
		}
		seen[id] = true
	}
	if n, src := historyOf(t, db, 4); n != 1 || src != "generated" {
		t.Errorf("history: %d rows from %q, want 1 row from the generated plan", n, src)
	}
}

func TestAPasteReplacesAMigratedWeekToo(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO weeks (week, kind, source, doc) VALUES (4, 'plan', 'migrated', '{"week":4,"days":[{"dayNumber":1,"exercises":[]}]}')`); err != nil {
		t.Fatal(err)
	}
	if err := db.PutPastedPlan(ctx, 4, []byte(pastedDoc)); err != nil {
		t.Fatal(err)
	}
	if ids, source := slots(t, db, 4); source != "pasted" || len(ids) != 3 {
		t.Errorf("source %q, slots %v, want source pasted and 3 slots", source, ids)
	}
	if n, src := historyOf(t, db, 4); n != 1 || src != "migrated" {
		t.Errorf("history: %d rows from %q, want 1 row from the migrated plan", n, src)
	}
	// And a paste over a paste.
	if err := db.PutPastedPlan(ctx, 4, []byte(pastedDoc)); err != nil {
		t.Fatal(err)
	}
	if n, src := historyOf(t, db, 4); n != 2 || src != "pasted" {
		t.Errorf("history after a second paste: %d rows, newest source %q, want 2 rows, pasted", n, src)
	}
}

func TestTheAgentNeverWritesIntoAPastedWeek(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if err := db.PutPastedPlan(ctx, 4, []byte(pastedDoc)); err != nil {
		t.Fatal(err)
	}
	before, _, _ := db.WeekDoc(ctx, 4, "plan")
	day := workout.PlanDay{DayNumber: 2, Exercises: []workout.PlanExercise{{PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10"}}}
	if err := db.PutPlanDay(ctx, 4, day, "ease"); !errors.Is(err, ErrMigrated) {
		t.Fatalf("PutPlanDay on a pasted week: got err %v, want ErrMigrated", err)
	}
	after, source, _ := db.WeekDoc(ctx, 4, "plan")
	if string(before) != string(after) || source != "pasted" {
		t.Errorf("the pasted week changed: %s -> %s (%s), want it unchanged and source pasted", before, after, source)
	}
	if n, _ := historyOf(t, db, 4); n != 0 {
		t.Errorf("a refused write archived the plan: %d rows, want 0", n)
	}
}

func TestAPastedPlanKeepsWhatTheStructDoesNotKnow(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if err := db.PutPastedPlan(ctx, 4, []byte(pastedDoc)); err != nil {
		t.Fatal(err)
	}
	var note, tag, cue string
	var kg float64
	err := db.Conn.QueryRow(ctx, `
		SELECT doc->>'note', doc->'days'->0->>'tag', doc->'days'->0->'exercises'->0->>'cue',
			(doc->'days'->0->'exercises'->0->>'targetWeightKg')::float8
		FROM weeks WHERE week = 4 AND kind = 'plan'`).Scan(&note, &tag, &cue, &kg)
	if err != nil {
		t.Fatal(err)
	}
	if note != "from the skill" || tag != "a" || cue != "slow" || kg != 22.5 {
		t.Errorf("kept %q %q %q %v, want %q %q %q %v", note, tag, cue, kg, "from the skill", "a", "slow", 22.5)
	}
}

// A first run has no person row: reading it says so, and the first PUT is an
// insert.
func TestTheFirstProfileIsAnInsert(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Person(ctx, "default"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Person with no row: got err %v, want ErrNotFound", err)
	}
	first := `{"body":{"heightCm":180,"weightKg":80,"trainingAge":"two years"},"goals":["build strength"],"schedule":{"daysPerWeek":4,"split":["push","pull","legs","full","rest","rest","rest"],"sessionBudget":{"weekday":{"minutes":60},"saturday":{"minutes":90}}}}`
	if err := db.PutPerson(ctx, "default", []byte(first)); err != nil {
		t.Fatal(err)
	}
	got, err := db.Person(ctx, "default")
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	json.Unmarshal(got, &a)
	json.Unmarshal([]byte(first), &b)
	if ja, jb := mustJSON(a), mustJSON(b); ja != jb {
		t.Errorf("stored %s, want %s", ja, jb)
	}
}

func mustJSON(v any) string { raw, _ := json.Marshal(v); return string(raw) }
