package main

import (
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The left-out-hunk check (#45), which reverify runs with --hunks N. A task's
// graded tests can pass even when part of the reference fix is missing, so an
// agent that makes only part of the change still scores. For a
// container-verified task, reverify puts back one hunk of the fix at a time,
// each in a fresh container, and runs the graded tests:
//   - a hunk is a block of lines the fix changes in a non-test .go file of
//     solution/overlay, as git diff -U0 reports it against environment/repo.
//     A file the fix adds is one hunk, and putting it back removes the file
//   - a hunk that only changes comments or spacing, so that go/scanner reads
//     the same tokens with and without it, is skipped. A //go: line counts as
//     code
//   - if test.sh fails or times out, the tests noticed the hunk, unless the
//     graded packages don't compile with it put back (go test -c): then it
//     can't be tested alone
//   - if test.sh passes, go build ./... must pass too, and test.sh must pass
//     as many times as the task has trials. Only then is the hunk flagged. It
//     means the tests didn't notice it, which a clean-up that changes no
//     behaviour can explain too. When the whole solution fails go build ./...,
//     that step is skipped and the task's results say so
//   - a hunk is not checked when a container errors or hits a limit, when the
//     file isn't the solution's before the hunk goes back or isn't the
//     put-back one after test.sh, or when test.sh fails and its graded
//     packages can't be read from it. Nothing in the check changes the task's
//     verdict
//   - at most N hunks of a fix run, spread from the first to the last

// hunkPlace is where a hunk is: lines Start to End of File in the solution. A
// hunk that only deletes lines has End = Start-1, where Start is the line after
// the deleted ones.
type hunkPlace struct {
	File  string `json:"file"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

func (p hunkPlace) String() string {
	switch {
	case p.End < p.Start:
		return fmt.Sprintf("%s: lines deleted before line %d", p.File, p.Start)
	case p.Start == p.End:
		return fmt.Sprintf("%s:%d", p.File, p.Start)
	}
	return fmt.Sprintf("%s:%d-%d", p.File, p.Start, p.End)
}

// hunkCheck counts what the left-out-hunk check did with a task's hunks, as
// meta.json and reverify.json record it. The flagged hunks are listed apart, as
// untested_hunks. A task without a hunkCheck was never checked.
type hunkCheck struct {
	// Checked hunks were judged: the tests noticed them, or they are flagged.
	Checked int `json:"checked"`
	// NotTestable hunks break go build ./... or the graded tests' build.
	NotTestable int `json:"not_testable_alone"`
	// Skipped hunks only change comments or spacing.
	Skipped int `json:"skipped"`
	// NotChecked hunks met a container error or a limit, weren't in place
	// while test.sh ran, or failed a test.sh whose graded packages are unknown.
	NotChecked int `json:"not_checked"`
	// CapHit is true when the fix has more hunks than --hunks allows.
	CapHit bool `json:"hunk_cap_hit"`
	// BuildUnchecked is true when the whole solution fails go build ./..., so
	// a flagged hunk may still break another package.
	BuildUnchecked bool `json:"build_unchecked,omitempty"`
}

// hunkResult is what checkHunks found for a task.
type hunkResult struct {
	check    hunkCheck
	untested []hunkPlace // the flagged hunks
	// notRegular are files of the fix whose path in environment/repo is a link
	// or not a regular file, so their hunks weren't looked for.
	notRegular []string
}

// fixHunk is one hunk of the fix. The solution's file with the hunk put back is
// built only when the hunk runs, so a fix with many hunks keeps one copy of
// each file, not one for every hunk.
type fixHunk struct {
	hunkPlace
	added bool       // the fix adds the file, so putting the hunk back removes it
	file  *fileLines // the lines of the file before and after the fix; nil when added
	r     diffRange
}

// fileLines are the lines of one file before and after the fix, shared by the
// file's hunks.
type fileLines struct{ before, after []string }

// putBack returns the solution's file with the hunk's old lines.
func (h fixHunk) putBack() ([]byte, error) {
	return h.r.putBack(h.file.before, h.file.after)
}

// hunkRun is what one run with a hunk put back saw. Only the first run of a
// hunk builds and compiles; later runs repeat test.sh.
type hunkRun struct {
	placed    bool // the file was the solution's before the hunk went back, and still the put-back one after test.sh
	passed    bool // test.sh passed
	fullBuild bool // the whole solution passes go build ./...
	builds    bool // go build ./... passes with the hunk put back; checked when test.sh passed
	compiles  bool // the graded packages compile with the hunk put back; checked when test.sh failed
}

// The Docker-backed hunk run sits behind a function value, like the other
// reverify steps.
var rvHunkFn = rvHunkRun

// checkHunks puts back up to limit hunks of the fix in dir, one at a time, and
// returns the counts, the hunks the graded tests didn't notice, and the files
// it couldn't look in. trials is the task's trial count. An error means the
// hunks couldn't be read.
func checkHunks(image, dir string, limit, trials int) (hunkResult, error) {
	scan, err := fixHunks(dir)
	if err != nil {
		return hunkResult{}, err
	}
	pkgs := gradedPackages(dir)
	tried := spreadHunks(scan.hunks, limit)
	res := hunkResult{
		check:      hunkCheck{Skipped: scan.skipped, CapHit: len(tried) < len(scan.hunks)},
		notRegular: scan.notRegular,
	}
	for _, h := range tried {
		if judgeHunk(image, dir, h, pkgs, trials, &res.check) {
			res.untested = append(res.untested, h.hunkPlace)
		}
	}
	return res, nil
}

// judgeHunk runs the graded tests with h put back, counts the hunk in check,
// and reports whether it is flagged.
func judgeHunk(image, dir string, h fixHunk, pkgs []string, trials int, check *hunkCheck) bool {
	run, err := rvHunkFn(image, dir, h, pkgs, true)
	if err != nil {
		check.NotChecked++
		return false
	}
	if !run.fullBuild {
		check.BuildUnchecked = true
	}
	switch {
	case !run.placed:
		// test.sh didn't run with the hunk put back.
		check.NotChecked++
		return false
	case !run.passed && len(pkgs) == 0:
		// Nothing to compile, so a hunk that breaks the build can't be told
		// from one the tests notice.
		check.NotChecked++
		return false
	case !run.passed && !run.compiles:
		check.NotTestable++
		return false
	case !run.passed:
		check.Checked++
		return false
	case run.fullBuild && !run.builds:
		check.NotTestable++
		return false
	}
	for range trials - 1 {
		again, err := rvHunkFn(image, dir, h, pkgs, false)
		if err != nil || !again.placed {
			check.NotChecked++
			return false
		}
		if !again.passed {
			check.Checked++
			return false
		}
	}
	check.Checked++
	return true
}

// hunkNote is what a task's note says about the check. The report cuts notes
// short, so the list of flagged hunks first says where all of it is.
func hunkNote(res hunkResult) string {
	var b strings.Builder
	if len(res.untested) > 0 {
		places := make([]string, len(res.untested))
		for i, p := range res.untested {
			places[i] = p.String()
		}
		fmt.Fprintf(&b, "hunks the tests didn't notice (full list in reverify.json): %s; ", strings.Join(places, ", "))
	}
	if res.check.BuildUnchecked {
		b.WriteString("go build ./... wasn't checked for the hunks, as the whole solution fails it; ")
	}
	if len(res.notRegular) > 0 {
		fmt.Fprintf(&b, "hunks not looked for, as environment/repo has a link or no regular file there: %s; ", strings.Join(res.notRegular, ", "))
	}
	return b.String()
}

// spreadHunks returns at most limit of hunks, spread evenly from the first to
// the last, so that a long fix isn't judged on its first files alone.
func spreadHunks(hunks []fixHunk, limit int) []fixHunk {
	if len(hunks) <= limit {
		return hunks
	}
	if limit < 2 {
		return hunks[:limit]
	}
	out := make([]fixHunk, limit)
	for i := range out {
		out[i] = hunks[i*(len(hunks)-1)/(limit-1)]
	}
	return out
}

// testPkgsRe matches the packages on the go test line of a tests/test.sh that
// mine writes: `if go test ./a/ ./b/  -run '^(...)$' ...`.
var testPkgsRe = regexp.MustCompile(`(?m)^if go test ((?:\./\S+/ )+) -run '\^\(`)

// gradedPackages returns the packages that dir's test.sh tests, as go test
// arguments, or nil when test.sh isn't one that mine writes. Then a failing run
// isn't checked, since the compile step has nothing to compile. The packages
// end up in a shell script, so one that go test wouldn't accept is never
// returned.
func gradedPackages(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, "tests", "test.sh"))
	if err != nil {
		return nil
	}
	m := testPkgsRe.FindStringSubmatch(string(raw))
	if m == nil {
		return nil
	}
	pkgs := strings.Fields(m[1])
	for _, p := range pkgs {
		inner, ok := strings.CutPrefix(p, "./")
		if !ok {
			return nil
		}
		if inner, ok = strings.CutSuffix(inner, "/"); !ok || !isPkgPath(inner) {
			return nil
		}
	}
	return pkgs
}

// errNotRegular marks a path of environment/repo that is a link or isn't a
// regular file, or that has a link on the way. checkSuite allows links there,
// and no stage follows them, so the fix's hunks in that file can't be found.
var errNotRegular = errors.New("not a regular file")

// fixScan is what fixHunks found in a task's fix.
type fixScan struct {
	hunks      []fixHunk
	skipped    int      // hunks that only change comments or spacing
	notRegular []string // files whose path in environment/repo is a link or not a regular file
}

// fixHunks returns the hunks of the fix in the non-test .go files of dir's
// solution overlay, in path and line order, how many hunks were skipped
// because they only change comments or spacing, and the files whose hunks
// couldn't be looked for.
func fixHunks(dir string) (fixScan, error) {
	overlay := filepath.Join(dir, "solution", "overlay")
	baseRepo := filepath.Join(dir, "environment", "repo")
	var scan fixScan
	err := filepath.WalkDir(overlay, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == overlay && errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipDir
			}
			return err
		}
		rel, err := filepath.Rel(overlay, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		fix, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		base, found, err := repoFile(baseRepo, rel)
		switch {
		case errors.Is(err, errNotRegular):
			scan.notRegular = append(scan.notRegular, rel)
		case err != nil:
			return err
		case !found && sameTokens(nil, fix):
			scan.skipped++
		case !found:
			scan.hunks = append(scan.hunks, fixHunk{hunkPlace: hunkPlace{File: rel, Start: 1, End: max(len(splitLines(fix)), 1)}, added: true})
		default:
			fh, n, err := fileHunks(rel, base, fix)
			if err != nil {
				return err
			}
			scan.hunks = append(scan.hunks, fh...)
			scan.skipped += n
		}
		return nil
	})
	return scan, err
}

// repoFile reads rel from the snapshot at repo without following a link. found
// is false when the snapshot has no file there, because the fix adds it.
func repoFile(repo, rel string) (data []byte, found bool, err error) {
	path := repo
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		last := i == len(parts)-1
		switch {
		case info.Mode()&fs.ModeSymlink != 0, last && !info.Mode().IsRegular():
			return nil, false, errNotRegular
		case !last && !info.IsDir():
			return nil, false, nil // a file where the fix has a directory
		}
	}
	data, err = os.ReadFile(path)
	return data, err == nil, err
}

// fileHunks returns the hunks between base and fix, two versions of the file
// rel, without the ones that only change comments or spacing, and how many of
// those there were.
func fileHunks(rel string, base, fix []byte) ([]fixHunk, int, error) {
	ranges, err := diffRanges(base, fix)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", rel, err)
	}
	lines := &fileLines{before: splitLines(base), after: splitLines(fix)}
	fixTokens := goTokens(fix)
	var hunks []fixHunk
	skipped := 0
	for _, r := range ranges {
		// The put-back file is only kept long enough to compare its tokens;
		// the hunk builds it again when it runs.
		putBack, err := r.putBack(lines.before, lines.after)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", rel, err)
		}
		if slices.Equal(goTokens(putBack), fixTokens) {
			skipped++
			continue
		}
		hunks = append(hunks, fixHunk{hunkPlace: r.place(rel), file: lines, r: r})
	}
	return hunks, skipped, nil
}

// diffRange is a hunk header of git diff -U0: lines oldStart to
// oldStart+oldCount-1 of the old file became lines newStart to
// newStart+newCount-1 of the new one. A range with no lines follows the line
// its start names.
type diffRange struct {
	oldStart, oldCount, newStart, newCount int
}

func (r diffRange) place(file string) hunkPlace {
	if r.newCount == 0 {
		return hunkPlace{File: file, Start: r.newStart + 1, End: r.newStart}
	}
	return hunkPlace{File: file, Start: r.newStart, End: r.newStart + r.newCount - 1}
}

// putBack returns the new file with this hunk's old lines in place of its new
// ones. before and after are the lines of the old and the new file.
func (r diffRange) putBack(before, after []string) ([]byte, error) {
	oldFrom, newFrom := r.oldStart-1, r.newStart-1
	if r.oldCount == 0 {
		oldFrom = r.oldStart
	}
	if r.newCount == 0 {
		newFrom = r.newStart
	}
	if oldFrom < 0 || newFrom < 0 || oldFrom+r.oldCount > len(before) || newFrom+r.newCount > len(after) {
		return nil, fmt.Errorf("hunk -%d,%d +%d,%d is outside the file", r.oldStart, r.oldCount, r.newStart, r.newCount)
	}
	var b strings.Builder
	for _, lines := range [][]string{after[:newFrom], before[oldFrom : oldFrom+r.oldCount], after[newFrom+r.newCount:]} {
		for _, line := range lines {
			b.WriteString(line)
		}
	}
	return []byte(b.String()), nil
}

// splitLines splits data after each newline, the way git counts lines: a last
// line without a newline still counts.
func splitLines(data []byte) []string {
	lines := strings.SplitAfter(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// hunkHeaderRe matches a hunk header of git diff -U0, which leaves out a count
// of 1.
var hunkHeaderRe = regexp.MustCompile(`(?m)^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// diffRanges runs git diff --no-index -U0 on copies of base and fix, so that
// git never reads a file of the suite itself, in the environment gitEnv
// gives it.
func diffRanges(base, fix []byte) ([]diffRange, error) {
	tmp, err := os.MkdirTemp("", "prospect-hunks-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, "old"), base, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "new"), fix, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command("git", "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "-U0", "--", "old", "new")
	cmd.Dir = tmp
	cmd.Env = gitEnv(tmp)
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		// git diff --no-index exits with 1 when the files differ.
	case errors.As(err, &exit):
		return nil, fmt.Errorf("git diff: %v: %s", err, firstLines(string(exit.Stderr), 3))
	case err != nil:
		return nil, fmt.Errorf("git diff: %w", err)
	}
	var ranges []diffRange
	for _, m := range hunkHeaderRe.FindAllStringSubmatch(string(out), -1) {
		ranges = append(ranges, diffRange{lineNumber(m[1]), hunkCount(m[2]), lineNumber(m[3]), hunkCount(m[4])})
	}
	return ranges, nil
}

// gitEnv is the environment for git diff in the directory home. Settings such
// as diff.algorithm, diff.interHunkContext or GIT_DIFF_OPTS would move the
// hunks, so none of the user's GIT_* variables or config files reach git, and
// GIT_DIR keeps it from reading the config of a repository that holds home.
func gitEnv(home string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_DIR=.", "HOME="+home, "XDG_CONFIG_HOME="+home)
}

func lineNumber(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func hunkCount(s string) int {
	if s == "" {
		return 1
	}
	return lineNumber(s)
}

// sameTokens reports whether a and b are the same Go code apart from comments
// and spacing: go/scanner reads the same tokens from both.
func sameTokens(a, b []byte) bool {
	return slices.Equal(goTokens(a), goTokens(b))
}

type goToken struct {
	tok token.Token
	lit string
}

// goTokens returns the tokens of src. Comments are left out, except //go:
// lines, which the go tool reads. A semicolon counts the same whether it is
// written or the scanner adds it at the end of a line. The semicolon or comma
// that the spec lets a program leave out before a closing bracket is left out,
// since gofmt adds or drops it when lines are joined or split: moving the body
// of `func f() { return 1 }`, or the arguments of a call, onto lines of their
// own only changes spacing.
func goTokens(src []byte) []goToken {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
	var out []goToken
	for {
		_, tok, lit := s.Scan()
		switch tok {
		case token.COMMENT:
			if !strings.HasPrefix(lit, "//go:") {
				continue
			}
		case token.RPAREN, token.RBRACK, token.RBRACE, token.EOF:
			if n := len(out); n > 0 && (out[n-1].tok == token.SEMICOLON || out[n-1].tok == token.COMMA) {
				out = out[:n-1]
			}
		case token.SEMICOLON:
			lit = ""
		}
		if tok == token.EOF {
			return out
		}
		out = append(out, goToken{tok, lit})
	}
}

// rvHunkRun runs the solution with one hunk put back, in a fresh container. A
// first run builds the whole solution, puts the hunk back, runs test.sh, and
// then runs go build ./... if test.sh passed, or go test -c on pkgs if it
// failed. A later run only repeats test.sh with the hunk put back. Every run
// checks that the file was the solution's before the hunk went back, and was
// still the put-back one, or still gone, after test.sh.
func rvHunkRun(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
	app := shellQuote("/app/" + h.File)
	putBack := "rm -f -- " + app
	after := fmt.Sprintf("if [ -e %s ] || [ -L %s ]; then POST=1; else POST=0; fi", app, app)
	stage := ""
	if !h.added {
		data, err := h.putBack()
		if err != nil {
			return hunkRun{}, err
		}
		stage, err = os.MkdirTemp("", "prospect-rv-hunk-")
		if err != nil {
			return hunkRun{}, err
		}
		defer os.RemoveAll(stage)
		dest := filepath.Join(stage, filepath.FromSlash(h.File))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return hunkRun{}, err
		}
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			return hunkRun{}, err
		}
		putBack = "cp -r /support/. /app/"
		after = fmt.Sprintf("cmp -s %s %s; POST=$?", shellQuote("/support/"+h.File), app)
	}
	var script strings.Builder
	script.WriteString("/solution/solve.sh >/dev/null 2>&1\ncd /app\n")
	if first {
		script.WriteString("go build ./... >/dev/null 2>&1; FB=$?\n")
	}
	fmt.Fprintf(&script, "cmp -s %s %s; PRE=$?\n", shellQuote("/solution/overlay/"+h.File), app)
	script.WriteString(putBack + "\n/tests/test.sh >/dev/null 2>&1\nHR=$(cat /logs/verifier/reward.txt 2>/dev/null)\n")
	script.WriteString(after + "\n")
	if first {
		quoted := make([]string, len(pkgs))
		for i, p := range pkgs {
			quoted[i] = shellQuote(p)
		}
		fmt.Fprintf(&script, `if [ "$HR" = 1 ]; then
  go build ./... >/dev/null 2>&1; HB=$?
else
  HC=0
  for p in %s; do go test -c -o /dev/null "$p" >/dev/null 2>&1 || HC=1; done
fi
`, strings.Join(quoted, " "))
	}
	script.WriteString(`echo "RVHUNK fullbuild=$FB reward=$HR build=$HB compile=$HC pre=$PRE post=$POST"` + "\n")
	text, err := rvContainer(image, dir, stage, script.String())
	if err != nil {
		return hunkRun{}, err
	}
	i := strings.LastIndex(text, "RVHUNK ")
	if i < 0 {
		return hunkRun{}, fmt.Errorf("no result from the hunk run")
	}
	got := map[string]string{}
	line, _, _ := strings.Cut(text[i+len("RVHUNK "):], "\n")
	for _, field := range strings.Fields(line) {
		k, v, _ := strings.Cut(field, "=")
		got[k] = v
	}
	if got["reward"] == "" {
		return hunkRun{}, fmt.Errorf("reward file missing")
	}
	return hunkRun{
		placed:    got["pre"] == "0" && got["post"] == "0",
		passed:    got["reward"] == "1",
		fullBuild: got["fullbuild"] == "0",
		builds:    got["build"] == "0",
		compiles:  got["compile"] == "0",
	}, nil
}
