package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const panicLog = "--- FAIL: TestA (0.00s)\npanic: boom [recovered]\n\ngoroutine 7 [running]:\nFAIL\tx\t0.01s\n"

// soloReply is what a scripted solo run returns for one test: the rewards and
// logs on the base code and with the solution.
type soloReply struct {
	base, fix, baseLog, fixLog string
	err                        error
	then                       *soloReply // the reply to later runs, when it differs
}

// failsAlone is a test that fails before the fix and passes after it.
func failsAlone(name string) soloReply {
	return soloReply{base: "0", fix: "1", baseLog: "--- FAIL: " + name + " (0.00s)\nFAIL\n"}
}

// failsBothWays is a test that fails alone with or without the fix.
func failsBothWays(name string) soloReply {
	r := failsAlone(name)
	r.fix, r.fixLog = "0", r.baseLog
	return r
}

// Go names may hold any letter or digit, which \w doesn't cover.
var soloNameRe = regexp.MustCompile(`-run '\^\(([\p{L}\p{N}_]+)\)\$'`)

// scriptedSolo answers each solo run by the one test its script selects and
// records those names.
func scriptedSolo(t *testing.T, replies map[string]soloReply, ran *[]string) func(string, string, string, string) (string, string, string, string, error) {
	later := map[string]soloReply{}
	return func(image, dir, supportDir, testSh string) (string, string, string, string, error) {
		m := soloNameRe.FindStringSubmatch(testSh)
		if m == nil {
			t.Errorf("solo script doesn't select one test:\n%s", testSh)
			return "", "", "", "", errors.New("unexpected solo run")
		}
		*ran = append(*ran, m[1])
		r, ok := later[m[1]]
		if !ok {
			r, ok = replies[m[1]]
		}
		if !ok {
			t.Errorf("unexpected solo run of %s", m[1])
			return "", "", "", "", errors.New("unexpected solo run")
		}
		if r.then != nil {
			later[m[1]] = *r.then
		}
		return r.base, r.fix, r.baseLog, r.fixLog, r.err
	}
}

func testShFor(pattern string) string {
	return "#!/bin/bash\ncd /app\nif go test ././  -run '" + pattern + "' -count=1 -timeout=480s >/tmp/verify.log 2>&1; then\n  echo 1 > /logs/verifier/reward.txt\nfi\n"
}

func TestReverifyPanicWitness(t *testing.T) {
	ab := []string{"TestA", "TestB"}
	abc := []string{"TestA", "TestB", "TestC"}
	base := func(log string) []scriptedTrialResult {
		return []scriptedTrialResult{witnessTrial(log), witnessTrial(log), witnessTrial(log)}
	}
	clean := witnessTrial("--- FAIL: TestA (0.00s)\n--- FAIL: TestB (0.00s)\n")
	injected := "TestB';touch /tmp/x;'"
	missingB := "base fails without failure witness (missing witness for TestB)"
	trace := "goroutine 7 [running]:\n"
	passesThenFails := failsAlone("TestB")
	second := failsBothWays("TestB")
	passesThenFails.then = &second
	for _, tc := range []struct {
		name        string
		tests       []string
		basePassing []string
		pattern     string // -run pattern of test.sh; all of tests when empty
		testSh      string // the whole test.sh, when not the emitted form
		trials      []scriptedTrialResult
		solo        map[string]soloReply
		verdict     string
		ran         []string
		note        string // the whole note, when set
		notes       []string
	}{
		{
			name:    "the other test fails alone",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsAlone("TestB")},
			verdict: "container-verified",
			ran:     []string{"TestB", "TestB", "TestB"},
			note:    "witness from solo base run: TestB",
		},
		{
			name:    "a subtest of the other test fails alone",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "0", fix: "1", baseLog: "--- FAIL: TestB/sub (0.00s)\n"}},
			verdict: "container-verified",
			ran:     []string{"TestB", "TestB", "TestB"},
		},
		{
			name:    "it passes alone",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "1", fix: "1", baseLog: "ok  \tx\t0.01s\n"}},
			verdict: "discard",
			ran:     []string{"TestB"},
			note:    missingB,
		},
		{
			name:    "it passes alone but prints a FAIL line",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "1", fix: "1", baseLog: "--- FAIL: TestB (0.00s)\nok  \tx\t0.01s\n"}},
			verdict: "discard",
			ran:     []string{"TestB"},
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "it fails alone without a FAIL line",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "0", fix: "1", baseLog: "exit status 3\nFAIL\n"}},
			verdict: "discard",
			ran:     []string{"TestB"},
			note:    missingB,
		},
		{
			name:    "only the run with the fix prints a FAIL line",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "0", fix: "1", baseLog: "exit status 3\n", fixLog: "--- FAIL: TestB (0.00s)\n"}},
			verdict: "discard",
			ran:     []string{"TestB"},
			note:    missingB,
		},
		{
			name:    "it passes alone on base and fails with the fix",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "1", fix: "0", fixLog: "--- FAIL: TestB (0.00s)\n"}},
			verdict: "discard",
			ran:     []string{"TestB"},
			note:    missingB,
		},
		{
			name:    "it fails alone with the fix too",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsBothWays("TestB")},
			verdict: "discard",
			ran:     []string{"TestB"},
			note:    missingB + "; fails alone with the fix too: TestB",
		},
		{
			name:    "two tests fail alone with the fix too",
			tests:   abc,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsBothWays("TestB"), "TestC": failsBothWays("TestC")},
			verdict: "discard",
			ran:     []string{"TestB", "TestC"},
			note:    "base fails without failure witness (missing witness for TestB, TestC); fails alone with the fix too: TestB, TestC",
		},
		{
			name:    "one of two tests fails alone with the fix too",
			tests:   abc,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsAlone("TestB"), "TestC": failsBothWays("TestC")},
			verdict: "discard",
			ran:     []string{"TestB", "TestC"},
			note:    "base fails without failure witness (missing witness for TestC); fails alone with the fix too: TestC",
		},
		{
			name:    "it passes with the fix in the first trial only",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": passesThenFails},
			verdict: "discard",
			ran:     []string{"TestB", "TestB"},
			note:    missingB + "; fails alone with the fix too: TestB",
		},
		{
			name:    "solo log shows a connection error",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "0", fix: "1", baseLog: "dial tcp 127.0.0.1:5432: connect: connection refused\n"}},
			verdict: "needs-compose",
			ran:     []string{"TestB"},
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "solo log with the fix shows a connection error",
			tests:   ab,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {base: "0", fix: "0", baseLog: "--- FAIL: TestB (0.00s)\n", fixLog: "dial tcp 127.0.0.1:5432: connect: connection refused\n"}},
			verdict: "needs-compose",
			ran:     []string{"TestB"},
			note:    "base fails with service-connection error (no assertion witness: missing witness for TestB); fails alone with the fix too: TestB",
		},
		{
			name:    "no panic line",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\nfatal error: all goroutines are asleep\n    x_test.go:9: panic: not at the start of a line\n" + trace + "exit status 2\n"),
			verdict: "discard",
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "timeout panic",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\npanic: test timed out after 8m0s\n\trunning tests:\n" + trace),
			verdict: "discard",
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "panic line printed by a test, with no trace",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\npanic: recovered by the handler\ngoroutine leak check passed\n    x_test.go:9: goroutine 3 [running]:\nFAIL\n"),
			verdict: "discard",
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "trace of a goroutine locked to its thread",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\npanic: boom\n\ngoroutine 1 gp=0xc000002380 m=0 [running, locked to thread]:\n"),
			solo:    map[string]soloReply{"TestB": failsAlone("TestB")},
			verdict: "container-verified",
			ran:     []string{"TestB", "TestB", "TestB"},
		},
		{
			name:    "trace of a goroutine in a synctest bubble",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\npanic: boom\n\ngoroutine 8 [running, synctest bubble 1]:\n"),
			solo:    map[string]soloReply{"TestB": failsAlone("TestB")},
			verdict: "container-verified",
			ran:     []string{"TestB", "TestB", "TestB"},
		},
		{
			name:    "panic with every witness present",
			tests:   ab,
			trials:  base("--- FAIL: TestA (0.00s)\n--- FAIL: TestB (0.00s)\npanic: boom\n" + trace),
			verdict: "container-verified",
		},
		{
			name:        "base-passing test is not run alone",
			tests:       abc,
			basePassing: []string{"TestC"},
			trials:      base(panicLog),
			solo:        map[string]soloReply{"TestB": failsAlone("TestB")},
			verdict:     "container-verified",
			ran:         []string{"TestB", "TestB", "TestB"},
		},
		{
			name:    "solo run error",
			tests:   abc,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": {err: errors.New("container timeout")}},
			verdict: "infra-error",
			ran:     []string{"TestB"},
			notes:   []string{"trial 1: solo run: TestB: container timeout"},
		},
		{
			name:    "invalid test name",
			tests:   []string{"TestA", injected, "Testlower"},
			pattern: "^(TestA)$",
			trials:  base(panicLog),
			verdict: "discard",
			notes:   []string{"missing witness for " + injected + ", Testlower"},
		},
		{
			name:    "test.sh already selects only the missing test",
			tests:   []string{"TestB"},
			trials:  base("panic: boom in a goroutine\n\n" + trace + "FAIL\tx\t0.01s\n"),
			verdict: "discard",
			notes:   []string{"missing witness for TestB"},
		},
		{
			name:    "test.sh quotes its -run pattern differently",
			tests:   ab,
			testSh:  strings.ReplaceAll(testShFor("^(TestA|TestB)$"), "'", `"`),
			trials:  base(panicLog),
			verdict: "discard",
			note:    missingB,
		},
		{
			name:  "panic only in the log of the run with the fix",
			tests: ab,
			trials: []scriptedTrialResult{{
				base: "0", fix: "0",
				baseLog: "--- FAIL: TestA (0.00s)\nFAIL\n",
				fixLog:  "panic: boom\n\n" + trace,
			}},
			verdict: "discard",
			note:    missingB,
		},
		{
			name:    "test names outside ASCII",
			tests:   []string{"TestA", "TestÜber", "Test世界"},
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestÜber": failsAlone("TestÜber"), "Test世界": failsAlone("Test世界")},
			verdict: "container-verified",
			ran:     []string{"TestÜber", "Test世界", "TestÜber", "Test世界", "TestÜber", "Test世界"},
			note:    "witness from solo base run: TestÜber, Test世界",
		},
		{
			name:    "panic only in the second trial",
			tests:   ab,
			trials:  []scriptedTrialResult{clean, witnessTrial(panicLog), clean},
			solo:    map[string]soloReply{"TestB": failsAlone("TestB")},
			verdict: "container-verified",
			ran:     []string{"TestB"},
			note:    "witness from solo base run: TestB",
		},
		{
			name:    "two missing tests",
			tests:   abc,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsAlone("TestB"), "TestC": failsAlone("TestC")},
			verdict: "container-verified",
			ran:     []string{"TestB", "TestC", "TestB", "TestC", "TestB", "TestC"},
			note:    "witness from solo base run: TestB, TestC",
		},
		{
			name:    "a solo log counts only for the test it ran",
			tests:   abc,
			trials:  base(panicLog),
			solo:    map[string]soloReply{"TestB": failsAlone("TestC"), "TestC": failsAlone("TestB")},
			verdict: "discard",
			ran:     []string{"TestB", "TestC"},
			notes:   []string{"missing witness for TestB, TestC"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := &Meta{Schema: metaSchema, TestNames: tc.tests, BasePassing: tc.basePassing}
			dir := writeRVTask(t, t.TempDir(), "task-a", meta)
			pattern := tc.pattern
			if pattern == "" {
				pattern = "^(" + strings.Join(tc.tests, "|") + ")$"
			}
			testSh := tc.testSh
			if testSh == "" {
				testSh = testShFor(pattern)
			}
			writeTree(t, dir, map[string]string{"tests/test.sh": testSh})
			calls := 0
			var ran []string
			installRVStub(t, rvStub{
				build:    func(tag, dir string) (string, error) { return "image", nil },
				trial:    scriptedTrials(tc.trials, &calls),
				codeOnly: unexpectedCodeOnly(t),
				solo:     scriptedSolo(t, tc.solo, &ran),
			})
			r := reverifyOne(dir, 0)
			if r.Verdict != tc.verdict {
				t.Fatalf("verdict = %q, want %q (note: %s)", r.Verdict, tc.verdict, r.Note)
			}
			if !slices.Equal(ran, tc.ran) {
				t.Errorf("solo runs = %q, want %q", ran, tc.ran)
			}
			if tc.note != "" && r.Note != tc.note {
				t.Errorf("note = %q, want %q", r.Note, tc.note)
			}
			for _, note := range tc.notes {
				if !strings.Contains(r.Note, note) {
					t.Errorf("note = %q, want it to contain %q", r.Note, note)
				}
			}
			if len(tc.ran) == 0 && strings.Contains(r.Note, "solo") {
				t.Errorf("note = %q, want no mention of a solo run", r.Note)
			}
			if tc.verdict != "container-verified" {
				return
			}
			if r.Trials != 3 || calls != 3 {
				t.Errorf("trials_run = %d, calls = %d, want 3", r.Trials, calls)
			}
			for _, name := range meta.failToPass() {
				if !strings.Contains(r.Witness, "--- FAIL: "+name) {
					t.Errorf("witness = %q, want a line for %s", r.Witness, name)
				}
			}
		})
	}
}

// TestReverifySoloRunInputs checks that a solo run gets the built image, the
// base run's support files, and test.sh with only its -run pattern changed.
func TestReverifySoloRunInputs(t *testing.T) {
	dir := writeRVTask(t, t.TempDir(), "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestA", "TestB"}})
	testSh := testShFor("^(TestA|TestB)$")
	writeTree(t, dir, map[string]string{"tests/test.sh": testSh})
	writeTree(t, filepath.Join(dir, "environment", "repo"), map[string]string{"go.mod": "module x\n"})
	writeTree(t, filepath.Join(dir, "solution", "overlay"), map[string]string{"assets/data.txt": "x\n"})
	var trialSupport string
	solos := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "built:1", nil },
		trial: func(image, dir, supportDir string) (string, string, string, string, error) {
			trialSupport = supportDir
			return "0", "1", panicLog, "", nil
		},
		codeOnly: func(image, dir string, support []string) (string, error) { return "1", nil },
		solo: func(image, soloDir, supportDir, script string) (string, string, string, string, error) {
			solos++
			if image != "built:1" || soloDir != dir {
				t.Errorf("solo run got image %q, dir %q", image, soloDir)
			}
			if supportDir == "" || supportDir != trialSupport {
				t.Errorf("solo support dir = %q, want the trial's %q", supportDir, trialSupport)
			}
			if want := testShFor("^(TestB)$"); script != want {
				t.Errorf("solo script:\n%s\nwant:\n%s", script, want)
			}
			return "0", "1", "--- FAIL: TestB (0.00s)\n", "", nil
		},
	})
	if r := reverifyOne(dir, 0); r.Verdict != "container-verified" || solos != 3 {
		t.Fatalf("verdict = %q, solo runs = %d, want container-verified and 3 (note: %s)", r.Verdict, solos, r.Note)
	}
	assertFileUnchanged(t, filepath.Join(dir, "tests", "test.sh"), []byte(testSh))
}

const panicValueBase = `// Package lookup is synthetic test data for the prospect test suite.
package lookup

// First returns the first element.
func First(s []int) int { return s[0] }

// Value returns the value.
func Value() int { return 1 }
`

const panicValueFix = `// Package lookup is synthetic test data for the prospect test suite.
package lookup

// First returns the first element, or 0 when there is none.
func First(s []int) int {
	if len(s) == 0 {
		return 0
	}
	return s[0]
}

// Value returns two.
func Value() int { return 2 }
`

// The first test panics on base, so the second one never starts there. The
// second prints more than the 50 lines test.sh shows, after its --- FAIL line.
const panicThenFailTest = `package lookup

import "testing"

func TestAlphaEmptyInput(t *testing.T) {
	if got := First(nil); got != 0 {
		t.Fatalf("First(nil) = %d, want 0", got)
	}
}

func TestZuluValue(t *testing.T) {
	for i := 0; i < 60; i++ {
		t.Logf("detail %d", i)
	}
	if Value() != 2 {
		t.Fatalf("Value() = %d, want 2", Value())
	}
}
`

const subtestPanicThenFailTest = `package lookup

import "testing"

func TestAlphaEmptyInput(t *testing.T) {
	t.Run("nil slice", func(t *testing.T) {
		if got := First(nil); got != 0 {
			t.Fatalf("First(nil) = %d, want 0", got)
		}
	})
}

func TestZuluValue(t *testing.T) {
	if Value() != 2 {
		t.Fatalf("Value() = %d, want 2", Value())
	}
}
`

// The second test reads a file the fix adds. Without the file, the old code
// exits without a --- FAIL line, so the test has a witness only if the run it
// takes the line from has the support files.
const supportPanicThenFailTest = `package lookup

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestAlphaEmptyInput(t *testing.T) {
	if got := First(nil); got != 0 {
		t.Fatalf("First(nil) = %d, want 0", got)
	}
}

func TestZuluValue(t *testing.T) {
	data, err := os.ReadFile("assets/want.txt")
	if err != nil {
		if Value() != 2 {
			os.Exit(3)
		}
		return
	}
	if got := strconv.Itoa(Value()); got != strings.TrimSpace(string(data)) {
		t.Fatalf("Value() = %s, want %s", got, data)
	}
}
`

// The second test only checks state the first one sets, so alone it fails with
// or without the fix.
const orderDependentTest = `package lookup

import "testing"

var ready bool

func TestAlphaEmptyInput(t *testing.T) {
	First(nil)
	ready = true
}

func TestZuluValue(t *testing.T) {
	if !ready {
		t.Fatal("needs TestAlphaEmptyInput first")
	}
}
`

// buildPanicRepo builds a repo whose fix adds two tests that don't pass on
// base, where the first one panics and so stops the run.
func buildPanicRepo(t *testing.T, test string, files map[string]string) string {
	t.Helper()
	r := newTestRepo(t, "lookup")
	r.write("go.mod", "module example.com/lookup\n\ngo 1.24\n")
	r.write("lookup.go", panicValueBase)
	r.commit("2026-03-01T10:00:00 +0000", "chore: init module")

	r.write("lookup.go", panicValueFix)
	r.write("lookup_test.go", test)
	for name, content := range files {
		r.write(name, content)
	}
	r.commit("2026-03-02T10:00:00 +0000", "fix: empty input no longer panics")
	return r.root
}

// TestReverifyWitnessAfterPanic mines repos whose first test panics on base
// and re-verifies them in containers.
func TestReverifyWitnessAfterPanic(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	for _, tc := range []struct {
		name    string
		test    string
		files   map[string]string
		verdict string
		note    string
	}{
		{name: "panic in the test", test: panicThenFailTest, verdict: "container-verified", note: "solo base run: TestZuluValue"},
		{name: "panic in a subtest", test: subtestPanicThenFailTest, verdict: "container-verified", note: "solo base run: TestZuluValue"},
		{name: "solo test needs a support file", test: supportPanicThenFailTest, files: map[string]string{"assets/want.txt": "2\n"}, verdict: "container-verified", note: "solo base run: TestZuluValue"},
		{name: "solo test depends on the panicking one", test: orderDependentTest, verdict: "discard", note: "fails alone with the fix too: TestZuluValue"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "suite")
			if err := mine(mineConfig{AllowHostExec: true, Repo: buildPanicRepo(t, tc.test, tc.files), Out: out, Env: map[string]string{}}); err != nil {
				t.Fatal(err)
			}
			task := filepath.Join(out, "fix-pr0-fix-empty-input-no-longer-panics")
			m, err := loadMeta(task)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(m.failToPass(), " "); got != "TestAlphaEmptyInput TestZuluValue" {
				t.Fatalf("precondition: fail-to-pass tests = %q", got)
			}
			testSh, err := os.ReadFile(filepath.Join(task, "tests", "test.sh"))
			if err != nil {
				t.Fatal(err)
			}
			r := reverifyOne(task, 0)
			if r.Verdict != tc.verdict {
				t.Fatalf("verdict = %q, want %s (note: %s)", r.Verdict, tc.verdict, r.Note)
			}
			if !strings.Contains(r.Note, tc.note) {
				t.Errorf("note = %q, want it to contain %q", r.Note, tc.note)
			}
			for _, name := range m.TestNames {
				if tc.verdict == "container-verified" && !strings.Contains(r.Witness, "--- FAIL: "+name+" ") {
					t.Errorf("witness = %q, want a line for %s", r.Witness, name)
				}
			}
			assertFileUnchanged(t, filepath.Join(task, "tests", "test.sh"), testSh)
		})
	}
}

// TestReverifySoloRunRewards checks that a solo run applies the solution
// between its two test runs, and that a run whose script leaves either reward
// out is an error, not a test without a witness. It needs Docker.
func TestReverifySoloRunRewards(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	dir := filepath.Join(t.TempDir(), "solo-rewards")
	writeTree(t, dir, map[string]string{
		"environment/Dockerfile":  "FROM golang:1.26-alpine\n" + taskDockerfileSteps,
		"environment/repo/go.mod": "module example.com/x\n",
		"tests/test.sh":           "",
		"solution/solve.sh":       "#!/bin/sh\ntouch /app-fixed\n",
	})
	if err := os.Chmod(filepath.Join(dir, "solution", "solve.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	image, err := rvBuildImage(sanitizeTag(filepath.Base(dir)), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rvRemoveImage(image) })
	// writes returns a script line that records reward only when the test on
	// /app-fixed holds.
	writes := func(test, reward string) string {
		return "if " + test + "; then mkdir -p /logs/verifier; echo " + reward + " > /logs/verifier/reward.txt; fi\n"
	}
	before := writes("[ ! -f /app-fixed ]", "0")
	after := writes("[ -f /app-fixed ]", "1")

	base, fix, _, _, err := rvSoloRun(image, dir, "", before+after)
	if err != nil || base != "0" || fix != "1" {
		t.Fatalf("rewards = %q, %q, %v, want 0 before the solution and 1 after it", base, fix, err)
	}
	for name, script := range map[string]string{
		"no reward with the fix": before,
		"no reward on base":      after,
	} {
		if base, fix, _, _, err := rvSoloRun(image, dir, "", script); err == nil {
			t.Errorf("%s: rewards = %q, %q with no error, want an error", name, base, fix)
		}
	}
}
