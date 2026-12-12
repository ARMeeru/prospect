package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// buildGitxRepo builds a throwaway repository with one commit that adds a test
// file holding a Test, a Fuzz target, a Benchmark, and a helper whose name
// merely contains "Test". addedTestFuncs must list only the first two: a
// Benchmark never runs under `go test -run`, and a helper is not a test.
func buildGitxRepo(t *testing.T) (string, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "gitxrepo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=Gitx Author",
			"GIT_AUTHOR_EMAIL=gitx@example.com",
			"GIT_COMMITTER_NAME=Gitx Author",
			"GIT_COMMITTER_EMAIL=gitx@example.com",
			"GIT_AUTHOR_DATE=2026-02-01T10:00:00 +0000",
			"GIT_COMMITTER_DATE=2026-02-01T10:00:00 +0000",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/gitx\n\ngo 1.22\n")
	write("lib.go", "package gitx\n\nfunc Greet() string { return \"hi\" }\n")
	run("add", ".")
	run("commit", "-q", "-m", "init")
	write("lib_test.go", `package gitx

import "testing"

func newTestServer() string { return "server" }

func TestGreet(t *testing.T) { _ = Greet() }

func FuzzGreet(f *testing.F) { f.Fuzz(func(t *testing.T, s string) {}) }

func BenchmarkGreet(b *testing.B) { _ = Greet() }
`)
	run("add", ".")
	run("commit", "-q", "-m", "test: add coverage")
	sha := run("rev-parse", "HEAD")
	return root, trimNewline(sha)
}

func trimNewline(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func TestAddedTestFuncsSkipsBenchmarksAndHelpers(t *testing.T) {
	repo, sha := buildGitxRepo(t)
	got := addedTestFuncs(repo, sha, []string{"lib_test.go"})
	want := []string{"TestGreet", "FuzzGreet"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("addedTestFuncs = %v, want %v", got, want)
	}
}
