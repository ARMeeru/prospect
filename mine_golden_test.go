package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMineSinceAndProbeRows(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build on a fixture repository")
	}
	r := newTestRepo(t, "since")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.commit("2026-02-01T23:59:59Z", "init")
	r.write("count.go", strings.Replace(countGo, "return n", "return n + 1", 1))
	r.write("count_test.go", countCapTest)
	r.commit("2026-02-02T00:00:00Z", "fix: count")
	for _, zone := range []string{"Pacific/Honolulu", "Pacific/Kiritimati"} {
		t.Run(zone, func(t *testing.T) {
			t.Setenv("TZ", zone)
			out := t.TempDir()
			if err := mine(mineConfig{Repo: r.root, Out: out, Since: "2026-02-02", ProbeOnly: true, AllowHostExec: true}); err != nil {
				t.Fatal(err)
			}
			m, err := loadManifest(out)
			if err != nil || m == nil {
				t.Fatalf("manifest: %v", err)
			}
			if m.Since != "2026-02-02T00:00:00Z" {
				t.Errorf("since = %q, want UTC midnight", m.Since)
			}
			var rows []resultRow
			if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(out, "results.json"))), &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || !rows[0].Compiles || rows[0].Skip != "probe-only" {
				t.Errorf("want exactly one compiled probe at midnight, got %+v", rows)
			}
		})
	}
}

func TestMineTrialPrefixes(t *testing.T) {
	for _, subjects := range [][]string{
		{"count", "count again"},
		{"count again", "count"},
		{"改正", "count"},
		{"a very long title shared by two commits", "a very long title shared by three commits"},
		{"a very long title shared by two commits", "a very long title shared beyond here"},
	} {
		used := map[string]bool{}
		var tasks []scoreInstance
		for _, subject := range subjects {
			c := candidate{Kind: fixPair, Subject: subject, FixSHA: "abcdef123456"}
			c.reserveID(used)
			tasks = append(tasks, scoreInstance{ID: c.id()})
		}
		j := newJoiner(tasks)
		for _, task := range tasks {
			trial := strings.TrimRight(task.ID[:min(32, len(task.ID))], "_-") + "__abcdefg"
			if got, err := j.match(trial); err != nil || got != task.ID {
				t.Errorf("trial %s matched %q, want %q: %v", trial, got, task.ID, err)
			}
		}
	}
}

func TestMineRepeatedSubject(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test on a fixture repository")
	}
	r := newTestRepo(t, "repeated")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.commit("2026-02-01T00:00:00Z", "init")
	for i := 1; i <= 2; i++ {
		r.write("count.go", strings.Replace(countGo, "return n", fmt.Sprintf("if n == %d { return 0 }; return n", i), 1))
		r.write(fmt.Sprintf("count%d_test.go", i), fmt.Sprintf("package fixturedata\nimport \"testing\"\nfunc TestCount%d(t *testing.T){if Count(%d)!=0 { t.Fatal() }}", i, i))
		r.commit(fmt.Sprintf("2026-02-0%dT00:00:00Z", i+1), "fix: count")
	}
	out := t.TempDir()
	if err := mine(mineConfig{Repo: r.root, Out: out, AllowHostExec: true, BaseImage: pinnedA}); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(out, "*", "meta.json"))
	if err != nil || len(paths) != 2 {
		t.Fatalf("want a task for each fix, got %v, %v", paths, err)
	}
	seen := map[string]bool{}
	for _, path := range paths {
		m, err := loadMeta(filepath.Dir(path))
		if err != nil || seen[m.Fix] || m.InstanceID != filepath.Base(filepath.Dir(path)) {
			t.Fatalf("duplicate or misnamed task: %+v, %v", m, err)
		}
		seen[m.Fix] = true
	}
}

func TestMineTaskDescription(t *testing.T) {
	r := totalRepo(t, "ci.yml", "{}", "a_test.go", "fix: ring \a and \v and \x7f "+strings.Repeat("界", 90), nil)
	c, err := discover(r.root, "", 0)
	if err != nil || len(c) != 1 {
		t.Fatalf("candidates: %v, %v", c, err)
	}
	dir, err := emitTask(t.TempDir(), r.root, "example", "", c[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	toml := mustRead(t, filepath.Join(dir, "task.toml"))
	if !strings.Contains(toml, `description = "fix: ring \u0007 and \u000b and \u007f `) || strings.Contains(toml, `\x`) || strings.ContainsRune(toml, utf8.RuneError) || strings.Contains(toml, `\ufffd`) {
		t.Fatalf("invalid or truncated TOML description: %s", toml)
	}
}

// dirManifest returns one "sha256  relpath" line per file under root,
// sorted by path. Byte-identity of the manifest implies byte-identity of
// every file mine wrote.
func dirManifest(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// suite.json carries timestamps and absolute repo paths; it is
		// asserted structurally by the tests, not hashed.
		if path == filepath.Join(root, "suite.json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("%x  %s", sha256.Sum256(data), filepath.ToSlash(rel)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// goldenCompare asserts got matches the committed golden file. Run with
// PROSPECT_UPDATE_GOLDEN=1 to rewrite goldens after an intended change.
func goldenCompare(t *testing.T, goldenPath string, got []byte) {
	t.Helper()
	if os.Getenv("PROSPECT_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("missing golden %s (run with PROSPECT_UPDATE_GOLDEN=1 to create): %v", goldenPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: output differs from golden\n--- got ---\n%s\n--- want ---\n%s", goldenPath, clip(got), clip(want))
	}
}

func clip(b []byte) string {
	const max = 4000
	if len(b) > max {
		return string(b[:max]) + "\n…(clipped)"
	}
	return string(b)
}

// TestMineFixtureGolden runs the full mine pipeline (host-side, no Docker)
// on the deterministic fixture repo and asserts every emitted byte against
// committed goldens. This is the refactor byte-identity harness: the golden
// set was generated before the Phase-1 refactor and any intended change to
// it must arrive in the same commit as the code that causes it.
func TestMineFixtureGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildFixtureRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{Repo: repo, Out: out, Env: map[string]string{}, AllowHostExec: true}); err != nil {
		t.Fatal(err)
	}

	goldenCompare(t, filepath.Join("testdata", "golden", "mine", "manifest.txt"), []byte(dirManifest(t, out)))

	// Full-content goldens for the files a human reviews when the manifest
	// moves: the run reports and one emitted task of each kind.
	fullContent := []string{
		"results.json",
		"summary.md",
		"fix-pr0-fix-clamp-negative-counts-to-zero/task.toml",
		"fix-pr0-fix-clamp-negative-counts-to-zero/meta.json",
		"fix-pr0-fix-clamp-negative-counts-to-zero/instruction.md",
		"fix-pr0-fix-clamp-negative-counts-to-zero/tests/test.sh",
		"tdd-pr0-test-repeat-repeats-input-n-times-tdd-9b/task.toml",
		"tdd-pr0-test-repeat-repeats-input-n-times-tdd-9b/meta.json",
	}
	for _, rel := range fullContent {
		data, err := os.ReadFile(filepath.Join(out, rel))
		if err != nil {
			t.Errorf("expected mine output %s: %v", rel, err)
			continue
		}
		goldenCompare(t, filepath.Join("testdata", "golden", "mine", filepath.FromSlash(rel)), data)
	}

	// suite.json: structural assertions (timestamps and paths vary).
	mf, err := loadManifest(out)
	if err != nil || mf == nil {
		t.Fatalf("suite.json missing or unreadable: %v", err)
	}
	if mf.RepoName != "fixturerepo" || mf.RepoPath == "" {
		t.Errorf("manifest repo identity = %q / %q", mf.RepoName, mf.RepoPath)
	}
	st := mf.stage("mine")
	if st == nil || st.Status != "ok" {
		t.Fatalf("manifest mine stage = %+v", st)
	}
	wantCounts := map[string]int{"candidates": 5, "mineable": 4, "compiled": 3, "verified": 3, "emitted": 3}
	for k, v := range wantCounts {
		if st.Counts[k] != v {
			t.Errorf("mine stage count %s = %d, want %d", k, st.Counts[k], v)
		}
	}
}
