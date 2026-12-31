package main

import (
	"encoding/json"
	"fmt"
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
		"echo-pr3023.txt": "surfaces as 400, matching prior behavior.",
		"echo-pr2994.txt": "* Set up upstream per test",
		"echo-pr3133.txt": "next to an inline verb route.",
	}
	for file, last := range cases {
		raw, err := os.ReadFile(filepath.Join("testdata", "instructions", file))
		if err != nil {
			t.Fatal(err)
		}
		got := cleanCommitBody(string(raw))
		if m := leftoverRe.FindString(got); m != "" {
			t.Errorf("%s: cleaned body still has %q:\n%s", file, m, got)
		}
		if !strings.HasSuffix(got, last) {
			t.Errorf("%s: cleaned body doesn't end with %q:\n%s", file, last, got)
		}
		if strings.Contains(got, "\n\n\n") {
			t.Errorf("%s: cleaned body keeps blank-line runs:\n%q", file, got)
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
		if got := cleanCommitBody(in); got != want {
			t.Errorf("cleanCommitBody(%q) = %q, want %q", in, got, want)
		}
	}
}

// A cut at a fixed byte once split pr2994 at "(RFC 9…" and could split a
// multi-byte character.
func TestCutText(t *testing.T) {
	long := strings.Repeat("First sentence here. ", 40) + "\n\n" + strings.Repeat("x", 400)
	if got, want := cutText(long, 600), strings.TrimSpace(strings.Repeat("First sentence here. ", 28))+" …"; got != want {
		t.Errorf("cutText cut at %q, want a sentence end", got[len(got)-30:])
	}
	// The only sentence end sits below half the limit, so the cut falls back
	// to the last space.
	early := "Fix it. " + strings.Repeat("wordy ", 30)
	if got, want := cutText(early, 100), "Fix it. "+strings.TrimSpace(strings.Repeat("wordy ", 15))+" …"; got != want {
		t.Errorf("cutText = %q, want %q", got, want)
	}
	for limit := 1; limit < 40; limit++ {
		got := cutText(strings.Repeat("界", 500), limit)
		if !utf8.ValidString(got) || len(strings.TrimSuffix(got, " …")) > limit {
			t.Fatalf("cutText(limit %d) = %q, want valid UTF-8 within the limit", limit, got)
		}
	}
}

// A cut inside a code block would leave it open, and the text after the body
// would read as code.
func TestCutTextInCode(t *testing.T) {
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
		if got := cutText(c.body, c.limit); got != c.want {
			t.Errorf("%s: cutText(%q, %d) = %q, want %q", name, c.body, c.limit, got, c.want)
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

// echoBody returns an Echo commit body from testdata/instructions.
func echoBody(t *testing.T, name string) string {
	t.Helper()
	return mustRead(t, filepath.Join("testdata", "instructions", name))
}

// metaCut reads instruction_cut from a task's meta.json. The key is absent when
// nothing was cut.
func metaCut(t *testing.T, dir string) bool {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(dir, "meta.json"))), &m); err != nil {
		t.Fatal(err)
	}
	cut, found := m["instruction_cut"]
	if found && cut != true {
		t.Errorf("instruction_cut = %v, want true or no key", cut)
	}
	return found
}

// TestBuildKeepsLongMessages builds a suite from fixes with the two Echo
// messages that lost graded behaviour at 1200 bytes (#100), one at the limit
// and one a byte over it.
func TestBuildKeepsLongMessages(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	atLimit := strings.Repeat("123456789\n", 799) + "1234567890"
	fixes := []struct {
		body string
		cut  bool
		want []string
	}{
		{echoBody(t, "echo-pr3133.txt"), false, []string{`Registering an inline verb route under a param gave the param node a
static child, so a sibling route ending in that param (` + "`/files/:path`" + `)
stopped matching values across slashes. When the inline verb child is
the node's only child, a param value without a split now takes the rest
of the path, as a leaf param does.`}},
		{echoBody(t, "echo-pr2994.txt"), false, []string{
			"allows combining them by joining values with commas).",
			"- no incoming X-Forwarded-For → only c.RealIP()\n",
			"- single-line single-entry → preserved + c.RealIP() at the tail\n",
			"comma-separated → preserved + c.RealIP() at the tail\n",
			"- multi-line headers (multiple X-Forwarded-For occurrences) → joined with , + c.RealIP() at the tail\n",
		}},
		{atLimit, false, []string{atLimit}},
		{atLimit + "1", true, []string{" …\n"}},
	}
	r := newTestRepo(t, "long")
	r.write("go.mod", "module example.com/fixturedata\n\ngo 1.24\n")
	r.commit("2026-02-01T10:00:00 +0000", "chore: init module")
	for i, f := range fixes {
		r.write(fmt.Sprintf("p%d/p.go", i), "package p\n\nfunc N() int { return 0 }\n")
		r.commit(fmt.Sprintf("2026-02-%02dT10:00:00 +0000", 2*i+2), "chore: add package")
		r.write(fmt.Sprintf("p%d/p.go", i), "package p\n\nfunc N() int { return 1 }\n")
		r.write(fmt.Sprintf("p%d/p_test.go", i), "package p\n\nimport \"testing\"\n\nfunc TestN(t *testing.T) {\n\tif N() != 1 {\n\t\tt.Fatal(N())\n\t}\n}\n")
		r.commit(fmt.Sprintf("2026-02-%02dT10:00:00 +0000", 2*i+3), fmt.Sprintf("fix: number (#%d)\n\n%s", 101+i, f.body))
	}
	out := filepath.Join(t.TempDir(), "suite")
	var err error
	printed := captureStdout(t, func() {
		err = runBuild(buildConfig{Repo: r.root, Out: out, Jobs: 1, AllowHostExec: true, Skip: map[string]bool{"reverify": true}, Env: map[string]string{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, report, _ := strings.Cut(printed, "== dedup")
	for i, f := range fixes {
		name := fmt.Sprintf("fix-pr%d-fix-number-%d", 101+i, 101+i)
		instr := mustRead(t, filepath.Join(out, name, "instruction.md"))
		for _, want := range f.want {
			if !strings.Contains(instr, want) {
				t.Errorf("%s: instruction.md lost %q", name, want)
			}
		}
		if got := metaCut(t, filepath.Join(out, name)); got != f.cut {
			t.Errorf("%s: instruction_cut = %v, want %v", name, got, f.cut)
		}
		if got := strings.Contains(report, "cut at 8000 bytes") && strings.Contains(report, name); got != f.cut {
			t.Errorf("%s: named as cut by build = %v, want %v:\n%s", name, got, f.cut, report)
		}
	}
}

// deleak used to drop every body line that starts like the text prospect puts
// around the body, not only prospect's own lines.
func TestDeleakKeepsLinesThatLookLikeTheFrame(t *testing.T) {
	const body = "Repository: the interface keeps its name.\n\nImplement the change in two steps.\n\nYour work will be validated by the server, so send it once.\n\nThe result should be two."
	for name, footer := range map[string]string{
		"from mine":   "Implement the change described above, following the repository's existing patterns. Your work will be validated by hidden verification tests.\n",
		"from deleak": "Your work will be validated by hidden verification tests. Do not add tests.\n",
	} {
		t.Run(name, func(t *testing.T) {
			r, fix := deleakRepo(t)
			root := t.TempDir()
			dir := writeRVTask(t, root, "a", &Meta{Schema: metaSchema, PR: 7, Base: testSHA, Fix: fix})
			path := filepath.Join(dir, "instruction.md")
			mustWrite(t, path, "# fix: sum\n\nRepository: `victim` (checked out at a fixed commit in `/app`)\n\n"+body+"\n\n"+footer)
			want := "# fix: sum\n\nRepository: `victim` (checked out at a fixed commit in `/app`)\n\n" + body + "\n\nYour work will be validated by hidden verification tests. Do not add tests.\n"
			for run := 1; run <= 2; run++ {
				if err := runDeleak(root, r.root, "victim"); err != nil {
					t.Fatal(err)
				}
				if got := mustRead(t, path); got != want {
					t.Errorf("run %d: instruction = %q, want %q", run, got, want)
				}
			}
		})
	}
}
