// Package load reads the inputs from disk.
//
// Every input lives outside this repo, in the workout folder that also holds
// the app and the skill. Nothing here writes; nothing here is copied in. The
// files on disk are the only copy, and a stale duplicate inside this repo is
// exactly the drift the app's sync-skill-data script exists to prevent.
package load

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"workouter-api/internal/model"
)

// Paths resolves everything from the workout folder root (the parent of this
// repo by default), so a different checkout only changes one flag.
type Paths struct {
	Root string
}

func (p Paths) skill(name string) string {
	return filepath.Join(p.Root, "skill-v2", "references", name)
}
func (p Paths) logsDir() string     { return filepath.Join(p.Root, "plans and logs") }
func (p Paths) Library() string     { return p.skill("movement-library.json") }
func (p Paths) GymProfile() string  { return p.skill("gym-profile.json") }
func (p Paths) UserProfile() string { return p.skill("user-profile.json") }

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

func Library(p Paths) (model.Library, error) {
	var l model.Library
	err := readJSON(p.Library(), &l)
	return l, err
}

func GymProfile(p Paths) (model.GymProfile, error) {
	var g model.GymProfile
	err := readJSON(p.GymProfile(), &g)
	return g, err
}

// UserProfile is passed through as raw JSON on purpose. It is the one input
// whose shape is still moving — openIssues was reshaped on 2026-08-11 — and
// the generator sends it verbatim rather than reading fields out of it.
func UserProfile(p Paths) ([]byte, error) { return os.ReadFile(p.UserProfile()) }

var (
	planFile = regexp.MustCompile(`^week-(\d+)-plan\.json$`)
	logFile  = regexp.MustCompile(`^workout-log-week-(\d+)\.json$`)
)

// Weeks reads every plan and log in the folder, keyed by week number. A week
// with a plan and no log is normal (it has not been trained yet); a log with
// no plan is not, and is reported rather than skipped.
func Weeks(p Paths) (map[int]model.Plan, map[int]model.Log, error) {
	entries, err := os.ReadDir(p.logsDir())
	if err != nil {
		return nil, nil, err
	}
	plans := map[int]model.Plan{}
	logs := map[int]model.Log{}
	for _, e := range entries {
		name := e.Name()
		if m := planFile.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			var pl model.Plan
			if err := readJSON(filepath.Join(p.logsDir(), name), &pl); err != nil {
				return nil, nil, err
			}
			plans[n] = pl
			continue
		}
		if m := logFile.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			var lg model.Log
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

// SortedWeeks returns the week numbers present in m, ascending.
func SortedWeeks[T any](m map[int]T) []int {
	ws := make([]int, 0, len(m))
	for w := range m {
		ws = append(ws, w)
	}
	sort.Ints(ws)
	return ws
}

// WeekFile is one plan or log file, kept as the bytes on disk.
//
// The typed readers above are for code that needs to look inside a week. This
// is for code that needs to STORE one. A struct round-trip drops every field
// the struct does not know about, and the fields model.Plan and model.Log do
// not know about are exactly the ones the app still owes -- day notes, the
// effective implement. Storing the bytes means they arrive the day the app
// sends them rather than being discarded on the way in.
type WeekFile struct {
	Week int
	Kind string // "plan" or "log"
	Name string
	Raw  []byte
}

// WeekFiles returns every plan and log in the folder, ascending by week and
// with plans before logs, so a run is reproducible and a diff of its output is
// readable.
func WeekFiles(p Paths) ([]WeekFile, error) {
	entries, err := os.ReadDir(p.logsDir())
	if err != nil {
		return nil, err
	}
	var out []WeekFile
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
		out = append(out, WeekFile{Week: n, Kind: kind, Name: name, Raw: raw})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Week != out[j].Week {
			return out[i].Week < out[j].Week
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

// Days reads decided days from a plan (runs/*-plan.json, or a week file) or a
// bare array of days (runs/*-decisions.json).
func Days(path string) ([]model.PlanDay, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p model.Plan
	if err := json.Unmarshal(b, &p); err == nil && len(p.Days) > 0 {
		return p.Days, nil
	}
	var days []model.PlanDay
	if err := json.Unmarshal(b, &days); err == nil && len(days) > 0 {
		return days, nil
	}
	return nil, fmt.Errorf("%s: neither a plan nor a list of days", path)
}
