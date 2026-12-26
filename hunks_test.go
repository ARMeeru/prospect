package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const calcBase = `// Package calc is synthetic test data for the prospect test suite.
package calc

// Abs returns the absolute value of x.
func Abs(x int) int {
	return x
}

// Clamp limits x to [lo, hi].
func Clamp(x, lo, hi int) int {
	return x
}
`

// calcFix has a hunk of each kind: a comment-only one at line 4, then the
// four below.
const calcFix = `// Package calc is synthetic test data for the prospect test suite.
package calc

// Abs returns the absolute value of x, which is never negative.
func Abs(x int) int {
	if x < 0 {
		return neg(x)
	}
	return x
}

func neg(x int) int { return -x }

// Clamp limits x to [lo, hi].
func Clamp(x, lo, hi int) int {
	return min(max(x, lo), hi)
}

// Limit is the largest value the tests use.
const Limit = 10
`

var (
	calcTested     = hunkPlace{File: "calc.go", Start: 6, End: 8}   // the check in Abs
	calcNoBuild    = hunkPlace{File: "calc.go", Start: 12, End: 13} // neg, which Abs calls
	calcUntested   = hunkPlace{File: "calc.go", Start: 16, End: 16} // the body of Clamp
	calcNoTestFile = hunkPlace{File: "calc.go", Start: 18, End: 20} // Limit, which only the test uses
)

// calcTest is the graded test. It checks Abs and nothing else.
const calcTest = `package calc

import "testing"

func TestAbs(t *testing.T) {
	if got := Abs(-Limit); got != Limit {
		t.Fatalf("Abs(%d) = %d, want %d", -Limit, got, Limit)
	}
}
`

// calcTestSh is tests/test.sh as mine writes it for calcTest.
const calcTestSh = `#!/bin/bash
set -u
mkdir -p /logs/verifier
cd /app
if [ -d /tests/overlay ]; then cp -r /tests/overlay/. /app/; fi
if go test ././  -run '^(TestAbs)$' -count=1 -timeout=480s >/tmp/verify.log 2>&1; then
  echo 1 > /logs/verifier/reward.txt
else
  echo 0 > /logs/verifier/reward.txt
  tail -50 /tmp/verify.log
fi
cat /logs/verifier/reward.txt
`

// writeCalcTask writes a task whose fix turns calcBase into calcFix and whose
// graded test is calcTest.
func writeCalcTask(t *testing.T, root, name string) string {
	t.Helper()
	dir := writeRVTask(t, root, name, &Meta{Schema: metaSchema, TestNames: []string{"TestAbs"}})
	writeTree(t, dir, map[string]string{
		"environment/Dockerfile":     "FROM golang:1.26-alpine\n" + taskDockerfileSteps,
		"environment/repo/go.mod":    "module example.com/calc\n\ngo 1.24\n",
		"environment/repo/calc.go":   calcBase,
		"solution/overlay/calc.go":   calcFix,
		"solution/solve.sh":          "#!/bin/bash\nset -u\ncp -r /solution/overlay/. /app/ 2>/dev/null || true\ncd /app && go build ./... || true\n",
		"tests/overlay/calc_test.go": calcTest,
		"tests/test.sh":              calcTestSh,
	})
	for _, script := range []string{"solution/solve.sh", "tests/test.sh"} {
		if err := os.Chmod(filepath.Join(dir, filepath.FromSlash(script)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// absTrial is a trial in which TestAbs fails on base and passes with the fix.
func absTrial() scriptedTrialResult {
	return scriptedTrialResult{base: "0", fix: "1", baseLog: "--- FAIL: TestAbs (0.00s)\n"}
}

// hunkReply is what a scripted hunk run returns.
type hunkReply struct {
	run hunkRun
	err error
}

var (
	noticed     = hunkReply{run: hunkRun{passed: false, compiles: true}}
	noCompile   = hunkReply{run: hunkRun{passed: false, compiles: false}}
	passes      = hunkReply{run: hunkRun{passed: true, fullBuild: true, builds: true}}
	breaksBuild = hunkReply{run: hunkRun{passed: true, fullBuild: true, builds: false}}
	passesAgain = hunkReply{run: hunkRun{passed: true}}
	failsAgain  = hunkReply{run: hunkRun{passed: false}}
)

// scriptedHunks answers the runs of each hunk in turn, records them, and checks
// that only the first run of a hunk is a first run and that every run gets the
// graded package of calcTestSh.
func scriptedHunks(t *testing.T, replies map[hunkPlace][]hunkReply, ran *[]hunkPlace) func(string, string, fixHunk, []string, bool) (hunkRun, error) {
	next := map[hunkPlace]int{}
	return func(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
		*ran = append(*ran, h.hunkPlace)
		i := next[h.hunkPlace]
		next[h.hunkPlace] = i + 1
		if first != (i == 0) {
			t.Errorf("run %d of %s: first = %v", i+1, h.hunkPlace, first)
		}
		if !slices.Equal(pkgs, []string{"././"}) {
			t.Errorf("run of %s got the graded packages %q, want [././]", h.hunkPlace, pkgs)
		}
		r, ok := replies[h.hunkPlace]
		if !ok || i >= len(r) {
			t.Errorf("unexpected run %d of %s", i+1, h.hunkPlace)
			return hunkRun{}, errors.New("unexpected hunk run")
		}
		return r[i].run, r[i].err
	}
}

func readRVResults(t *testing.T, root string) []rvResult {
	t.Helper()
	var results []rvResult
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(root, "reverify.json"))), &results); err != nil {
		t.Fatal(err)
	}
	return results
}

// TestFixHunks finds the hunks of calcFix, without the comment-only one, and
// puts back each one on its own.
func TestFixHunks(t *testing.T) {
	dir := writeCalcTask(t, t.TempDir(), "task-a")
	hunks, skipped, err := fixHunks(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []hunkPlace
	for _, h := range hunks {
		got = append(got, h.hunkPlace)
	}
	if want := []hunkPlace{calcTested, calcNoBuild, calcUntested, calcNoTestFile}; !slices.Equal(got, want) || skipped != 1 {
		t.Fatalf("hunks = %v, skipped = %d, want %v and the comment-only one at calc.go:4 skipped", got, skipped, want)
	}
	if want := strings.Replace(calcFix, "return min(max(x, lo), hi)", "return x", 1); string(hunks[2].putBack) != want {
		t.Errorf("the solution with Clamp's hunk put back:\n%s\nwant:\n%s", hunks[2].putBack, want)
	}
}

// TestFixHunksFiles checks which files of the overlay have hunks: non-test Go
// files, read without following a link in environment/repo, even one that
// points outside the suite. A file the fix adds is one hunk, unless it holds
// no code, and a changed //go: line is code.
func TestFixHunksFiles(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{
		"secret.go": "package secret\n\nconst S = 1\n",
		"pkg/x.go":  "package pkg\n\nconst X = 1\n",
	})
	repo := filepath.Join(dir, "environment", "repo")
	writeTree(t, repo, map[string]string{
		"a_test.go":      "package a\n",
		"notes.md":       "old\n",
		"real/linked.go": "package real\n\nconst V = 1\n",
		"directive.go":   "//go:build linux\n\npackage a\n",
	})
	for link, target := range map[string]string{
		"linked.go": "real/linked.go",
		"dir":       "real",
		"out.go":    filepath.Join(outside, "secret.go"),
		"outdir":    filepath.Join(outside, "pkg"),
	} {
		if err := os.Symlink(target, filepath.Join(repo, link)); err != nil {
			t.Fatal(err)
		}
	}
	writeTree(t, filepath.Join(dir, "solution", "overlay"), map[string]string{
		"a_test.go":     "package a\n\nconst T = 2\n",
		"notes.md":      "new\n",
		"linked.go":     "package real\n\nconst V = 2\n",
		"dir/linked.go": "package real\n\nconst V = 2\n",
		"out.go":        "package secret\n\nconst S = 2\n",
		"outdir/x.go":   "package pkg\n\nconst X = 2\n",
		"added.go":      "package a\n\n// W is new.\nconst W = 1\n",
		"comment.go":    "// Only a comment.\n",
		"directive.go":  "//go:build darwin\n\npackage a\n",
	})
	hunks, skipped, err := fixHunks(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []fixHunk{
		{hunkPlace: hunkPlace{File: "added.go", Start: 1, End: 4}, added: true},
		{hunkPlace: hunkPlace{File: "directive.go", Start: 1, End: 1}, putBack: []byte("//go:build linux\n\npackage a\n")},
	}
	if len(hunks) != len(want) || skipped != 1 {
		t.Fatalf("hunks = %+v, skipped = %d, want %+v and comment.go skipped", hunks, skipped, want)
	}
	for i, h := range hunks {
		if h.hunkPlace != want[i].hunkPlace || h.added != want[i].added || string(h.putBack) != string(want[i].putBack) {
			t.Errorf("hunk %d = %+v, want %+v", i, h, want[i])
		}
	}
	if hunks, skipped, err := fixHunks(t.TempDir()); err != nil || len(hunks) != 0 || skipped != 0 {
		t.Errorf("no solution/overlay: hunks = %v, skipped = %d, %v, want none", hunks, skipped, err)
	}
}

func TestDiffRangePlace(t *testing.T) {
	for _, c := range []struct {
		note, base, fix string
		want            []hunkPlace
	}{
		{"lines added", "a\nb\n", "a\nx\ny\nb\n", []hunkPlace{{"f.go", 2, 3}}},
		{"lines changed", "a\nb\nc\n", "x\nb\ny\n", []hunkPlace{{"f.go", 1, 1}, {"f.go", 3, 3}}},
		{"a line deleted", "a\nb\nc\n", "a\nc\n", []hunkPlace{{"f.go", 2, 1}}},
		{"the first line deleted", "a\nb\n", "b\n", []hunkPlace{{"f.go", 1, 0}}},
	} {
		ranges, err := diffRanges([]byte(c.base), []byte(c.fix))
		if err != nil {
			t.Fatalf("%s: %v", c.note, err)
		}
		var got []hunkPlace
		for _, r := range ranges {
			got = append(got, r.place("f.go"))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: places = %v, want %v", c.note, got, c.want)
		}
	}
	if got, want := (hunkPlace{"f.go", 2, 1}).String(), "f.go: lines deleted before line 2"; got != want {
		t.Errorf("a deletion reads %q, want %q", got, want)
	}
}

// Putting back every hunk, the last one first, gives the old file byte for byte.
func TestPutBackRestoresBase(t *testing.T) {
	for note, c := range map[string][2]string{
		"calc":                          {calcBase, calcFix},
		"lines added at the top":        {"b\nc\n", "a\nb\nc\n"},
		"lines deleted at the end":      {"a\nb\nc\n", "a\n"},
		"every line deleted":            {"a\nb\n", ""},
		"from an empty file":            {"", "a\n"},
		"old file without a last \\n":   {"a\nb", "a\nb\nc\n"},
		"new file without a last \\n":   {"a\nb\n", "a\nc"},
		"lines that end in \\r\\n":      {"a\r\nb\r\n", "a\r\nB\r\nc\r\n"},
		"a change next to a deletion":   {"a\nb\nc\nd\n", "a\nB\nd\n"},
		"several hunks, one per change": {"1\n2\n3\n4\n5\n6\n", "1\nx\n3\n4\ny\n6\nz\n"},
	} {
		base, fix := []byte(c[0]), []byte(c[1])
		ranges, err := diffRanges(base, fix)
		if err != nil || len(ranges) == 0 {
			t.Fatalf("%s: ranges = %v, %v", note, ranges, err)
		}
		lines := splitLines(fix)
		for i := len(ranges) - 1; i >= 0; i-- {
			out, err := ranges[i].putBack(splitLines(base), lines)
			if err != nil {
				t.Fatalf("%s: %v", note, err)
			}
			lines = splitLines(out)
		}
		if got := strings.Join(lines, ""); got != c[0] {
			t.Errorf("%s: every hunk put back gives %q, want %q", note, got, c[0])
		}
	}
}

func TestSameTokens(t *testing.T) {
	const code = "package p\n\n// F returns one.\nfunc F() string {\n\tx := 1\n\treturn g(x, \"a\", `b`)\n}\n"
	const directive = "package p\n\n//go:noinline\nfunc F() int { return 1 }\n"
	for _, c := range []struct {
		note, a, b string
		same       bool
	}{
		{"comment changed", code, strings.Replace(code, "returns one", "returns 1", 1), true},
		{"comment added", code, strings.Replace(code, "\tx := 1", "\t// one\n\tx := 1 /* still one */", 1), true},
		{"indentation and blank lines", code, strings.Replace(code, "\tx := 1\n", "\n        x :=   1\n\n", 1), true},
		{"statements on one line", code, strings.Replace(code, "x := 1\n\treturn", "x := 1; return", 1), true},
		{"body on the line of the brace", code, strings.Replace(code, "{\n\tx := 1\n\treturn g(x, \"a\", `b`)\n}", "{ x := 1; return g(x, \"a\", `b`) }", 1), true},
		{"arguments on their own lines", code, strings.Replace(code, "g(x, \"a\", `b`)", "g(\n\t\tx,\n\t\t\"a\",\n\t\t`b`,\n\t)", 1), true},
		{"no newline at the end", code, strings.TrimSuffix(code, "\n"), true},
		{"value changed", code, strings.Replace(code, "x := 1", "x := 2", 1), false},
		{"string changed", code, strings.Replace(code, "\"a\"", "\"A\"", 1), false},
		{"raw string changed", code, strings.Replace(code, "`b`", "`b `", 1), false},
		{"identifier changed", code, strings.Replace(code, "g(x", "h(x", 1), false},
		{"argument added", code, strings.Replace(code, "`b`)", "`b`, y)", 1), false},
		{"//go: line changed", directive, strings.Replace(directive, "noinline", "nosplit", 1), false},
		{"//go: line removed", directive, strings.Replace(directive, "//go:noinline\n", "", 1), false},
		{"a comment that mentions //go:", directive, strings.Replace(directive, "\nfunc", "\n// see //go:build\nfunc", 1), true},
	} {
		if got := sameTokens([]byte(c.a), []byte(c.b)); got != c.same {
			t.Errorf("%s: sameTokens = %v, want %v\n%s", c.note, got, c.same, c.b)
		}
	}
}

func TestGradedPackages(t *testing.T) {
	for _, c := range []struct {
		note, testSh string
		want         []string
	}{
		{"the root package", calcTestSh, []string{"././"}},
		{"two packages", strings.Replace(calcTestSh, "go test ././  -run", "go test ./a/ ./b/c/  -run", 1), []string{"./a/", "./b/c/"}},
		{"a test.sh that mine doesn't write", "#!/bin/bash\ngo test ./...\n", nil},
		{"a package go test wouldn't accept", strings.Replace(calcTestSh, "go test ././  -run", "go test ./$(id)/  -run", 1), nil},
	} {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{"tests/test.sh": c.testSh})
		if got := gradedPackages(dir); !slices.Equal(got, c.want) {
			t.Errorf("%s: graded packages = %q, want %q", c.note, got, c.want)
		}
	}
}

// TestReverifyHunkOutcomes re-verifies a task with --hunks (#45). Its fix has a
// comment-only hunk, one the graded test notices, one it doesn't, one without
// which the graded package doesn't compile, and one without which go build
// ./... fails. Only the one the test doesn't notice is flagged, after passing
// once per trial, and the task stays container-verified.
func TestReverifyHunkOutcomes(t *testing.T) {
	root := t.TempDir()
	dir := writeCalcTask(t, root, "task-a")
	var ran []hunkPlace
	calls := 0
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "image", nil },
		trial:    scriptedTrials([]scriptedTrialResult{absTrial(), absTrial(), absTrial()}, &calls),
		codeOnly: unexpectedCodeOnly(t),
		hunk: scriptedHunks(t, map[hunkPlace][]hunkReply{
			calcTested:     {noticed},
			calcNoBuild:    {breaksBuild},
			calcUntested:   {passes, passesAgain, passesAgain},
			calcNoTestFile: {noCompile},
		}, &ran),
	})
	if err := runReverify([]string{root}, 1, nil, 20); err != nil {
		t.Fatal(err)
	}
	if want := []hunkPlace{calcTested, calcNoBuild, calcUntested, calcUntested, calcUntested, calcNoTestFile}; !slices.Equal(ran, want) {
		t.Errorf("hunk runs = %v, want %v and none for the comment-only hunk", ran, want)
	}

	want := hunkCheck{Checked: 2, NotTestable: 2, Skipped: 1}
	m, err := loadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !m.ContainerVerified || m.HunkCheck == nil || *m.HunkCheck != want || !slices.Equal(m.UntestedHunks, []hunkPlace{calcUntested}) {
		t.Errorf("meta.json: container_verified = %v, hunk_check = %+v, untested_hunks = %v; want true, %+v, [%v]", m.ContainerVerified, m.HunkCheck, m.UntestedHunks, want, calcUntested)
	}
	r := readRVResults(t, root)[0]
	if r.Verdict != "container-verified" || r.HunkCheck == nil || *r.HunkCheck != want || !slices.Equal(r.UntestedHunks, []hunkPlace{calcUntested}) {
		t.Errorf("reverify.json = %+v, hunk_check %+v; want container-verified, %+v and [%v]", r, r.HunkCheck, want, calcUntested)
	}
	if !strings.Contains(r.Note, "hunks the tests didn't notice: calc.go:16") {
		t.Errorf("note = %q, want the hunk the tests didn't notice", r.Note)
	}
	if report := mustRead(t, filepath.Join(root, "reverify-report.md")); !strings.Contains(report, "| container-verified | task-a | 3 | 1 of 2 checked, 2 not testable alone, 1 skipped |") {
		t.Errorf("report doesn't count the hunks:\n%s", report)
	}
}

// TestReverifyHunkFlakyAndErrors checks that a hunk the tests pass only
// sometimes counts as noticed, that a container error or a hit limit leaves a
// hunk not checked without changing the verdict, and that the build step is
// skipped, and said to be, when the whole solution fails go build ./....
func TestReverifyHunkFlakyAndErrors(t *testing.T) {
	dir := writeCalcTask(t, t.TempDir(), "task-a")
	var ran []hunkPlace
	calls := 0
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "image", nil },
		trial:    scriptedTrials([]scriptedTrialResult{absTrial(), absTrial(), absTrial()}, &calls),
		codeOnly: unexpectedCodeOnly(t),
		hunk: scriptedHunks(t, map[hunkPlace][]hunkReply{
			calcTested:     {{err: errors.New("docker run: exit 125")}},
			calcNoBuild:    {passes, failsAgain},
			calcUntested:   {passes, {err: errors.New("the container hit its limit (memory)")}},
			calcNoTestFile: {{run: hunkRun{passed: true}}, passesAgain, passesAgain},
		}, &ran),
	})
	r := reverifyOne(dir, 20)
	want := hunkCheck{Checked: 2, Skipped: 1, NotChecked: 2, BuildUnchecked: true}
	if r.Verdict != "container-verified" || r.HunkCheck == nil || *r.HunkCheck != want {
		t.Fatalf("verdict = %q, hunk_check = %+v, want container-verified and %+v (note: %s)", r.Verdict, r.HunkCheck, want, r.Note)
	}
	if !slices.Equal(r.UntestedHunks, []hunkPlace{calcNoTestFile}) {
		t.Errorf("untested hunks = %v, want only %v: the one that passed only sometimes is noticed", r.UntestedHunks, calcNoTestFile)
	}
	if !strings.Contains(r.Note, "go build ./... wasn't checked") {
		t.Errorf("note = %q, want it to say the build wasn't checked", r.Note)
	}
}

// TestReverifyWithoutHunksKeepsResults checks that a run without --hunks puts
// back no hunks and keeps what an earlier run recorded.
func TestReverifyWithoutHunksKeepsResults(t *testing.T) {
	root := t.TempDir()
	dir := writeCalcTask(t, root, "task-a")
	m, err := loadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	earlier := hunkCheck{Checked: 2, NotTestable: 2, Skipped: 1}
	m.UntestedHunks, m.HunkCheck = []hunkPlace{calcUntested}, &earlier
	if err := saveMeta(dir, m); err != nil {
		t.Fatal(err)
	}
	calls := 0
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "image", nil },
		trial:    scriptedTrials([]scriptedTrialResult{absTrial(), absTrial(), absTrial()}, &calls),
		codeOnly: unexpectedCodeOnly(t),
		hunk: func(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
			t.Errorf("hunk run for %s without --hunks", h.hunkPlace)
			return hunkRun{}, errors.New("unexpected hunk run")
		},
	})
	if err := runReverify([]string{root}, 1, nil, 0); err != nil {
		t.Fatal(err)
	}
	m, err = loadMeta(dir)
	if err != nil || m.HunkCheck == nil || *m.HunkCheck != earlier || !slices.Equal(m.UntestedHunks, []hunkPlace{calcUntested}) {
		t.Errorf("meta.json after a run without --hunks: hunk_check = %+v, untested_hunks = %v, %v; want the earlier results", m.HunkCheck, m.UntestedHunks, err)
	}
	if r := readRVResults(t, root)[0]; r.HunkCheck != nil {
		t.Errorf("reverify.json has a hunk check without --hunks: %+v", r.HunkCheck)
	}
}

// TestReverifyClearsOldUntestedHunks checks that with --hunks, a task that is no
// longer container-verified loses the results of an earlier check.
func TestReverifyClearsOldUntestedHunks(t *testing.T) {
	root := t.TempDir()
	dir := writeCalcTask(t, root, "task-a")
	m, err := loadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.UntestedHunks, m.HunkCheck = []hunkPlace{calcUntested}, &hunkCheck{Checked: 2}
	if err := saveMeta(dir, m); err != nil {
		t.Fatal(err)
	}
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{base: "0", fix: "0", baseLog: "--- FAIL: TestAbs (0.00s)\n"},
			absTrial(),
			absTrial(),
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
		hunk: func(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
			t.Errorf("hunk run for %s on a flaky task", h.hunkPlace)
			return hunkRun{}, errors.New("unexpected hunk run")
		},
	})
	if err := runReverify([]string{root}, 1, nil, 20); err != nil {
		t.Fatal(err)
	}
	if m, err := loadMeta(dir); err != nil || m.ContainerVerified || m.HunkCheck != nil || m.UntestedHunks != nil {
		t.Errorf("meta.json after a flaky run: container_verified = %v, hunk_check = %+v, untested_hunks = %v, %v; want false and no results", m.ContainerVerified, m.HunkCheck, m.UntestedHunks, err)
	}
}

// TestReverifyHunkCap checks that --hunks caps the hunks of a fix, spread from
// its first hunk to its last.
func TestReverifyHunkCap(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestAbs"}})
	var base, fix strings.Builder
	base.WriteString("package many\n")
	fix.WriteString("package many\n")
	for i := range 25 {
		fmt.Fprintf(&base, "\nconst C%d = %d\n", i, i)
		fmt.Fprintf(&fix, "\nconst C%d = %d\n", i, i+100)
	}
	writeTree(t, dir, map[string]string{"environment/repo/many.go": base.String(), "solution/overlay/many.go": fix.String()})
	var ran []int
	calls := 0
	installRVStub(t, rvStub{
		build:    func(tag, dir string) (string, error) { return "image", nil },
		trial:    scriptedTrials([]scriptedTrialResult{absTrial(), absTrial(), absTrial()}, &calls),
		codeOnly: unexpectedCodeOnly(t),
		hunk: func(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
			ran = append(ran, h.Start)
			return noticed.run, nil
		},
	})
	if err := runReverify([]string{root}, 1, nil, 20); err != nil {
		t.Fatal(err)
	}
	if r := readRVResults(t, root)[0]; r.HunkCheck == nil || *r.HunkCheck != (hunkCheck{Checked: 20, CapHit: true}) {
		t.Errorf("hunk_check = %+v, want 20 checked and the cap hit", r.HunkCheck)
	}
	// The hunks are the constants, at lines 3, 5, ..., 51.
	if len(ran) != 20 || ran[0] != 3 || ran[len(ran)-1] != 51 || !slices.IsSorted(ran) {
		t.Errorf("hunk runs at lines %v, want 20 from 3 to 51", ran)
	}
	if report := mustRead(t, filepath.Join(root, "reverify-report.md")); !strings.Contains(report, "| 0 of 20 checked, cap hit |") {
		t.Errorf("report doesn't say the cap was hit:\n%s", report)
	}
}

// extraFix is a file the fix adds. Only otherFix calls it, and the graded test
// doesn't test either.
const extraFix = `package calc

// Double returns 2x.
func Double(x int) int { return 2 * x }
`

const otherBase = `// Package other is synthetic test data for the prospect test suite.
package other

import "example.com/calc"

// Twice returns 2|x|.
func Twice(x int) int { return calc.Abs(x) + calc.Abs(x) }
`

const otherFix = `// Package other is synthetic test data for the prospect test suite.
package other

import "example.com/calc"

// Twice returns 2|x|.
func Twice(x int) int { return calc.Double(calc.Abs(x)) }
`

// TestReverifyHunkRuns puts back each hunk of calcFix, the file the fix adds,
// and a change to a package the graded test doesn't build, in real containers.
// It needs Docker.
func TestReverifyHunkRuns(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	dir := writeCalcTask(t, t.TempDir(), "hunk-runs")
	writeTree(t, dir, map[string]string{
		"environment/repo/other/other.go": otherBase,
		"solution/overlay/other/other.go": otherFix,
		"solution/overlay/extra.go":       extraFix,
	})
	image, err := rvBuildImage(sanitizeTag(filepath.Base(dir)), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rvRemoveImage(image) })

	check, untested, err := checkHunks(image, dir, 20, 3)
	if err != nil {
		t.Fatal(err)
	}
	// Without the check in Abs the test fails. Without neg the graded package
	// doesn't compile, without Limit the test doesn't, and without Double the
	// other package doesn't. The test doesn't notice Clamp or the other package.
	want := hunkCheck{Checked: 3, NotTestable: 3, Skipped: 1}
	wantUntested := []hunkPlace{calcUntested, {File: "other/other.go", Start: 7, End: 7}}
	if check != want || !slices.Equal(untested, wantUntested) {
		t.Errorf("hunk check = %+v, untested = %v; want %+v and %v", check, untested, want, wantUntested)
	}
}
