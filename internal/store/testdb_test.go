package store

import (
	"testing"

	"workouter-api/internal/testdb"
)

// testDB is a new, empty database with every migration applied, dropped when
// the test ends; see testdb.New.
func testDB(t *testing.T) *DB {
	t.Helper()
	return New(testdb.New(t))
}
