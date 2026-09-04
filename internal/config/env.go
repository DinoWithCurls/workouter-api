// Package config finds the API key without putting it on a flag.
//
// A key passed as -key lands in shell history and in ps output. The two
// acceptable sources are the process environment and a .env file that is
// never committed, and this package reads both in that order.
package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

const KeyName = "GROQ_API_KEY"

// LoadEnvFile reads KEY=VALUE lines and sets any name not already present in
// the environment. Values already exported win, so a one-off override on the
// command line does not require editing the file.
//
// A missing file is not an error: the environment alone is a valid setup.
func LoadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if _, present := os.LookupEnv(name); !present {
			os.Setenv(name, value)
		}
	}
	return sc.Err()
}

// APIKey returns the Groq key, or an error naming both places it was not.
func APIKey() (string, error) {
	key := strings.TrimSpace(os.Getenv(KeyName))
	if key == "" {
		return "", fmt.Errorf("%s is not set: export it, or put it in the .env file next to go.mod", KeyName)
	}
	return key, nil
}

// Redact renders a key for logs and health checks. Enough to tell two keys
// apart; not enough to use one.
func Redact(key string) string {
	if key == "" {
		return "missing"
	}
	if len(key) <= 10 {
		return "present"
	}
	return key[:4] + "..." + key[len(key)-4:]
}
