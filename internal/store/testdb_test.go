package store

import (
	"testing"

	"workouter-api/internal/testdb"
)

// testDB is testdb.New as a *DB.
func testDB(t *testing.T) *DB {
	t.Helper()
	return New(testdb.New(t))
}
