package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// deleakRepo builds a repo whose last commit changes the body of Total.
func deleakRepo(t *testing.T) (*testRepo, string) {
	t.Helper()
	r := newTestRepo(t, "victim")
	src := "package a\n\nfunc Total(n int) int {\n\t_ = n\n\t_ = n\n\t_ = n\n\t_ = n\n\treturn 1\n}\n"
	r.write("a.go", src)
	r.commit("2026-03-01T10:00:00 +0000", "chore: init")
	r.write("a.go", strings.Replace(src, "return 1", "return 2", 1))
	r.write(".gitattributes", "a.go diff=custom\n")
	r.commit("2026-03-02T10:00:00 +0000", "fix: total")
	return r, must(git(r.root, "rev-parse", "HEAD"))
}

// TestDeleakRunsNoRepoCommands covers commands named in the config of a repo
// someone else prepared. deleak has no --allow-host-exec, so none may run.
func TestDeleakRunsNoRepoCommands(t *testing.T) {
	for name, setup := range map[string]func(r *testRepo, fix, cmd string) string{
		"textconv": func(r *testRepo, fix, cmd string) string {
			r.git("", "config", "diff.custom.textconv", cmd)
			return fix
		},
		"signature check": func(r *testRepo, fix, cmd string) string {
			raw := must(git(r.root, "cat-file", "commit", fix))
			signed := strings.Replace(raw, "\n\n", "\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n iQ==\n -----END PGP SIGNATURE-----\n\n", 1)
			mustWrite(t, filepath.Join(r.root, "signed"), signed+"\n")
			id := must(git(r.root, "hash-object", "-t", "commit", "-w", "signed"))
			r.git("", "reset", "-q", "--hard", id)
			r.git("", "config", "log.showSignature", "true")
			r.git("", "config", "gpg.program", cmd)
			return id
		},
		"partial clone": func(r *testRepo, fix, cmd string) string {
			r.git("", "config", "core.repositoryformatversion", "1")
			r.git("", "config", "extensions.partialClone", "origin")
			r.git("", "config", "remote.origin.promisor", "true")
			r.git("", "config", "remote.origin.url", r.root)
			r.git("", "config", "remote.origin.uploadpack", cmd)
			return testSHA // not in the repo, so git would fetch it
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, fix := deleakRepo(t)
			tmp := t.TempDir()
			marker, cmd := filepath.Join(tmp, "ran"), filepath.Join(tmp, "cmd.sh")
			if err := os.WriteFile(cmd, []byte("#!/bin/sh\necho ran >'"+marker+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			fix = setup(r, fix, cmd)
			root := t.TempDir()
			writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: fix})
			// The commit is missing in the partial clone case, so only there is an
			// error expected.
			if err := runDeleak(root, r.root, "victim"); (err != nil) != (fix == testSHA) {
				t.Fatal(err)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("deleak ran a command from the repo's config")
			}
		})
	}
}

// TestDeleakReadsFixFromRepo checks that deleak still finds the fix wherever
// mine could have found it, even if the local branch has moved since.
func TestDeleakReadsFixFromRepo(t *testing.T) {
	for name, setup := range map[string]func(r *testRepo) string{
		"branch": func(r *testRepo) string { return r.root },
		"detached HEAD": func(r *testRepo) string {
			r.git("", "checkout", "-q", "--detach")
			r.git("", "branch", "-f", "main", "HEAD^")
			return r.root
		},
		"worktree": func(r *testRepo) string {
			dir := filepath.Join(t.TempDir(), "wt")
			r.git("", "worktree", "add", "-q", "--detach", dir)
			r.git("", "reset", "-q", "--hard", "HEAD^")
			return dir
		},
		"deleted branch": func(r *testRepo) string {
			r.git("", "checkout", "-q", "-b", "topic")
			r.git("", "checkout", "-q", "main")
			r.git("", "reset", "-q", "--hard", "HEAD^")
			r.git("", "branch", "-q", "-D", "topic")
			return r.root
		},
		"remote branch only": func(r *testRepo) string {
			r.git("", "update-ref", "refs/remotes/origin/main", "HEAD")
			r.git("", "reset", "-q", "--hard", "HEAD^")
			return r.root
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, fix := deleakRepo(t)
			root := t.TempDir()
			dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: fix})
			if err := runDeleak(root, setup(r), "victim"); err != nil {
				t.Fatal(err)
			}
			m, err := loadMeta(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(m.ChangedSymbols, []string{"Total"}) {
				t.Errorf("changed symbols = %v, want [Total]", m.ChangedSymbols)
			}
		})
	}
}

// TestDeleakKeepsResultsWhenFixIsMissing covers a --repo without the fix
// commit: an empty symbol list would clear an earlier leak flag.
func TestDeleakKeepsResultsWhenFixIsMissing(t *testing.T) {
	r, _ := deleakRepo(t)
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: testSHA, LeakFlag: true, ChangedSymbols: []string{"Total"}})
	if err := runDeleak(root, r.root, "victim"); err == nil {
		t.Error("deleak succeeded without the fix commit")
	}
	m, err := loadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !m.LeakFlag || !slices.Equal(m.ChangedSymbols, []string{"Total"}) {
		t.Errorf("leak flag = %v, symbols = %v; want the earlier results kept", m.LeakFlag, m.ChangedSymbols)
	}
}

// TestDeleakReadsSHA256Repo covers repos that use git's SHA-256 object format.
func TestDeleakReadsSHA256Repo(t *testing.T) {
	r := &testRepo{t: t, root: t.TempDir()}
	r.git("", "init", "-q", "-b", "main", "--object-format=sha256")
	r.write("a.go", "package a\n")
	r.commit("2026-03-01T10:00:00 +0000", "chore: init")
	fix := must(git(r.root, "rev-parse", "HEAD"))
	root := t.TempDir()
	writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: fix, Fix: fix})
	if err := runDeleak(root, r.root, "victim"); err != nil {
		t.Error(err)
	}
}

// TestDeleakChecksOtherTasksWhenOneFixIsMissing covers a suite with one stale
// task: the others are still checked, and the command still fails.
func TestDeleakChecksOtherTasksWhenOneFixIsMissing(t *testing.T) {
	r, fix := deleakRepo(t)
	base := must(git(r.root, "rev-parse", "HEAD^"))
	for _, missing := range []string{testSHA, testSHA + testSHA[:24]} {
		root := t.TempDir()
		writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: missing})
		writeRVTask(t, root, "task-b", &Meta{Schema: metaSchema, Base: testSHA, Fix: base})
		dir := writeRVTask(t, root, "task-c", &Meta{Schema: metaSchema, Base: base, Fix: fix})
		if err := runDeleak(root, r.root, "victim"); err == nil || !strings.Contains(err.Error(), "1 of 3 tasks") {
			t.Errorf("err = %v, want one of three tasks reported", err)
		}
		m, err := loadMeta(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.ChangedSymbols, []string{"Total"}) {
			t.Errorf("changed symbols of the last task = %v, want [Total]", m.ChangedSymbols)
		}
	}
}
