package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// git runs a git command in dir and returns stdout (trimmed).
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

type commit struct {
	sha, subject string
}

// testTouchingCommits lists commits (newest first) that touched *_test.go.
func testTouchingCommits(repo, since string, limit int) ([]commit, error) {
	args := []string{"log", "--no-merges", "--format=%H%x1f%s"}
	if since != "" {
		args = append(args, "--since="+since)
	}
	args = append(args, "--", "*_test.go")
	out, err := git(repo, args...)
	if err != nil {
		return nil, err
	}
	var cs []commit
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 2)
		if len(parts) != 2 {
			continue
		}
		cs = append(cs, commit{sha: parts[0], subject: parts[1]})
		if limit > 0 && len(cs) >= limit {
			break
		}
	}
	return cs, nil
}

// copyCommits fetches the given commits and their parents into a temporary bare
// repository. Git runs commands named in a repository's own config (textconv,
// gpg.program, a partial clone's uploadpack) even for show and log. A fetch
// doesn't copy that config, and by ID it also finds commits that are no longer
// on a branch.
func copyCommits(repo string, shas []string) (string, func(), error) {
	src, err := filepath.Abs(repo)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "prospect-commits-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	format := "sha256"
	if slices.ContainsFunc(shas, func(sha string) bool { return len(sha) != 64 }) {
		format = "sha1"
	}
	fetch := func(ids ...string) error {
		_, err := git(dir, append([]string{"-c", "protocol.version=2", "fetch", "-q", "--depth=2", "--no-tags", "--", src}, ids...)...)
		return err
	}
	_, err = git(dir, "init", "-q", "--bare", "--object-format="+format)
	if err == nil && len(shas) > 0 {
		if err = fetch(shas...); err != nil {
			// One missing commit fails the whole fetch, so get the others one
			// at a time. Reading a missing one later reports it.
			for _, sha := range shas {
				if fetch(sha) == nil {
					err = nil
				}
			}
		}
	}
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return dir, cleanup, nil
}

// existsAt reports whether path exists in the tree at sha (false for a file
// the commit deleted).
func existsAt(repo, sha, path string) bool {
	_, err := git(repo, "cat-file", "-e", sha+":"+path)
	return err == nil
}

// changedFiles returns all files changed by a commit.
func changedFiles(repo, sha string) ([]string, error) {
	out, err := git(repo, "show", "--name-only", "--format=", sha)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\n") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

func commitBody(repo, sha string) string {
	out, _ := git(repo, "log", "-1", "--format=%b", sha)
	return strings.TrimSpace(out)
}

func parentOf(repo, sha string) (string, error) {
	return git(repo, "rev-parse", sha+"^")
}

// worktreeAt creates a detached worktree at sha. Returns dir and cleanup.
func worktreeAt(repo, sha string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "prospect-wt-")
	if err != nil {
		return "", nil, err
	}
	if _, err := git(repo, "worktree", "add", "--detach", "-q", dir, sha); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	cleanup := func() {
		git(repo, "worktree", "remove", "--force", dir)
		os.RemoveAll(dir)
	}
	return dir, cleanup, nil
}

// checkoutFiles materializes files from fromSha into dir (overlay).
func checkoutFiles(dir, fromSha string, files []string) error {
	args := append([]string{"checkout", "-q", fromSha, "--"}, files...)
	_, err := git(dir, args...)
	return err
}

// testFuncName reports the name of a top-level `func TestXxx(…)` or
// `func FuzzXxx(…)` declaration added by a diff line. The name must start with
// the prefix: `Test` inside an identifier such as newTestServer makes a helper,
// not a test. Benchmarks are left out on purpose, because `go test -run` never
// executes them, so grading one would report a test that never ran.
func testFuncName(line string) (string, bool) {
	if !strings.HasPrefix(line, "+func ") {
		return "", false
	}
	rest := strings.TrimPrefix(line, "+func ")
	name, ok := goIdent(rest)
	if !ok {
		return "", false
	}
	if len(rest) <= len(name) {
		return "", false
	}
	switch rest[len(name)] {
	case '(', '[':
	default:
		return "", false
	}
	if isTestName(name) {
		return name, true
	}
	return "", false
}

// goIdent reads the Go identifier at the start of s. A method declaration starts with "(",
// so it yields no identifier and is not a test.
func goIdent(s string) (string, bool) {
	end := 0
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		if r != '_' && !unicode.IsLetter(r) && !(end > 0 && unicode.IsDigit(r)) {
			break
		}
		end += size
	}
	if end == 0 {
		return "", false
	}
	return s[:end], true
}

// addedTestFuncs extracts Test/Fuzz function names added by a commit's test diff.
func addedTestFuncs(repo, sha string, testFiles []string) []string {
	seen := map[string]bool{}
	var names []string
	for _, f := range testFiles {
		out, err := git(repo, "show", sha, "--", f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			name, ok := testFuncName(line)
			if !ok || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}
