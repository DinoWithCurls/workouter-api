package seed

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/model"
	"workouter-api/internal/testdb"
)

// seedDB is a migrated database with one movement stored the way a first seed
// writes it, and the connection to it.
func seedDB(t *testing.T) (context.Context, *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	pool := testdb.New(t)
	pc, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pc.Release)
	conn := pc.Conn()
	if _, err := conn.Exec(ctx, `INSERT INTO implements (id, label, basis, rungs) VALUES ('cable', 'Cable', 'stack', '{10,20}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, implements, spot_it, cues)
		VALUES ('upright_row', 'delts', 'Upright Row', '{cable}', 'a bar to the chin', '["old cue"]')`); err != nil {
		t.Fatal(err)
	}
	return ctx, conn
}

func fileMovement(mod func(*model.Pattern)) (model.Library, model.GymProfile) {
	p := model.Pattern{ID: "upright_row", Muscle: "delts", Name: "Upright Row",
		SpotIt: "a bar to the chin", Cues: []string{"old cue"}}
	mod(&p)
	return model.Library{Patterns: []model.Pattern{p}},
		model.GymProfile{
			Implements: map[string]model.Implement{"cable": {Label: "Cable", Basis: "stack", Rungs: []float64{10, 20}}},
			Movements:  map[string][]string{"upright_row": {"cable"}},
		}
}

func TestDisplayTextIsUpdatedFromTheFile(t *testing.T) {
	ctx, conn := seedDB(t)
	lib, gym := fileMovement(func(p *model.Pattern) {
		p.Name = "Cable Upright Row"
		p.Youtube = "https://youtu.be/x"
		p.Cues = []string{"elbows lead", "no shrug"}
	})
	if err := reportDrift(ctx, conn, lib, gym); err != nil {
		t.Fatalf("display text counted as drift: %v", err)
	}
	lines, err := syncDisplayText(ctx, conn, lib)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "movement upright_row: name, youtube, cues updated" {
		t.Errorf("report %q", lines)
	}
	var name, yt, cues string
	if err := conn.QueryRow(ctx, `SELECT name, youtube, cues::text FROM movements WHERE id = 'upright_row'`).
		Scan(&name, &yt, &cues); err != nil {
		t.Fatal(err)
	}
	if name != "Cable Upright Row" || yt != "https://youtu.be/x" || cues != `["elbows lead", "no shrug"]` {
		t.Errorf("stored %q %q %s", name, yt, cues)
	}
	// A second run finds nothing to do.
	if lines, err := syncDisplayText(ctx, conn, lib); err != nil || len(lines) != 0 {
		t.Errorf("second run: %q, %v", lines, err)
	}
}

func TestDisplayTextClearedInTheFileIsCleared(t *testing.T) {
	ctx, conn := seedDB(t)
	lib, _ := fileMovement(func(p *model.Pattern) { p.SpotIt = ""; p.Cues = nil })
	lines, err := syncDisplayText(ctx, conn, lib)
	if err != nil || len(lines) != 1 || lines[0] != "movement upright_row: spot_it, cues updated" {
		t.Fatalf("report %q, %v", lines, err)
	}
	var spot *string
	var cues string
	if err := conn.QueryRow(ctx, `SELECT spot_it, cues::text FROM movements WHERE id = 'upright_row'`).Scan(&spot, &cues); err != nil {
		t.Fatal(err)
	}
	if spot != nil || cues != "[]" {
		t.Errorf("stored %v %s", spot, cues)
	}
}

func TestMeaningDriftStillRefuses(t *testing.T) {
	ctx, conn := seedDB(t)
	for _, c := range []struct {
		name string
		mod  func(*model.Pattern)
		gym  []string
		want string
	}{
		{"muscle", func(p *model.Pattern) { p.Muscle = "traps" }, []string{"cable"}, "movement upright_row: muscle stored"},
		{"implements", func(*model.Pattern) {}, []string{"cable", "barbell"}, "movement upright_row: implements stored"},
	} {
		lib, gym := fileMovement(c.mod)
		gym.Movements["upright_row"] = c.gym
		err := reportDrift(ctx, conn, lib, gym)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want refusal naming %q, got %v", c.name, c.want, err)
		}
	}
	// A cue change alongside a muscle change is still refused whole.
	lib, gym := fileMovement(func(p *model.Pattern) { p.Muscle = "traps"; p.Cues = []string{"new"} })
	if err := reportDrift(ctx, conn, lib, gym); err == nil {
		t.Error("muscle drift passed when display text also differed")
	}
}
