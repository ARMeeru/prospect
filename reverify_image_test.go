package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReverifyRunsTheImageItBuilt checks that every container of a task runs
// the image its own build returned.
func TestReverifyRunsTheImageItBuilt(t *testing.T) {
	dir := writeRVTask(t, t.TempDir(), "task-a", &Meta{Schema: metaSchema, TestNames: []string{"TestX"}})
	writeTree(t, filepath.Join(dir, "environment", "repo"), map[string]string{"go.mod": "module x\n", "x.go": "package x\n\nconst V = 1\n"})
	writeTree(t, filepath.Join(dir, "solution", "overlay"), map[string]string{"assets/data.txt": "x\n", "x.go": "package x\n\nconst V = 2\n"})
	var ran []string
	installRVStub(t, rvStub{
		build: func(tag, dir string) (string, error) { return "built:1", nil },
		trial: func(image, dir, supportDir string) (string, string, string, string, error) {
			ran = append(ran, image)
			return "0", "1", "--- FAIL: TestX (0.00s)\n", "", nil
		},
		codeOnly: func(image, dir string, support []string) (string, error) {
			ran = append(ran, image)
			return "1", nil
		},
		hunk: func(image, dir string, h fixHunk, pkgs []string, first bool) (hunkRun, error) {
			ran = append(ran, image)
			return hunkRun{placed: true, passed: false, fullBuild: true, compiles: true}, nil
		},
	})
	var removed []string
	rvRemoveImageFn = func(image string) { removed = append(removed, image) }
	if r := reverifyOne(dir, 20); r.Verdict != "container-verified" {
		t.Fatalf("verdict = %q (note: %s)", r.Verdict, r.Note)
	}
	if got := strings.Join(ran, " "); got != strings.TrimSpace(strings.Repeat("built:1 ", 5)) {
		t.Errorf("containers ran %q, want the built image in 3 trials, the code-only run and the hunk run", got)
	}
	if len(removed) != 1 || removed[0] != "built:1" {
		t.Errorf("removed %q, want the built image once", removed)
	}
}

// TestReverifyImagesOfSameNamedTasks builds two tasks with the same name from
// different suites. The second build moves the tag, and the first task must
// still run its own image. It needs Docker.
func TestReverifyImagesOfSameNamedTasks(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	dirs, images := map[string]string{}, map[string]string{}
	for _, suite := range []string{"release", "nightly"} {
		dir := filepath.Join(t.TempDir(), "same-name")
		writeTree(t, dir, map[string]string{
			"environment/Dockerfile":  "FROM golang:1.26-alpine\n" + taskDockerfileSteps + dockerEnvLine("SUITE", suite),
			"environment/repo/go.mod": "module example.com/x\n",
			"tests/test.sh":           "",
			"solution/solve.sh":       "",
		})
		image, err := rvBuildImage(sanitizeTag(filepath.Base(dir)), dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { rvRemoveImage(image) })
		dirs[suite], images[suite] = dir, image
	}
	for suite, dir := range dirs {
		out, err := rvContainer(images[suite], dir, "", "echo $SUITE")
		if err != nil || strings.TrimSpace(out) != suite {
			t.Errorf("%s ran an image marked %q (err %v)", suite, strings.TrimSpace(out), err)
		}
	}
}
