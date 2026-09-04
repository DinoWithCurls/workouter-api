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
func (p Paths) SkillRules() string  { return filepath.Join(p.Root, "skill-v2", "SKILL.md") }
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

func SkillRules(p Paths) ([]byte, error) { return os.ReadFile(p.SkillRules()) }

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
