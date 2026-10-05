package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
)

// ClaimModel takes the lock that says this process owns model calls for one
// Groq key, and holds it for as long as conn is open. Groq's limits are per
// account, not per process: the server and an eval on the same key share one
// 8,000-token minute, and neither sees the other spend. So only one process
// on a key calls the model at a time; a second gets false. The lock is in
// Postgres, so it holds across every process on the same database; a process
// on another database cannot see it, which is why a deployed server has a key
// of its own.
//
// conn must be one connection, not a pool: a session lock belongs to the
// connection that took it.
func ClaimModel(ctx context.Context, conn Conn, apiKey string) (bool, error) {
	sum := sha256.Sum256([]byte("workouter model owner\x00" + apiKey))
	var ok bool
	err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, int64(binary.BigEndian.Uint64(sum[:8]))).Scan(&ok)
	return ok, err
}

// ErrModelOwned is the message for a process refused the model.
const ErrModelOwned = "another process owns model calls for this Groq key (the server, or another run on this database); stop it, wait for it, or use a different GROQ_API_KEY"
