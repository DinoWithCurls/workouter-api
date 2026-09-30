// Package migrations carries the schema as numbered SQL files, embedded in the
// binary.
//
// Embedded rather than read from disk so that applying a migration does not
// depend on the working directory, and so the binary that runs on a server is
// the same artefact as the one that ran in development.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
