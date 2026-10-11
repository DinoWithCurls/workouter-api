package store

import (
	"context"
	"testing"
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
		t.Errorf("names: %v", got)
	}
}
