package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestMovementNames(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name) VALUES
		('leg_press', 'quads', 'Leg Press'), ('face_pull', 'rear delts', 'Face Pull')`); err != nil {
		t.Fatal(err)
	}
	got, err := db.MovementNames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["leg_press"] != "Leg Press" || got["face_pull"] != "Face Pull" {
		t.Errorf("names: got %v, want leg_press Leg Press and face_pull Face Pull only", got)
	}
}

func TestMovementDisplayTextMayBeEdited(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, implements)
		VALUES ('upright_row', 'delts', 'Upright Row', '{cable}')`); err != nil {
		t.Fatal(err)
	}
	for _, set := range []string{
		`name = 'Cable Upright Row'`,
		`spot_it = 'a bar pulled to the chin'`,
		`youtube = 'https://youtu.be/x'`,
		`cues = '["elbows lead"]'::jsonb`,
	} {
		if _, err := db.Conn.Exec(ctx, `UPDATE movements SET `+set+` WHERE id = 'upright_row'`); err != nil {
			t.Errorf("UPDATE %s: got err %v, want nil", set, err)
		}
	}
	var name, spot, yt, cues string
	if err := db.Conn.QueryRow(ctx, `SELECT name, spot_it, youtube, cues::text FROM movements WHERE id = 'upright_row'`).
		Scan(&name, &spot, &yt, &cues); err != nil {
		t.Fatal(err)
	}
	if name != "Cable Upright Row" || spot != "a bar pulled to the chin" || yt != "https://youtu.be/x" || cues != `["elbows lead"]` {
		t.Errorf("row after edits: got %q %q %q %s, want %q %q %q %s", name, spot, yt, cues,
			"Cable Upright Row", "a bar pulled to the chin", "https://youtu.be/x", `["elbows lead"]`)
	}
}

func TestMovementMeaningIsAppendOnly(t *testing.T) {
	db, ctx := testDB(t), context.Background()
	if _, err := db.Conn.Exec(ctx, `INSERT INTO movements (id, muscle, name, implements)
		VALUES ('upright_row', 'delts', 'Upright Row', '{cable}')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, stmt, why string }{
		{"muscle", `UPDATE movements SET muscle = 'traps' WHERE id = 'upright_row'`, "append-only"},
		{"implements", `UPDATE movements SET implements = '{barbell}' WHERE id = 'upright_row'`, "append-only"},
		{"id", `UPDATE movements SET id = 'high_pull' WHERE id = 'upright_row'`, "append-only"},
		{"created_at", `UPDATE movements SET created_at = now() + interval '1 day' WHERE id = 'upright_row'`, "append-only"},
		{"name with muscle", `UPDATE movements SET name = 'Row', muscle = 'traps' WHERE id = 'upright_row'`, "append-only"},
		{"delete", `DELETE FROM movements WHERE id = 'upright_row'`, "never DELETEd"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := db.Conn.Exec(ctx, c.stmt)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "23001" {
				t.Errorf("%s: got %v, want restrict_violation", c.stmt, err)
				return
			}
			if !strings.Contains(pg.Message, c.why) {
				t.Errorf("%s: message %q, want %q in it", c.stmt, pg.Message, c.why)
			}
		})
	}
	var n int
	var muscle, name string
	if err := db.Conn.QueryRow(ctx, `SELECT count(*), min(muscle), min(name) FROM movements`).Scan(&n, &muscle, &name); err != nil {
		t.Fatal(err)
	}
	if n != 1 || muscle != "delts" || name != "Upright Row" {
		t.Errorf("row changed despite refusals: got %d %s %s, want 1 delts Upright Row", n, muscle, name)
	}
}
