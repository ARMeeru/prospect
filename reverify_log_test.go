package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const longFailTest = `package longlog

import "testing"

func TestAlphaFailsOnBase(t *testing.T) {
	if Value() != 2 {
		t.Fatalf("Value() = %d, want 2", Value())
	}
}

func TestZuluFailsOnBaseWithLongLog(t *testing.T) {
	for i := 0; i < 60; i++ {
		t.Logf("detail %d", i)
	}
	if Value() != 2 {
		t.Fatalf("Value() = %d, want 2", Value())
	}
}
`

// buildLongLogRepo builds a repo whose fix adds two tests that fail on base;
// the second test prints more than 50 lines before its --- FAIL line.
func buildLongLogRepo(t *testing.T) string {
	t.Helper()
	r := newTestRepo(t, "longlog")
	r.write("go.mod", "module example.com/longlog\n\ngo 1.24\n")
	r.write("value.go", "// Package longlog is synthetic test data for the prospect test suite.\npackage longlog\n\n// Value returns the value.\nfunc Value() int { return 1 }\n")
	r.commit("2026-03-01T10:00:00 +0000", "chore: init module")

	r.write("value.go", "// Package longlog is synthetic test data for the prospect test suite.\npackage longlog\n\n// Value returns two.\nfunc Value() int { return 2 }\n")
	r.write("value_test.go", longFailTest)
	r.commit("2026-03-02T10:00:00 +0000", "fix: value is two")
	return r.root
}

// TestReverifyFullBaseWitnessLog checks that the base log carries every
// fail-to-pass FAIL line even when test.sh only prints the last 50 lines.
func TestReverifyFullBaseWitnessLog(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: buildLongLogRepo(t), Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-value-is-two")
	m, err := loadMeta(task)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.TestNames) != 2 {
		t.Fatalf("test_names = %v, want two tests", m.TestNames)
	}
	r := reverifyOne(task, 0)
	if r.Verdict != "container-verified" {
		t.Fatalf("verdict = %q, want container-verified (note: %s)", r.Verdict, r.Note)
	}
	for _, name := range m.TestNames {
		if !strings.Contains(r.Witness, name) {
			t.Errorf("witness = %q, want it to name %s", r.Witness, name)
		}
	}
}
