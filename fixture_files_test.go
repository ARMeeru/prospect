package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// capsFixture is the test data the fix commit adds. The blank last line checks
// that the file is copied byte for byte, not trimmed.
const capsFixture = "500 100\n7 7\n\n"

// testRepo is a throwaway git repo for building commit histories in tests.
type testRepo struct {
	t    *testing.T
	root string
}

func newTestRepo(t *testing.T, name string) *testRepo {
	t.Helper()
	r := &testRepo{t: t, root: filepath.Join(t.TempDir(), name)}
	if err := os.MkdirAll(r.root, 0o755); err != nil {
		t.Fatal(err)
	}
	r.git("", "init", "-q", "-b", "main")
	return r
}

func (r *testRepo) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) remove(name string) {
	r.t.Helper()
	if err := os.Remove(filepath.Join(r.root, filepath.FromSlash(name))); err != nil {
		r.t.Fatal(err)
	}
}

// commit stages everything and commits it with a fixed date, so SHAs and
// commit order don't depend on the clock.
func (r *testRepo) commit(date, msg string) {
	r.t.Helper()
	r.git(date, "add", "-A")
	r.git(date, "commit", "-q", "-m", msg)
}

func (r *testRepo) git(date string, args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.root
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Fixture Author",
		"GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=Fixture Author",
		"GIT_COMMITTER_EMAIL=fixture@example.com",
		"GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_DATE="+date,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// countGo is the starting Count, before the cap.
const countGo = `// Package fixturedata is synthetic test data for the prospect test suite.
package fixturedata

// Count returns the number of items.
func Count(n int) int {
	return n
}
`

// countCapTest is a graded test that reads its cases from _fixture/caps.txt.
const countCapTest = `package fixturedata

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestCountCap(t *testing.T) {
	data, err := os.ReadFile("_fixture/caps.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		f := strings.Fields(line)
		in, _ := strconv.Atoi(f[0])
		want, _ := strconv.Atoi(f[1])
		if got := Count(in); got != want {
			t.Fatalf("Count(%d) = %d, want %d", in, got, want)
		}
	}
}
`

// buildFixtureDataRepo builds a two-commit repo whose fix commit changes code,
// adds a test, and adds the test data that test reads (_fixture/caps.txt).
func buildFixtureDataRepo(t *testing.T) string {
	t.Helper()
	r := newTestRepo(t, "fixturedata")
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
	r.write("count_test.go", countCapTest)
	r.write("_fixture/caps.txt", capsFixture)
	r.commit("2026-02-02T10:00:00 +0000", "fix: cap counts at 100")
	return r.root
}

func TestIsTestFixture(t *testing.T) {
	for path, want := range map[string]bool{
		"_fixture/dist/index.html":  true,
		"middleware/testdata/a.txt": true,
		"testdata/golden.go":        true,
		"internal/_data/x.json":     true,
		"count.go":                  false,
		"_doc.go":                   false, // a file, not a directory the go tool skips
		"docs/testdata.md":          false,
		"static/index.html":         false,
	} {
		if got := isTestFixture(path); got != want {
			t.Errorf("isTestFixture(%q) = %v, want %v", path, got, want)
		}
	}
}

// TestFixtureFilesShipWithTests checks that test data added by a fix commit
// goes into tests/overlay, so the task can be solved with the code change
// alone (issue #3).
func TestFixtureFilesShipWithTests(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildFixtureDataRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: repo, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-cap-counts-at-100")
	if _, err := os.Stat(task); err != nil {
		t.Fatalf("task not emitted: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(task, "tests", "overlay", "_fixture", "caps.txt"))
	if err != nil {
		t.Fatalf("fixture missing from tests/overlay: %v", err)
	}
	if string(got) != capsFixture {
		t.Errorf("tests/overlay fixture = %q, want %q", got, capsFixture)
	}

	var solution []string
	if err := filepath.WalkDir(filepath.Join(task, "solution", "overlay"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(filepath.Join(task, "solution", "overlay"), path)
			solution = append(solution, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(solution, ",") != "count.go" {
		t.Errorf("solution/overlay = %v, want only the code change [count.go]", solution)
	}

	m, err := loadMeta(task)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(m.FixtureFiles, ",") != "_fixture/caps.txt" {
		t.Errorf("meta fixture_files = %v", m.FixtureFiles)
	}

	// Grade the way test.sh does: starting repo, then the agent's change
	// (here the reference code change), then tests/overlay on top.
	grade := func(withFix bool) bool {
		t.Helper()
		app := filepath.Join(t.TempDir(), "app")
		copyTree(t, filepath.Join(task, "environment", "repo"), app)
		if withFix {
			copyTree(t, filepath.Join(task, "solution", "overlay"), app)
		}
		copyTree(t, filepath.Join(task, "tests", "overlay"), app)
		cmd := exec.Command("go", "test", "-run", "^(TestCountCap)$", "-count=1", ".")
		cmd.Dir = app
		return cmd.Run() == nil
	}
	if !grade(true) {
		t.Error("code change alone does not pass the graded test")
	}
	if grade(false) {
		t.Error("starting repo passes the graded test")
	}
}

// TestBaseGetsTheFixtures checks that mine copies the fix commit's test data
// onto the base before running the graded test there. Here the fix commit
// changes unrelated code and adds a test that already passes on the base once
// its data is present, so there is no bug to mine. Without the data the base
// would fail on the missing file, and mine would emit a task whose only
// "fix" is a file the tests ship anyway.
func TestBaseGetsTheFixtures(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	r := newTestRepo(t, "fixtureonbase")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.write("version.go", "package fixturedata\n\n// Version is the module version.\nconst Version = \"1.0\"\n")
	r.commit("2026-02-01T10:00:00 +0000", "chore: init module")

	r.write("version.go", "package fixturedata\n\n// Version is the module version.\nconst Version = \"1.1\"\n")
	r.write("count_test.go", countCapTest)
	r.write("_fixture/caps.txt", "7 7\n42 42\n")
	r.commit("2026-02-02T10:00:00 +0000", "fix: bump version")

	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	rows := readResults(t, out)
	if len(rows) != 1 {
		t.Fatalf("results = %+v, want one row", rows)
	}
	if rows[0].Emitted {
		t.Errorf("emitted a task for a commit that fixes nothing: %+v", rows[0])
	}
	if !rows[0].BeforeOK {
		t.Errorf("graded test failed on the base, want it to pass once the fixture is there: %+v", rows[0])
	}
}

// TestDeletedTestdataIsNotAFixture checks that a file the fix commit deletes
// under testdata/ is not treated as test data to ship: it doesn't exist at the
// fix commit, so there is nothing to copy.
func TestDeletedTestdataIsNotAFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	r := newTestRepo(t, "deletedtestdata")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.write("testdata/old.txt", "500 500\n")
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
	r.remove("testdata/old.txt")
	r.commit("2026-02-02T10:00:00 +0000", "fix: cap counts at 100")

	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-cap-counts-at-100")
	if _, err := os.Stat(task); err != nil {
		t.Fatalf("task not emitted: %v (results: %+v)", err, readResults(t, out))
	}
	m, err := loadMeta(task)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.FixtureFiles) != 0 {
		t.Errorf("meta fixture_files = %v, want none", m.FixtureFiles)
	}
	if _, err := os.Stat(filepath.Join(task, "tests", "overlay", "testdata", "old.txt")); err == nil {
		t.Error("tests/overlay has the deleted testdata/old.txt")
	}
}

func readResults(t *testing.T, out string) []resultRow {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(out, "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rows []resultRow
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}
