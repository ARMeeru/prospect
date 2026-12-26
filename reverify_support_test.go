package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStageSupportFiles(t *testing.T) {
	task := t.TempDir()
	writeTree(t, filepath.Join(task, "environment", "repo"), map[string]string{
		"go.mod":               "module x\n",
		"handler.go":           "package x\n",
		"templates/page.tmpl":  "old",
		"vendor/modules.txt":   "",
		"internal/old_test.go": "package x\n",
	})
	writeTree(t, filepath.Join(task, "solution", "overlay"), map[string]string{
		"handler.go":             "package x\n// fixed\n",
		"new.go":                 "package x\n",
		"asm_amd64.s":            "",
		"go.sum":                 "",
		"vendor/y/y.go":          "package y\n",
		"templates/page.tmpl":    "new",
		"static/index.html":      "<h1>hi</h1>",
		"config/defaults.yaml":   "a: 1\n",
		"internal/vendor/z/z.md": "vendored",
	})

	stage, files, cleanup, err := stageSupportFiles(task)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	slices.Sort(files)
	want := []string{"config/defaults.yaml", "static/index.html"}
	if !slices.Equal(files, want) {
		t.Fatalf("support files = %v, want %v (added, non-Go, not vendored; modified files stay with the solution)", files, want)
	}
	got, err := os.ReadFile(filepath.Join(stage, "static", "index.html"))
	if err != nil || string(got) != "<h1>hi</h1>" {
		t.Errorf("staged static/index.html = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(stage, "templates", "page.tmpl")); !os.IsNotExist(err) {
		t.Errorf("modified file templates/page.tmpl was staged for the base run: %v", err)
	}

	cleanup()
	if _, err := os.Stat(stage); !os.IsNotExist(err) {
		t.Errorf("cleanup left %s behind", stage)
	}
}

func TestStageSupportFilesNone(t *testing.T) {
	task := t.TempDir()
	writeTree(t, filepath.Join(task, "solution", "overlay"), map[string]string{"fix.go": "package x\n"})
	stage, files, cleanup, err := stageSupportFiles(task)
	defer cleanup()
	if err != nil || stage != "" || len(files) != 0 {
		t.Fatalf("Go-only solution: stage=%q files=%v err=%v, want none", stage, files, err)
	}

	stage, files, cleanup, err = stageSupportFiles(t.TempDir())
	defer cleanup()
	if err != nil || stage != "" || len(files) != 0 {
		t.Fatalf("no solution/overlay: stage=%q files=%v err=%v, want none", stage, files, err)
	}
}

// assetTest reads a file outside testdata/, so mine ships it only with the
// solution, as with the Echo static-directory task in #4.
const assetTest = `package asset

import (
	"os"
	"strings"
	"testing"
)

func TestGreetingMatchesAsset(t *testing.T) {
	data, err := os.ReadFile("assets/greeting.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := Greeting(), strings.TrimSpace(string(data)); got != want {
		t.Fatalf("Greeting() = %q, want %q", got, want)
	}
}
`

// buildAssetRepo builds a repo whose fix commit adds assets/greeting.txt and
// a test that reads it. With realFix the commit also changes Greeting, so the
// base fails on the bug; without it the only change to Go code is a comment,
// so the base fails only because the asset is missing.
func buildAssetRepo(t *testing.T, realFix bool) string {
	t.Helper()
	r := newTestRepo(t, "asset")
	r.write("go.mod", "module example.com/asset\n\ngo 1.24\n")
	r.write("greeting.go", "// Package asset is synthetic test data for the prospect test suite.\npackage asset\n\n// Greeting returns the greeting.\nfunc Greeting() string { return \"hello\" }\n")
	r.commit("2026-03-01T10:00:00 +0000", "chore: init module")

	greeting := `"hello"`
	if realFix {
		greeting = `"hello, world"`
	}
	r.write("greeting.go", "// Package asset is synthetic test data for the prospect test suite.\npackage asset\n\n// Greeting returns the greeting shown on the home page.\nfunc Greeting() string { return "+greeting+" }\n")
	r.write("greeting_test.go", assetTest)
	r.write("assets/greeting.txt", strings.Trim(greeting, `"`)+"\n")
	r.commit("2026-03-02T10:00:00 +0000", "fix: greeting matches the asset")
	return r.root
}

// unreadAssetTest grades Greeting without reading any file, so an added
// non-Go file the fix ships alongside it can't matter to the outcome.
const unreadAssetTest = `package asset

import "testing"

func TestGreetingFullWelcome(t *testing.T) {
	if got, want := Greeting(), "hello, world"; got != want {
		t.Fatalf("Greeting() = %q, want %q", got, want)
	}
}
`

// buildUnreadAssetRepo builds a repo whose fix adds docs/CHANGES.md, which
// the graded test never reads, alongside a real code fix.
func buildUnreadAssetRepo(t *testing.T) string {
	t.Helper()
	r := newTestRepo(t, "asset")
	r.write("go.mod", "module example.com/asset\n\ngo 1.24\n")
	r.write("greeting.go", "// Package asset is synthetic test data for the prospect test suite.\npackage asset\n\n// Greeting returns the greeting.\nfunc Greeting() string { return \"hello\" }\n")
	r.commit("2026-03-01T10:00:00 +0000", "chore: init module")

	r.write("greeting.go", "// Package asset is synthetic test data for the prospect test suite.\npackage asset\n\n// Greeting returns the greeting shown on the home page.\nfunc Greeting() string { return \"hello, world\" }\n")
	r.write("greeting_test.go", unreadAssetTest)
	r.write("docs/CHANGES.md", "# Changes\n\n- Greeting shows the full welcome.\n")
	r.commit("2026-03-02T10:00:00 +0000", "fix: greeting shows the full welcome")
	return r.root
}

// TestReverifyRejectsMissingSupportFileWitness mines and re-verifies the
// asset repos in containers. It needs Docker and the golang:1.26-alpine
// image, so it runs only with PROSPECT_DOCKER_TESTS=1.
func TestReverifyRejectsMissingSupportFileWitness(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	for _, tc := range []struct {
		name     string
		repo     func(*testing.T) string
		taskDir  string
		verdict  string
		support  []string
		noteWant string
	}{
		{
			name:     "asset-only",
			repo:     func(t *testing.T) string { return buildAssetRepo(t, false) },
			taskDir:  "fix-pr0-fix-greeting-matches-the-asset",
			verdict:  "discard",
			support:  []string{"assets/greeting.txt"},
			noteWant: "missing files",
		},
		{
			// The code fix is correct, but the graded test reads the asset,
			// which ships only with the solution: an agent can't pass it.
			name:     "real-fix",
			repo:     func(t *testing.T) string { return buildAssetRepo(t, true) },
			taskDir:  "fix-pr0-fix-greeting-matches-the-asset",
			verdict:  "discard",
			support:  []string{"assets/greeting.txt"},
			noteWant: "#29",
		},
		{
			name:     "unread-asset",
			repo:     buildUnreadAssetRepo,
			taskDir:  "fix-pr0-fix-greeting-shows-the-full-welcome",
			verdict:  "container-verified",
			support:  []string{"docs/CHANGES.md"},
			noteWant: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "suite")
			if err := mine(mineConfig{AllowHostExec: true, Repo: tc.repo(t), Out: out, Env: map[string]string{}}); err != nil {
				t.Fatal(err)
			}
			task := filepath.Join(out, tc.taskDir)
			for _, f := range tc.support {
				if _, err := os.Stat(filepath.Join(task, "solution", "overlay", filepath.FromSlash(f))); err != nil {
					t.Fatalf("precondition: %s should ship with the solution: %v", f, err)
				}
				if _, err := os.Stat(filepath.Join(task, "environment", "repo", filepath.FromSlash(f))); !os.IsNotExist(err) {
					t.Fatalf("precondition: %s should be absent from the base repo: %v", f, err)
				}
			}
			r := reverifyOne(task, 0)
			if r.Verdict != tc.verdict {
				t.Fatalf("verdict = %q, want %q (note: %s)", r.Verdict, tc.verdict, r.Note)
			}
			if !slices.Equal(r.SupportFiles, tc.support) {
				t.Errorf("support files = %v, want %v", r.SupportFiles, tc.support)
			}
			if tc.noteWant != "" && !strings.Contains(r.Note, tc.noteWant) {
				t.Errorf("note = %q, want it to contain %q", r.Note, tc.noteWant)
			}
			if tc.verdict == "discard" && len(tc.support) > 0 && !strings.Contains(r.Note, tc.support[0]) {
				t.Errorf("note = %q, want it to name %s", r.Note, tc.support[0])
			}
		})
	}
}

// TestReverifyStagingErrorInfraError forces stageSupportFiles to fail (an
// unreadable overlay subdirectory) and checks reverifyOne reports
// infra-error with a "support files:" note instead of running trials. The
// unreadable directory needs a non-root user.
func TestReverifyStagingErrorInfraError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions, so staging can't be forced to fail")
	}
	task := t.TempDir()
	writeTree(t, filepath.Join(task, "environment"), map[string]string{"Dockerfile": "FROM scratch\n"})
	locked := filepath.Join(task, "solution", "overlay", "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "image", nil },
		trial:    unexpectedTrial(t),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(task, 0)
	if r.Verdict != "infra-error" {
		t.Fatalf("verdict = %q, want infra-error (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "support files:") {
		t.Errorf("note = %q, want the support files staging error", r.Note)
	}
}
