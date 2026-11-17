package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"workouter-api/internal/groq"
)

// Run is a file in runs/: the days a command planned, and what it planned them
// from. Old files are the bare list of days with no Meta, and ReadRun still
// reads them.
type Run struct {
	Meta Meta
	Days []Day
}

// Meta is where a run came from, so a re-score can tell which code, rules and
// database it ran against, and can refuse a run that belongs to another.
type Meta struct {
	Tool   string
	Commit string
	// Dirty says the checkout had uncommitted changes, so Commit is not the
	// whole of the code that ran.
	Dirty       bool
	RulesSHA256 string
	// Database is the database's name alone, never the URL it came from.
	Database string
	Week     int
	Days     []int
	Phase    string
	// Prompt is the prompt version the run used: "v1" or "v2". A run file
	// without it reads as v1.
	Prompt   string
	Effort   string
	Cap      int
	MaxOut   int
	MaxTurns int
	Model    string
	Started  time.Time
}

// PromptVersion is the prompt the run used: a file written before the field
// existed reads as v1.
func (m Meta) PromptVersion() string {
	if m.Prompt == "" {
		return "v1"
	}
	return m.Prompt
}

// NewMeta is a run's Meta with what only the environment knows filled in: the
// time, the model, the checkout, the rules read. The caller sets the rest.
func NewMeta(tool string, rules []byte, database string) Meta {
	sum := sha256.Sum256(rules)
	m := Meta{Tool: tool, RulesSHA256: hex.EncodeToString(sum[:]), Database: database, Model: groq.DefaultModel, Started: time.Now()}
	m.Commit, m.Dirty = checkout()
	return m
}

// checkout is the commit the working directory is at and whether it has
// uncommitted changes. Outside a checkout, or with no git, both are empty.
func checkout() (commit string, dirty bool) {
	head, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", false
	}
	status, err := exec.Command("git", "status", "--porcelain").Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(head)), len(bytes.TrimSpace(status)) > 0
}

// Tokens is what the run spent: every turn of every day, accepted or not.
func (r Run) Tokens() int {
	n := 0
	for _, d := range r.Days {
		n += d.Tokens()
	}
	return n
}

// Turns is how many requests the run sent.
func (r Run) Turns() int {
	n := 0
	for _, d := range r.Days {
		n += len(d.Turns)
	}
	return n
}

// Accepted is the days the gate accepted, in order.
func (r Run) Accepted() []Day {
	var out []Day
	for _, d := range r.Days {
		if d.Accepted {
			out = append(out, d)
		}
	}
	return out
}

// ReadRun reads a run file: the object WriteRun makes, or the bare list of days
// older files hold, which comes back with a zero Meta. A plan or any other JSON
// is refused: its fields would otherwise decode into empty days.
func ReadRun(path string) (Run, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Run{}, err
	}
	var r Run
	switch b = bytes.TrimSpace(b); {
	case bytes.HasPrefix(b, []byte("{")):
		err = json.Unmarshal(b, &r)
		if err == nil && r.Meta.Tool == "" {
			err = errNotARun
		}
	case bytes.HasPrefix(b, []byte("[")):
		err = json.Unmarshal(b, &r.Days)
		if err == nil && !hasTurns(r.Days) {
			err = errNotARun
		}
	default:
		err = errNotARun
	}
	if err != nil {
		return Run{}, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

var errNotARun = errors.New("not a run file")

// hasTurns says some day was conversed: a list of plan days decodes as days
// with none.
func hasTurns(days []Day) bool {
	for _, d := range days {
		if len(d.Turns) > 0 {
			return true
		}
	}
	return false
}

// IsNotARun says err is ReadRun finding something that is not a run file, as
// opposed to a file it could not read.
func IsNotARun(err error) bool { return errors.Is(err, errNotARun) }

// WriteRun writes a run file, making its folder.
func WriteRun(path string, r Run) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}
