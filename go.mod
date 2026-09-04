module workouter-api

go 1.27.0

// The first dependency this module has ever had, and it is a Postgres driver.
// There is no version of "talk to Postgres" that is standard library, and pgx
// is the one that speaks the binary protocol and handles numeric without
// routing exact weights through a float. Run `go mod tidy` to write go.sum.
require github.com/jackc/pgx/v5 v5.7.5
