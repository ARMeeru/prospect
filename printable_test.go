package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A suite or a jobs directory may come from someone else. evilName holds a
// newline, which could fake a line of output, and an escape sequence, which
// could drive the terminal. shownName is how it has to print.
const (
	evilName  = "task\n\x1b[31mfake"
	shownName = `task\n\x1b[31mfake`
)

// spaced is ordinary text that strconv.Quote would still escape: a no-break
// space, an ideographic space and an emoji held together by a zero width joiner.
const spaced = "a\u00a0b\u3000c \U0001f469\u200d\U0001f4bb"

// The whole output is compared, so a second line or a raw control character
// anywhere fails the case.
func TestReverifyPrintsOneLinePerResult(t *testing.T) {
	missing := "base fails without failure witness (missing witness for "
	for _, tc := range []struct {
		name     string
		task     string
		testName string
		baseLog  string
		buildErr string
		verdict  string
		line     string
	}{
		{
			name:     "test name",
			task:     "task-a",
			testName: "TestA\x1b[31mRED\n[container-verified] task-b ",
			verdict:  "discard",
			line:     "task-a " + missing + `TestA\x1b[31mRED\n[container-verified] task-b )`,
		},
		{
			name:     "directory name",
			task:     evilName,
			testName: "TestX",
			baseLog:  "--- FAIL: TestX (0.00s)\n",
			verdict:  "container-verified",
			line:     shownName + " ",
		},
		{
			name:     "build error",
			task:     "task-a",
			testName: "TestX",
			buildErr: "docker build: step 2\r\x1b[2K[container-verified] task-b\nlast\tcolumn",
			verdict:  "build-failure",
			line:     `task-a docker build: step 2\r\x1b[2K[container-verified] task-b\nlast\tcolumn`,
		},
		{
			// U+009B starts an escape sequence on its own, and so can the bare
			// byte, which is not valid UTF-8.
			name:     "other control characters among ordinary text",
			task:     "task-a",
			testName: "TestX",
			buildErr: "a\u009b31m b\x9b c\x7f d\x00 é 世界 \ufffd \\n \"q\" " + spaced,
			verdict:  "build-failure",
			line:     "task-a " + `a\u009b31m b\x9b c\x7f d\x00 é 世界 ` + "\ufffd" + ` \n "q" ` + spaced,
		},
		{
			name:     "normal note",
			task:     "task-a",
			testName: "TestÜber",
			verdict:  "discard",
			line:     "task-a " + missing + "TestÜber)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeRVTask(t, root, tc.task, &Meta{Schema: metaSchema, TestNames: []string{tc.testName}})
			installRVStub(t, rvStub{
				build: func(tag, dir string) (string, error) {
					if tc.buildErr != "" {
						return "", errors.New(tc.buildErr)
					}
					return "image", nil
				},
				trial: func(tag, dir, supportDir string) (string, string, string, string, error) {
					return "0", "1", tc.baseLog, "", nil
				},
				codeOnly: unexpectedCodeOnly(t),
			})
			// A suite of nothing but build failures is also an error.
			printed := captureStdout(t, func() { runReverify([]string{root}, 1, nil, 0) })
			want := fmt.Sprintf("re-verifying 1 artifacts with 1 workers\n[%s] %s\n\nDone: map[%s:1]\n", tc.verdict, tc.line, tc.verdict)
			if printed != want {
				t.Errorf("printed %q\nwant    %q", printed, want)
			}
		})
	}
}

func TestDedupEscapesTaskNames(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{evilName + "-a", evilName + "-b"} {
		writeRVTask(t, root, name, &Meta{Schema: metaSchema, TestFiles: []string{"a_test.go"}})
	}
	printed := captureStdout(t, func() {
		if err := runDedup(root); err != nil {
			t.Fatal(err)
		}
	})
	want := "c01 (2): " + shownName + "-a, " + shownName + "-b\n\ntasks: 2 → clusters (effective-N): 1\n"
	if printed != want {
		t.Errorf("printed %q\nwant    %q", printed, want)
	}
}

func TestIssuesEscapesTaskNames(t *testing.T) {
	fakeIssueGH(t)
	root := t.TempDir()
	writeRVTask(t, root, evilName+"-a", &Meta{Schema: metaSchema})
	issueFixture(t, root, evilName+"-b", "team/project")
	// The fake gh knows no pull request 8, so this one stays a change-spec.
	dir := writeRVTask(t, root, evilName+"-c", &Meta{Schema: metaSchema, PR: 8})
	mustWrite(t, filepath.Join(dir, "task.toml"), "source = \"https://github.com/team/project/pull/8\"\n[task]\n")
	printed := captureStdout(t, func() {
		if err := runIssues(root, "team/project"); err != nil {
			t.Fatal(err)
		}
	})
	want := "change-spec | " + shownName + "-a (no source/pr)\n" +
		"bug-report   | " + shownName + "-b (issue #12)\n" +
		"change-spec | " + shownName + "-c\n"
	if printed != want {
		t.Errorf("printed %q\nwant    %q", printed, want)
	}
}

func TestDeleakEscapesTaskNames(t *testing.T) {
	r, fix := deleakRepo(t)
	root := t.TempDir()
	writeRVTask(t, root, evilName+"-a", &Meta{Schema: metaSchema, Base: testSHA, Fix: testSHA})
	writeRVTask(t, root, evilName+"-b", &Meta{Schema: metaSchema, Base: testSHA, Fix: fix})
	printed := captureStdout(t, func() {
		if err := runDeleak(root, r.root, "victim"); err == nil {
			t.Error("deleak succeeded without the first task's fix commit")
		}
	})
	row := "%-60s %-8s %s\n"
	want := fmt.Sprintf(row, "task", "flagged", "symbols-in-instruction") +
		fmt.Sprintf(row, shownName+"-a", "SKIPPED", "fix commit "+testSHA+" is not in --repo") +
		fmt.Sprintf(row, shownName+"-b", "-", "")
	if printed != want {
		t.Errorf("printed %q\nwant    %q", printed, want)
	}
}

func TestAuditEscapesTrialNames(t *testing.T) {
	jobs := t.TempDir()
	writeTree(t, filepath.Join(jobs, evilName), map[string]string{"agent/log.txt": "git clone owner/repo\n"})
	printed := captureStdout(t, func() {
		if err := runAudit(jobs, "owner/repo"); err == nil {
			t.Error("audit passed a trial that names the origin")
		}
	})
	want := "AUDIT VIOLATIONS (1 trials referenced origin \"owner/repo\") — trials voided:\n  " + shownName + "\n"
	if printed != want {
		t.Errorf("printed %q\nwant    %q", printed, want)
	}
}

// The scorecard is printed and also written to a file, where a newline in an ID
// would start a row of its own.
func TestScoreEscapesSuiteText(t *testing.T) {
	one, two := "one\n\x1b[31mred", "two\r\x1b[0m"
	first, second := "c1\n\x1b[2J", "c2\r\x1b]0;title\x07"
	suite := t.TempDir()
	writeRVTask(t, suite, "a", &Meta{Schema: metaSchema, InstanceID: one, Cluster: first})
	writeRVTask(t, suite, "b", &Meta{Schema: metaSchema, InstanceID: two, Cluster: second})
	sweep := func(oneReward, twoReward string) string {
		jobs := t.TempDir()
		writeTree(t, jobs, map[string]string{"job/result.json": fmt.Sprintf(
			`{"stats":{"evals":{"x":{"reward_stats":{"reward":{%q:["one__1","one__2"],%q:["two__1","two__2"]}}}}}}`,
			oneReward, twoReward)})
		return jobs
	}
	out := filepath.Join(t.TempDir(), "card")
	printed := captureStdout(t, func() {
		if err := runScore(suite, []sweepInput{{Label: "A", Dir: sweep("1.0", "0.0")}, {Label: "B", Dir: sweep("0.0", "1.00")}}, "", out); err != nil {
			t.Fatal(err)
		}
	})
	written := mustRead(t, out+".md")
	for _, line := range []string{
		`| c1\n\x1b[2J | 1 | ✓ | ✗ |`,
		`| c2\r\x1b]0;title\a | 1 | ✗ | ✓ |`,
		`| one\n\x1b[31mred | ✓ | ✗ |`,
		`| two\r\x1b[0m | ✗ | ✓ |`,
		`  - A only: c1\n\x1b[2J`,
		`  - B only: c2\r\x1b]0;title\a`,
	} {
		if !strings.Contains(written, "\n"+line+"\n") {
			t.Errorf("scorecard.md = %q\nwant the line %q", written, line)
		}
	}
	if !strings.Contains(printed, "\n"+written+"\nwrote ") {
		t.Errorf("printed %q\nwant it to hold scorecard.md, %q", printed, written)
	}
}

func TestReverifyReportEscapesSuiteText(t *testing.T) {
	root := t.TempDir()
	captureStdout(t, func() {
		writeRVReport(root, []rvResult{{
			Dir:     filepath.Join(root, "task\r| container-verified |\nx"),
			Verdict: "discard",
			Trials:  3,
			Witness: "w\r\x1b[31m| a\nb",
			Note:    "n\r| container-verified |\nx\x1b",
		}}, false, false)
	})
	report := mustRead(t, filepath.Join(root, "reverify-report.md"))
	_, rows, _ := strings.Cut(report, "|---|---|---|---|---|---|\n")
	// A newline in the witness or the note becomes a space, as before.
	want := `| discard | task\r| container-verified |\nx | 3 |  | w\r\x1b[31m| a b | n\r| container-verified | x\x1b |` + "\n"
	if rows != want {
		t.Errorf("rows %q\nwant %q", rows, want)
	}
}

func TestSummaryEscapesRepositoryText(t *testing.T) {
	out := t.TempDir()
	rows := []resultRow{{Kind: "fix", Skip: "compile-coupled: a\r| b\nc\x1b", Subject: "fix\r| d\ne\x1b[2J"}}
	if err := writeReports(mineConfig{Out: out}, "victim", rows, 1, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	summary := mustRead(t, filepath.Join(out, "summary.md"))
	_, got, _ := strings.Cut(summary, "| kind | pr | verified | note | subject |\n|---|---|---|---|---|\n")
	want := `| fix | 0 | false | compile-coupled: a\r| b c\x1b | fix\r| d e\x1b[2J |` + "\n"
	if got != want {
		t.Errorf("rows %q\nwant %q", got, want)
	}
}

// fakeDocker makes every docker command succeed, so that mine takes a service
// as started without running one.
func fakeDocker(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// totalRepo is a repository with one workflow, whose last commit fixes what
// its new test checks. prepare runs before that commit.
func totalRepo(t *testing.T, workflow, service, testFile, subject string, prepare func(r *testRepo)) *testRepo {
	t.Helper()
	r := newTestRepo(t, "victim")
	src := "package a\n\nimport \"errors\"\n\nfunc Check() error { return errors.New(\"nope\") }\n"
	r.write("go.mod", "module example.com/a\n\ngo 1.24\n")
	r.write("a.go", src)
	r.write(".github/workflows/"+workflow, "jobs:\n  t:\n    services:\n      "+service)
	r.commit("2026-03-01T10:00:00 +0000", "chore: init")
	r.write("a.go", strings.Replace(src, "nope", "bad input", 1))
	r.write(testFile, "package a\n\nimport (\n\t\"strings\"\n\t\"testing\"\n)\n\nfunc TestCheck(t *testing.T) {\n\tif err := Check(); !strings.Contains(err.Error(), \"bad\") {\n\t\tt.Fatal(err)\n\t}\n}\n")
	if prepare != nil {
		prepare(r)
	}
	r.commit("2026-03-02T10:00:00 +0000", subject)
	return r
}

// The whole output is compared, as for reverify.
func TestMineEscapesRepositoryText(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test on a fixture repository")
	}
	run := func(t *testing.T, r *testRepo) (printed, out string) {
		t.Helper()
		fakeDocker(t)
		out = filepath.Join(t.TempDir(), "suite")
		printed = captureStdout(t, func() {
			if err := mine(mineConfig{Repo: r.root, Out: out, Env: map[string]string{}, AllowHostExec: true}); err != nil {
				t.Fatal(err)
			}
		})
		return printed, out
	}

	t.Run("workflow name, subject and test file name", func(t *testing.T) {
		// U+009B is the control character git leaves unquoted in a file
		// name, and only with core.quotePath off.
		r := totalRepo(t, "test\n\x1b[31m.yml", "db:\n        image: postgres\n", "a\u009b31m_test.go", "fix: total\r\x1b[31mred",
			func(r *testRepo) { r.git("", "config", "core.quotePath", "false") })
		printed, out := run(t, r)
		want := "discovered 1 candidates (1 mineable)\n" +
			`services up: test\n\x1b[31m.yml` + "\n" +
			`[1/1] fix fix: total\r\x1b[31mred` + "\n" +
			`  lint: message-assertion tests in a\u009b31m_test.go` + "\n" +
			"  ✓ verified → fix-pr0-fix-total-31mred\n" +
			"\nDone: 1 candidates, 1 compiled, 1 verified, 1 emitted → " + out + "\n"
		if printed != want {
			t.Errorf("printed %q\nwant    %q", printed, want)
		}
	})

	t.Run("service name and emit error", func(t *testing.T) {
		// A submodule among the test data can't be copied into the task.
		sub := "testdata/sub\u009b2J"
		r := totalRepo(t, "test.yml", `"db\n\e[31m":`+"\n        image: -x\n        ports: [\"5432:5432\"]\n", "a_test.go", "fix: total",
			func(r *testRepo) {
				r.git("", "config", "core.quotePath", "false")
				if err := os.MkdirAll(filepath.Join(r.root, sub), 0o755); err != nil {
					t.Fatal(err)
				}
				r.git("", "update-index", "--add", "--cacheinfo", "160000,"+must(git(r.root, "rev-parse", "HEAD"))+","+sub)
			})
		printed, out := run(t, r)
		fix := must(git(r.root, "rev-parse", "HEAD"))
		want := "discovered 1 candidates (1 mineable)\n" +
			`services: service db\n\x1b[31m: image "-x" is not a plain image reference (continuing without)` + "\n" +
			"[1/1] fix fix: total\n" +
			"  lint: message-assertion tests in a_test.go\n" +
			"  emit failed: git cat-file blob " + fix + `:testdata/sub\u009b2J: exit status 128` + "\n" +
			"\nDone: 1 candidates, 1 compiled, 1 verified, 0 emitted → " + out + "\n"
		if printed != want {
			t.Errorf("printed %q\nwant    %q", printed, want)
		}
	})
}

// The error line is printed by main, so these run it in a child process. The
// whole of stderr is compared: it has to be one line.
func TestCLIErrorIsOneLine(t *testing.T) {
	check := func(t *testing.T, want string, args ...string) {
		t.Helper()
		stdout, stderr, exit := streams(t, cliCommand(args...))
		if exit != 1 || stdout != "" || stderr != want {
			t.Errorf("exit %d, stdout %q, stderr %q\nwant exit 1 and stderr %q", exit, stdout, stderr, want)
		}
	}

	t.Run("directory name", func(t *testing.T) {
		root := t.TempDir()
		writeTree(t, filepath.Join(root, evilName), map[string]string{"task.toml": "[task]\n", "meta.json": "{"})
		check(t, "error: "+root+"/"+shownName+"/meta.json: unexpected end of JSON input\n", "dedup", root)
	})

	t.Run("instance ID", func(t *testing.T) {
		suite, jobs := t.TempDir(), t.TempDir()
		writeRVTask(t, suite, "a", &Meta{Schema: metaSchema, InstanceID: "one\n\x1b[31mred", Cluster: "c1"})
		writeRVTask(t, suite, "b", &Meta{Schema: metaSchema, InstanceID: "one\r", Cluster: "c2"})
		writeTree(t, jobs, map[string]string{"job/result.json": `{"stats":{"evals":{"x":{"reward_stats":{"reward":{"1.0":["one__1"]}}}}}}`})
		check(t, "error: A ("+jobs+`): trial "one__1" is ambiguous: prefix "one" matches instances one\n\x1b[31mred, one\r (shared truncation prefix)`+"\n",
			"score", "--suite", suite, "A="+jobs)
	})
}
