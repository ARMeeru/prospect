package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type scriptedTrialResult struct {
	base, fix, baseLog, fixLog string
}

func scriptedTrials(results []scriptedTrialResult, calls *int) func(string, string, string) (string, string, string, string, error) {
	return func(tag, dir, supportDir string) (string, string, string, string, error) {
		i := *calls
		*calls = i + 1
		if i >= len(results) {
			return "", "", "", "", fmt.Errorf("unexpected trial %d", i+1)
		}
		r := results[i]
		return r.base, r.fix, r.baseLog, r.fixLog, nil
	}
}

func cleanTrial() scriptedTrialResult {
	return scriptedTrialResult{base: "0", fix: "1", baseLog: "--- FAIL: TestX (0.00s)\n"}
}

func TestReverifyFullTrialBudget(t *testing.T) {
	cases := []struct {
		note    string
		subject string
		want    int
	}{
		{note: "default budget", subject: "widget", want: 3},
		{note: "flake-prone budget", subject: "concurrent limiter", want: 5},
	}
	for _, c := range cases {
		t.Run(c.note, func(t *testing.T) {
			root := t.TempDir()
			dir := writeRVTask(t, root, "task-a", &Meta{
				Schema:    metaSchema,
				Subject:   c.subject,
				TestNames: []string{"TestX"},
			})
			results := make([]scriptedTrialResult, c.want)
			for i := range results {
				results[i] = cleanTrial()
			}
			calls := 0
			installRVStub(t, rvStub{
				build:    func(tag, dir string) (string, error) { return "image", nil },
				trial:    scriptedTrials(results, &calls),
				codeOnly: unexpectedCodeOnly(t),
			})
			r := reverifyOne(dir, 0)
			if r.Verdict != "container-verified" {
				t.Fatalf("verdict = %q, want container-verified (note: %s)", r.Verdict, r.Note)
			}
			if r.Trials != c.want || calls != c.want {
				t.Errorf("trials_run = %d, calls = %d, want %d", r.Trials, calls, c.want)
			}
		})
	}
}

func TestReverifyFixFailPassPassIsFlaky(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{base: "0", fix: "0", baseLog: "--- FAIL: TestX (0.00s)\n"},
			cleanTrial(),
			cleanTrial(),
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "flaky" {
		t.Fatalf("verdict = %q, want flaky (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 3 || calls != 3 {
		t.Errorf("trials_run = %d, calls = %d, want 3", r.Trials, calls)
	}
	if !r.FixFailAny {
		t.Error("fix_fail_any = false, want true")
	}
}

func TestReverifyAllFixFailuresDiscard(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{base: "0", fix: "0", baseLog: "--- FAIL: TestX (0.00s)\n"},
			{base: "0", fix: "0", baseLog: "--- FAIL: TestX (0.00s)\n"},
			{base: "0", fix: "0", baseLog: "--- FAIL: TestX (0.00s)\n"},
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "discard" {
		t.Fatalf("verdict = %q, want discard (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 3 || calls != 3 {
		t.Errorf("trials_run = %d, calls = %d, want 3", r.Trials, calls)
	}
	if !r.FixFailAny {
		t.Error("fix_fail_any = false, want true")
	}
}

func TestReverifyBasePassOnTrial2IsFlaky(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			cleanTrial(),
			{base: "1", fix: "1"},
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "flaky" {
		t.Fatalf("verdict = %q, want flaky (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 2 || calls != 2 {
		t.Errorf("trials_run = %d, calls = %d, want 2", r.Trials, calls)
	}
	if !r.BasePassAny {
		t.Error("base_pass_any = false, want true")
	}
}

func TestReverifyBasePassOnTrial1Discards(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{base: "1", fix: "1"},
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "discard" {
		t.Fatalf("verdict = %q, want discard (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 1 || calls != 1 {
		t.Errorf("trials_run = %d, calls = %d, want 1", r.Trials, calls)
	}
}

func TestReverifyConnectionErrorAfterPassIsFlaky(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			cleanTrial(),
			{
				base:    "0",
				fix:     "0",
				baseLog: "--- FAIL: TestX (0.00s)\n",
				fixLog:  "dial tcp 127.0.0.1:5432: connect: connection refused",
			},
			cleanTrial(),
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "flaky" {
		t.Fatalf("verdict = %q, want flaky (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 3 || calls != 3 {
		t.Errorf("trials_run = %d, calls = %d, want 3", r.Trials, calls)
	}
}

func TestReverifyConnectionErrorOnFirstFixFailureNeedsCompose(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{
				base:    "0",
				fix:     "0",
				baseLog: "--- FAIL: TestX (0.00s)\n",
				fixLog:  "dial tcp 127.0.0.1:5432: connect: connection refused",
			},
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir, 0)
	if r.Verdict != "needs-compose" {
		t.Fatalf("verdict = %q, want needs-compose (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 1 || calls != 1 {
		t.Errorf("trials_run = %d, calls = %d, want 1", r.Trials, calls)
	}
}

func TestReverifyFlakyCountedSeparately(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	m := &suiteManifest{Schema: manifestSchema, RepoName: "test"}
	if err := m.save(root); err != nil {
		t.Fatal(err)
	}
	calls := 0
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "image", nil },
		trial: scriptedTrials([]scriptedTrialResult{
			{base: "0", fix: "0", baseLog: "--- FAIL: TestX (0.00s)\n"},
			cleanTrial(),
			cleanTrial(),
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	if err := runReverify([]string{root}, 1, nil, 0); err != nil {
		t.Fatalf("runReverify: %v", err)
	}
	mf, err := loadManifest(root)
	if err != nil || mf == nil {
		t.Fatalf("suite.json: %v", err)
	}
	st := mf.stage("reverify")
	if st == nil || st.Counts["flaky"] != 1 || st.Counts["container-verified"] != 0 {
		t.Errorf("reverify stage = %+v, want flaky count 1 and no container-verified", st)
	}
	report, err := os.ReadFile(filepath.Join(root, "reverify-report.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "flaky=1") {
		t.Errorf("report missing flaky count:\n%s", report)
	}
	meta, err := loadMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	if meta.ContainerVerified {
		t.Error("flaky task has container_verified = true")
	}
}
