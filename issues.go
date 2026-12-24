package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// reinstruct replaces commit-body instructions with the linked issue's
// symptom text where one exists (issues describe symptoms; commits describe
// cures), and tags instruction_class accordingly:
//   bug-report   — instruction from a linked issue
//   change-spec  — instruction remains the fix commit's own narration

// fixesRe matches a line starting with GitHub's closing syntax: a keyword, an
// optional colon, then the issue as #N, OWNER/REPO#N or its URL.
var fixesRe = regexp.MustCompile(`(?im)^\s*(?:close[sd]?|fix(?:es|ed)?|resolve[sd]?):?[ \t]+(?:https://github\.com/([^/\s]+/[^/\s]+)/issues/|([^/\s#]+/[^/\s#]+)?#)(\d+)\b`)

// linkedIssues returns the numbers that body's closing lines give for issues of
// repo, in order. A reference to another repository is left out.
func linkedIssues(body, repo string) []int {
	var nums []int
	for _, m := range fixesRe.FindAllStringSubmatch(body, -1) {
		if named := m[1] + m[2]; named == "" || strings.EqualFold(named, repo) {
			nums = append(nums, atoi(m[3]))
		}
	}
	return nums
}

var issueRepoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*/[A-Za-z0-9_.-]+$`)
var sourceRe = regexp.MustCompile(`(?m)^source = "([^"]+)"`)

func validateIssueRepo(repo string) error {
	if !issueRepoRe.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return fmt.Errorf("--issue-repo requires OWNER/REPO on github.com")
	}
	return nil
}

// isPRSource reports whether a task's source is pull request pr of repo on
// github.com. mine records the origin remote's own form, so the scheme, a port,
// a www prefix, a .git suffix and extra slashes are accepted. Lookups never use the source.
func isPRSource(source, repo string, pr int) bool {
	u, err := url.Parse(source)
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	got := strings.Replace(path.Clean(u.Path), ".git/pull/", "/pull/", 1)
	return host == "github.com" && strings.EqualFold(got, fmt.Sprintf("/%s/pull/%d", repo, pr))
}

// issueBodyLimit is the most bytes of issue text an instruction keeps: a pasted
// log shouldn't become the instruction.
const issueBodyLimit = 8000

type issueInfo struct{ title, body string }

func fetchIssue(slug string, num int) (issueInfo, error) {
	out, err := ghJSON("repos/" + slug + "/issues/" + fmt.Sprint(num))
	if err != nil {
		return issueInfo{}, err
	}
	var r struct {
		Title       string    `json:"title"`
		Body        string    `json:"body"`
		PullRequest *struct{} `json:"pull_request"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return issueInfo{}, err
	}
	// The issues endpoint returns pull requests too.
	if r.PullRequest != nil {
		return issueInfo{}, nil
	}
	return issueInfo{title: r.Title, body: r.Body}, nil
}

func ghJSON(path string) ([]byte, error) {
	cmd := exec.Command("gh", "api", "--hostname", "github.com", path)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// gh prints the HTTP status on stderr. A missing PR or issue has
		// no body to use. Other failures must not silently change the task.
		if strings.Contains(stderr.String(), "(HTTP 404)") {
			return []byte("{}"), nil
		}
		return nil, fmt.Errorf("gh api %s: %w: %s", path, err, firstLines(stderr.String(), 2))
	}
	return out, nil
}

// fetchPRBody returns a PR's body text.
func fetchPRBody(slug string, num int) (string, error) {
	out, err := ghJSON("repos/" + slug + "/pulls/" + fmt.Sprint(num))
	if err != nil {
		return "", err
	}
	var r struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", err
	}
	return r.Body, nil
}

// stripControl drops control characters other than newline and tab. Commit and
// issue text can carry terminal escape sequences, which would change what a
// reviewer sees when printing instruction.md.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// printable escapes every control character in s, newlines included, and every
// byte that isn't UTF-8, and leaves the rest as it is. Text that someone else
// wrote then stays on its line and can't drive the terminal it is printed to.
func printable(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if unicode.IsControl(r) || r == utf8.RuneError && n == 1 {
			q := strconv.Quote(s[:n])
			b.WriteString(q[1 : len(q)-1])
		} else {
			b.WriteString(s[:n])
		}
		s = s[n:]
	}
	return b.String()
}

func runIssues(root, repo string) error {
	if err := validateIssueRepo(repo); err != nil {
		return err
	}
	if err := checkSuite(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	classCounts := map[string]int{}
	// Check the whole suite before the first lookup or instruction rewrite.
	type task struct {
		dir    string
		meta   Meta
		lookup bool
	}
	var tasks []task
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() {
			continue
		}
		tomlRaw, err := os.ReadFile(filepath.Join(dir, "task.toml"))
		if err != nil {
			continue
		}
		meta, err := loadMeta(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err // schema-1 metadata: run prospect migrate first
		}
		src := sourceRe.FindSubmatch(tomlRaw)
		lookup := src != nil && meta.PR != 0
		if lookup && !isPRSource(string(src[1]), repo, meta.PR) {
			return fmt.Errorf("%s: source does not match --issue-repo %s and PR %d", dir, repo, meta.PR)
		}
		tasks = append(tasks, task{dir, meta, lookup})
	}

	// GitHub answers 404 for everything in a repository that gh can't see, and
	// each of those would count as a pull request without an issue.
	if slices.ContainsFunc(tasks, func(t task) bool { return t.lookup }) {
		raw, err := ghJSON("repos/" + repo)
		if err == nil && string(raw) == "{}" {
			err = fmt.Errorf("gh can't see %s: check --issue-repo and the account gh is logged in to", repo)
		}
		if err != nil {
			recordStage(root, "issues", "failed", err.Error(), nil)
			return err
		}
	}

	for _, t := range tasks {
		dir, meta := t.dir, t.meta
		cls := "change-spec"
		newInstr := ""
		// deleak only saw the commit text. If it hasn't run yet, it will check
		// the issue text itself.
		deleaked := slices.Contains(meta.StagesRun, "deleak")
		lookupFailed := func(err error) error {
			err = fmt.Errorf("%s: %w", printable(filepath.Base(dir)), err)
			recordStage(root, "issues", "failed", err.Error(), nil)
			return err
		}
		if t.lookup {
			body, err := fetchPRBody(repo, meta.PR)
			if err != nil {
				return lookupFailed(err)
			}
			for _, num := range linkedIssues(body, repo) {
				iss, err := fetchIssue(repo, num)
				if err != nil {
					return lookupFailed(err)
				}
				if len(strings.TrimSpace(iss.body)) > 40 {
					text := strings.TrimSpace(strings.ReplaceAll(iss.body, "\r\n", "\n"))
					if deleaked {
						text = stripDirectives(text)
					}
					newInstr = fmt.Sprintf("# %s\n\nRepository: `%s` (checked out at a fixed commit in `/app`)\n\n%s\n\nYour work will be validated by hidden verification tests. Do not add tests.\n",
						iss.title, repoDisplayName(root), cutBody(text, issueBodyLimit))
					cls = "bug-report"
					fmt.Printf("bug-report   | %s (issue #%d)\n", printable(filepath.Base(dir)), num)
					break
				}
			}
		}
		if newInstr == "" && meta.InstructionClass == "bug-report" {
			// A later 404 or edited PR does not restore the commit text.
			cls = "bug-report"
			fmt.Printf("bug-report   | %s (kept existing issue text)\n", printable(filepath.Base(dir)))
		} else if !t.lookup {
			fmt.Printf("change-spec | %s (no source/pr)\n", printable(filepath.Base(dir)))
		} else if cls == "change-spec" {
			fmt.Printf("change-spec | %s\n", printable(filepath.Base(dir)))
		}

		if newInstr != "" {
			newInstr = stripControl(newInstr)
			if err := os.WriteFile(filepath.Join(dir, "instruction.md"), []byte(newInstr), 0o644); err != nil {
				return err
			}
			if deleaked {
				nominateLeaks(&meta, newInstr)
			}
		}
		classCounts[cls]++
		meta.InstructionClass = cls
		meta.StagesRun = addStage(meta.StagesRun, "issues")
		if err := saveMeta(dir, meta); err != nil {
			return err
		}
	}
	recordStage(root, "issues", "ok", "", classCounts)
	return nil
}

// repoDisplayName recovers the repo display name from the suite manifest,
// falling back to the root dir name. (The old sibling-meta keyword scan
// never fired: meta.json has no keywords field.)
func repoDisplayName(root string) string {
	if m, err := loadManifest(root); err == nil && m != nil && m.RepoName != "" {
		return m.RepoName
	}
	return filepath.Base(root)
}
