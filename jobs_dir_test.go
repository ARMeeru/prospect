package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJobsDirLinks covers links in a Harbor jobs directory. One that score or
// audit would read is an error, because skipping it would hide a rate-limit
// hit or an origin fetch. Links the commands never read are allowed.
func TestJobsDirLinks(t *testing.T) {
	for _, c := range []struct {
		path    string
		refused bool
	}{
		{"job2", true},
		{"job/trial2", true},
		{"job/result.json", true},
		{"job/trial/result.json", true},
		{"job/trial/exception.txt", true},
		{"job/trial/agent", true},
		{"job/trial/agent/transcript.txt", true},
		{"job/trial/agent/sessions/s.jsonl", true},
		{"job/trial/agent/debug/latest", false},
		{"job/trial/artifacts/app/result.json", false},
	} {
		t.Run(c.path, func(t *testing.T) {
			jobs, target := t.TempDir(), t.TempDir()
			link := filepath.Join(jobs, filepath.FromSlash(c.path))
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			_, scoreErr := loadSweep(sweepInput{Label: "L", Dir: jobs}, newJoiner(nil))
			for cmd, err := range map[string]error{"score": scoreErr, "audit": runAudit(jobs, "owner/repo")} {
				if !c.refused && err != nil {
					t.Errorf("%s: %v, want the link allowed", cmd, err)
				}
				if c.refused && (err == nil || !strings.Contains(err.Error(), link)) {
					t.Errorf("%s: err = %v, want a refusal naming the link", cmd, err)
				}
			}
		})
	}
}

// TestScoreRefusesLinkedMetadata covers the suite score reads its clusters from.
func TestScoreRefusesLinkedMetadata(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, InstanceID: "task-a", Cluster: "c01"})
	path := filepath.Join(dir, "meta.json")
	outside := filepath.Join(t.TempDir(), "meta.json")
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSuiteInstances(root); err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("err = %v, want the linked meta.json refused", err)
	}
}
