package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// manifestSchema is the current suite.json schema version.
const manifestSchema = 1

// stageRecord is one pipeline stage's entry in suite.json.
type stageRecord struct {
	Name      string         `json:"name"`
	Timestamp string         `json:"timestamp"`
	Status    string         `json:"status"` // ok | failed | skipped
	Note      string         `json:"note,omitempty"`
	Counts    map[string]int `json:"counts,omitempty"`
}

// suiteManifest is suite.json at a tasks root: repo identity, mine config,
// per-stage records, and totals. score and later phases read it.
type suiteManifest struct {
	Schema   int               `json:"schema"`
	RepoName string            `json:"repo_name"`
	RepoURL  string            `json:"repo_url,omitempty"`
	RepoPath string            `json:"repo_path,omitempty"`
	Since    string            `json:"since,omitempty"`
	Limit    int               `json:"limit,omitempty"`
	Public   bool              `json:"public"`
	Env      map[string]string `json:"env,omitempty"`
	Stages   []stageRecord     `json:"stages"`
	Totals   map[string]int    `json:"totals,omitempty"`
}

// mine replaces each task directory, so only the top-level entries need
// checking before it writes suite.json and the reports.
func checkSuiteRoot(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := checkSuiteEntry(filepath.Join(root, e.Name()), e); err != nil {
			return err
		}
	}
	return nil
}

// checkSuite also refuses symlinks inside task directories, which the later
// stages rewrite and mount into containers. Only the source tree under
// environment/repo may contain links: no stage follows them.
func checkSuite(root string) error {
	if err := checkSuiteRoot(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() || !isTaskDir(dir) {
			continue
		}
		repo := filepath.Join(dir, "environment", "repo")
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := checkSuiteEntry(p, d); err != nil {
				return err
			}
			if p == repo && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func checkSuiteEntry(path string, entry os.DirEntry) error {
	switch {
	case entry.IsDir(), entry.Type().IsRegular():
		return nil
	case entry.Type()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symlink, refusing to use this suite", path)
	default:
		return fmt.Errorf("%s: expected a regular file or directory", path)
	}
}

// isTaskDir reports whether dir holds a task: stages act on directories with
// a meta.json or a task.toml and ignore the rest.
func isTaskDir(dir string) bool {
	for _, f := range []string{"meta.json", "task.toml"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			return true
		}
	}
	return false
}

// loadManifest reads suite.json under root; (nil, nil) when absent.
func loadManifest(root string) (*suiteManifest, error) {
	raw, err := os.ReadFile(filepath.Join(root, "suite.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var m suiteManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (m *suiteManifest) save(root string) error {
	mj, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, "suite.json"), mj, 0o644)
}

// stage returns the record for name, or nil.
func (m *suiteManifest) stage(name string) *stageRecord {
	for i := range m.Stages {
		if m.Stages[i].Name == name {
			return &m.Stages[i]
		}
	}
	return nil
}

// setStage upserts a stage record (matched by name) with a fresh timestamp.
func (m *suiteManifest) setStage(name, status, note string, counts map[string]int) {
	rec := stageRecord{
		Name:      name,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Status:    status,
		Note:      note,
		Counts:    counts,
	}
	if cur := m.stage(name); cur != nil {
		*cur = rec
		return
	}
	m.Stages = append(m.Stages, rec)
}

// recordStage upserts a stage record in an existing suite.json. Roots
// without a manifest (pre-manifest suites) are left untouched: stage
// commands remain usable there, they just are not tracked.
func recordStage(root, name, status, note string, counts map[string]int) {
	m, err := loadManifest(root)
	if err != nil || m == nil {
		return
	}
	m.setStage(name, status, note, counts)
	m.save(root)
}
