package seed

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/workout"
)

// reportDrift compares what the files say against what the store already holds,
// for what is append-only (an implement's rungs, beyond_step and inverted, and
// `movements.muscle` and `movements.implements`), and fails if they disagree.
// A movement's display text is not drift: syncDisplayText updates it.
//
// A new row is not drift -- that is the additive case these tables are built
// for, and the inserts handle it. Drift is a row that exists and differs.
func reportDrift(ctx context.Context, conn *pgx.Conn, lib workout.Library, gym workout.GymProfile) error {
	var diffs []string

	rows, err := conn.Query(ctx, `SELECT id, label, basis, rungs, beyond_step, inverted FROM implements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	stored := map[string]workout.Implement{}
	for rows.Next() {
		var id string
		var im workout.Implement
		var beyond *float64
		if err := rows.Scan(&id, &im.Label, &im.Basis, &im.Rungs, &beyond, &im.Inverted); err != nil {
			rows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		if beyond != nil {
			im.BeyondStep = *beyond
		}
		stored[id] = im
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, id := range sortedKeys(gym.Implements) {
		was, ok := stored[id]
		if !ok {
			continue
		}
		f := gym.Implements[id]
		if !sameFloats(was.Rungs, f.Rungs) {
			diffs = append(diffs, fmt.Sprintf("implement %s: rungs stored %v, file %v", id, was.Rungs, f.Rungs))
		}
		if was.BeyondStep != f.BeyondStep {
			diffs = append(diffs, fmt.Sprintf("implement %s: beyondStep stored %v, file %v", id, was.BeyondStep, f.BeyondStep))
		}
		if was.Inverted != f.Inverted {
			diffs = append(diffs, fmt.Sprintf("implement %s: inverted stored %v, file %v", id, was.Inverted, f.Inverted))
		}
	}

	mrows, err := conn.Query(ctx, `SELECT id, muscle, implements FROM movements`)
	if err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	type mrow struct {
		muscle     string
		implements []string
	}
	storedM := map[string]mrow{}
	for mrows.Next() {
		var id string
		var m mrow
		if err := mrows.Scan(&id, &m.muscle, &m.implements); err != nil {
			mrows.Close()
			return fmt.Errorf("drift check: %w", err)
		}
		storedM[id] = m
	}
	mrows.Close()
	if err := mrows.Err(); err != nil {
		return fmt.Errorf("drift check: %w", err)
	}
	for _, p := range lib.Patterns {
		was, ok := storedM[p.ID]
		if !ok {
			continue
		}
		if was.muscle != p.Muscle {
			diffs = append(diffs, fmt.Sprintf("movement %s: muscle stored %q, file %q", p.ID, was.muscle, p.Muscle))
		}
		if !sameStrings(was.implements, gym.Movements[p.ID]) {
			diffs = append(diffs, fmt.Sprintf("movement %s: implements stored %v, file %v",
				p.ID, was.implements, gym.Movements[p.ID]))
		}
	}

	if len(diffs) == 0 {
		return nil
	}
	sort.Strings(diffs)
	return fmt.Errorf("the files and the store disagree on %d field(s), and these are\nappend-only so a re-seed cannot reconcile them:\n\n  %s\n\nWrite a migration, or start clean:\n  docker compose down -v && docker compose up -d && go run ./cmd/dbmigrate && go run ./cmd/dbseed",
		len(diffs), strings.Join(diffs, "\n  "))
}

// syncDisplayText brings the stored display text of every movement the store
// already holds (name, spot_it, youtube, cues, rom_variants,
// default_rom_variant) to what the file says, and returns one line per movement
// changed. The trigger on `movements` lets these columns change; reportDrift
// has already refused anything else.
func syncDisplayText(ctx context.Context, conn *pgx.Conn, lib workout.Library) ([]string, error) {
	rows, err := conn.Query(ctx, `SELECT id, name, COALESCE(spot_it, ''), COALESCE(youtube, ''), cues, rom_variants, COALESCE(default_rom_variant, '') FROM movements`)
	if err != nil {
		return nil, fmt.Errorf("display text: %w", err)
	}
	type text struct {
		name, spotIt, youtube string
		cues                  []string
		rom                   map[string]workout.RomVariant
		defaultRom            string
	}
	stored := map[string]text{}
	for rows.Next() {
		var id string
		var t text
		var raw, rom []byte
		if err := rows.Scan(&id, &t.name, &t.spotIt, &t.youtube, &raw, &rom, &t.defaultRom); err != nil {
			rows.Close()
			return nil, fmt.Errorf("display text: %w", err)
		}
		if err := json.Unmarshal(raw, &t.cues); err != nil {
			rows.Close()
			return nil, fmt.Errorf("display text: movement %s cues: %w", id, err)
		}
		if rom != nil {
			if err := json.Unmarshal(rom, &t.rom); err != nil {
				rows.Close()
				return nil, fmt.Errorf("display text: movement %s rom variants: %w", id, err)
			}
		}
		stored[id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("display text: %w", err)
	}

	var lines []string
	for _, p := range lib.Patterns {
		was, ok := stored[p.ID]
		if !ok {
			continue
		}
		var changed []string
		if was.name != p.Name {
			changed = append(changed, "name")
		}
		if was.spotIt != p.SpotIt {
			changed = append(changed, "spot_it")
		}
		if was.youtube != p.Youtube {
			changed = append(changed, "youtube")
		}
		if !sameStrings(was.cues, p.Cues) {
			changed = append(changed, "cues")
		}
		if !reflect.DeepEqual(was.rom, p.RomVariants) && (len(was.rom) > 0 || len(p.RomVariants) > 0) {
			changed = append(changed, "rom_variants")
		}
		if was.defaultRom != p.DefaultRomVariant {
			changed = append(changed, "default_rom_variant")
		}
		if len(changed) == 0 {
			continue
		}
		cues, err := cuesJSON(p.Cues)
		if err != nil {
			return nil, fmt.Errorf("movement %s cues: %w", p.ID, err)
		}
		rom, err := romVariantsJSON(p.RomVariants)
		if err != nil {
			return nil, fmt.Errorf("movement %s rom variants: %w", p.ID, err)
		}
		if _, err := conn.Exec(ctx, `
			UPDATE movements SET name = $2, spot_it = $3, youtube = $4, cues = $5::jsonb,
				rom_variants = $6::jsonb, default_rom_variant = $7
			WHERE id = $1`,
			p.ID, p.Name, nilIfEmpty(p.SpotIt), nilIfEmpty(p.Youtube), cues, rom, nilIfEmpty(p.DefaultRomVariant)); err != nil {
			return nil, fmt.Errorf("movement %s: %w", p.ID, err)
		}
		lines = append(lines, fmt.Sprintf("movement %s: %s updated", p.ID, strings.Join(changed, ", ")))
	}
	return lines, nil
}

func sameFloats(a, b []float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
