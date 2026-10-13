// Command token manages the bearer tokens the API accepts, one per device.
//
//	go run ./cmd/token -new phone       mint a token, print it once
//	go run ./cmd/token -list            every token, revoked ones too
//	go run ./cmd/token -revoke phone    by name or id; the next request fails
//
// Only a hash is stored, so a lost token is revoked and replaced, not
// recovered. -new prints the token alone on stdout, so a script can capture it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"workouter-api/internal/api"
	"workouter-api/internal/config"
	"workouter-api/internal/store"
)

func main() {
	var (
		newName = flag.String("new", "", "mint a token for a device with this name")
		list    = flag.Bool("list", false, "list the tokens")
		revoke  = flag.String("revoke", "", "revoke the live token with this name or id")
	)
	flag.Parse()

	if err := run(*newName, *list, *revoke); err != nil {
		fmt.Fprintln(os.Stderr, "token:", err)
		os.Exit(1)
	}
}

func run(newName string, list bool, revoke string) error {
	n := 0
	for _, set := range []bool{newName != "", list, revoke != ""} {
		if set {
			n++
		}
	}
	if n != 1 {
		return errors.New("give exactly one of -new <name>, -list, -revoke <name>")
	}
	_ = config.LoadEnvFile(".env")
	url, err := config.DatabaseURL()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return fmt.Errorf("connecting to %s: %w", config.RedactURL(url), err)
	}
	defer conn.Close(ctx)
	db := store.New(conn)

	switch {
	case newName != "":
		t, plain, err := db.CreateToken(ctx, api.PersonID, newName)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "token %s for %q; it is shown once and cannot be recovered:\n", t.ID, t.Name)
		fmt.Println(plain)
	case list:
		tokens, err := db.Tokens(ctx)
		if err != nil {
			return err
		}
		for _, t := range tokens {
			state := "live"
			if t.RevokedAt != nil {
				state = "revoked " + t.RevokedAt.Format(time.DateOnly)
			}
			fmt.Printf("%s  %-16s  created %s  %s\n", t.ID, t.Name, t.CreatedAt.Format(time.DateOnly), state)
		}
	default:
		if err := db.RevokeToken(ctx, revoke); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("no live token with name or id %q", revoke)
			}
			return err
		}
		fmt.Printf("revoked %q\n", revoke)
	}
	return nil
}
