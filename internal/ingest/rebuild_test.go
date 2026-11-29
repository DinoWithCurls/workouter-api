package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"workouter-api/internal/store"
	"workouter-api/internal/testdb"
	"workouter-api/internal/workout"
)

// newDB is a migrated database holding a small hand-written library: seven
// movements over four implements, one of them an assist stack.
func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, ctx := store.New(testdb.New(t)), context.Background()
	for _, im := range []struct {
		id       string
		inverted bool
	}{{"plate_loaded", false}, {"dumbbell", false}, {"pin_stack", false}, {"assist_stack", true}} {
		if _, err := db.Conn.Exec(ctx, `INSERT INTO implements (id, label, basis, inverted) VALUES ($1, $1, 'total', $2)`, im.id, im.inverted); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range []struct {
		id    string
		impls []string
	}{
		{"leg_press", []string{"plate_loaded"}},
		{"curl", []string{"dumbbell", "plate_loaded"}},
		{"face_pull", []string{"pin_stack"}},
		{"lateral_raise", []string{"dumbbell"}},
		{"assisted_pull", []string{"assist_stack"}},
		{"shrug", []string{"dumbbell"}},
		{"pushdown", []string{"pin_stack"}},
	} {
		if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, implements) VALUES ($1, 'm', $1, $2)`, m.id, m.impls); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// putRaw stores a week's document as given, valid for jsonb or not for the model.
func putRaw(t *testing.T, db *store.DB, week int, kind, doc string) {
	t.Helper()
	if _, err := db.Conn.Exec(context.Background(), `
		INSERT INTO weeks (week, kind, doc) VALUES ($1, $2, $3::jsonb)
		ON CONFLICT (week, kind) DO UPDATE SET doc = EXCLUDED.doc`, week, kind, doc); err != nil {
		t.Fatal(err)
	}
}

// put stores a plan or a log, replacing the one the week already has.
func put(t *testing.T, db *store.DB, week int, kind string, doc any) {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	putRaw(t, db, week, kind, string(raw))
}

// sets is working sets at one load, one per rep count.
func sets(load float64, reps ...int) []workout.LoggedSet {
	out := make([]workout.LoggedSet, len(reps))
	for i, r := range reps {
		out[i] = workout.LoggedSet{WeightKg: kg(load), Reps: r}
	}
	return out
}

// lift is a week with one planned slot on day 1, done at the target, as 10/9/8.
func lift(t *testing.T, db *store.DB, week int, pattern string, load float64, impl string) {
	t.Helper()
	slot := fmt.Sprintf("w%d-%s", week, pattern)
	put(t, db, week, "plan", workout.Plan{Week: week, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: slot, PatternID: pattern, TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(load), Implement: impl}}}}})
	put(t, db, week, "log", workout.Log{Week: week, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: slot, PatternID: pattern, SetsLogged: sets(load, 10, 9, 8), Implement: impl}}}}})
}

func rebuild(t *testing.T, db *store.DB, upTo int, dryRun bool) Counts {
	t.Helper()
	c, err := Rebuild(context.Background(), db, upTo, dryRun)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// rows is every stored digest as a show line, by week then movement.
func rows(t *testing.T, db *store.DB) []string {
	t.Helper()
	hist, err := db.History(context.Background(), 1000, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all []store.Digest
	for _, ds := range hist {
		all = append(all, ds...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Week != all[j].Week {
			return all[i].Week < all[j].Week
		}
		return all[i].MovementID < all[j].MovementID
	})
	out := make([]string, len(all))
	for i, g := range all {
		out[i] = show(g)
	}
	return out
}

// show is a digest as one line carrying every field, "-" where it is nil.
func show(g store.Digest) string {
	num := func(f *float64) string {
		if f == nil {
			return "-"
		}
		return fmt.Sprintf("%g", *f)
	}
	text := func(s *string) string {
		if s == nil {
			return "-"
		}
		return *s
	}
	day, slope, note := "-", "-", "-"
	if g.Day != nil {
		day = fmt.Sprint(*g.Day)
	}
	if g.RepSlope != nil {
		slope = fmt.Sprintf("%.3f", *g.RepSlope)
	}
	if g.Note != nil {
		note = fmt.Sprintf("%q", *g.Note)
	}
	return fmt.Sprintf("w%d %s d%s load=%s top=%s impl=%s reps=%v diff=%s note=%s pw=%s pr=%s drop=%t later=%t pain=%t site=%s slope=%s n=%d v=%d outgrown=%t incomplete=%t offplan=%t",
		g.Week, g.MovementID, day, num(g.CarriedLoadKg), num(g.TopLoadKg), text(g.Implement), g.Reps, text(g.Difficulty), note,
		num(g.PrescribedWeightKg), text(g.PrescribedReps), g.Dropped, g.Later, g.PainFlag, text(g.PainSite), slope,
		g.Exposures, g.DigestVersion, g.ImplementOutgrown, g.Incomplete, g.OffPlan)
}

// showCounts is a Counts as one line carrying every field.
func showCounts(c Counts) string {
	return fmt.Sprintf("written=%d skipped=%d swapped=%d dropped=%d collapsed=%d outcome=%d withImpl=%d orphans=%v unknown=%v outgrown=%v pains=%q",
		c.Written, c.Skipped, c.Swapped, c.Dropped, c.Collapsed, c.OutcomeInDifficulty, c.WithImplement,
		c.Orphans, c.UnknownImplements, c.Outgrown, c.Pains)
}

func sameLines(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got:\n  %s\nwant:\n  %s", what, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func sameCounts(t *testing.T, c Counts, want string) {
	t.Helper()
	if got := showCounts(c); got != want {
		t.Errorf("counts:\n got: %s\nwant: %s", got, want)
	}
}

func TestRebuildWritesARowForEachMovementsWeek(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "w1-lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
		{SlotID: "w1-fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(30), Implement: "pin_stack"},
	}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "w1-lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), PerformedOrder: 1, Difficulty: "hard", Notes: "slow eccentric"},
		{SlotID: "w1-fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 9), PerformedOrder: 2, Implement: "pin_stack"},
	}}}})
	// Week 2: leg press on two days (heavy, then light at 90 after a 95 first set),
	// the light day's log naming no implement. Its last set is under the plan's 95,
	// so the row is that day's, not the heavy one.
	put(t, db, 2, "plan", workout.Plan{Week: 2, Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: "w2-lp1", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(105), Implement: "plate_loaded"},
			{SlotID: "w2-fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
		}},
		{DayNumber: 3, Exercises: []workout.PlanExercise{
			{SlotID: "w2-lp3", PatternID: "leg_press", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(95), Implement: "plate_loaded"},
		}},
	}})
	put(t, db, 2, "log", workout.Log{Week: 2, Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "w2-lp1", PatternID: "leg_press", SetsLogged: sets(105, 10, 10, 9), PerformedOrder: 1, Difficulty: "hard", Notes: "felt heavy", Implement: "plate_loaded"},
			{SlotID: "w2-fp", PatternID: "face_pull", SetsLogged: sets(20, 12), PerformedOrder: 2, Difficulty: "moderate"},
		}},
		{DayNumber: 3, Exercises: []workout.LogExercise{
			{SlotID: "w2-lp3", PatternID: "leg_press", PerformedOrder: 2, Difficulty: "easy", Notes: "easier today",
				SetsLogged: []workout.LoggedSet{{WeightKg: kg(95), Reps: 10}, {WeightKg: kg(90), Reps: 9}, {WeightKg: kg(90), Reps: 8}}},
		}},
	}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 face_pull d1 load=25 top=25 impl=pin_stack reps=[12 12 9] diff=- note=- pw=30 pr=12-15 drop=false later=false pain=false site=- slope=-1.500 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=hard note="slow eccentric" pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 face_pull d1 load=20 top=20 impl=pin_stack reps=[12] diff=moderate note=- pw=25 pr=12-15 drop=true later=false pain=false site=- slope=- n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 leg_press d3 load=90 top=105 impl=plate_loaded reps=[10 9 8] diff=easy note="felt heavy | easier today" pw=95 pr=10-12 drop=true later=true pain=false site=- slope=-1.000 n=2 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=4 skipped=0 swapped=0 dropped=2 collapsed=1 outcome=0 withImpl=4 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildUpToLeavesLaterWeeksAlone(t *testing.T) {
	db := newDB(t)
	for w, load := range map[int]float64{1: 100, 2: 105, 3: 110} {
		lift(t, db, w, "leg_press", load, "plate_loaded")
	}
	sameCounts(t, rebuild(t, db, 0, false), `written=3 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=3 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)

	// Week 3 would now be a drop; a rebuild up to 2 does not look.
	lift(t, db, 2, "leg_press", 102.5, "plate_loaded")
	lift(t, db, 3, "leg_press", 90, "plate_loaded")
	c := rebuild(t, db, 2, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 leg_press d1 load=102.5 top=102.5 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w3 leg_press d1 load=110 top=110 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildUpToOnAFreshStoreWritesNoLaterWeek(t *testing.T) {
	db := newDB(t)
	for w, load := range map[int]float64{1: 100, 2: 105, 3: 110} {
		lift(t, db, w, "leg_press", load, "plate_loaded")
	}
	c := rebuild(t, db, 2, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 leg_press d1 load=105 top=105 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildDryRunCountsAndWritesNothing(t *testing.T) {
	db := newDB(t)
	lift(t, db, 1, "leg_press", 100, "plate_loaded")
	lift(t, db, 2, "leg_press", 105, "plate_loaded")

	dry := rebuild(t, db, 0, true)
	if got := rows(t, db); len(got) != 0 {
		t.Fatalf("a dry run wrote %d rows, want 0: %v", len(got), got)
	}
	real := rebuild(t, db, 0, false)
	if !reflect.DeepEqual(dry, real) {
		t.Errorf("dry run counted %+v, want the real run's %+v", dry, real)
	}
	before := rows(t, db)
	sameLines(t, "rows", before,
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 leg_press d1 load=105 top=105 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)

	// Over rows already there: the log changes, the dry run sees it and leaves them be.
	lift(t, db, 2, "leg_press", 90, "plate_loaded")
	c := rebuild(t, db, 0, true)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=1 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
	sameLines(t, "rows after the dry run", rows(t, db), before...)
}

func TestRebuildTwiceGivesTheSameRowsAndCounts(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "k-lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
		{SlotID: "k-fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
	}}}})
	log := workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "k-lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Notes: "hurts a bit"},
		{SlotID: "k-fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12)},
	}}}}
	put(t, db, 1, "log", log)

	first := rebuild(t, db, 0, false)
	firstRows := rows(t, db)
	second := rebuild(t, db, 0, false)
	if !reflect.DeepEqual(first, second) {
		t.Errorf("counts changed on a rerun: %+v then %+v, want the same", first, second)
	}
	sameLines(t, "rows after a rerun", rows(t, db), firstRows...)
	sameLines(t, "rows", firstRows,
		`w1 face_pull d1 load=25 top=25 impl=pin_stack reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note="hurts a bit" pw=- pr=8-10 drop=false later=false pain=true site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, second, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=["week 1 d1  leg_press                  site not named hurts a bit"]`)
}

// A movement taken out of the log but still in the plan is a skipped slot, so
// it is counted and has no row; the row from the earlier rebuild is deleted.
// Taken out of the plan as well it is simply gone.
func TestRebuildDeletesTheRowOfAMovementTakenOutOfAWeek(t *testing.T) {
	db := newDB(t)
	leg := workout.PlanExercise{SlotID: "k-lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"}
	pull := workout.PlanExercise{SlotID: "k-fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"}
	legDone := workout.LogExercise{SlotID: "k-lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8)}
	pullDone := workout.LogExercise{SlotID: "k-fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12)}
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{leg, pull}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{legDone, pullDone}}}})
	rebuild(t, db, 0, false)
	if got := rows(t, db); len(got) != 2 {
		t.Fatalf("setup wrote %d rows, want 2: %v", len(got), got)
	}
	legRow := `w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`

	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{legDone}}}})
	c := rebuild(t, db, 0, false)
	sameLines(t, "rows with face_pull out of the log", rows(t, db), legRow)
	sameCounts(t, c, `written=1 skipped=1 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=1 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)

	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{leg}}}})
	c = rebuild(t, db, 0, false)
	sameLines(t, "rows with face_pull out of the plan too", rows(t, db), legRow)
	sameCounts(t, c, `written=1 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=1 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildAPlanWithNoLogIsNotSkippedWork(t *testing.T) {
	db := newDB(t)
	lift(t, db, 1, "leg_press", 100, "plate_loaded")
	// Planned, not trained yet.
	put(t, db, 2, "plan", workout.Plan{Week: 2, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "w2-lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(105), Implement: "plate_loaded"},
		{SlotID: "w2-fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
	}}}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=1 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=1 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

// The log's own target is not a prescription: only a stored plan prescribes.
func TestRebuildALogWithNoPlanIsOffPlanWork(t *testing.T) {
	db := newDB(t)
	lift(t, db, 1, "leg_press", 100, "plate_loaded")
	put(t, db, 3, "log", workout.Log{Week: 3, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{PatternID: "leg_press", SetsLogged: sets(105, 10, 9, 8), Implement: "plate_loaded", TargetReps: "8-10", TargetWeightKg: kg(110)},
	}}}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w3 leg_press d1 load=105 top=105 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=- drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=true`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildOffPlanSwappedAndSkippedWork(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "filled", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
		{SlotID: "swapped", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
		{SlotID: "outcome", PatternID: "curl", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(10), Implement: "dumbbell"},
		{SlotID: "nosets", PatternID: "assisted_pull", TargetSets: 3, TargetReps: "6-8", TargetWeightKg: kg(40), Implement: "assist_stack"},
		{SlotID: "unlogged", PatternID: "pushdown", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(20), Implement: "pin_stack"},
	}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "filled", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8)},
		{PatternID: "lateral_raise", SetsLogged: sets(10, 12, 12, 10), Implement: "dumbbell", Unplanned: true, InsteadOf: "swapped"},
		// Sets and still skipped: the outcome decides.
		{SlotID: "outcome", PatternID: "curl", SetsLogged: sets(10, 10), Outcome: "skipped"},
		{SlotID: "nosets", PatternID: "assisted_pull"},
		{PatternID: "shrug", SetsLogged: sets(15, 12, 12, 12), Unplanned: true},
	}}}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 lateral_raise d1 load=10 top=10 impl=dumbbell reps=[12 12 10] diff=- note=- pw=- pr=- drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=true`,
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w1 shrug d1 load=15 top=15 impl=- reps=[12 12 12] diff=- note=- pw=- pr=- drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=true`)
	sameCounts(t, c, `written=3 skipped=3 swapped=1 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

// Assist is read backwards: more of it is the lighter load.
func TestRebuildAssistStackDropsRunBackwards(t *testing.T) {
	for _, c := range []struct {
		name, impl string
		withImpl   int
	}{
		{"implement recorded", "assist_stack", 3},
		// The movement has one implement, and that is the direction used, though
		// the row says nothing of it.
		{"none recorded", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := newDB(t)
			for w, assist := range []float64{40, 45, 35} {
				lift(t, db, w+1, "assisted_pull", assist, c.impl)
			}
			counts := rebuild(t, db, 0, false)

			impl := "-"
			if c.impl != "" {
				impl = c.impl
			}
			sameLines(t, "rows", rows(t, db),
				`w1 assisted_pull d1 load=40 top=40 impl=`+impl+` reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
				`w2 assisted_pull d1 load=45 top=45 impl=`+impl+` reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=true later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
				`w3 assisted_pull d1 load=35 top=35 impl=`+impl+` reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
			sameCounts(t, counts, fmt.Sprintf(`written=3 skipped=0 swapped=0 dropped=1 collapsed=0 outcome=0 withImpl=%d orphans=map[] unknown=map[] outgrown=map[] pains=[]`, c.withImpl))
		})
	}
}

// The order exposures are sorted in decides which one is a row's last and what
// a drop is measured against, so week beats day and a tie keeps logged order.
func TestRebuildOrdersExposuresByWeekThenDay(t *testing.T) {
	t.Run("a later week on an earlier day", func(t *testing.T) {
		db := newDB(t)
		put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 4, Exercises: []workout.PlanExercise{
			{SlotID: "w1", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"}}}}})
		put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 4, Exercises: []workout.LogExercise{
			{SlotID: "w1", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Implement: "plate_loaded"}}}}})
		put(t, db, 2, "plan", workout.Plan{Week: 2, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: "w2", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(90), Implement: "plate_loaded"}}}}})
		put(t, db, 2, "log", workout.Log{Week: 2, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "w2", PatternID: "leg_press", SetsLogged: sets(90, 10, 9, 8), Implement: "plate_loaded"}}}}})

		c := rebuild(t, db, 0, false)

		sameLines(t, "rows", rows(t, db),
			`w1 leg_press d4 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
			`w2 leg_press d1 load=90 top=90 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=true later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
		sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=1 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
	})

	t.Run("two exposures on one day", func(t *testing.T) {
		db := newDB(t)
		put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: "w1", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"}}}}})
		put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "w1", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Implement: "plate_loaded"},
			{PatternID: "leg_press", SetsLogged: sets(95, 10, 9, 8), Implement: "plate_loaded", Unplanned: true}}}}})

		c := rebuild(t, db, 0, false)

		// The planned slot is built first and is the heavier, so it is the row.
		sameLines(t, "rows", rows(t, db),
			`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=true later=false pain=false site=- slope=-1.000 n=2 v=7 outgrown=false incomplete=false offplan=false`)
		sameCounts(t, c, `written=1 skipped=0 swapped=0 dropped=1 collapsed=1 outcome=0 withImpl=1 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
	})
}

// An id in a document that the library no longer has gets no row. It is counted
// once for the movement, not once per exposure, and a planned ghost nobody
// logged is an orphan, not a skipped slot.
func TestRebuildOrphansHaveNoRowAndDoNotFailTheRun(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
		{SlotID: "g1", PatternID: "ghost", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(20)},
		{SlotID: "g2", PatternID: "ghost_unlogged", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(20)},
	}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8)},
			{SlotID: "g1", PatternID: "ghost", SetsLogged: sets(20, 10, 10, 10)},
		}},
		{DayNumber: 2, Exercises: []workout.LogExercise{
			{PatternID: "ghost", SetsLogged: sets(20, 10, 10, 10), Unplanned: true},
		}},
	}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=1 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=1 orphans=map[ghost:1 ghost_unlogged:1] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildPainsAreListedWithTheirSite(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: "c1", PatternID: "curl", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(10), Implement: "dumbbell"},
			{SlotID: "fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
			{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
			{SlotID: "pd", PatternID: "pushdown", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(20), Implement: "pin_stack"},
		}},
		{DayNumber: 3, Exercises: []workout.PlanExercise{
			{SlotID: "c3", PatternID: "curl", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(10), Implement: "dumbbell"},
		}},
	}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: "c1", PatternID: "curl", SetsLogged: sets(10, 10, 10, 9), Notes: "wrist pain"},
			{SlotID: "fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12), Notes: "left shoulder hurt on the last rep"},
			{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Notes: "hurts a bit"},
			{SlotID: "pd", PatternID: "pushdown", SetsLogged: sets(20, 12, 12, 12), Notes: "elbow aches and the pain stays through every set, even the light ones"},
		}},
		{DayNumber: 3, Exercises: []workout.LogExercise{
			{SlotID: "c3", PatternID: "curl", SetsLogged: sets(10, 10, 10, 10), Notes: "ok now"},
		}},
	}})
	put(t, db, 2, "plan", workout.Plan{Week: 2, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "lp2", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(105), Implement: "plate_loaded"}}}}})
	put(t, db, 2, "log", workout.Log{Week: 2, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "lp2", PatternID: "leg_press", SetsLogged: sets(105, 10, 9, 8), Notes: "knee pain on the way down"}}}}})

	c := rebuild(t, db, 0, false)

	// By movement, then week; a joined note is cut at the first " | ", and a
	// long one at 61 characters.
	sameCounts(t, c, `written=5 skipped=0 swapped=0 dropped=0 collapsed=1 outcome=0 withImpl=5 orphans=map[] unknown=map[] outgrown=map[] pains=`+
		`["week 1 d3  curl                       wrist          wrist pain …" `+
		`"week 1 d1  face_pull                  shoulder       left shoulder hurt on the last rep" `+
		`"week 1 d1  leg_press                  site not named hurts a bit" `+
		`"week 2 d1  leg_press                  knee           knee pain on the way down" `+
		`"week 1 d1  pushdown                   elbow          elbow aches and the pain stays through every set, even the li..."]`)
	// A load that went up (100 to 105) is flagged all the same.
	var up string
	for _, r := range rows(t, db) {
		if strings.HasPrefix(r, "w2 leg_press ") {
			up = r
		}
	}
	if want := `w2 leg_press d1 load=105 top=105 impl=plate_loaded reps=[10 9 8] diff=- note="knee pain on the way down" pw=- pr=8-10 drop=false later=false pain=true site=knee slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`; up != want {
		t.Errorf("row:\n got: %s\nwant: %s", up, want)
	}
}

// The report line keeps a note of 64 characters whole and cuts one of 65.
func TestRebuildPainNoteIsCutAboveSixtyFourCharacters(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
		{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
	}}}})
	whole := "knee pain" + strings.Repeat("x", 55)
	long := whole + "x"
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12), Notes: whole},
		{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Notes: long},
	}}}})

	c := rebuild(t, db, 0, false)

	if len(whole) != 64 || len(long) != 65 {
		t.Fatalf("fixture notes are %d and %d long, want 64 and 65", len(whole), len(long))
	}
	want := []string{
		"week 1 d1  face_pull                  knee           " + whole,
		"week 1 d1  leg_press                  knee           " + long[:61] + "...",
	}
	if !slices.Equal(c.Pains, want) {
		t.Errorf("pains:\n got: %q\nwant: %q", c.Pains, want)
	}
}

// The row is the heaviest exposure's, off-plan or not, whatever the first one was.
func TestRebuildAWeekShowingOffPlanWorkIsMarkedOffPlan(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"}}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Implement: "plate_loaded"}}},
		{DayNumber: 3, Exercises: []workout.LogExercise{{PatternID: "leg_press", SetsLogged: sets(105, 10, 9, 8), Implement: "plate_loaded", Unplanned: true}}},
	}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 leg_press d3 load=105 top=105 impl=plate_loaded reps=[10 9 8] diff=- note=- pw=- pr=- drop=false later=false pain=false site=- slope=-1.000 n=2 v=7 outgrown=false incomplete=false offplan=true`)
	sameCounts(t, c, `written=1 skipped=0 swapped=0 dropped=0 collapsed=1 outcome=0 withImpl=1 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildAnOutcomeInTheDifficultyIsKeptAsIncomplete(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
		{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
		{SlotID: "fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
	}}}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
		{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 6), Difficulty: "couldn't complete"},
		// The newer way of saying it: an outcome, with a real difficulty beside it.
		{SlotID: "fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 9), Difficulty: "hard", Outcome: "incomplete"},
	}}}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 face_pull d1 load=25 top=25 impl=pin_stack reps=[12 12 9] diff=hard note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=-1.500 n=1 v=7 outgrown=false incomplete=true offplan=false`,
		`w1 leg_press d1 load=100 top=100 impl=plate_loaded reps=[10 6] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-4.000 n=1 v=7 outgrown=false incomplete=true offplan=false`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=1 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

// An implement the library does not have, or has but not for this movement, is
// counted and left off the row rather than failing the run.
func TestRebuildCountsImplementsTheLibraryDoesNotAllow(t *testing.T) {
	db := newDB(t)
	week := func(w int) {
		put(t, db, w, "plan", workout.Plan{Week: w, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: fmt.Sprint("lr", w), PatternID: "lateral_raise", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(8)},
			{SlotID: fmt.Sprint("cu", w), PatternID: "curl", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(10)},
			{SlotID: fmt.Sprint("pd", w), PatternID: "pushdown", TargetSets: 3, TargetReps: "10-12", TargetWeightKg: kg(20), Implement: "pin_stack"},
			{SlotID: fmt.Sprint("fp", w), PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25)},
		}}}})
		put(t, db, w, "log", workout.Log{Week: w, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
			{SlotID: fmt.Sprint("lr", w), PatternID: "lateral_raise", SetsLogged: sets(8, 12, 12, 12), Implement: "kettlebell"},
			{SlotID: fmt.Sprint("cu", w), PatternID: "curl", SetsLogged: sets(10, 10, 10, 10), Implement: "pin_stack"},
			{SlotID: fmt.Sprint("pd", w), PatternID: "pushdown", SetsLogged: sets(20, 12, 12, 12)},
			{SlotID: fmt.Sprint("fp", w), PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12)},
		}}}})
	}
	week(1)
	week(2)

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 curl d1 load=10 top=10 impl=- reps=[10 10 10] diff=- note=- pw=- pr=10-12 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=true incomplete=false offplan=false`,
		`w1 face_pull d1 load=25 top=25 impl=- reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w1 lateral_raise d1 load=8 top=8 impl=- reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w1 pushdown d1 load=20 top=20 impl=pin_stack reps=[12 12 12] diff=- note=- pw=- pr=10-12 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 curl d1 load=10 top=10 impl=- reps=[10 10 10] diff=- note=- pw=- pr=10-12 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=true incomplete=false offplan=false`,
		`w2 face_pull d1 load=25 top=25 impl=- reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 lateral_raise d1 load=8 top=8 impl=- reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 pushdown d1 load=20 top=20 impl=pin_stack reps=[12 12 12] diff=- note=- pw=- pr=10-12 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	// face_pull names none anywhere and is not counted; pushdown takes the plan's.
	sameCounts(t, c, `written=8 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[kettlebell:2] outgrown=map[w1 curl@pin_stack:1 w2 curl@pin_stack:1] pains=[]`)
}

// With no implement recorded on a movement that has two, nothing says they
// differ, so the loads are compared as they stand.
func TestRebuildComparesLoadsAsTheyStandWhenNoImplementIsRecorded(t *testing.T) {
	db := newDB(t)
	lift(t, db, 1, "curl", 20, "")
	lift(t, db, 2, "curl", 15, "")

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 curl d1 load=20 top=20 impl=- reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=false later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 curl d1 load=15 top=15 impl=- reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=true later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=1 collapsed=0 outcome=0 withImpl=0 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

// A day done without a load carries none, but the week's top is still the heavy
// day's, and the next week's drop is judged against that day, not against nothing.
func TestRebuildASetWithNoLoadCarriesNoneAndResetsNothing(t *testing.T) {
	db := newDB(t)
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{
		{DayNumber: 1, Exercises: []workout.PlanExercise{{SlotID: "c1", PatternID: "curl", TargetSets: 2, TargetReps: "8-10", TargetWeightKg: kg(20)}}},
		{DayNumber: 3, Exercises: []workout.PlanExercise{{SlotID: "c3", PatternID: "curl", TargetSets: 2, TargetReps: "12-15"}}},
	}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{
		{DayNumber: 1, Exercises: []workout.LogExercise{{SlotID: "c1", PatternID: "curl", SetsLogged: sets(20, 10, 10)}}},
		{DayNumber: 3, Exercises: []workout.LogExercise{{SlotID: "c3", PatternID: "curl", SetsLogged: []workout.LoggedSet{{Reps: 12}, {Reps: 10}}}}},
	}})
	lift(t, db, 2, "curl", 15, "")

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 curl d3 load=- top=20 impl=- reps=[12 10] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=-2.000 n=2 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 curl d1 load=15 top=15 impl=- reps=[10 9 8] diff=- note=- pw=- pr=8-10 drop=true later=false pain=false site=- slope=-1.000 n=1 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=1 collapsed=1 outcome=0 withImpl=0 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}

func TestRebuildErrors(t *testing.T) {
	t.Run("no weeks", func(t *testing.T) {
		c, err := Rebuild(context.Background(), newDB(t), 0, false)
		if err == nil || !strings.Contains(err.Error(), "go run ./cmd/dbseed") {
			t.Errorf("err = %v, want one saying to run cmd/dbseed", err)
		}
		if !reflect.DeepEqual(c, Counts{}) {
			t.Errorf("counts = %+v, want none", c)
		}
	})

	// It is plans that are counted, so a store holding only logs reads as empty.
	t.Run("logs but no plan", func(t *testing.T) {
		db := newDB(t)
		put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
			{PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8)}}}}})
		c, err := Rebuild(context.Background(), db, 0, false)
		if err == nil || !strings.Contains(err.Error(), "no weeks in the store") {
			t.Errorf("err = %v, want no weeks in the store", err)
		}
		if !reflect.DeepEqual(c, Counts{}) {
			t.Errorf("counts = %+v, want none", c)
		}
	})

	// A table gone from a throwaway database stands for any read that fails.
	for _, table := range []string{"movements", "implements"} {
		t.Run("the "+table+" cannot be read", func(t *testing.T) {
			db := newDB(t)
			lift(t, db, 1, "leg_press", 100, "plate_loaded")
			if _, err := db.Conn.Exec(context.Background(), `DROP TABLE `+table+` CASCADE`); err != nil {
				t.Fatal(err)
			}

			c, err := Rebuild(context.Background(), db, 0, false)

			if err == nil || !strings.Contains(err.Error(), table) {
				t.Errorf("err = %v, want one naming %s", err, table)
			}
			if !reflect.DeepEqual(c, Counts{}) {
				t.Errorf("counts = %+v, want none", c)
			}
		})
	}

	for _, kind := range []string{"plan", "log"} {
		t.Run("a "+kind+" of the wrong shape", func(t *testing.T) {
			db := newDB(t)
			lift(t, db, 1, "leg_press", 100, "plate_loaded")
			rebuild(t, db, 0, false)
			before := rows(t, db)
			putRaw(t, db, 2, kind, `{"days": "x"}`)

			c, err := Rebuild(context.Background(), db, 0, false)

			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("reading weeks: week 2 %s:", kind)) {
				t.Errorf("err = %v, want one naming week 2's %s", err, kind)
			}
			if !reflect.DeepEqual(c, Counts{}) {
				t.Errorf("counts = %+v, want none", c)
			}
			sameLines(t, "rows", rows(t, db), before...)
		})
	}

	// The column refuses a difficulty it does not know, after every row has been
	// counted; the delete before it is rolled back with the rest.
	t.Run("a row the store refuses", func(t *testing.T) {
		db := newDB(t)
		put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{{DayNumber: 1, Exercises: []workout.PlanExercise{
			{SlotID: "lp", PatternID: "leg_press", TargetSets: 3, TargetReps: "8-10", TargetWeightKg: kg(100), Implement: "plate_loaded"},
			{SlotID: "fp", PatternID: "face_pull", TargetSets: 3, TargetReps: "12-15", TargetWeightKg: kg(25), Implement: "pin_stack"},
		}}}})
		log := func(difficulty string) {
			put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{{DayNumber: 1, Exercises: []workout.LogExercise{
				{SlotID: "lp", PatternID: "leg_press", SetsLogged: sets(100, 10, 9, 8), Difficulty: difficulty},
				{SlotID: "fp", PatternID: "face_pull", SetsLogged: sets(25, 12, 12, 12), Difficulty: "hard"},
			}}}})
		}
		log("hard")
		rebuild(t, db, 0, false)
		before := rows(t, db)
		if len(before) != 2 {
			t.Fatalf("setup wrote %d rows, want 2", len(before))
		}

		log("brutal")
		c, err := Rebuild(context.Background(), db, 0, false)

		if err == nil || !strings.Contains(err.Error(), "week 1 leg_press") || !strings.Contains(err.Error(), "week_digests_difficulty_known") {
			t.Errorf("err = %v, want the refused leg_press row named with its constraint", err)
		}
		sameCounts(t, c, `written=2 skipped=0 swapped=0 dropped=0 collapsed=0 outcome=0 withImpl=2 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
		sameLines(t, "rows", rows(t, db), before...)
	})
}

// A heavy day that hit the top of its range and a light day that did not: the
// row is the heavy day's, so rule 3 reads the reps that reached the top. Two
// days at one load show the later; a movement done once is as it was; a second
// day the person lowered below its plan is the row.
func TestRebuildShowsTheHeavyDayOfAHeavyAndLightWeek(t *testing.T) {
	db := newDB(t)
	slot := func(w, day int, load float64, target string) workout.PlanDay {
		return workout.PlanDay{DayNumber: day, Exercises: []workout.PlanExercise{
			{SlotID: fmt.Sprintf("w%dd%d", w, day), PatternID: "pushdown", TargetSets: 3, TargetReps: target, TargetWeightKg: kg(load), Implement: "pin_stack"}}}
	}
	done := func(w, day int, load float64, reps ...int) workout.LogDay {
		return workout.LogDay{DayNumber: day, Exercises: []workout.LogExercise{
			{SlotID: fmt.Sprintf("w%dd%d", w, day), PatternID: "pushdown", SetsLogged: sets(load, reps...), Implement: "pin_stack"}}}
	}
	// Week 1: heavy 25 at the top of 12-15, then light 20 short of it.
	put(t, db, 1, "plan", workout.Plan{Week: 1, Days: []workout.PlanDay{slot(1, 1, 25, "12-15"), slot(1, 4, 20, "12-15")}})
	put(t, db, 1, "log", workout.Log{Week: 1, Days: []workout.LogDay{done(1, 1, 25, 15, 15, 15), done(1, 4, 20, 13, 12, 12)}})
	// Week 2: the same load on both days.
	put(t, db, 2, "plan", workout.Plan{Week: 2, Days: []workout.PlanDay{slot(2, 1, 25, "12-15"), slot(2, 4, 25, "12-15")}})
	put(t, db, 2, "log", workout.Log{Week: 2, Days: []workout.LogDay{done(2, 1, 25, 15, 15, 15), done(2, 4, 25, 13, 12, 12)}})
	// Week 3: one day.
	put(t, db, 3, "plan", workout.Plan{Week: 3, Days: []workout.PlanDay{slot(3, 1, 30, "12-15")}})
	put(t, db, 3, "log", workout.Log{Week: 3, Days: []workout.LogDay{done(3, 1, 30, 12, 12, 12)}})
	// Week 4: the second day was planned at 30 and lifted at 25, the person
	// lowering it: the row is where they ended, not the 30.
	put(t, db, 4, "plan", workout.Plan{Week: 4, Days: []workout.PlanDay{slot(4, 1, 30, "12-15"), slot(4, 4, 30, "12-15")}})
	put(t, db, 4, "log", workout.Log{Week: 4, Days: []workout.LogDay{done(4, 1, 30, 12, 12, 11), done(4, 4, 25, 12, 12, 12)}})

	c := rebuild(t, db, 0, false)

	sameLines(t, "rows", rows(t, db),
		`w1 pushdown d1 load=25 top=25 impl=pin_stack reps=[15 15 15] diff=- note=- pw=- pr=12-15 drop=true later=false pain=false site=- slope=0.000 n=2 v=7 outgrown=false incomplete=false offplan=false`,
		`w2 pushdown d4 load=25 top=25 impl=pin_stack reps=[13 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=-0.500 n=2 v=7 outgrown=false incomplete=false offplan=false`,
		`w3 pushdown d1 load=30 top=30 impl=pin_stack reps=[12 12 12] diff=- note=- pw=- pr=12-15 drop=false later=false pain=false site=- slope=0.000 n=1 v=7 outgrown=false incomplete=false offplan=false`,
		`w4 pushdown d4 load=25 top=30 impl=pin_stack reps=[12 12 12] diff=- note=- pw=30 pr=12-15 drop=true later=false pain=false site=- slope=0.000 n=2 v=7 outgrown=false incomplete=false offplan=false`)
	sameCounts(t, c, `written=4 skipped=0 swapped=0 dropped=2 collapsed=3 outcome=0 withImpl=4 orphans=map[] unknown=map[] outgrown=map[] pains=[]`)
}
