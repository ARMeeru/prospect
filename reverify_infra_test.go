package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type rvStub struct {
	build    func(tag, dir string) (string, error)
	trial    func(tag, dir, supportDir string) (string, string, string, string, error)
	codeOnly func(tag, dir string, support []string) (string, error)
	solo     func(tag, dir, supportDir, testSh string) (string, string, string, string, error)
	hunk     func(tag, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error)
}

// installRVStub swaps the Docker-backed reverify steps for scripted ones.
func installRVStub(t *testing.T, stub rvStub) {
	t.Helper()
	oldBuild, oldRemove, oldTrial, oldCodeOnly, oldSolo, oldHunk := rvBuildImageFn, rvRemoveImageFn, rvTrialFn, rvCodeOnlyFn, rvSoloFn, rvHunkFn
	if stub.build != nil {
		rvBuildImageFn = stub.build
		rvRemoveImageFn = func(string) {}
	}
	if stub.trial != nil {
		rvTrialFn = stub.trial
	}
	if stub.codeOnly != nil {
		rvCodeOnlyFn = stub.codeOnly
	}
	if stub.solo != nil {
		rvSoloFn = stub.solo
	}
	if stub.hunk != nil {
		rvHunkFn = stub.hunk
	}
	t.Cleanup(func() {
		rvBuildImageFn = oldBuild
		rvRemoveImageFn = oldRemove
		rvTrialFn = oldTrial
		rvCodeOnlyFn = oldCodeOnly
		rvSoloFn = oldSolo
		rvHunkFn = oldHunk
	})
}

func writeRVTask(t *testing.T, root, name string, meta *Meta) string {
	t.Helper()
	dir := filepath.Join(root, name)
	writeTree(t, dir, map[string]string{"task.toml": "[task]\n"})
	if meta != nil {
		raw, err := json.MarshalIndent(meta, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertFileUnchanged(t *testing.T, path string, before []byte) {
	t.Helper()
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("%s changed:\nbefore: %s\nafter: %s", path, before, after)
	}
}

func unexpectedTrial(t *testing.T) func(string, string, string) (string, string, string, string, error) {
	return func(tag, dir, supportDir string) (string, string, string, string, error) {
		t.Errorf("unexpected trial for %s", dir)
		return "", "", "", "", errors.New("unexpected trial")
	}
}

func unexpectedCodeOnly(t *testing.T) func(string, string, []string) (string, error) {
	return func(tag, dir string, support []string) (string, error) {
		t.Errorf("unexpected code-only run for %s", dir)
		return "", errors.New("unexpected code-only run")
	}
}

func TestReverifyInfraErrorOnTrialError(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}, StagesRun: []string{"mine"}})
	beforeMeta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	beforeTOML, err := os.ReadFile(filepath.Join(dir, "task.toml"))
	if err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			return "", "", "", "", errors.New("docker run: exit 1")
		},
		codeOnly: unexpectedCodeOnly(t),
	})

	r := reverifyOne(dir, 0)
	if r.Verdict != "infra-error" {
		t.Fatalf("verdict = %q, want infra-error (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "trial 1") || !strings.Contains(r.Note, "docker run") {
		t.Errorf("note = %q, want the trial error", r.Note)
	}
	assertFileUnchanged(t, filepath.Join(dir, "meta.json"), beforeMeta)
	assertFileUnchanged(t, filepath.Join(dir, "task.toml"), beforeTOML)
}

func TestReverifyInfraErrorOnCodeOnlyError(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	writeTree(t, filepath.Join(dir, "environment", "repo"), map[string]string{"go.mod": "module x\n"})
	writeTree(t, filepath.Join(dir, "solution", "overlay"), map[string]string{"assets/data.txt": "x\n"})
	beforeMeta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			return "0", "1", "--- FAIL: TestX (0.00s)\n", "", nil
		},
		codeOnly: func(tag, dir string, support []string) (string, error) {
			return "", errors.New("reward file missing")
		},
	})

	r := reverifyOne(dir, 0)
	if r.Verdict != "infra-error" {
		t.Fatalf("verdict = %q, want infra-error (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "code-only run") || !strings.Contains(r.Note, "reward file missing") {
		t.Errorf("note = %q, want the code-only run error", r.Note)
	}
	assertFileUnchanged(t, filepath.Join(dir, "meta.json"), beforeMeta)
}

func TestReverifyAllInfraErrorReturnsError(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}, StagesRun: []string{"mine"}})
	writeRVTask(t, root, "task-b", nil)
	beforeMeta, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := &suiteManifest{Schema: manifestSchema, RepoName: "test"}
	if err := m.save(root); err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			return "", "", "", "", errors.New("reward file missing")
		},
		codeOnly: unexpectedCodeOnly(t),
	})

	if err := runReverify([]string{root}, 1, nil, 0); err == nil {
		t.Fatal("runReverify returned nil when every task was infra-error")
	}

	report, err := os.ReadFile(filepath.Join(root, "reverify-report.md"))
	if err != nil {
		t.Fatalf("report not written: %v", err)
	}
	if !strings.Contains(string(report), "infra-error=2") {
		t.Errorf("report missing infra-error count:\n%s", report)
	}
	mf, err := loadManifest(root)
	if err != nil || mf == nil {
		t.Fatalf("suite.json: %v", err)
	}
	st := mf.stage("reverify")
	if st == nil || st.Status != "ok" || st.Counts["infra-error"] != 2 {
		t.Errorf("reverify stage = %+v, want ok with infra-error count 2", st)
	}
	assertFileUnchanged(t, filepath.Join(dir, "meta.json"), beforeMeta)
}

func TestReverifyAllBuildFailureReturnsError(t *testing.T) {
	root := t.TempDir()
	writeRVTask(t, root, "task-a", nil)
	writeRVTask(t, root, "task-b", nil)
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "", errors.New("docker build: boom") },
		trial:    unexpectedTrial(t),
		codeOnly: unexpectedCodeOnly(t),
	})

	if err := runReverify([]string{root}, 1, nil, 0); err == nil {
		t.Fatal("runReverify returned nil when every task was build-failure")
	}
	report, err := os.ReadFile(filepath.Join(root, "reverify-report.md"))
	if err != nil {
		t.Fatalf("report not written: %v", err)
	}
	if !strings.Contains(string(report), "build-failure=2") {
		t.Errorf("report missing build-failure count:\n%s", report)
	}
}

func TestReverifyOneVerifiedAmongInfraNoError(t *testing.T) {
	root := t.TempDir()
	writeRVTask(t, root, "infra-task", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	okDir := writeRVTask(t, root, "ok-task", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	m := &suiteManifest{Schema: manifestSchema, RepoName: "test"}
	if err := m.save(root); err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			if filepath.Base(dir) == "infra-task" {
				return "", "", "", "", errors.New("docker run: exit 1")
			}
			return "0", "1", "--- FAIL: TestX (0.00s)\n", "", nil
		},
		codeOnly: unexpectedCodeOnly(t),
	})

	if err := runReverify([]string{root}, 1, nil, 0); err != nil {
		t.Fatalf("runReverify returned error with one verified task: %v", err)
	}
	mf, err := loadManifest(root)
	if err != nil || mf == nil {
		t.Fatalf("suite.json: %v", err)
	}
	st := mf.stage("reverify")
	if st == nil || st.Counts["infra-error"] != 1 || st.Counts["container-verified"] != 1 {
		t.Errorf("reverify stage = %+v, want one infra-error and one container-verified", st)
	}
	okMeta, err := loadMeta(okDir)
	if err != nil {
		t.Fatal(err)
	}
	if !okMeta.ContainerVerified || !slices.Contains(okMeta.StagesRun, "reverify") {
		t.Errorf("verified task meta not backfilled: %+v", okMeta)
	}
}
