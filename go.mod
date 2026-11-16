module workouter-api

go 1.27.4

require (
	// The first dependency this module has ever had, and it is a Postgres driver.
	// There is no version of "talk to Postgres" that is standard library, and pgx
	// is the one that speaks the binary protocol and handles numeric without
	// routing exact weights through a float. Run `go mod tidy` to write go.sum.
	github.com/jackc/pgx/v5 v5.11.0
	github.com/tiktoken-go/tokenizer v0.10.0
	golang.org/x/time v0.16.0
)

require (
	github.com/dlclark/regexp2/v2 v2.5.1 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	golang.org/x/sync v0.23.0 // indirect
	golang.org/x/text v0.42.0 // indirect
)
