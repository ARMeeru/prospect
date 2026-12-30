package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// reverify loads each emitted task's real artifact (build environment image,
// run tests/test.sh on base → expect 0, apply solution → expect 1) inside
// containers. This is the verifier-of-the-verifier: what Phase 1 verified was
// the recipe, not the artifact.
//
// Policy (per Phase-1 external review):
//   - risk-weighted trials: 5 for flake-prone (concurrency) tasks, 3 floor;
//     container-verified requires the base to fail and the fix to pass in
//     every trial, and trials_run equals that budget
//   - base passing on trial 1 ⇒ discard (poisonous: bug not reliably
//     observable); base passing on a later trial ⇒ flaky
//   - fix failing on every trial ⇒ discard; a mix of fix passes and failures
//     ⇒ flaky; flaky is not container-verified
//   - base must show a `--- FAIL` line for every fail-to-pass test
//     (test_names minus base_passing_tests) on every trial; a base-passing
//     test never counts as a witness, and no fail-to-pass tests means discard
//   - a panic stops the rest of a package's tests, so when the base log shows
//     one (a test timeout aside), each fail-to-pass test without a line runs
//     alone, on the base code and then with the solution, in a container of its
//     own. Its base `--- FAIL` line is the witness only if it also passes alone
//     with the solution. A solo witness means the test, run alone, fails before
//     the fix and passes after it. It doesn't show that the test would have
//     failed in the full run
//   - trials run the full budget unless a base pass, a missing witness, a
//     connection error before any fix pass, or an infra error stops early
//   - both-directions-fail with connection errors ⇒ bucket "needs-compose",
//     not discard: the instance is recoverable, its services are missing
//   - a task with support files also needs one code-only pass (solution
//     without the support files + tests): the files ship only with the
//     solution today, so a correct code fix can't pass a task whose graded
//     tests need them; discard pending #29
//   - with --hunks N, a container-verified task then gets the left-out-hunk
//     check (hunks.go, #45): up to N hunks of the fix are put back one at a
//     time and the graded tests run again. Hunks they don't notice are flagged
//     in meta.json; nothing in the check changes the verdict
//   - trial/solo/code-only errors and support-file staging errors ⇒ "infra-error":
//     the host failed to run the task, not the task failed verification;
//     meta.json stays untouched like build-failure

var flakeRe = regexp.MustCompile(`(?i)(concurrent|waitgroup|race|mutex|goroutine|refresh|replay|serial|retry|flaky|timeout)`)

var envErrRe = regexp.MustCompile(`(?i)(dial tcp|connection refused|no such host|connect: |i/o timeout)`)

// maxWitnessLine is the most kept of one witness line, which go test writes as
// "--- FAIL: TestX (0.01s)" and which ends up in meta.json and the report.
const maxWitnessLine = 1 << 10

var panicLineRe = regexp.MustCompile(`(?m)^panic: .*`)

// goroutineRe matches the header of the trace under a real panic, which a test
// that only prints a "panic: " line doesn't produce.
var goroutineRe = regexp.MustCompile(`(?m)^goroutine \d+ .*\[running`)

// runPatternRe matches the -run argument of an emitted tests/test.sh.
var runPatternRe = regexp.MustCompile(`-run '\^\([^'\n]*\)\$'`)

// The Docker-backed reverify steps sit behind function values so tests can
// script trial results without Docker (#46, #47 and #57 reuse this seam).
var (
	rvBuildImageFn  = rvBuildImage
	rvRemoveImageFn = rvRemoveImage
	rvTrialFn       = rvTrial
	rvCodeOnlyFn    = rvCodeOnlyRun
	rvSoloFn        = rvSoloRun
)

type rvResult struct {
	Dir         string `json:"dir"`
	BuildOK     bool   `json:"build_ok"`
	Trials      int    `json:"trials_run"`
	BasePassAny bool   `json:"base_pass_any"`
	FixFailAny  bool   `json:"fix_fail_any"`
	Verdict     string `json:"verdict"` // container-verified | flaky | needs-compose | discard | build-failure | infra-error
	Witness     string `json:"failure_witness,omitempty"`
	// SupportFiles are the non-source files the fix adds. They are present
	// in the base run, so their absence can't pass for the bug.
	SupportFiles []string `json:"support_files,omitempty"`
	Note         string   `json:"note,omitempty"`
	// The left-out-hunk check, when --hunks asked for it: the hunks the graded
	// tests didn't notice, and the counts. A task that wasn't checked has no
	// HunkCheck.
	UntestedHunks []hunkPlace `json:"untested_hunks,omitempty"`
	HunkCheck     *hunkCheck  `json:"hunk_check,omitempty"`
}

// runReverify re-verifies the tasks under roots. hunks is the most hunks of
// each container-verified task's fix to check (--hunks); 0 skips the check and
// keeps the results an earlier run recorded.
func runReverify(roots []string, jobs int, publicRoots map[string]bool, hunks int) error {
	// Docker volume mounts require absolute paths; resolve every root early
	// so a relative CLI argument cannot poison trials or report filtering.
	absRoots := make([]string, len(roots))
	absPublic := map[string]bool{}
	for i, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		absRoots[i] = abs
		if publicRoots[filepath.Clean(root)] {
			absPublic[abs] = true
		}
	}
	var dirs []string
	for _, root := range absRoots {
		if err := checkSuite(root); err != nil {
			return err
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				if _, err := os.Stat(filepath.Join(root, e.Name(), "task.toml")); err == nil {
					dir := filepath.Join(root, e.Name())
					// Refuse schema-1 metadata before spending container time;
					// task dirs without meta.json stay tolerated.
					if _, err := loadMeta(dir); err != nil && !os.IsNotExist(err) {
						return err
					}
					// A missing Dockerfile fails that task's build instead.
					if _, err := taskDockerfile(dir); err != nil && !os.IsNotExist(err) {
						return err
					}
					dirs = append(dirs, dir)
				}
			}
		}
	}
	fmt.Printf("re-verifying %d artifacts with %d workers\n", len(dirs), jobs)

	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := make([]rvResult, 0, len(dirs))
	for _, dir := range dirs {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			r := reverifyOne(dir, hunks)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
			// The directory name and much of the note come from the suite.
			fmt.Printf("[%s] %s %s\n", r.Verdict, printable(filepath.Base(dir)), printable(r.Note))
		}(dir)
	}
	wg.Wait()

	for _, root := range absRoots {
		writeRVReport(root, results, absPublic[root], hunks > 0)
	}
	counts := map[string]int{}
	for _, r := range results {
		counts[r.Verdict]++
	}
	fmt.Printf("\nDone: %v\n", counts)
	return reverifyOutcome(results)
}

// reverifyOutcome returns an error when every task failed the same
// infrastructure way, so a broken host (missing mounts, SELinux denial,
// broken image) cannot pass for a bad suite. One task judged normally
// means the run produced a real verdict.
func reverifyOutcome(results []rvResult) error {
	if len(results) == 0 {
		return nil
	}
	allInfra, allBuild := true, true
	for _, r := range results {
		allInfra = allInfra && r.Verdict == "infra-error"
		allBuild = allBuild && r.Verdict == "build-failure"
	}
	if allInfra {
		return fmt.Errorf("every task is infra-error (%d tasks)", len(results))
	}
	if allBuild {
		return fmt.Errorf("every task is build-failure (%d tasks)", len(results))
	}
	return nil
}

// reverifyOne re-verifies the task in dir, and with hunks > 0 runs the
// left-out-hunk check on up to that many hunks.
func reverifyOne(dir string, hunks int) rvResult {
	name := filepath.Base(dir)
	res := rvResult{Dir: dir}

	meta, _ := loadMeta(dir) // schema checked by runReverify; zero Meta when meta.json is absent
	trials := 3
	if flakeRe.MatchString(strings.ToLower(meta.Subject + " " + strings.Join(meta.TestNames, " "))) {
		trials = 5
		res.Note = "elevated-trials; "
	}

	image, err := rvBuildImageFn(sanitizeTag(name), dir)
	if err != nil {
		res.Verdict = "build-failure"
		res.Note += err.Error()
		return res
	}
	defer rvRemoveImageFn(image)
	res.BuildOK = true

	supportDir, support, cleanup, err := stageSupportFiles(dir)
	if err != nil {
		res.Verdict = "infra-error"
		res.Note += "support files: " + err.Error()
		return res
	}
	defer cleanup()
	res.SupportFiles = support

	required := meta.failToPass()
	fixPassAny := false
	var soloNames []string // tests that got a witness from a solo run
	for t := 1; t <= trials; t++ {
		baseReward, fixReward, baseLog, fixLog, err := rvTrialFn(image, dir, supportDir)
		if err != nil {
			res.Verdict = "infra-error"
			res.Note += fmt.Sprintf("trial %d: %v; ", t, err)
			return res
		}
		res.Trials = t
		basePass := baseReward == "1"
		fixPass := fixReward == "1"
		if basePass {
			res.BasePassAny = true
			if t == 1 {
				res.Verdict = "discard"
				if len(support) > 0 {
					res.Note += fmt.Sprintf("base passed with the fix's support files present (%s): the failure came from the missing files, not the bug", strings.Join(support, ", "))
				} else {
					res.Note += "base passed (bug not reliably observable)"
				}
				return res
			}
			res.Verdict = "flaky"
			res.Note += fmt.Sprintf("base passed on trial %d; ", t)
			return res
		}
		witness, missing := failureWitness(baseLog, required)
		var soloConnErr string
		var failBoth []string
		if len(missing) > 0 && panicked(baseLog) {
			lines, connErr, both, err := soloWitnesses(image, dir, supportDir, missing)
			if err != nil {
				res.Verdict = "infra-error"
				res.Note += fmt.Sprintf("trial %d: solo run: %v; ", t, err)
				return res
			}
			soloConnErr, failBoth = connErr, both
			// A test that stays missing returns below, before the note is used.
			for _, n := range missing {
				if !slices.Contains(soloNames, n) {
					soloNames = append(soloNames, n)
				}
			}
			witness, missing = failureWitness(witness+"\n"+lines, required)
		}
		if len(required) == 0 || len(missing) > 0 {
			// reward 0 without an assertion-level failure for every fail-to-pass
			// test: build error, module fetch, panic, or an exit without --- FAIL.
			reason := "no fail-to-pass tests"
			if len(required) > 0 {
				reason = "missing witness for " + strings.Join(missing, ", ")
			}
			if soloConnErr != "" || envErrRe.MatchString(baseLog) {
				res.Verdict = "needs-compose"
				res.Note += fmt.Sprintf("base fails with service-connection error (no assertion witness: %s)", reason)
			} else {
				res.Verdict = "discard"
				res.Note += fmt.Sprintf("base fails without failure witness (%s)", reason)
			}
			if len(failBoth) > 0 {
				res.Note += "; fails alone with the fix too: " + strings.Join(failBoth, ", ")
			}
			return res
		}
		if res.Witness == "" {
			res.Witness = witness
		}
		if !fixPass {
			// retry within the trial budget to separate flake from hard fail;
			// a connection-error signature before any fix pass means services
			// are missing, while after a pass it is just a flaky trial.
			res.FixFailAny = true
			if !fixPassAny && envErrRe.MatchString(fixLog) {
				res.Verdict = "needs-compose"
				res.Note += "fix fails with service-connection error"
				return res
			}
			res.Note += fmt.Sprintf("fix-fail trial %d; ", t)
			continue
		}
		fixPassAny = true
	}
	if res.FixFailAny {
		if fixPassAny {
			res.Verdict = "flaky"
			res.Note += fmt.Sprintf("fix failed in some of %d trials", trials)
		} else {
			res.Verdict = "discard"
			res.Note += "fix does not pass within trial budget"
		}
		return res
	}
	res.Verdict = "container-verified"
	if len(support) > 0 {
		// Support files ship only with the solution, so the graded tests
		// must also pass with the code change alone. One run is enough;
		// the trials already established the base/fix direction.
		reward, err := rvCodeOnlyFn(image, dir, support)
		if err != nil {
			res.Verdict = "infra-error"
			res.Note += "code-only run: " + err.Error()
			return res
		}
		if reward != "1" {
			res.Verdict = "discard"
			res.Note += fmt.Sprintf("solution without the support files fails (%s): the task needs them shipped with the tests (#29)", strings.Join(support, ", "))
			return res
		}
	}
	if hunks > 0 {
		found, err := checkHunks(image, dir, hunks, trials)
		if err != nil {
			// The check only adds to the verdict, so an error leaves the task
			// unchecked, and meta.json keeps what an earlier check found.
			res.Note += "hunk check: " + err.Error() + "; "
		} else {
			res.UntestedHunks, res.HunkCheck = found.untested, &found.check
			res.Note += hunkNote(found)
		}
	}
	if len(soloNames) > 0 {
		res.Note += "witness from solo base run: " + strings.Join(soloNames, ", ")
	}
	return res
}

// panicked reports whether log shows a panic, which stops the rest of a
// package's tests. The panic go test raises on its own timeout doesn't count.
func panicked(log string) bool {
	if !goroutineRe.MatchString(log) {
		return false
	}
	for _, line := range panicLineRe.FindAllString(log, -1) {
		if !strings.HasPrefix(line, "panic: test timed out after") {
			return true
		}
	}
	return false
}

// soloWitnesses runs each named test alone, on the base code and then with the
// solution. It returns the base --- FAIL lines of the tests that fail that way
// and pass with the solution, the first connection error in the logs of these
// runs, and the tests that fail both times: a test that needs another one to run
// first says nothing about the fix. The names come from meta.json, which is
// untrusted, and end up in a shell script, so a name go test wouldn't accept is
// never run. Neither is one that leaves test.sh as it was.
func soloWitnesses(image, dir, supportDir string, names []string) (lines, connErr string, failBoth []string, err error) {
	testSh, err := os.ReadFile(filepath.Join(dir, "tests", "test.sh"))
	if err != nil {
		return "", "", nil, err
	}
	var witnessed strings.Builder
	for _, name := range names {
		if !isTestName(name) {
			continue
		}
		solo := runPatternRe.ReplaceAllLiteralString(string(testSh), "-run "+shellQuote("^("+name+")$"))
		if solo == string(testSh) {
			continue
		}
		baseReward, fixReward, baseLog, fixLog, err := rvSoloFn(image, dir, supportDir, solo)
		if err != nil {
			return "", "", nil, fmt.Errorf("%s: %w", name, err)
		}
		if connErr == "" {
			connErr = cmp.Or(envErrRe.FindString(baseLog), envErrRe.FindString(fixLog))
		}
		switch {
		case baseReward == "0" && fixReward == "1":
			line, _ := failureWitness(baseLog, []string{name})
			fmt.Fprintln(&witnessed, line)
		case baseReward == "0" && fixReward == "0":
			failBoth = append(failBoth, name)
		}
	}
	return witnessed.String(), connErr, failBoth, nil
}

// failureWitness asserts the base-direction failure is assertion-level
// ("--- FAIL: <expected test>") for every required test name. It returns the
// matching witness lines joined in name order and the names with no matching
// line. Note: Go appends a duration suffix ("--- FAIL: TestX (0.01s)"), so
// compare on the test name only.
func failureWitness(baseLog string, testNames []string) (string, []string) {
	matched := map[string]string{}
	for line := range strings.SplitSeq(baseLog, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "--- FAIL: ") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, "--- FAIL: "))
		name := rest
		if i := strings.IndexAny(rest, " ("); i >= 0 {
			name = rest[:i]
		}
		for _, n := range testNames {
			if _, ok := matched[n]; ok {
				continue
			}
			if name == n || strings.HasPrefix(name, n+"/") {
				if len(line) > maxWitnessLine {
					line = strings.ToValidUTF8(line[:maxWitnessLine], "")
				}
				matched[n] = line
			}
		}
	}
	var lines, missing []string
	for _, n := range testNames {
		line, ok := matched[n]
		if !ok {
			missing = append(missing, n)
			continue
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), missing
}

// stageSupportFiles copies the files the fix adds that aren't Go source or
// build files (fixtures, templates, static assets) into a temporary
// directory, which rvTrial applies before the base run. Only added files
// count: a modified non-Go file can be the fix itself, and giving it to the
// base would hide the bug. An added file can also be the fix (a missing
// template whose absence is the bug); staging it then makes the base pass
// and discards the task. The code-only run in reverifyOne likewise discards
// tasks whose graded tests need the added files. Both are deliberate
// conservative choices until #29 ships support files with the tests.
// "Added" means absent from environment/repo, which comes from git archive,
// so a modified export-ignore file (.gitattributes) looks added. Returns ""
// and no files when there are none.
func stageSupportFiles(dir string) (string, []string, func(), error) {
	noop := func() {}
	overlay := filepath.Join(dir, "solution", "overlay")
	baseRepo := filepath.Join(dir, "environment", "repo")
	var files []string
	err := filepath.WalkDir(overlay, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == overlay && os.IsNotExist(err) {
				return filepath.SkipDir
			}
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(overlay, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if isGoBuildFile(rel) {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(baseRepo, filepath.FromSlash(rel))); err == nil {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil || len(files) == 0 {
		return "", nil, noop, err
	}
	stage, err := os.MkdirTemp("", "prospect-rv-support-")
	if err != nil {
		return "", nil, noop, err
	}
	cleanup := func() { os.RemoveAll(stage) }
	for _, f := range files {
		if err := copyFile(filepath.Join(overlay, filepath.FromSlash(f)), filepath.Join(stage, filepath.FromSlash(f))); err != nil {
			cleanup()
			return "", nil, noop, err
		}
	}
	return stage, files, cleanup, nil
}

func copyFile(src, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// isGoBuildFile reports whether the go tool compiles path or resolves
// modules from it, which makes it part of the code change.
func isGoBuildFile(path string) bool {
	switch filepath.Base(path) {
	case "go.mod", "go.sum", "go.work", "go.work.sum":
		return true
	}
	if strings.HasPrefix(path, "vendor/") || strings.Contains(path, "/vendor/") {
		return true
	}
	switch filepath.Ext(path) {
	case ".go", ".s", ".S", ".sx", ".c", ".h", ".cc", ".cpp", ".cxx", ".hh", ".hpp", ".hxx", ".m", ".f", ".F", ".for", ".f90", ".syso", ".swig", ".swigcxx":
		return true
	}
	return false
}

// sanitizeTag builds a docker-safe repository tag from a task name.
func sanitizeTag(name string) string {
	trimmed := strings.Trim(regexp.MustCompile(`[^a-zA-Z0-9-]`).ReplaceAllString(strings.ToLower(name), "-"), "-")
	if trimmed == "" {
		return "prospect-rv"
	}
	return "prospect-rv-" + trimmed
}

// rvBuildImage builds the task's environment image and returns a name that only
// this build has. Another task, or another prospect run, can move tag to a
// different image at any time, and Docker may then delete the one it had. tag
// stays on the image between runs so that the next build is fast.
//
// The Dockerfile goes in on stdin, so what gets built is exactly what
// taskDockerfile checked, and a Dockerfile or Containerfile in the folder is
// ignored.
func rvBuildImage(tag, dir string) (string, error) {
	df, err := taskDockerfile(dir)
	if err != nil {
		return "", err
	}
	image := tag + ":" + rand.Text()
	out, err := runDocker(25*time.Minute, df, "build", "--rm", "-q", "-t", tag, "-t", image, "-f", "-", filepath.Join(dir, "environment"))
	if errors.Is(err, errDockerStopped) {
		return "", fmt.Errorf("docker build: %w", err)
	}
	if err != nil {
		return "", fmt.Errorf("docker build: %s", firstLines(out, 3))
	}
	return image, nil
}

// maxDockerOutput is the most output kept from one docker command. A trial
// prints the base log, which the task controls. It is a variable for the tests.
var maxDockerOutput = 16 << 20

// errDockerStopped is returned when runDocker stopped the command itself.
var errDockerStopped = errors.New("stopped")

// runDocker runs docker with args and stdin and returns its combined output. It
// stops the command after timeout, or once it has printed more than
// maxDockerOutput.
func runDocker(timeout time.Duration, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	out := &cappedBuffer{limit: maxDockerOutput, full: cancel}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), out, out
	err := cmd.Run()
	switch {
	case out.over:
		return "", fmt.Errorf("%w: it printed more than %d MB", errDockerStopped, maxDockerOutput>>20)
	case ctx.Err() != nil:
		return "", fmt.Errorf("%w: it ran for more than %v", errDockerStopped, timeout)
	}
	return out.buf.String(), err
}

// cappedBuffer keeps up to limit bytes. The write that would pass the limit
// fails and calls full.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
	full  func()
	over  bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.over || b.buf.Len()+len(p) > b.limit {
		b.over = true
		b.full()
		return 0, errDockerStopped
	}
	return b.buf.Write(p)
}

// rvRemoveImage removes the name rvBuildImage returned. The image itself stays
// while tag still points to it.
func rvRemoveImage(image string) {
	exec.Command("docker", "rmi", image).Run()
}

// rvTrial runs one trial: fresh container, support files → base test →
// solve → fix test. supportDir is "" when the fix adds no support files.
func rvTrial(image, dir, supportDir string) (baseReward, fixReward, baseLog, fixLog string, err error) {
	return rvBeforeAfter(image, dir, supportDir, "/tests/test.sh")
}

// rvSoloRun is rvTrial with testSh, a copy of tests/test.sh that selects one
// test, as the test script.
func rvSoloRun(image, dir, supportDir, testSh string) (baseReward, fixReward, baseLog, fixLog string, err error) {
	return rvBeforeAfter(image, dir, supportDir, "bash -c "+shellQuote(testSh))
}

// rvBeforeAfter runs the test command on the base code and again with the
// solution applied, in one fresh container.
func rvBeforeAfter(image, dir, supportDir, test string) (baseReward, fixReward, baseLog, fixLog string, err error) {
	script := `if [ -d /support ]; then cp -r /support/. /app/; fi
` + test + ` >/tmp/base.log 2>&1
BR=$(cat /logs/verifier/reward.txt 2>/dev/null)
[ -f /tmp/verify.log ] && cp /tmp/verify.log /tmp/base.log
/solution/solve.sh >/dev/null 2>&1
rm -f /logs/verifier/reward.txt
` + test + ` >/tmp/fix.log 2>&1
FR=$(cat /logs/verifier/reward.txt 2>/dev/null)
echo "RVBASE=$BR RVFIX=$FR"
echo "--BASELOG--"
cat /tmp/base.log
echo "--FIXLOG--"
tail -40 /tmp/fix.log
`
	text, err := rvContainer(image, dir, supportDir, script)
	if err != nil {
		return "", "", "", "", err
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "RVBASE=") {
			fmt.Sscanf(line, "RVBASE=%s RVFIX=%s", &baseReward, &fixReward)
		}
	}
	if i := strings.Index(text, "--BASELOG--"); i >= 0 {
		baseLog = text[i+len("--BASELOG--"):]
		if j := strings.Index(baseLog, "--FIXLOG--"); j >= 0 {
			baseLog = baseLog[:j]
		}
	}
	if j := strings.Index(text, "--FIXLOG--"); j >= 0 {
		fixLog = text[j:]
	}
	if baseReward == "" || fixReward == "" {
		return baseReward, fixReward, baseLog, fixLog, fmt.Errorf("reward file missing")
	}
	return baseReward, fixReward, baseLog, fixLog, nil
}

// rvCodeOnlyRun applies the solution, removes the support files from the
// worktree and runs the graded tests once. It answers whether the code
// change alone passes: support files ship only with the solution today, so
// a task whose graded tests need them can't be passed by a correct code fix
// (#29). Returns the reward ("1" pass, "0" fail).
func rvCodeOnlyRun(image, dir string, support []string) (string, error) {
	var rm strings.Builder
	for _, f := range support {
		fmt.Fprintf(&rm, "rm -f -- %s\n", shellQuote("/app/"+f))
	}
	script := `/solution/solve.sh >/dev/null 2>&1
` + rm.String() + `/tests/test.sh >/tmp/codeonly.log 2>&1
CR=$(cat /logs/verifier/reward.txt 2>/dev/null)
echo "RVCODE=$CR"
`
	text, err := rvContainer(image, dir, "", script)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, "RVCODE=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "RVCODE=")), nil
		}
	}
	return "", fmt.Errorf("reward file missing")
}

// shellQuote single-quotes s for POSIX sh, so repo paths with spaces or
// metacharacters stay one literal argument.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// rvLimitCheck runs after a trial's script. Docker reports nothing when the
// kernel kills a process inside the container for memory, or refuses it a new
// one, so the trial would look like a task whose tests fail. The files are
// missing under cgroup v1, where a hit limit stays unnoticed.
const rvLimitCheck = `
status=$?
hit=$(
  awk '$1 == "oom_kill" && $2 > 0 { print "memory" }' /sys/fs/cgroup/memory.events 2>/dev/null
  awk '$1 == "max" && $2 > 0 { print "process" }' /sys/fs/cgroup/pids.events 2>/dev/null
)
if [ -n "$hit" ]; then printf '\nRVLIMIT=%s\n' "$(echo $hit)"; fi
exit $status
`

// rvContainer runs script in a fresh container with the task's tests and
// solution mounted read-only (plus staged support files at /support when
// supportDir is set) and returns the combined output.
func rvContainer(image, dir, supportDir, script string) (string, error) {
	name := "prospect-rvc-" + strings.ToLower(rand.Text())
	out, err := runDocker(20*time.Minute, "", rvRunArgs(name, image, dir, supportDir, script+rvLimitCheck)...)
	if errors.Is(err, errDockerStopped) {
		// That stopped the docker client, not the container.
		removeContainer(name)
		return "", fmt.Errorf("docker run: %w", err)
	}
	if i := strings.LastIndex(out, "\nRVLIMIT="); i >= 0 {
		return "", fmt.Errorf("the container hit its limit (%s)", firstLines(out[i+len("\nRVLIMIT="):], 1))
	}
	// systemd can stop the whole container once one process in it is killed for
	// memory, and then rvLimitCheck doesn't run.
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 137 {
		return "", fmt.Errorf("the container was killed, probably at its memory limit")
	}
	if err != nil {
		return "", fmt.Errorf("docker run: %v: %s", err, firstLines(out, 3))
	}
	return out, nil
}

// rvRunArgs builds the docker run arguments for one trial. The task's tests,
// solution and support files are mounted read-only: code running in the
// trial must not be able to change the files later trials and the shipped
// task use. Capabilities stay at Docker's default, as in Harbor, so a verdict
// holds where the task later runs. The memory and process limits are meant to
// stop a runaway task, not to be reached by a normal test run, and they apply to
// each worker's container. CPU time and disk space have no limit of their own.
func rvRunArgs(name, image, dir, supportDir, script string) []string {
	args := []string{"run", "--rm", "--name", name,
		"--security-opt=no-new-privileges",
		"--memory=4g", "--memory-swap=4g", "--pids-limit=4096",
		"--tmpfs", "/logs:size=64m",
		"-v", filepath.Join(dir, "tests") + ":/tests:ro",
		"-v", filepath.Join(dir, "solution") + ":/solution:ro"}
	if supportDir != "" {
		args = append(args, "-v", supportDir+":/support:ro")
	}
	return append(args, image, "bash", "-c", script)
}

// writeRVReport writes the report and reverify.json for the results under
// root, and records them in each task's meta.json. hunksChecked says whether
// this run had --hunks: only then do its hunk results replace the recorded ones.
func writeRVReport(root string, results []rvResult, public, hunksChecked bool) {
	root = filepath.Clean(root)
	var mine []rvResult
	for _, r := range results {
		if strings.HasPrefix(filepath.Clean(r.Dir), root+string(os.PathSeparator)) || filepath.Clean(r.Dir) == root {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return
	}
	counts := map[string]int{}
	for _, r := range mine {
		counts[r.Verdict]++
	}
	rj, _ := json.MarshalIndent(mine, "", "  ")
	os.WriteFile(filepath.Join(root, "reverify.json"), rj, 0o644)
	var b strings.Builder
	fmt.Fprintf(&b, "# re-verification — %s\n\n", root)
	fmt.Fprintf(&b, "Counts: %s\n\n", formatVerdictCounts(counts))
	b.WriteString("Each verdict relies on the task's own test script, so only trust it for suites you built yourself.\n\n")
	b.WriteString("| verdict | task | trials | hunks not noticed | witness | note |\n|---|---|---|---|---|---|\n")
	for _, r := range mine {
		// The task name, the witness and the note come from the suite.
		fmt.Fprintf(&b, "| %s | %s | %d | %s | %s | %s |\n", r.Verdict, printable(filepath.Base(r.Dir)), r.Trials, hunkCell(r), printable(oneLine(r.Witness)), printable(oneLine(r.Note)))
	}
	os.WriteFile(filepath.Join(root, "reverify-report.md"), []byte(b.String()), 0o644)

	// backfill per-artifact metadata: container verification status,
	// origin visibility, failure witness; retire the stale host-only flag.
	// infra-error and build-failure say nothing about the task, so meta.json
	// stays untouched.
	vis := "private"
	if public {
		vis = "public"
	}
	for _, r := range mine {
		if !r.BuildOK || r.Verdict == "infra-error" {
			continue
		}
		m, err := loadMeta(r.Dir)
		if err != nil {
			continue // no meta.json: nothing to backfill
		}
		m.ContainerVerified = r.Verdict == "container-verified"
		if hunksChecked && (r.HunkCheck != nil || r.Verdict != "container-verified") {
			// A task that is no longer container-verified had no hunks put
			// back, so it has no results now. One whose check failed keeps
			// the earlier results.
			m.UntestedHunks, m.HunkCheck = r.UntestedHunks, r.HunkCheck
		}
		m.OriginVisibility = vis
		if r.Witness != "" {
			m.FailureWitness = r.Witness
		}
		m.StagesRun = addStage(m.StagesRun, "reverify")
		saveMeta(r.Dir, m)
	}
	recordStage(root, "reverify", "ok", "", counts)
}

// hunkCell is the report's cell for the left-out-hunk check: how many of the
// checked hunks the graded tests didn't notice, then the hunks that weren't
// judged. It is empty for a task that wasn't checked.
func hunkCell(r rvResult) string {
	c := r.HunkCheck
	if c == nil {
		return ""
	}
	s := fmt.Sprintf("%d of %d checked", len(r.UntestedHunks), c.Checked)
	for _, part := range []struct {
		n    int
		what string
	}{{c.NotTestable, "not testable alone"}, {c.Skipped, "skipped"}, {c.NotChecked, "not checked"}} {
		if part.n > 0 {
			s += fmt.Sprintf(", %d %s", part.n, part.what)
		}
	}
	if c.CapHit {
		s += ", cap hit"
	}
	if c.BuildUnchecked {
		s += ", build not checked"
	}
	return s
}

// formatVerdictCounts renders verdict counts in a stable order for reports.
func formatVerdictCounts(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s=%d", k, counts[k])
	}
	return strings.Join(parts, ", ")
}
