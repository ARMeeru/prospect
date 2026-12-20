package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// mineBasePassingTask mines buildBasePassingRepo and returns the suite and
// the emitted task directory.
func mineBasePassingTask(t *testing.T) (out, task string) {
	t.Helper()
	out = filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: buildBasePassingRepo(t), Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	return out, filepath.Join(out, "fix-pr0-fix-clamp-negative-counts")
}

func TestMineRecordsAddedTestsThatPassOnBase(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	out, task := mineBasePassingTask(t)
	m, err := loadMeta(task)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.TestNames, []string{"TestCountClampsNegative", "TestCountKeepsPositive"}) {
		t.Errorf("test_names = %v, want both added tests", m.TestNames)
	}
	if !slices.Equal(m.BasePassing, []string{"TestCountKeepsPositive"}) {
		t.Errorf("base_passing_tests = %v, want [TestCountKeepsPositive]", m.BasePassing)
	}
	if got := m.failToPass(); !slices.Equal(got, []string{"TestCountClampsNegative"}) {
		t.Errorf("failToPass() = %v, want [TestCountClampsNegative]", got)
	}

	testSh, err := os.ReadFile(filepath.Join(task, "tests", "test.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(testSh), "-run '^(TestCountClampsNegative|TestCountKeepsPositive)$'") {
		t.Errorf("test.sh does not grade both added tests:\n%s", testSh)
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

// TestBasePassingTestsGuardAgainstWrongFixes runs test.sh's go test command
// on the emitted task. A Count that always returns 0 passes
// TestCountClampsNegative; only the base-passing TestCountKeepsPositive
// catches it.
func TestBasePassingTestsGuardAgainstWrongFixes(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	_, task := mineBasePassingTask(t)
	testSh, err := os.ReadFile(filepath.Join(task, "tests", "test.sh"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^if (go test .*) >/tmp/verify\.log`).FindSubmatch(testSh)
	if m == nil {
		t.Fatalf("no go test command in test.sh:\n%s", testSh)
	}
	graded := string(m[1])

	// grade lays out /app the way test.sh sees it: the starting repo, then
	// the agent's change, then tests/overlay on top.
	grade := func(change func(app string)) (bool, string) {
		t.Helper()
		app := filepath.Join(t.TempDir(), "app")
		copyTree(t, filepath.Join(task, "environment", "repo"), app)
		change(app)
		copyTree(t, filepath.Join(task, "tests", "overlay"), app)
		cmd := exec.Command("bash", "-c", graded)
		cmd.Dir = app
		out, err := cmd.CombinedOutput()
		return err == nil, string(out)
	}

	wrongFix := func(app string) {
		src := "package fixturedata\n\nfunc Count(int) int { return 0 }\n"
		if err := os.WriteFile(filepath.Join(app, "count.go"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if ok, out := grade(wrongFix); ok {
		t.Errorf("a Count that always returns 0 passes %q:\n%s", graded, out)
	}
	solution := func(app string) { copyTree(t, filepath.Join(task, "solution", "overlay"), app) }
	if ok, out := grade(solution); !ok {
		t.Errorf("the reference fix fails %q:\n%s", graded, out)
	}
}
