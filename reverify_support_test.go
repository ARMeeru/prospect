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

// TestReverifyRejectsMissingSupportFileWitness mines and re-verifies both
// asset repos in containers. It needs Docker and the golang:1.26-alpine image,
// so it runs only with PROSPECT_DOCKER_TESTS=1.
func TestReverifyRejectsMissingSupportFileWitness(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	for _, tc := range []struct {
		name    string
		realFix bool
		verdict string
	}{
		{"asset-only", false, "discard"},
		{"real-fix", true, "container-verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "suite")
			if err := mine(mineConfig{AllowHostExec: true, Repo: buildAssetRepo(t, tc.realFix), Out: out, Env: map[string]string{}}); err != nil {
				t.Fatal(err)
			}
			task := filepath.Join(out, "fix-pr0-fix-greeting-matches-the-asset")
			if _, err := os.Stat(filepath.Join(task, "solution", "overlay", "assets", "greeting.txt")); err != nil {
				t.Fatalf("precondition: asset should ship only with the solution: %v", err)
			}
			r := reverifyOne(task)
			if r.Verdict != tc.verdict {
				t.Fatalf("verdict = %q, want %q (note: %s)", r.Verdict, tc.verdict, r.Note)
			}
			if !slices.Equal(r.SupportFiles, []string{"assets/greeting.txt"}) {
				t.Errorf("support files = %v", r.SupportFiles)
			}
			if !tc.realFix && !strings.Contains(r.Note, "missing files") {
				t.Errorf("note = %q, want it to name the missing support files", r.Note)
			}
		})
	}
}
