package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSHA = "0123456789abcdef0123456789abcdef01234567"

func TestSuiteRequiresOrdinaryEntries(t *testing.T) {
	t.Chdir(t.TempDir())
	task := writeRVTask(t, ".", "task-a", &Meta{Schema: metaSchema})
	for _, path := range []string{"report.sock", filepath.Join(task, "worker.sock")} {
		t.Run(path, func(t *testing.T) {
			listener, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			if err := runDedup("."); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("dedup with socket %s: got %v, want refusal naming the entry", path, err)
			}
		})
	}
}

// TestDeleakRefusesOptionAsCommitID covers a meta.json whose fix is a git
// option: git show would run with --output and overwrite the named file.
func TestDeleakRefusesOptionAsCommitID(t *testing.T) {
	repo := newTestRepo(t, "victim")
	repo.write("a.go", "package a\n")
	repo.commit("2026-03-01T10:00:00 +0000", "chore: init")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	mustWrite(t, outside, "keep me\n")

	for _, m := range []Meta{
		{Schema: metaSchema, Base: testSHA, Fix: "--output=" + outside},
		{Schema: metaSchema, Base: "--output=" + outside, Fix: testSHA},
		{Schema: metaSchema, Base: testSHA, Fix: testSHA + " --output=" + outside},
	} {
		root := t.TempDir()
		writeRVTask(t, root, "task-a", &m)
		err := runDeleak(root, repo.root, "victim")
		if err == nil || !strings.Contains(err.Error(), "is not a commit ID") {
			t.Errorf("base %q fix %q: err = %v, want a commit ID error", m.Base, m.Fix, err)
		}
		if got := mustRead(t, outside); got != "keep me\n" {
			t.Errorf("fix %q: file outside the suite now holds %q", m.Fix, got)
		}
	}
}

// TestLoadMetaAcceptsCommitIDs pins the IDs git writes: SHA-1, SHA-256 and
// abbreviated ones.
func TestLoadMetaAcceptsCommitIDs(t *testing.T) {
	for _, id := range []string{testSHA, testSHA + testSHA[:24], testSHA[:7]} {
		dir := writeRVTask(t, t.TempDir(), "task-a", &Meta{Schema: metaSchema, Base: id, Fix: id})
		if _, err := loadMeta(dir); err != nil {
			t.Errorf("%d-character ID: %v", len(id), err)
		}
	}
}

// TestStagesRefuseSymlinkedSuiteFiles runs every stage that writes to a suite
// on one whose files or directories link to a path outside it.
func TestStagesRefuseSymlinkedSuiteFiles(t *testing.T) {
	stages := map[string]func(root string) error{
		"deleak":   func(root string) error { return runDeleak(root, t.TempDir(), "x") },
		"dedup":    runDedup,
		"issues":   func(root string) error { return runIssues(root, "team/project") },
		"migrate":  runMigrate,
		"reverify": func(root string) error { return runReverify([]string{root}, 1, nil, 0) },
		"build": func(root string) error {
			skip := map[string]bool{}
			for _, s := range buildStages {
				skip[s] = true
			}
			return runBuild(buildConfig{Repo: t.TempDir(), Out: root, Skip: skip})
		},
		"mine": func(root string) error {
			r := newTestRepo(t, "mined")
			r.write("a.go", "package a\n")
			r.commit("2026-03-01T10:00:00 +0000", "chore: init")
			return mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: root, Env: map[string]string{}})
		},
	}
	links := []string{
		"suite.json", "reverify.json", "task-a",
		"task-a/task.toml", "task-a/meta.json", "task-a/instruction.md",
		"task-a/tests", "task-a/solution/overlay/x.txt", "task-a/environment", "task-a/environment/repo",
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { t.Error("reverify built an image"); return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			return "0", "1", "", "", nil
		},
		codeOnly: unexpectedCodeOnly(t),
	})
	for name, run := range stages {
		for _, link := range links {
			if (name == "mine" || name == "build") && strings.Contains(link, "/") {
				continue // mine deletes task directories before writing them
			}
			t.Run(name+"/"+link, func(t *testing.T) {
				root := t.TempDir()
				if link != "task-a" {
					writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, InstanceID: "task-a", Base: testSHA, Fix: testSHA})
				}
				outside := filepath.Join(t.TempDir(), "outside")
				mustWrite(t, outside, "keep me\n")
				p := filepath.Join(root, filepath.FromSlash(link))
				if err := os.RemoveAll(p); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, p); err != nil {
					t.Fatal(err)
				}
				err := run(root)
				if err == nil || !strings.Contains(err.Error(), "is a symlink") {
					t.Errorf("err = %v, want a symlink error", err)
				}
				if got := mustRead(t, outside); got != "keep me\n" {
					t.Errorf("file outside the suite now holds %q", got)
				}
			})
		}
	}
}

// TestReverifyRefusesSymlinkWithoutMeta covers a task dir with no meta.json,
// which reverify still runs.
func TestReverifyRefusesSymlinkWithoutMeta(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", nil)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "solution")); err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
			return "0", "1", "", "", nil
		},
		codeOnly: unexpectedCodeOnly(t),
	})
	err := runReverify([]string{root}, 1, nil, 0)
	if err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Errorf("err = %v, want a symlink error", err)
	}
}

// TestCheckSuiteAllowsRepoSymlinks pins what stays allowed: links in a mined
// repo's own source tree, links in directories that aren't tasks, and a suite
// path that is itself a link.
func TestCheckSuiteAllowsRepoSymlinks(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: testSHA})
	for _, d := range []string{filepath.Join(dir, "environment", "repo"), filepath.Join(root, "notes")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("README.md", filepath.Join(d, "link")); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{root, alias} {
		if err := checkSuite(r); err != nil {
			t.Errorf("checkSuite(%s) = %v, want nil", r, err)
		}
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
