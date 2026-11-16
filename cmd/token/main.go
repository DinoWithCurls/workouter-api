// Command token manages the bearer tokens the API accepts, one per device.
//
//	go run ./cmd/token -new phone       mint a token, print it once
//	go run ./cmd/token -list            every token, revoked ones too
//	go run ./cmd/token -revoke phone    by name or id; the next request fails
//	go run ./cmd/token -restore phone-x make a revoked token live again; refused while another is live
//	go run ./cmd/token -key             print a new app key; touches nothing
//
// Only a hash is stored, so a lost token is revoked and replaced, not
// recovered. -new and -key print their secret alone on stdout, so a script can
// capture it. -key is for WORKOUTER_APP_KEY and the phone's build: the phone
// then enrols itself and shows up in -list as phone-xxxxxxxx. Revoking it lets
// a new device with the key enrol, but never that phone again: a lost phone
// stays out. -restore is the way back from a mistaken revoke.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"workouter-api/internal/api"
	"workouter-api/internal/config"
	"workouter-api/internal/store"
)

func main() {
	var (
		newName = flag.String("new", "", "mint a token for a device with this name")
		list    = flag.Bool("list", false, "list the tokens")
		revoke  = flag.String("revoke", "", "revoke the live token with this name or id")
		restore = flag.String("restore", "", "make the revoked token with this name or id live again")
		newKey  = flag.Bool("key", false, "print a new random app key")
	)
	flag.Parse()

	if err := run(*newName, *list, *revoke, *restore, *newKey); err != nil {
		fmt.Fprintln(os.Stderr, "token:", err)
		os.Exit(1)
	}
}

// newAppKey is 32 random bytes, base64url: no colon, which separates the key
// from the device ID in a bearer.
func newAppKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func run(newName string, list bool, revoke, restore string, newKey bool) error {
	n := 0
	for _, set := range []bool{newName != "", list, revoke != "", restore != "", newKey} {
		if set {
			n++
		}
	}
	if n != 1 {
		return errors.New("give exactly one of -new <name>, -list, -revoke <name>, -restore <name>, -key")
	}
	if newKey {
		k, err := newAppKey()
		if err != nil {
			return err
		}
		fmt.Println(k)
		return nil
	}
	ctx := context.Background()
	conn, err := config.Connect(ctx)
	if err != nil {
		return err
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
	case restore != "":
		t, err := db.RestoreToken(ctx, restore)
		switch {
		case errors.Is(err, store.ErrNotFound):
			return fmt.Errorf("no revoked token with name or id %q", restore)
		case err != nil:
			return err
		}
		fmt.Printf("restored %q\n", t.Name)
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
