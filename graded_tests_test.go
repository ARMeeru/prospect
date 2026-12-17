package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// buildBasePassingRepo builds a repo whose fix commit adds two tests:
// TestCountClampsNegative fails on base, TestCountKeepsPositive already
// passes there.
func buildBasePassingRepo(t *testing.T) string {
	t.Helper()
	r := newTestRepo(t, "basepassing")
	r.write("go.mod", "module example.com/basepassing\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.commit("2026-04-01T10:00:00 +0000", "chore: init module")

	r.write("count.go", `// Package fixturedata is synthetic test data for the prospect test suite.
package fixturedata

// Count returns the number of items, never negative.
func Count(n int) int {
	if n < 0 {
		return 0
	}
	return n
}
`)
	r.write("count_test.go", `package fixturedata

import "testing"

func TestCountClampsNegative(t *testing.T) {
	if got := Count(-1); got != 0 {
		t.Fatalf("Count(-1) = %d, want 0", got)
	}
}

func TestCountKeepsPositive(t *testing.T) {
	if got := Count(3); got != 3 {
		t.Fatalf("Count(3) = %d, want 3", got)
	}
}
`)
	r.commit("2026-04-02T10:00:00 +0000", "fix: clamp negative counts")
	return r.root
}

func TestMineGradesOnlyTestsThatFailOnBase(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: buildBasePassingRepo(t), Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-clamp-negative-counts")
	m, err := loadMeta(task)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.TestNames, []string{"TestCountClampsNegative"}) {
		t.Errorf("test_names = %v, want only the test that fails on base", m.TestNames)
	}
	if !slices.Equal(m.BasePassing, []string{"TestCountKeepsPositive"}) {
		t.Errorf("base_passing_tests = %v, want [TestCountKeepsPositive]", m.BasePassing)
	}

	testSh, err := os.ReadFile(filepath.Join(task, "tests", "test.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(testSh), "-run '^(TestCountClampsNegative)$'") {
		t.Errorf("test.sh does not grade only the failing test:\n%s", testSh)
	}

	rows := readResults(t, out)
	var found bool
	for _, r := range rows {
		if r.Subject == "fix: clamp negative counts" {
			found = true
			if !r.Verified || !slices.Equal(r.BasePassing, []string{"TestCountKeepsPositive"}) {
				t.Errorf("results.json row = %+v", r)
			}
		}
	}
	if !found {
		t.Error("results.json has no row for the fix commit")
	}
}
