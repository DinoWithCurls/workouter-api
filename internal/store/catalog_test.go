package store

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The library the API serves is docs/examples/library.json: stored from the
// example's own rows, Catalog gives the example back.
func TestCatalogServesTheExample(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Movements []struct {
			ID, Muscle, Name, SpotIt, Youtube string
			Implements, Cues                  []string
			RomVariants                       json.RawMessage
			DefaultRomVariant                 *string
		}
		Implements map[string]struct {
			Label, Basis string
			Rungs        []float64
			BeyondStep   *float64
			Inverted     bool
		}
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for id, im := range want.Implements {
		if _, err := db.Conn.Exec(ctx, `INSERT INTO implements (id, label, basis, rungs, beyond_step, inverted)
			VALUES ($1, $2, $3, $4, $5, $6)`, id, im.Label, im.Basis, im.Rungs, im.BeyondStep, im.Inverted); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range want.Movements {
		cues, _ := json.Marshal(m.Cues)
		var rom *string
		if m.RomVariants != nil {
			s := string(m.RomVariants)
			rom = &s
		}
		if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, implements, spot_it, youtube, cues, rom_variants, default_rom_variant)
			VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8::jsonb, $9)`,
			m.ID, m.Muscle, m.Name, m.Implements, m.SpotIt, m.Youtube, string(cues), rom, m.DefaultRomVariant); err != nil {
			t.Fatal(err)
		}
	}

	got, err := db.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("Catalog: got\n%s\nwant the example:\n%s", got, raw)
	}

	// A movement without variants has neither key, not a null.
	var doc struct {
		Movements []map[string]json.RawMessage
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for _, m := range doc.Movements {
		var id string
		json.Unmarshal(m["id"], &id)
		_, rom := m["romVariants"]
		_, def := m["defaultRomVariant"]
		if (id == "dip") != (rom && def) || (id != "dip" && (rom || def)) {
			t.Errorf("%s: got romVariants present %v, defaultRomVariant present %v, want both only for dip", id, rom, def)
		}
	}
}

// A movement may carry variants and no default, or the reverse; each key is
// present only when it has a value.
func TestCatalogOmitsWhatIsNull(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, rom_variants) VALUES
		('a', 'arms', 'A', '{"x": {"label": "X", "cues": []}}'),
		('b', 'arms', 'B', NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Conn.Exec(ctx, `UPDATE movements SET default_rom_variant = 'x' WHERE id = 'b'`); err != nil {
		t.Fatal(err)
	}
	got, err := db.Catalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Movements []map[string]json.RawMessage
	}
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatal(err)
	}
	for i, c := range []struct {
		name     string
		rom, def bool
	}{{"variants and no default", true, false}, {"default and no variants", false, true}} {
		t.Run(c.name, func(t *testing.T) {
			_, rom := doc.Movements[i]["romVariants"]
			_, def := doc.Movements[i]["defaultRomVariant"]
			if rom != c.rom || def != c.def {
				t.Errorf("movement %d: got romVariants present %v, defaultRomVariant present %v, want %v, %v", i, rom, def, c.rom, c.def)
			}
		})
	}
}
