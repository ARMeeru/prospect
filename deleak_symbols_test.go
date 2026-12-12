package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitCommit(t *testing.T, dir, msg string) string {
	t.Helper()
	for _, args := range [][]string{
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", msg},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rev-parse: %v", err)
	}
	return string(out[:len(out)-1])
}

// A change on the line that declares a function must name that function, not
// the one declared before it, as git's hunk header does (issue #12).
func TestChangedSymbolsUsesEnclosingDecl(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	src := `package a

func first() {}

func second() int {
	return 1
}

var counter = 0
`
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	gitCommit(t, dir, "base")

	changed := `package a

func first() {}

func second() int64 {
	return 1
}

var counter = 5
`
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	fixSha := gitCommit(t, dir, "fix")

	got := changedSymbols(dir, fixSha, []string{"a.go"})
	want := map[string]bool{"second": true}
	for _, name := range got {
		if !want[name] {
			t.Fatalf("changedSymbols = %v, the change of `var counter` after `func first` named %q; want only [second]", got, name)
		}
	}
	if len(got) != 1 {
		t.Fatalf("changedSymbols = %v, want [second]", got)
	}
}
