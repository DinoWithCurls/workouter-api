package seed

// The seed inputs are read from disk: the movement library, the gym profile,
// the user profile, and the stored plan and log files.
//
// The inputs live outside this repo, in a data folder next to it. Nothing here
// writes, and nothing is copied in: the files on disk are the only copy, and a
// stale duplicate inside the repo would drift.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"workouter-api/internal/workout"
)

// dataPaths resolves everything from the data folder root (the parent of this
// repo by default), so a different checkout only changes one flag.
type dataPaths struct {
	Root string
}

// The movement library, gym profile and user profile are the skill's reference
// files, which are canonical; the app fetches the first two from the API.
func (p dataPaths) reference(name string) string {
	return filepath.Join(p.Root, "skill-v2", "references", name)
}
func (p dataPaths) logsDir() string         { return filepath.Join(p.Root, "plans and logs") }
func (p dataPaths) libraryFile() string     { return p.reference("movement-library.json") }
func (p dataPaths) gymProfileFile() string  { return p.reference("gym-profile.json") }
func (p dataPaths) userProfileFile() string { return p.reference("user-profile.json") }

func readJSON[T any](path string, out *T) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

func readLibrary(p dataPaths) (workout.Library, error) {
	var l workout.Library
	err := readJSON(p.libraryFile(), &l)
	return l, err
}

func readGymProfile(p dataPaths) (workout.GymProfile, error) {
	var g workout.GymProfile
	err := readJSON(p.gymProfileFile(), &g)
	return g, err
}

// readUserProfile passes the profile through as raw JSON on purpose. It is the
// one input whose shape still moves, so it is stored verbatim rather than read
// field by field.
func readUserProfile(p dataPaths) ([]byte, error) { return os.ReadFile(p.userProfileFile()) }

var (
	planFile = regexp.MustCompile(`^week-(\d+)-plan\.json$`)
	logFile  = regexp.MustCompile(`^workout-log-week-(\d+)\.json$`)
)

// readWeeks reads every plan and log in the folder, keyed by week number. A week
// with a plan and no log is normal (it has not been trained yet); a log with
// no plan is not, and is reported rather than skipped.
func readWeeks(p dataPaths) (map[int]workout.Plan, map[int]workout.Log, error) {
	entries, err := os.ReadDir(p.logsDir())
	if err != nil {
		return nil, nil, err
	}
	plans := map[int]workout.Plan{}
	logs := map[int]workout.Log{}
	for _, e := range entries {
		name := e.Name()
		if m := planFile.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			var pl workout.Plan
			if err := readJSON(filepath.Join(p.logsDir(), name), &pl); err != nil {
				return nil, nil, err
			}
			plans[n] = pl
			continue
		}
		if m := logFile.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			var lg workout.Log
			if err := readJSON(filepath.Join(p.logsDir(), name), &lg); err != nil {
				return nil, nil, err
			}
			logs[n] = lg
		}
	}
	for w := range logs {
		if _, ok := plans[w]; !ok {
			return nil, nil, fmt.Errorf("week %d has a log but no plan", w)
		}
	}
	return plans, logs, nil
}

// weekFile is one plan or log file, kept as the bytes on disk.
//
// The typed readers above are for code that needs to look inside a week. This
// is for code that needs to STORE one. A struct round-trip drops every field
// the struct does not know about, such as day notes or the effective
// implement. Storing the bytes keeps them.
type weekFile struct {
	Week int
	Kind string // "plan" or "log"
	Name string
	Raw  []byte
}

// weekFiles returns every plan and log in the folder, ascending by week and
// with plans before logs, so a run is reproducible and a diff of its output is
// readable.
func weekFiles(p dataPaths) ([]weekFile, error) {
	entries, err := os.ReadDir(p.logsDir())
	if err != nil {
		return nil, err
	}
	var out []weekFile
	for _, e := range entries {
		name := e.Name()
		kind := ""
		var num string
		if m := planFile.FindStringSubmatch(name); m != nil {
			kind, num = "plan", m[1]
		} else if m := logFile.FindStringSubmatch(name); m != nil {
			kind, num = "log", m[1]
		} else {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a week number", name, num)
		}
		raw, err := os.ReadFile(filepath.Join(p.logsDir(), name))
		if err != nil {
			return nil, err
		}
		if !json.Valid(raw) {
			return nil, fmt.Errorf("%s is not valid JSON", name)
		}
		out = append(out, weekFile{Week: n, Kind: kind, Name: name, Raw: raw})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Week != out[j].Week {
			return out[i].Week < out[j].Week
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}
