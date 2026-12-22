package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The credential is assembled at run time so the literal never appears in
// the source as a URL with a password in it.
var originSecret = "hunter" + "2"

func TestPublicRepoURL(t *testing.T) {
	cases := map[string]string{
		"https://alice:" + originSecret + "@example.com/o/r.git": "https://example.com/o/r",
		"https://" + originSecret + "@example.com/o/r":           "https://example.com/o/r",
		"https://example.com/o/r.git?token=" + originSecret:      "https://example.com/o/r",
		"ssh://git@example.com/o/r.git":                          "ssh://example.com/o/r",
		"git@github.com:o/r.git":                                 "https://github.com/o/r",
		"https://github.com/o/r.git":                             "https://github.com/o/r",
		"https://github.com/o/r.git/":                            "https://github.com/o/r",
		"https://github.com/o/r/":                                "https://github.com/o/r",
		"":                                                       "",
		"/srv/git/r.git":                                         "",
	}
	for in, want := range cases {
		if got := publicRepoURL(in); got != want {
			t.Errorf("publicRepoURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMineDropsOriginCredentials mines a repository whose origin URL carries a
// password and checks that it reaches neither suite.json nor task.toml.
func TestMineDropsOriginCredentials(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	r := newTestRepo(t, "credorigin")
	r.git("", "remote", "add", "origin", "https://alice:"+originSecret+"@example.com/o/r.git")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.commit("2026-02-01T10:00:00 +0000", "chore: init module")
	r.write("count.go", `// Package fixturedata is synthetic test data for the prospect test suite.
package fixturedata

// Count returns the number of items, capped at 100.
func Count(n int) int {
	if n > 100 {
		return 100
	}
	return n
}
`)
	r.write("count_test.go", `package fixturedata

import "testing"

func TestCountCap(t *testing.T) {
	if got := Count(500); got != 100 {
		t.Fatalf("Count(500) = %d, want 100", got)
	}
}
`)
	r.commit("2026-02-02T10:00:00 +0000", "fix: cap counts at 100 (#7)")

	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := filepath.Glob(filepath.Join(out, "fix-pr7-*", "task.toml"))
	if len(tasks) != 1 {
		t.Fatalf("want one emitted task, got %v (results: %+v)", tasks, readResults(t, out))
	}
	toml, err := os.ReadFile(tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	suite, err := os.ReadFile(filepath.Join(out, "suite.json"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"task.toml": toml, "suite.json": suite} {
		if s := string(data); strings.Contains(s, originSecret) || strings.Contains(s, "alice") {
			t.Errorf("%s carries the origin credentials:\n%s", name, s)
		}
	}
	if !strings.Contains(string(toml), `source = "https://example.com/o/r/pull/7"`) {
		t.Errorf("task.toml lost its source link:\n%s", toml)
	}
}
