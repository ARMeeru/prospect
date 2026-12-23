package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

// apiGH is fakeIssueGH answering with these objects, keyed by their path under
// repos/team/project/. It returns the call log.
func apiGH(t *testing.T, objects map[string]any) string {
	t.Helper()
	log := fakeIssueGH(t)
	bin := filepath.Dir(log)
	for path, object := range objects {
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(bin, strings.ReplaceAll("repos/team/project/"+path, "/", "_")), string(raw))
	}
	mustWrite(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho \"$*\" >> \"$CALLS\"\nexec cat \""+bin+"/$(echo \"$4\" | tr / _)\"\n")
	return log
}

// linkedInstruction runs the issues stage on one task whose pull request has
// prBody, and returns the instruction and the gh calls. #12 and #13 are issues,
// #5 is a pull request and #6 is an issue with too little text to use.
func linkedInstruction(t *testing.T, prBody string) (string, string) {
	t.Helper()
	issue := func(num int) map[string]any {
		return map[string]any{"title": fmt.Sprintf("Issue %d", num), "body": fmt.Sprintf("The text of issue %d, long enough to serve as an instruction.", num)}
	}
	pull := issue(5)
	pull["pull_request"] = map[string]any{"url": "https://api.github.com/repos/team/project/pulls/5"}
	short := issue(6)
	short["body"] = "Too short."
	log := apiGH(t, map[string]any{
		"pulls/7":   map[string]any{"body": prBody},
		"issues/5":  pull,
		"issues/6":  short,
		"issues/12": issue(12),
		"issues/13": issue(13),
		// The number in the real line of TestIssuesLinkedIssue.
		"issues/3056": issue(3056),
	})
	root := t.TempDir()
	dir := issueFixture(t, root, "a", "team/project")
	if err := runIssues(root, "team/project"); err != nil {
		t.Fatal(err)
	}
	return mustRead(t, filepath.Join(dir, "instruction.md")), mustRead(t, log)
}

// Only GitHub's closing syntax, naming this repository, links an issue.
func TestIssuesLinkedIssue(t *testing.T) {
	cases := map[string]int{
		"Fixes #12":                     12,
		"fixes: #12":                    12,
		"  Closes #12.":                 12,
		"FIXES   #12":                   12,
		"Fixes #12 and #13.":            12,
		"Summary.\r\n\r\nFixes #12\r\n": 12,
		"Fixes team/project#12":         12,
		"Fixes Team/Project#12":         12,
		"Fixes https://github.com/team/project/issues/12":                  12,
		"Closes: https://github.com/Team/Project/issues/12#issuecomment-1": 12,

		// labstack/echo#3260: the issue it took this number for was a pull
		// request, and the line doesn't link it either way.
		"Fixes: no open issue; sibling of #3056 (case-insensitive matching) and": 0,
		"Fixes the panic reported in #12":                                        0,
		"This PR fixes #12":                                                      0,
		"Prefixes #12":                                                           0,
		"Fixes\n#12":                                                             0,
		"Fixes#12":                                                               0,
		"Fixes #12abc":                                                           0,
		"Fixes other/project#12":                                                 0,
		"Fixes team/other#12":                                                    0,
		"Fixes project#12":                                                       0,
		"Fixes x/team/project#12":                                                0,
		"Fixes https://github.com/other/project/issues/12":                       0,
		"Fixes https://example.com/team/project/issues/12":                       0,
		"Fixes https://github.com/team/project/discussions/12":                   0,

		// A later closing line is tried when an earlier one gives no issue.
		"Fixes other/project#12\nCloses #13": 13,
		"Fixes #5\nFixes #12":                12,
		"Fixes #6\nFixes #12":                12,
		"Fixes #99\nFixes #12":               12,
		"Fixes #12\nFixes #13":               12,
	}
	for _, keyword := range []string{"close", "closes", "closed", "fix", "fixes", "fixed", "resolve", "resolves", "resolved"} {
		cases[keyword+" #13"] = 13
	}
	for body, want := range cases {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			got, calls := linkedInstruction(t, body)
			if want == 0 {
				if got != "original" {
					t.Errorf("instruction = %q, want it left alone; gh calls:\n%s", got, calls)
				}
			} else if !strings.HasPrefix(got, fmt.Sprintf("# Issue %d\n", want)) {
				t.Errorf("instruction = %q, want issue #%d; gh calls:\n%s", got, want, calls)
			}
		})
	}
}

// The issues endpoint also returns pull requests, which describe a change and
// not a symptom.
func TestIssuesSkipPullRequest(t *testing.T) {
	got, calls := linkedInstruction(t, "Fixes #5")
	if got != "original" {
		t.Errorf("instruction = %q, want it left alone", got)
	}
	if !strings.Contains(calls, "repos/team/project/issues/5\n") {
		t.Errorf("#5 was not looked up, so this shows nothing; gh calls:\n%s", calls)
	}
}

// A number in another repository is not looked up in this one.
func TestIssuesIgnoreOtherRepository(t *testing.T) {
	_, calls := linkedInstruction(t, "Fixes other/project#12")
	if strings.Contains(calls, "/issues/") {
		t.Errorf("looked up another repository's number:\n%s", calls)
	}
}

// issueTextFor runs the issues stage on one task linked to an issue with this
// body, and returns what the instruction keeps of it.
func issueTextFor(t *testing.T, body string) string {
	t.Helper()
	apiGH(t, map[string]any{
		"pulls/7":   map[string]any{"body": "Fixes #12"},
		"issues/12": map[string]any{"title": "Long", "body": body},
	})
	root := t.TempDir()
	dir := issueFixture(t, root, "a", "team/project")
	if err := runIssues(root, "team/project"); err != nil {
		t.Fatal(err)
	}
	got := mustRead(t, filepath.Join(dir, "instruction.md"))
	_, got, start := strings.Cut(got, "in `/app`)\n\n")
	got, end := strings.CutSuffix(got, "\n\nYour work will be validated by hidden verification tests. Do not add tests.\n")
	if !start || !end {
		t.Fatalf("instruction lost its frame: %q", mustRead(t, filepath.Join(dir, "instruction.md")))
	}
	return got
}

// The longest issue behind an Echo task is 3438 bytes, and a cut at 1500 lost
// a requirement or left a code block open in five of them.
func TestIssuesKeepWholeBody(t *testing.T) {
	ordinary := strings.Repeat("A requirement of the fix.\n\n", 100) + "```go\n" + strings.Repeat("call()\n", 100) + "```\n\nThe last requirement."
	// 8000 bytes once the line endings are normalized, more before.
	atLimit := strings.Repeat("123456789\n", 799) + "1234567890"
	for name, body := range map[string]string{"ordinary": ordinary, "at the limit": atLimit} {
		t.Run(name, func(t *testing.T) {
			if got := issueTextFor(t, "\r\n"+strings.ReplaceAll(body, "\n", "\r\n")+"\r\n"); got != body {
				t.Errorf("kept %d of %d bytes, ending %q", len(got), len(body), got[max(0, len(got)-60):])
			}
		})
	}
}

func TestIssuesCutLongBody(t *testing.T) {
	// The cut lands in a pasted log, so the block is closed again. A line is 12
	// bytes and 665 of them fit under 8000 after the 12 bytes before them.
	log := "A log:\n\n```\n" + strings.Repeat("log-line-01\n", 700) + "```\n"
	sentences := strings.Repeat("A full sentence. ", 500)
	for name, c := range map[string]struct{ body, want string }{
		"code block":    {log, "A log:\n\n```\n" + strings.Repeat("log-line-01\n", 665) + "…\n```"},
		"sentence":      {sentences, strings.TrimSpace(strings.Repeat("A full sentence. ", 470)) + " …"},
		"one byte over": {strings.Repeat("123456789\n", 800) + "1", strings.TrimSpace(strings.Repeat("123456789\n", 800)) + " …"},
		// Three bytes each, so byte 8000 is inside a character.
		"multi-byte": {strings.Repeat("界", 4000), strings.Repeat("界", 2666) + " …"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := issueTextFor(t, c.body); got != c.want {
				t.Errorf("kept %d bytes, want %d; ending %q, want %q", len(got), len(c.want), got[max(0, len(got)-60):], c.want[len(c.want)-60:])
			}
		})
	}
}

func TestIssuesRequireExplicitRepo(t *testing.T) {
	for _, repo := range []string{"", "team/elsewhere", "team", "team/project/extra", "team/..", "team/project?x=1"} {
		t.Run("repo="+repo, func(t *testing.T) {
			log := fakeIssueGH(t)
			root := t.TempDir()
			dir := issueFixture(t, root, "a", "team/project")
			if err := runIssues(root, repo); err == nil || !strings.Contains(err.Error(), "--issue-repo") {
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

func TestIssuesUsageExitsTwo(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIRefusesWithoutAllowHostExec$")
	cmd.Env = append(os.Environ(), "PROSPECT_TEST_CLI=issues\x1f"+t.TempDir())
	msg, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(msg), "--issue-repo") {
		t.Errorf("issues without the flag: err %v, output %q; want exit 2 naming --issue-repo", err, msg)
	}
}

func TestIsPRSource(t *testing.T) {
	for source, want := range map[string]bool{
		"https://github.com/team/project/pull/7":             true,
		"https://GitHub.com/Team/Project/pull/7":             true,
		"https://github.com/team/project//pull/7":            true,
		"https://github.com/team/project.git//pull/7":        true,
		"https://www.github.com/team/project/pull/7":         true,
		"http://github.com/team/project/pull/7":              true,
		"ssh://github.com/team/project/pull/7":               true,
		"ssh://github.com:22/team/project/pull/7":            true,
		"https://github.com/team/project/pull/8":             false,
		"https://github.com/team/other/pull/7":               false,
		"https://github.com/x/team/project/pull/7":           false,
		"https://notgithub.com/team/project/pull/7":          false,
		"https://github.com.example/team/project/pull/7":     false,
		"https://github.com@example.com/team/project/pull/7": false,
		"https://example.com/github.com/team/project/pull/7": false,
	} {
		if got := isPRSource(source, "team/project", 7); got != want {
			t.Errorf("isPRSource(%q) = %v, want %v", source, got, want)
		}
	}
}

func TestIssueRepoNames(t *testing.T) {
	for repo, want := range map[string]bool{
		"team/project": true, "handle_corp/my.repo_x-1": true,
		"": false, "team": false, "a/b/c": false, "team/.": false, "team/..": false,
		"../project": false, "-x/project": false, "team/a b": false, "team/a?b": false, "team/a#b": false,
	} {
		if err := validateIssueRepo(repo); (err == nil) != want {
			t.Errorf("validateIssueRepo(%q) = %v, want valid %v", repo, err, want)
		}
	}
}

// The leak checks must describe the issue text the task ships with, whichever of
// the two stages runs first.
func TestLeakChecksCoverIssueText(t *testing.T) {
	for _, order := range []string{"deleak issues", "issues deleak", "deleak issues deleak"} {
		t.Run(order, func(t *testing.T) {
			r, fix := deleakRepo(t)
			apiGH(t, map[string]any{
				"pulls/7":   map[string]any{"body": "Fixes #12"},
				"issues/12": map[string]any{"title": "Wrong sum", "body": "Total returns one for every input. Add a test for it. The result should be two."},
			})
			root := t.TempDir()
			dir := writeRVTask(t, root, "a", &Meta{Schema: metaSchema, PR: 7, Base: testSHA, Fix: fix})
			mustWrite(t, filepath.Join(dir, "task.toml"), "source = \"https://github.com/team/project/pull/7\"\n[task]\n")
			mustWrite(t, filepath.Join(dir, "instruction.md"), "# fix: sum\n\nRepository: `victim`\n\nClamp the result.\n")
			for _, stage := range strings.Fields(order) {
				var err error
				if stage == "deleak" {
					err = runDeleak(root, r.root, "victim")
				} else {
					err = runIssues(root, "team/project")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			text := mustRead(t, filepath.Join(dir, "instruction.md"))
			if !strings.Contains(text, "Total returns one for every input. The result should be two.") {
				t.Errorf("instruction = %q, want the issue text without its request for a test", text)
			}
			m, err := loadMeta(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !m.LeakFlag || !slices.Equal(m.LeakSymbols, []string{"Total"}) || len(m.LeakVerbs) != 0 {
				t.Errorf("leak flag = %v, symbols = %q, verbs = %q; want only the symbol Total, from the issue text", m.LeakFlag, m.LeakSymbols, m.LeakVerbs)
			}
			if m.InstructionClass != "bug-report" {
				t.Errorf("class = %q, want bug-report", m.InstructionClass)
			}
		})
	}
}

// Without deleak, issues must not strip or judge anything.
func TestIssuesWithoutDeleakKeepText(t *testing.T) {
	apiGH(t, map[string]any{
		"pulls/7":   map[string]any{"body": "Fixes #12"},
		"issues/12": map[string]any{"title": "Wrong sum", "body": "Clamp returns one for every input. Add a test for it."},
	})
	root := t.TempDir()
	dir := issueFixture(t, root, "a", "team/project")
	if err := runIssues(root, "team/project"); err != nil {
		t.Fatal(err)
	}
	m, err := loadMeta(dir)
	if text := mustRead(t, filepath.Join(dir, "instruction.md")); err != nil || !strings.Contains(text, "Add a test for it.") || m.LeakFlag {
		t.Errorf("instruction = %q, leak flag = %v, err = %v; want the whole issue text and no flag", text, m.LeakFlag, err)
	}
}
