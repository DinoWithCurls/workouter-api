package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

const DatabaseURLName = "DATABASE_URL"

// DatabaseURL returns the connection string, or an error naming where it was
// not found.
//
// One variable, no components. A host/port/user/password/dbname set is five
// things to keep in step across three environments; a URL is one string that
// a managed provider hands you ready to paste. It is never a flag, for the
// same reason the API key is never a flag: it contains a password, and flags
// land in shell history and in ps output.
func DatabaseURL() (string, error) {
	url := strings.TrimSpace(os.Getenv(DatabaseURLName))
	if url == "" {
		return "", fmt.Errorf("%s is not set: export it, or put it in the .env file next to go.mod "+
			"(docker compose up -d, then copy the line from .env.example)", DatabaseURLName)
	}
	return url, nil
}

var passwordInURL = regexp.MustCompile(`://([^:/@]+):([^@]*)@`)

// RedactURL renders a connection string for logs and health checks: everything
// except the password, which is replaced rather than truncated so the shape of
// the URL stays readable.
func RedactURL(url string) string {
	return passwordInURL.ReplaceAllString(url, "://$1:***@")
}
