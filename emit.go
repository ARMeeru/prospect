package main

import (
	"encoding/json"
	"fmt"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// emitTask writes a Harbor-format task directory for a verified candidate.
func emitTask(outRoot, repo, repoName, repoURL string, cand candidate, finalEnv map[string]string) (string, error) {
	dir := filepath.Join(outRoot, cand.id())
	// Start from an empty directory: files left by an earlier run, symlinks
	// included, must not decide where this run writes, and a task this run
	// rejects must not stay behind from an earlier one.
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := checkTaskInputs(cand, finalEnv); err != nil {
		return "", err
	}
	for _, d := range []string{"environment", "tests", "solution"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return "", err
		}
	}

	// instruction.md — what the agent sees. No mention of hidden tests or fix.
	body, cut := cutBody(cleanCommitBody(commitBody(repo, cand.FixSHA)))
	instr := instructionText("# "+cand.Subject, repoName, body, minedFooter)
	if err := os.WriteFile(filepath.Join(dir, "instruction.md"), []byte(stripControl(instr)), 0o644); err != nil {
		return "", err
	}

	// task.toml — contract validated against harbor's TaskConfig pydantic
	// model: schema_version is a string, task.name is org/name, authors are
	// tables, source is a root-level string (must precede any [section]).
	var toml strings.Builder
	toml.WriteString("schema_version = \"1\"\n")
	if repoURL != "" && cand.PRNumber > 0 {
		source := fmt.Sprintf("%s/pull/%d", strings.TrimSuffix(repoURL, ".git"), cand.PRNumber)
		fmt.Fprintf(&toml, "source = %s\n", tomlString(source))
	}
	toml.WriteString("\n[task]\n")
	fmt.Fprintf(&toml, "name = %s\n", tomlString("prospect/"+cand.id()))
	toml.WriteString("version = \"1.0.0\"\n")
	fmt.Fprintf(&toml, "description = %s\n", tomlString(oneLine(cand.Subject)))
	toml.WriteString("authors = [{ name = \"prospect\" }]\n")
	fmt.Fprintf(&toml, "keywords = [%s]\n", quotedList([]string{"mined", "go", repoName}))
	fmt.Fprintf(&toml, "\n[verifier]\ntimeout_sec = 900\n")
	toml.WriteString("\n[agent]\ntimeout_sec = 1800\n")
	if len(finalEnv) > 0 {
		toml.WriteString("\n[verifier.env]\n")
		for _, k := range sortedKeys(finalEnv) {
			fmt.Fprintf(&toml, "%s = %s\n", k, tomlString(finalEnv[k]))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "task.toml"), []byte(toml.String()), 0o644); err != nil {
		return "", err
	}

	// environment: Dockerfile + base-commit snapshot
	var df strings.Builder
	fmt.Fprintf(&df, "FROM %s\n", cand.BaseImage)
	df.WriteString(taskDockerfileSteps)
	for _, k := range sortedKeys(finalEnv) {
		df.WriteString(dockerEnvLine(k, finalEnv[k]))
	}
	if err := os.WriteFile(filepath.Join(dir, "environment", "Dockerfile"), []byte(df.String()), 0o644); err != nil {
		return "", err
	}
	if err := gitArchive(repo, cand.BaseSHA, filepath.Join(dir, "environment", "repo")); err != nil {
		return "", fmt.Errorf("snapshot base tree: %w", err)
	}

	// tests: hidden reference tests + runner
	testOverlay := filepath.Join(dir, "tests", "overlay")
	if cand.Kind == fixPair {
		for _, f := range cand.TestFiles {
			if err := writeFileFromCommit(repo, cand.FixSHA, f, filepath.Join(testOverlay, f)); err != nil {
				return "", err
			}
		}
		// Test data the fix commit added ships with the tests: if it went
		// into the solution, a correct fix from the agent would still fail.
		for _, f := range cand.FixtureFiles {
			if err := writeBlobFromCommit(repo, cand.FixSHA, f, filepath.Join(testOverlay, f)); err != nil {
				return "", err
			}
		}
	}
	testSh := fmt.Sprintf(`#!/bin/bash
set -u
mkdir -p /logs/verifier
cd /app
if [ -d /tests/overlay ]; then cp -r /tests/overlay/. /app/; fi
if go test %s -run '^(%s)$' -count=1 -timeout=480s >/tmp/verify.log 2>&1; then
  echo 1 > /logs/verifier/reward.txt
else
  echo 0 > /logs/verifier/reward.txt
  tail -50 /tmp/verify.log
fi
cat /logs/verifier/reward.txt
`, shellPkgPaths(cand.Pkgs), strings.Join(cand.TestNames, "|"))
	if err := os.WriteFile(filepath.Join(dir, "tests", "test.sh"), []byte(testSh), 0o755); err != nil {
		return "", err
	}

	// solution: full post-fix state of every file the fix commit changed
	solOverlay := filepath.Join(dir, "solution", "overlay")
	fixFiles, err := changedFiles(repo, cand.FixSHA)
	if err != nil {
		return "", err
	}
	withTests := map[string]bool{}
	if cand.Kind == fixPair {
		for _, f := range append(append([]string{}, cand.TestFiles...), cand.FixtureFiles...) {
			withTests[f] = true
		}
	}
	for _, f := range fixFiles {
		if !filepath.IsLocal(f) {
			return "", fmt.Errorf("fix commit path %q leaves the task directory", f)
		}
		if withTests[f] {
			continue // already in tests/overlay
		}
		if err := writeFileFromCommit(repo, cand.FixSHA, f, filepath.Join(solOverlay, f)); err != nil {
			continue // non-text or vanished file: skip
		}
	}
	solveSh := `#!/bin/bash
set -u
cp -r /solution/overlay/. /app/ 2>/dev/null || true
cd /app && go build ./... || true
`
	if err := os.WriteFile(filepath.Join(dir, "solution", "solve.sh"), []byte(solveSh), 0o755); err != nil {
		return "", err
	}

	// meta.json (miner bookkeeping, not part of Harbor format) plus the
	// generated [metadata] section, including the canonical join key.
	m := Meta{
		InstanceID:   cand.id(),
		Kind:         string(cand.Kind),
		Base:         cand.BaseSHA,
		Fix:          cand.FixSHA,
		Subject:      cand.Subject,
		PR:           cand.PRNumber,
		TestFiles:    cand.TestFiles,
		FixtureFiles: cand.FixtureFiles,
		TestNames:    cand.TestNames,
		BasePassing:  cand.BasePassing,
		VerifierLint: cand.VerifierLint,
		StagesRun:    []string{"mine"},

		InstructionCut: cut,
	}
	if err := saveMeta(dir, m); err != nil {
		return "", err
	}
	return dir, nil
}

// checkTaskInputs rejects values from the mined repository that emitTask
// would otherwise write into test.sh, the Dockerfile or task.toml unescaped,
// or use as paths under the task directory.
func checkTaskInputs(cand candidate, env map[string]string) error {
	for _, n := range cand.TestNames {
		if !isTestName(n) {
			return fmt.Errorf("test name %q is not a Go test or fuzz function name", n)
		}
	}
	for _, p := range cand.Pkgs {
		if !isPkgPath(p) {
			return fmt.Errorf("package path %q has characters go test does not accept", p)
		}
	}
	for _, f := range cand.TestFiles {
		if !filepath.IsLocal(f) {
			return fmt.Errorf("test file path %q leaves the task directory", f)
		}
	}
	for _, f := range cand.FixtureFiles {
		if !filepath.IsLocal(f) {
			return fmt.Errorf("fixture file path %q leaves the task directory", f)
		}
	}
	for _, k := range sortedKeys(env) {
		if err := checkEnv(k, env[k]); err != nil {
			return err
		}
	}
	return nil
}

// isTestName reports whether go test treats a function with this name as a
// test or fuzz target: Test or Fuzz on its own, or followed by a character
// that is not a lowercase letter (the rule cmd/go applies).
func isTestName(name string) bool {
	if !token.IsIdentifier(name) {
		return false
	}
	for _, prefix := range []string{"Test", "Fuzz"} {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if name == prefix {
			return true
		}
		r, _ := utf8.DecodeRuneInString(name[len(prefix):])
		return !unicode.IsLower(r)
	}
	return false
}

// pkgSegment is the character set go test accepts in a directory name of an
// import path; anything else fails to build with "malformed import path".
var pkgSegment = regexp.MustCompile(`^[A-Za-z0-9._~+-]+$`)

func isPkgPath(p string) bool {
	if p == "." {
		return true
	}
	if !filepath.IsLocal(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." || seg == "..." || !pkgSegment.MatchString(seg) {
			return false
		}
	}
	return true
}

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// checkEnv accepts an environment variable that can be written as a
// Dockerfile ENV line and a TOML string without changing its meaning.
func checkEnv(k, v string) error {
	if !envKey.MatchString(k) {
		return fmt.Errorf("env name %q is not a valid variable name", k)
	}
	if !utf8.ValidString(v) {
		return fmt.Errorf("env %s: value is not valid UTF-8", k)
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("env %s: value contains a control character", k)
		}
	}
	return nil
}

// taskDockerfileSteps follows the FROM line in every task's Dockerfile. If it
// changes, taskDockerfileRe must still accept the old text, or reverify refuses
// the suites that earlier releases built.
const taskDockerfileSteps = "RUN apk add --no-cache git bash build-base\nWORKDIR /app\nCOPY repo/ ./\nRUN go mod download || true\n"

// taskDockerfileRe matches the whole of a Dockerfile that mine writes: a golang
// alpine image, the steps above, and one line per --env value, escaped the way
// dockerEnvLine does it.
var taskDockerfileRe = regexp.MustCompile(`\AFROM golang:1\.[0-9]+-alpine(@sha256:[0-9a-f]{64})?\n` +
	regexp.QuoteMeta(taskDockerfileSteps) +
	`(ENV [A-Za-z_][A-Za-z0-9_]*="([^"\\$\x00-\x1f\x7f]|\\["\\$])*"\n)*\z`)

// maxTaskDockerfile is far more than a Dockerfile with --env values needs.
const maxTaskDockerfile = 4 << 20

// taskDockerfile returns the Dockerfile to build the task in dir from, and
// refuses one that mine didn't write. Docker builds it with the user's own
// images and registry logins, so another FROM or COPY --from could put a private
// image's files within reach of the task. The result names the base image in
// full, because podman matches a short name to any local image ending in /golang.
func taskDockerfile(dir string) (string, error) {
	path := filepath.Join(dir, "environment", "Dockerfile")
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxTaskDockerfile+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxTaskDockerfile || !taskDockerfileRe.Match(raw) {
		return "", fmt.Errorf("%s: not a Dockerfile that prospect writes, refusing to build it", path)
	}
	return "FROM docker.io/library/" + strings.TrimPrefix(string(raw), "FROM "), nil
}

// dockerEnvLine writes an ENV instruction whose value reaches the container
// unchanged: quoted, with the characters the Dockerfile parser treats
// specially inside double quotes escaped.
func dockerEnvLine(k, v string) string {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)
	return fmt.Sprintf("ENV %s=\"%s\"\n", k, esc.Replace(v))
}

// gitArchive extracts the repo tree at sha into dest (no .git).
func gitArchive(repo, sha, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "prospect-archive-*.tar")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	tmp.Close()
	if _, err := git(repo, "archive", "--format=tar", "-o", tmp.Name(), sha); err != nil {
		return err
	}
	return exec.Command("tar", "-x", "-f", tmp.Name(), "-C", dest).Run()
}

// writeFileFromCommit materializes <sha>:<path> to <dest>.
func writeFileFromCommit(repo, sha, path, dest string) error {
	out, err := git(repo, "show", sha+":"+path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, []byte(out+"\n"), 0o644)
}

// writeBlobFromCommit writes the exact bytes of path at sha to dest. Unlike
// writeFileFromCommit it doesn't trim or add a newline, so binary fixtures and
// expected-output files that tests compare byte for byte stay unchanged.
func writeBlobFromCommit(repo, sha, path, dest string) error {
	cmd := exec.Command("git", "cat-file", "blob", sha+":"+path)
	cmd.Dir = repo
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("git cat-file blob %s:%s: %w", sha, path, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, out, 0o644)
}

// instructionBodyLimit is the most bytes of a commit message or issue that an
// instruction keeps: a pasted log shouldn't become the instruction.
const instructionBodyLimit = 8000

// The last line of an instruction, as mine writes it and as deleak and issues
// leave it.
const (
	minedFooter = "Implement the change described above, following the repository's existing patterns. Your work will be validated by hidden verification tests."
	finalFooter = "Your work will be validated by hidden verification tests. Do not add tests."
)

// instructionText puts prospect's own lines around body. heading is the first
// line, "# " and the title.
func instructionText(heading, repoName, body, footer string) string {
	return fmt.Sprintf("%s\n\nRepository: `%s` (checked out at a fixed commit in `/app`)\n\n%s\n\n%s\n", heading, repoName, body, footer)
}

// splitInstruction undoes instructionText. Only the line right after the heading
// and the last line can be prospect's own, so a body line that starts the same
// way stays. ok is false when the text has no heading.
func splitInstruction(text string) (heading, body string, ok bool) {
	heading, body, ok = strings.Cut(text, "\n\n")
	if !ok {
		return "", "", false
	}
	body = strings.TrimSpace(body)
	if strings.HasPrefix(body, "Repository: `") {
		_, body, _ = strings.Cut(body, "\n")
		body = strings.TrimSpace(body)
	}
	last := strings.LastIndex(body, "\n") + 1
	if strings.HasPrefix(body[last:], "Implement the change described above") || strings.HasPrefix(body[last:], "Your work will be validated by hidden verification tests.") {
		body = strings.TrimSpace(body[:last])
	}
	return heading, body, true
}

// trailerRe matches git trailer lines. Squash merges keep each squashed
// commit's trailers, so they appear mid-body as well as at the end.
var trailerRe = regexp.MustCompile(`(?im)^[ \t]*(co-authored-by|signed-off-by|reviewed-by|acked-by|tested-by|reported-by|suggested-by|helped-by|cc|change-id):[ \t].*$`)

// separatorRe matches the dashed line GitHub puts before a squash merge's
// collected trailers.
var separatorRe = regexp.MustCompile(`(?m)^[ \t]*-{3,}[ \t]*$`)

// placeholderRe matches a line that is only a PR-template heading such as
// "<Description>" or "* <Backwards compatibility>", left in by an author who
// wrote under it instead of replacing it.
var placeholderRe = regexp.MustCompile(`(?m)^[ \t]*(?:[*-][ \t]+)?<[A-Za-z][A-Za-z /-]{0,40}>[ \t]*$`)

var htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)

var blankRunRe = regexp.MustCompile(`\n[ \t]*(?:\n[ \t]*)+\n`)

// cleanCommitBody turns a fix commit body into instruction text: trailers,
// squash separators and template placeholders are removed.
func cleanCommitBody(body string) string {
	s := strings.ReplaceAll(body, "\r\n", "\n")
	s = htmlCommentRe.ReplaceAllString(s, "")
	s = trailerRe.ReplaceAllString(s, "")
	s = separatorRe.ReplaceAllString(s, "")
	s = placeholderRe.ReplaceAllString(s, "")
	s = blankRunRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// cutBody shortens s to instructionBodyLimit and reports whether it had to.
func cutBody(s string) (string, bool) {
	return cutText(s, instructionBodyLimit), len(s) > instructionBodyLimit
}

// cutText cuts s, if longer than limit bytes, at the last sentence end, or
// failing that the last line break or space, that keeps at least half of it,
// never inside a character. It marks the cut with an ellipsis and closes a code
// block left open, so that text after s isn't read as code.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = strings.TrimSpace(s[:cutPoint(s, limit)])
	// The closing fence adds to the length, like the ellipsis.
	fence, endsOnFence := openFence(s)
	switch {
	case fence != "":
		// The ellipsis is indented like the fence, to stay in a list item.
		indent := fence[:len(fence)-len(strings.TrimLeft(fence, " "))]
		return s + "\n" + indent + "…\n" + fence
	case endsOnFence:
		// A closing fence with text after it no longer closes.
		return s + "\n…"
	}
	return s + " …"
}

// fenceRe matches a code fence line: what precedes the fence (indentation, maybe
// a list marker), the fence and the info string.
var fenceRe = regexp.MustCompile("^([ \t]*(?:(?:[-*+]|[0-9]+[.)])[ \t]+)?)(`{3,}|~{3,})(.*)$")

// openFence returns the line that would close the code block s ends inside, or
// "" if it ends outside one, and whether the last line of s is a fence.
func openFence(s string) (closer string, endsOnFence bool) {
	var indent int
	var open string
	for _, line := range strings.Split(s, "\n") {
		m := fenceRe.FindStringSubmatch(line)
		endsOnFence = false
		switch {
		case m == nil:
		case open == "":
			// A backtick in the info string makes it inline code instead.
			if m[2][0] != '`' || !strings.Contains(m[3], "`") {
				indent, open, endsOnFence = len(m[1]), m[2], true
			}
		case strings.HasPrefix(m[2], open) && strings.TrimSpace(m[3]) == "" && len(m[1]) <= indent+3:
			open, endsOnFence = "", true
		}
	}
	if open == "" {
		return "", endsOnFence
	}
	return strings.Repeat(" ", indent) + open, endsOnFence
}

// cutPoint returns where to cut s so the result is at most limit bytes.
func cutPoint(s string, limit int) int {
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	head := s[:limit]
	floor := limit / 2
	best := -1
	for _, end := range []string{". ", ".\n", "! ", "!\n", "? ", "?\n"} {
		if i := strings.LastIndex(head, end); i >= 0 && i+1 > best {
			best = i + 1
		}
	}
	if best >= floor {
		return best
	}
	if i := strings.LastIndexAny(head, "\n "); i >= floor {
		return i
	}
	return limit
}

func shellPkgPaths(pkgs []string) string {
	var b strings.Builder
	for _, p := range pkgs {
		fmt.Fprintf(&b, "./%s/ ", p)
	}
	return b.String()
}

// JSON's string encoder uses escapes TOML accepts. TOML also requires
// escaping DEL, which the JSON encoder leaves literal.
func tomlString(s string) string {
	raw, _ := json.Marshal(s)
	return strings.ReplaceAll(string(raw), "\x7f", `\u007f`)
}

func quotedList(xs []string) string {
	for i, x := range xs {
		xs[i] = tomlString(x)
	}
	return strings.Join(xs, ", ")
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\"", "'")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 200 {
		end := 200
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end]
	}
	return s
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
