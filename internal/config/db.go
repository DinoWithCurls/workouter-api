package config

import (
	"context"
	"fmt"
	neturl "net/url"
	"os"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DatabaseURLName is the variable DatabaseURL reads.
const DatabaseURLName = "DATABASE_URL"

// DatabaseURL is one variable, no components: a URL is one string that a
// managed provider hands you ready to paste. It is never a flag, for the same
// reason the API key is never a flag: it contains a password, and flags land in
// shell history and in ps output.
func DatabaseURL() (string, error) {
	url := strings.TrimSpace(os.Getenv(DatabaseURLName))
	if url == "" {
		return "", fmt.Errorf("%s is not set: export it, or put it in the .env file next to go.mod "+
			"(docker compose up -d, then copy the line from .env.example)", DatabaseURLName)
	}
	return url, nil
}

// Connect opens one connection to DATABASE_URL, read from the environment or
// .env. A connection that fails names the redacted URL and how to start the
// local database, the usual cause.
func Connect(ctx context.Context) (*pgx.Conn, error) {
	_ = LoadEnvFile(".env")
	url, err := DatabaseURL()
	if err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w\n\nis the database up? `docker compose up -d`", RedactURL(url), err)
	}
	return conn, nil
}

// DatabaseName is the database a URL names, without host, user or password:
// what a run file may record about where it ran. "" when the URL has none.
func DatabaseName(url string) string {
	u, err := neturl.Parse(url)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(u.Path, "/")
}

var passwordInURL = regexp.MustCompile(`://([^:/@]+):([^@]*)@`)

// RedactURL renders a connection string for logs and health checks: everything
// except the password, which is replaced rather than truncated so the shape of
// the URL stays readable.
func RedactURL(url string) string {
	return passwordInURL.ReplaceAllString(url, "://$1:***@")
}
