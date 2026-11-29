package seed

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/testdb"
	"workouter-api/internal/workout"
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

func fileMovement(mod func(*workout.Pattern)) (workout.Library, workout.GymProfile) {
	p := workout.Pattern{ID: "upright_row", Muscle: "delts", Name: "Upright Row",
		SpotIt: "a bar to the chin", Cues: []string{"old cue"}}
	mod(&p)
	return workout.Library{Patterns: []workout.Pattern{p}},
		workout.GymProfile{
			Implements: map[string]workout.Implement{"cable": {Label: "Cable", Basis: "stack", Rungs: []float64{10, 20}}},
			Movements:  map[string][]string{"upright_row": {"cable"}},
		}
}

func TestDisplayTextIsUpdatedFromTheFile(t *testing.T) {
	ctx, conn := seedDB(t)
	lib, gym := fileMovement(func(p *workout.Pattern) {
		p.Name = "Cable Upright Row"
		p.Youtube = "https://youtu.be/x"
		p.Cues = []string{"elbows lead", "no shrug"}
	})
	if err := reportDrift(ctx, conn, lib, gym); err != nil {
		t.Fatalf("display text counted as drift: got err %v, want nil", err)
	}
	lines, err := syncDisplayText(ctx, conn, lib)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "movement upright_row: name, youtube, cues updated" {
		t.Errorf("report %q, want [%q]", lines, "movement upright_row: name, youtube, cues updated")
	}
	var name, yt, cues string
	if err := conn.QueryRow(ctx, `SELECT name, youtube, cues::text FROM movements WHERE id = 'upright_row'`).
		Scan(&name, &yt, &cues); err != nil {
		t.Fatal(err)
	}
	if name != "Cable Upright Row" || yt != "https://youtu.be/x" || cues != `["elbows lead", "no shrug"]` {
		t.Errorf("stored %q %q %s, want %q %q %s", name, yt, cues, "Cable Upright Row", "https://youtu.be/x", `["elbows lead", "no shrug"]`)
	}
	// A second run finds nothing to do.
	if lines, err := syncDisplayText(ctx, conn, lib); err != nil || len(lines) != 0 {
		t.Errorf("second run: got %q, %v, want no lines and nil error", lines, err)
	}
}

func TestDisplayTextClearedInTheFileIsCleared(t *testing.T) {
	ctx, conn := seedDB(t)
	lib, _ := fileMovement(func(p *workout.Pattern) { p.SpotIt = ""; p.Cues = nil })
	lines, err := syncDisplayText(ctx, conn, lib)
	if err != nil || len(lines) != 1 || lines[0] != "movement upright_row: spot_it, cues updated" {
		t.Fatalf("report %q, %v, want [%q] and nil error", lines, err, "movement upright_row: spot_it, cues updated")
	}
	var spot *string
	var cues string
	if err := conn.QueryRow(ctx, `SELECT spot_it, cues::text FROM movements WHERE id = 'upright_row'`).Scan(&spot, &cues); err != nil {
		t.Fatal(err)
	}
	if spot != nil || cues != "[]" {
		t.Errorf("stored %v %s, want nil %s", spot, cues, "[]")
	}
}

func TestMeaningDriftStillRefuses(t *testing.T) {
	ctx, conn := seedDB(t)
	for _, c := range []struct {
		name string
		mod  func(*workout.Pattern)
		gym  []string
		want string
	}{
		{"muscle", func(p *workout.Pattern) { p.Muscle = "traps" }, []string{"cable"}, "movement upright_row: muscle stored"},
		{"implements", func(*workout.Pattern) {}, []string{"cable", "barbell"}, "movement upright_row: implements stored"},
	} {
		t.Run(c.name, func(t *testing.T) {
			lib, gym := fileMovement(c.mod)
			gym.Movements["upright_row"] = c.gym
			err := reportDrift(ctx, conn, lib, gym)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("want refusal naming %q, got %v", c.want, err)
			}
		})
	}
	// A cue change alongside a muscle change is still refused whole.
	lib, gym := fileMovement(func(p *workout.Pattern) { p.Muscle = "traps"; p.Cues = []string{"new"} })
	if err := reportDrift(ctx, conn, lib, gym); err == nil {
		t.Error("muscle drift passed when display text also differed: got err nil, want a refusal")
	}
}

func TestRomVariantsAreSeededAndSynced(t *testing.T) {
	ctx, conn := seedDB(t)
	variants := func(label string) map[string]workout.RomVariant {
		return map[string]workout.RomVariant{
			"upright": {Label: label, Cues: []string{"tall"}},
			"leaning": {Label: "Leaning", Cues: []string{"forward"}},
		}
	}
	read := func(id string) (rom *string, def *string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT rom_variants::text, default_rom_variant FROM movements WHERE id = $1`, id).
			Scan(&rom, &def); err != nil {
			t.Fatal(err)
		}
		return
	}

	// The stored movement has none; the file now gives it some.
	lib, _ := fileMovement(func(p *workout.Pattern) { p.RomVariants = variants("Upright"); p.DefaultRomVariant = "upright" })
	lines, err := syncDisplayText(ctx, conn, lib)
	if err != nil || len(lines) != 1 || lines[0] != "movement upright_row: rom_variants, default_rom_variant updated" {
		t.Fatalf("report %q, %v, want [%q] and nil error", lines, err, "movement upright_row: rom_variants, default_rom_variant updated")
	}
	rom, def := read("upright_row")
	if rom == nil || def == nil || *def != "upright" ||
		*rom != `{"leaning": {"cues": ["forward"], "label": "Leaning"}, "upright": {"cues": ["tall"], "label": "Upright"}}` {
		t.Errorf("stored %v %v, want both variants labelled Upright and Leaning, default %q", rom, def, "upright")
	}
	if lines, err := syncDisplayText(ctx, conn, lib); err != nil || len(lines) != 0 {
		t.Errorf("second run: got %q, %v, want no lines and nil error", lines, err)
	}

	// A changed label is updated and reported alone.
	lib, _ = fileMovement(func(p *workout.Pattern) {
		p.RomVariants = variants("Upright (triceps)")
		p.DefaultRomVariant = "upright"
	})
	lines, err = syncDisplayText(ctx, conn, lib)
	if err != nil || len(lines) != 1 || lines[0] != "movement upright_row: rom_variants updated" {
		t.Fatalf("report %q, %v, want [%q] and nil error", lines, err, "movement upright_row: rom_variants updated")
	}
	if rom, _ := read("upright_row"); rom == nil || !strings.Contains(*rom, "Upright (triceps)") {
		t.Errorf("stored %v, want %q in it", rom, "Upright (triceps)")
	}

	// Removed from the file, both go back to NULL.
	lib, _ = fileMovement(func(*workout.Pattern) {})
	lines, err = syncDisplayText(ctx, conn, lib)
	if err != nil || len(lines) != 1 || lines[0] != "movement upright_row: rom_variants, default_rom_variant updated" {
		t.Fatalf("report %q, %v, want [%q] and nil error", lines, err, "movement upright_row: rom_variants, default_rom_variant updated")
	}
	if rom, def := read("upright_row"); rom != nil || def != nil {
		t.Errorf("stored %v %v, want NULL", rom, def)
	}
}

func TestRomVariantsJSON(t *testing.T) {
	if got, err := romVariantsJSON(nil); got != nil || err != nil {
		t.Errorf("none: got %v, %v, want nil and nil error", got, err)
	}
	got, err := romVariantsJSON(map[string]workout.RomVariant{"a": {Label: "A", Cues: []string{"c"}}})
	if err != nil || got == nil || *got != `{"a":{"label":"A","cues":["c"]}}` {
		t.Errorf("one: got %v, %v, want %q and nil error", got, err, `{"a":{"label":"A","cues":["c"]}}`)
	}
}
