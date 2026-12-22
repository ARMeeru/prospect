package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Keep the real gh and its credentials out of these tests.
func fakeIssueGH(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	mustWrite(t, log, "")
	t.Setenv("CALLS", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := os.WriteFile(filepath.Join(bin, "gh"), []byte(`#!/bin/sh
echo "$*" >> "$CALLS"
case "$*" in
  "auth status --hostname github.com") exit 0 ;;
  "api --hostname github.com repos/team/project/pulls/7") echo '{"body":"Fixes #12"}' ;;
  "api --hostname github.com repos/team/project/issues/12") echo '{"title":"Greeting","body":"The greeting should include the full name of the visitor."}' ;;
  *) exit 1 ;;
esac
`), 0755)
	if err != nil {
		t.Fatal(err)
	}
	return log
}

func issueFixture(t *testing.T, root, task, slug string) string {
	t.Helper()
	dir := writeRVTask(t, root, task, &Meta{Schema: metaSchema, PR: 7})
	mustWrite(t, filepath.Join(dir, "task.toml"), "source = \"https://github.com/"+slug+"/pull/7\"\n[task]\n")
	mustWrite(t, filepath.Join(dir, "instruction.md"), "original")
	return dir
}

func TestIssuesRequireExplicitRepo(t *testing.T) {
	for _, repo := range []string{"", "team/elsewhere", "team", "team/project/extra"} {
		t.Run("repo="+repo, func(t *testing.T) {
			log := fakeIssueGH(t)
			root := t.TempDir()
			dir := issueFixture(t, root, "a", "team/project")
			args := []string{root}
			if repo != "" {
				args = append(args, "--issue-repo", repo)
			}
			if err := cmdIssues(args); err == nil || !strings.Contains(err.Error(), "--issue-repo") {
				t.Errorf("got %v, want repository authorization error", err)
			}
			if calls := mustRead(t, log); calls != "" {
				t.Errorf("unexpected gh calls: %s", calls)
			}
			if text := mustRead(t, filepath.Join(dir, "instruction.md")); text != "original" {
				t.Error("rewrote instruction")
			}
		})
	}
}

func TestIssuesCheckWholeSuiteBeforeLookup(t *testing.T) {
	log := fakeIssueGH(t)
	root := t.TempDir()
	issueFixture(t, root, "a", "team/project")
	issueFixture(t, root, "b", "team/other")
	if err := cmdIssues([]string{root, "--issue-repo", "team/project"}); err == nil {
		t.Error("accepted mixed sources")
	}
	if calls := mustRead(t, log); calls != "" {
		t.Errorf("unexpected gh calls: %s", calls)
	}
}

func TestIssuesAuthorized(t *testing.T) {
	log := fakeIssueGH(t)
	root := t.TempDir()
	dir := issueFixture(t, root, "a", "Team/Project")
	if err := cmdIssues([]string{root, "--issue-repo", "team/project"}); err != nil {
		t.Fatal(err)
	}
	if text := mustRead(t, filepath.Join(dir, "instruction.md")); !strings.Contains(text, "full name of the visitor") {
		t.Errorf("instruction = %q, gh calls = %q", text, mustRead(t, log))
	}
}

func TestBuildWithIssueRepo(t *testing.T) {
	log := fakeIssueGH(t)
	r := newTestRepo(t, "local")
	r.write("README.md", "local fixture\n")
	r.commit("2026-03-01T10:00:00 +0000", "initial")
	root := t.TempDir()
	dir := issueFixture(t, root, "task", "team/project")
	if err := cmdBuild([]string{r.root, "--allow-host-exec", "--out", root, "--skip", "reverify,deleak,dedup", "--issue-repo", "team/project"}); err != nil {
		t.Fatal(err)
	}
	m, err := loadMeta(dir)
	if err != nil || m.InstructionClass != "bug-report" {
		t.Fatalf("class = %q, err = %v, gh calls = %q", m.InstructionClass, err, mustRead(t, log))
	}
}

func TestBuildRejectsInvalidIssueRepoBeforeMining(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	if err := runBuild(buildConfig{Out: out, IssueRepo: "team"}); err == nil || !strings.Contains(err.Error(), "--issue-repo") {
		t.Errorf("expected --issue-repo error, got %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("expected no output directory, stat returned %v", err)
	}
}
