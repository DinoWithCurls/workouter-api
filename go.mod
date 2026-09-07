module workouter-api

go 1.27.0

// The first dependency this module has ever had, and it is a Postgres driver.
// There is no version of "talk to Postgres" that is standard library, and pgx
// is the one that speaks the binary protocol and handles numeric without
// routing exact weights through a float. Run `go mod tidy` to write go.sum.
require github.com/jackc/pgx/v5 v5.7.5

require (
	github.com/dlclark/regexp2/v2 v2.5.1 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/tiktoken-go/tokenizer v0.8.1 // indirect
	golang.org/x/crypto v0.37.0 // indirect
	golang.org/x/text v0.24.0 // indirect
)
