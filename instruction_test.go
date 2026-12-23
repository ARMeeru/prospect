package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// leftoverRe matches what #7 found in Echo instructions: trailers, squash
// separators and PR-template headings.
var leftoverRe = regexp.MustCompile(`(?im)(co-authored-by:|^-{3,}$|^\*?\s*<[A-Za-z ]+>\s*$)`)

// TestCleanCommitBodyEcho cleans the Echo fix commit bodies named in #7,
// kept in testdata/instructions.
func TestCleanCommitBodyEcho(t *testing.T) {
	cases := map[string]string{
		"echo-pr2599.txt": "stay within the served root.",
		"echo-pr2629.txt": "updated to the field-prefixed form.",
		"echo-pr3023.txt": "routing benchmarks used to measure both this and the companion router PR.",
		"echo-pr2994.txt": `Replace the "set if empty" guard with always-append.`,
	}
	for file, last := range cases {
		raw, err := os.ReadFile(filepath.Join("testdata", "instructions", file))
		if err != nil {
			t.Fatal(err)
		}
		got := cleanCommitBody(string(raw), instructionBodyLimit)
		if m := leftoverRe.FindString(got); m != "" {
			t.Errorf("%s: cleaned body still has %q:\n%s", file, m, got)
		}
		if !strings.HasSuffix(strings.TrimSuffix(got, " …"), last) {
			t.Errorf("%s: cleaned body doesn't end with %q:\n%s", file, last, got)
		}
		if len(got) > instructionBodyLimit+len(" …") || strings.Contains(got, "\n\n\n") {
			t.Errorf("%s: cleaned body is %d bytes or keeps blank-line runs:\n%q", file, len(got), got)
		}
	}
}

func TestCleanCommitBody(t *testing.T) {
	cases := map[string]string{
		"Counts below zero clamp to zero instead of passing through.":                      "Counts below zero clamp to zero instead of passing through.",
		"Return <nil> instead of an empty slice; callers check for nil.":                   "Return <nil> instead of an empty slice; callers check for nil.",
		"Fix it.\n\n<!-- Describe your change -->\nDetails.\r\n\r\nSigned-off-by: A <a@x>": "Fix it.\n\nDetails.",
		"* <Description>\n\nFix it.\n\n---------\n\nCo-authored-by: B <b@x>\n":             "Fix it.",
		"Fix it.\r\nMore detail.\r\n\r\nCo-authored-by: B <b@x>\r\n":                       "Fix it.\nMore detail.",
	}
	for in, want := range cases {
		if got := cleanCommitBody(in, instructionBodyLimit); got != want {
			t.Errorf("cleanCommitBody(%q) = %q, want %q", in, got, want)
		}
	}
}

// emit cut bodies at byte 1200, which split pr2994 at "(RFC 9…" and can
// split a multi-byte character.
func TestCleanCommitBodyCut(t *testing.T) {
	long := strings.Repeat("First sentence here. ", 40) + "\n\n" + strings.Repeat("x", 400)
	if got, want := cleanCommitBody(long, 600), strings.TrimSpace(strings.Repeat("First sentence here. ", 28))+" …"; got != want {
		t.Errorf("cleanCommitBody cut at %q, want a sentence end", got[len(got)-30:])
	}
	// The only sentence end sits below half the limit, so the cut falls back
	// to the last space.
	early := "Fix it. " + strings.Repeat("wordy ", 30)
	if got, want := cleanCommitBody(early, 100), "Fix it. "+strings.TrimSpace(strings.Repeat("wordy ", 15))+" …"; got != want {
		t.Errorf("cleanCommitBody = %q, want %q", got, want)
	}
	for limit := 1; limit < 40; limit++ {
		got := cleanCommitBody(strings.Repeat("界", 500), limit)
		if !utf8.ValidString(got) || len(strings.TrimSuffix(got, " …")) > limit {
			t.Fatalf("cleanCommitBody(limit %d) = %q, want valid UTF-8 within the limit", limit, got)
		}
	}
}

// A cut inside a code block would leave it open, and the text after the body
// would read as code.
func TestCleanCommitBodyCutInCode(t *testing.T) {
	cases := map[string]struct {
		body  string
		limit int
		want  string
	}{
		"open block":            {"Intro.\n\n```go\naaaa\nbbbb\ncccc\n```", 25, "Intro.\n\n```go\naaaa\nbbbb\n…\n```"},
		"tildes":                {"~~~\naaaa\nbbbb\ncccc", 10, "~~~\naaaa\n…\n~~~"},
		"cut on the closer":     {"```\naaaa\n```\nbbbb cccc dddd", 15, "```\naaaa\n```\n…"},
		"after a closed block":  {"```\naaaa\n```\nbbbb cccc dddd", 23, "```\naaaa\n```\nbbbb cccc …"},
		"longer closer":         {"```\naaaa\n`````\nbbbb cccc dddd", 25, "```\naaaa\n`````\nbbbb cccc …"},
		"shorter fence inside":  {"````\n```\naaaa\nbbbb\ncccc", 19, "````\n```\naaaa\nbbbb\n…\n````"},
		"other fence inside":    {"```\n~~~\naaaa\nbbbb\ncccc", 18, "```\n~~~\naaaa\nbbbb\n…\n```"},
		"info string inside":    {"```\n```go\naaaa\nbbbb\ncccc", 20, "```\n```go\naaaa\nbbbb\n…\n```"},
		"indented fence inside": {"```\n    ```\naaaa\nbbbb\ncccc", 22, "```\n    ```\naaaa\nbbbb\n…\n```"},
		"block in a list":       {"1. Run:\n\n   ```\n   aaaa\n   bbbb", 25, "1. Run:\n\n   ```\n   aaaa\n   …\n   ```"},
		"block opening a list":  {"- ```\n  aaaa\n  bbbb", 14, "- ```\n  aaaa\n  …\n  ```"},
		"closed list block":     {"- ```\n  aaaa\n  ```\nbbbb cccc dddd", 30, "- ```\n  aaaa\n  ```\nbbbb cccc …"},
		"backticks in a line":   {"```aaaa``` bbbb cccc dddd", 17, "```aaaa``` bbbb …"},
	}
	for name, c := range cases {
		if got := cleanCommitBody(c.body, c.limit); got != c.want {
			t.Errorf("%s: cleanCommitBody(%q, %d) = %q, want %q", name, c.body, c.limit, got, c.want)
		}
	}
}

// TestMineCleansInstruction mines a squash-merged fix whose body has a PR
// template heading and a co-author trailer, and checks instruction.md.
func TestMineCleansInstruction(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	r := newTestRepo(t, "instr")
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
	r.write("count_test.go", `package fixturedata

import "testing"

func TestCountCap(t *testing.T) {
	if got := Count(500); got != 100 {
		t.Fatalf("Count(500) = %d, want 100", got)
	}
}
`)
	r.commit("2026-02-02T10:00:00 +0000", "fix: cap counts at 100 (#7)\n\n* <Description>\n\nCount caps at 100.\n\nCo-Authored-By: Bot <bot@example.com>\n\n---------\n\nCo-authored-by: Bot <bot@example.com>")

	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	tasks, _ := filepath.Glob(filepath.Join(out, "fix-pr7-*", "instruction.md"))
	if len(tasks) != 1 {
		t.Fatalf("want one emitted task, got %v (results: %+v)", tasks, readResults(t, out))
	}
	instr, err := os.ReadFile(tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	if m := leftoverRe.FindString(string(instr)); m != "" || !strings.Contains(string(instr), "\n\nCount caps at 100.\n\nImplement the change") {
		t.Errorf("instruction.md not cleaned (found %q):\n%s", m, instr)
	}
}

// TestInstructionsHaveNoControlCharacters covers terminal escape sequences in
// text from a commit message and from a GitHub issue.
func TestInstructionsHaveNoControlCharacters(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	const esc = "\x1b[2J\x1b[31m\u009b1m\r"
	check := func(from, got string, want ...string) {
		t.Helper()
		if strings.ContainsAny(got, "\x1b\u009b\r") {
			t.Errorf("%s: control characters in %q", from, got)
		}
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q is missing from %q", from, w, got)
			}
		}
	}

	r := newTestRepo(t, "escapes")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.write("count.go", countGo)
	r.commit("2026-02-01T10:00:00 +0000", "chore: init module")
	r.write("count.go", strings.Replace(countGo, "return n", "return n + 1", 1))
	r.write("count_test.go", "package fixturedata\n\nimport \"testing\"\n\nfunc TestCount(t *testing.T) {\n\tif Count(1) != 2 {\n\t\tt.Fatal(\"wrong count\")\n\t}\n}\n")
	r.commit("2026-02-02T10:00:00 +0000", "fix: count "+esc+"one more\n\nCount was\toff by one "+esc+"for every input.")
	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{AllowHostExec: true, Repo: r.root, Out: out, Env: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	mined, _ := filepath.Glob(filepath.Join(out, "fix-*", "instruction.md"))
	if len(mined) != 1 {
		t.Fatalf("mined %v, want one task", mined)
	}
	check("commit", mustRead(t, mined[0]), "one more", "Count was\toff by one")

	log := fakeIssueGH(t)
	gh := filepath.Join(filepath.Dir(log), "gh")
	script := strings.Replace(mustRead(t, gh), `echo '{"title"`, `printf '%s\n' '{"title"`, 1)
	mustWrite(t, gh, strings.Replace(script, `"body":"The greeting`, `"body":"\u001b[2J\u009b1m\r\nThe greeting`, 1))
	root := t.TempDir()
	dir := issueFixture(t, root, "a", "team/project")
	if err := runIssues(root, "team/project"); err != nil {
		t.Fatal(err)
	}
	check("issue", mustRead(t, filepath.Join(dir, "instruction.md")), "The greeting should include")
}
