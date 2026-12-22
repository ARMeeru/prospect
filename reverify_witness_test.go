package main

import (
	"strings"
	"testing"
)

func witnessTrial(baseLog string) scriptedTrialResult {
	return scriptedTrialResult{base: "0", fix: "1", baseLog: baseLog}
}

func TestReverifyMissingWitnessForSecondFailToPassTestDiscards(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{
		Schema:    metaSchema,
		TestNames: []string{"TestA", "TestB"},
	})
	calls := 0
	missing := witnessTrial("--- FAIL: TestA (0.00s)\n")
	installRVStub(t, rvStub{
		build: func(tag, dir string) error { return nil },
		trial: scriptedTrials([]scriptedTrialResult{
			missing,
			missing,
			missing,
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir)
	if r.Verdict != "discard" {
		t.Fatalf("verdict = %q, want discard (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "TestB") {
		t.Errorf("note = %q, want it to name TestB", r.Note)
	}
	if r.Trials != 1 || calls != 1 {
		t.Errorf("trials_run = %d, calls = %d, want 1", r.Trials, calls)
	}
}

func TestReverifyBasePassingTestPassOnBaseStillVerified(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{
		Schema:      metaSchema,
		TestNames:   []string{"TestA", "TestB"},
		BasePassing: []string{"TestB"},
	})
	calls := 0
	trial := witnessTrial("--- FAIL: TestA (0.00s)\n")
	installRVStub(t, rvStub{
		build: func(tag, dir string) error { return nil },
		trial: scriptedTrials([]scriptedTrialResult{
			trial,
			trial,
			trial,
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir)
	if r.Verdict != "container-verified" {
		t.Fatalf("verdict = %q, want container-verified (note: %s)", r.Verdict, r.Note)
	}
	if r.Trials != 3 || calls != 3 {
		t.Errorf("trials_run = %d, calls = %d, want 3", r.Trials, calls)
	}
}

func TestReverifyBasePassingFailNeverCountsAsWitness(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{
		Schema:      metaSchema,
		TestNames:   []string{"TestA", "TestB"},
		BasePassing: []string{"TestB"},
	})
	calls := 0
	trial := witnessTrial("--- FAIL: TestB (0.00s)\n")
	installRVStub(t, rvStub{
		build: func(tag, dir string) error { return nil },
		trial: scriptedTrials([]scriptedTrialResult{
			trial,
			trial,
			trial,
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir)
	if r.Verdict != "discard" {
		t.Fatalf("verdict = %q, want discard (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "TestA") {
		t.Errorf("note = %q, want it to name TestA", r.Note)
	}
	if r.Witness != "" {
		t.Errorf("witness = %q, want no witness from a base-passing test", r.Witness)
	}
	if r.Trials != 1 || calls != 1 {
		t.Errorf("trials_run = %d, calls = %d, want 1", r.Trials, calls)
	}
}

func TestReverifyWitnessRequiredOnEveryTrial(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{
		Schema:    metaSchema,
		TestNames: []string{"TestA"},
	})
	calls := 0
	pass := witnessTrial("--- FAIL: TestA (0.00s)\n")
	installRVStub(t, rvStub{
		build: func(tag, dir string) error { return nil },
		trial: scriptedTrials([]scriptedTrialResult{
			pass,
			witnessTrial("exit status 3\n"),
			pass,
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir)
	if r.Verdict != "discard" {
		t.Fatalf("verdict = %q, want discard (note: %s)", r.Verdict, r.Note)
	}
	if !strings.Contains(r.Note, "TestA") {
		t.Errorf("note = %q, want it to name TestA", r.Note)
	}
	if r.Trials != 2 || calls != 2 {
		t.Errorf("trials_run = %d, calls = %d, want 2", r.Trials, calls)
	}
}

func TestReverifyWitnessForEveryFailToPassTest(t *testing.T) {
	root := t.TempDir()
	dir := writeRVTask(t, root, "task-a", &Meta{
		Schema:    metaSchema,
		TestNames: []string{"TestA", "TestB"},
	})
	calls := 0
	trial := witnessTrial("--- FAIL: TestB (0.00s)\n--- FAIL: TestA (0.00s)\n")
	installRVStub(t, rvStub{
		build: func(tag, dir string) error { return nil },
		trial: scriptedTrials([]scriptedTrialResult{
			trial,
			trial,
			trial,
		}, &calls),
		codeOnly: unexpectedCodeOnly(t),
	})
	r := reverifyOne(dir)
	if r.Verdict != "container-verified" {
		t.Fatalf("verdict = %q, want container-verified (note: %s)", r.Verdict, r.Note)
	}
	for _, want := range []string{"--- FAIL: TestA", "--- FAIL: TestB"} {
		if !strings.Contains(r.Witness, want) {
			t.Errorf("witness = %q, want it to contain %q", r.Witness, want)
		}
	}
}
