package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const pinnedFrom = "FROM golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe\n"

// TestReverifyRefusesOtherDockerfiles checks that reverify stops before it
// builds anything when a task has a Dockerfile that mine doesn't write. Such a
// file can build from, or copy out of, any image the user has or can pull.
func TestReverifyRefusesOtherDockerfiles(t *testing.T) {
	own := pinnedFrom + taskDockerfileSteps
	// The part up to the size limit is a Dockerfile that mine could have written.
	large := own + "ENV A=\"" + strings.Repeat("x", maxTaskDockerfile+1-len(own)-len("ENV A=\"\"\n")) + "\"\n"
	for name, df := range map[string]string{
		"another base image":      "FROM internal/api:latest\n" + taskDockerfileSteps,
		"golang from a registry":  "FROM registry.example.com/golang:1.26-alpine\n" + taskDockerfileSteps,
		"named build stage":       "FROM internal/api:latest AS x\n" + own,
		"copy from an image":      own + "COPY --from=internal/api:latest / /loot\n",
		"mount from an image":     own + "RUN --mount=from=internal/api:latest,target=/x cp -r /x /loot\n",
		"parser directive":        "# syntax=example.com/frontend\n" + own,
		"env value left open":     own + "ENV A=\"x\\\"\nCOPY --from=internal/api:latest / /loot\n",
		"env value expands":       own + "ENV A=\"$PATH\"\n",
		"extra step":              own + "RUN true\n",
		"line break in a value":   own + "ENV A=\"x\nRUN --mount=from=internal/api:latest,target=/x cp -r /x /loot #\"\n",
		"nul in a value":          own + "ENV A=\"x\x00\"\n",
		"tab in a value":          own + "ENV A=\"x\ty\"\n",
		"other golang tag":        "FROM golang:1.26-alpine-internal\n" + taskDockerfileSteps,
		"short digest":            strings.Replace(own, "3bbe\n", "\n", 1),
		"too large":               large + "RUN true\n",
		"carriage return":         own + "ENV A=\"x\rCOPY --from=internal/api:latest / /loot\"\n",
		"digest with a tail":      strings.Replace(own, "3bbe\n", "3bbe AS x\n", 1),
		"empty file":              "",
		"steps without a newline": strings.TrimSuffix(own, "\n"),
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			task := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema})
			writeTree(t, task, map[string]string{"environment/Dockerfile": df})
			built := false
			installRVStub(t, rvStub{build: func(tag, dir string) (string, error) {
				built = true
				return "", os.ErrInvalid
			}})
			err := runReverify([]string{root}, 1, nil, 0)
			if err == nil || !strings.Contains(err.Error(), filepath.Join(task, "environment", "Dockerfile")) {
				t.Errorf("err = %v, want a refusal that names the Dockerfile", err)
			}
			if built {
				t.Error("the image was built before the refusal")
			}
		})
	}
}

// TestReverifyAcceptsItsOwnDockerfiles covers every form a release has written:
// with and without a digest, and with --env values that need escaping.
func TestReverifyAcceptsItsOwnDockerfiles(t *testing.T) {
	env := ""
	for _, v := range []string{"", "plain", `C:\dir\`, `say "hi"`, "a $b ${c}", "é", `\`, `"`} {
		env += dockerEnvLine("K_1", v)
	}
	for name, df := range map[string]string{
		"pinned":          pinnedFrom + taskDockerfileSteps,
		"not pinned":      "FROM golang:1.26-alpine\n" + taskDockerfileSteps,
		"with env values": pinnedFrom + taskDockerfileSteps + env,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"environment/Dockerfile": df})
			got, err := taskDockerfile(dir)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.Replace(df, "FROM golang:", "FROM docker.io/library/golang:", 1); got != want {
				t.Errorf("builds from\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestReverifyRefusesUnreadableDockerfile checks that only a missing file is
// left for the build to report.
func TestReverifyRefusesUnreadableDockerfile(t *testing.T) {
	root := t.TempDir()
	task := writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema})
	if err := os.MkdirAll(filepath.Join(task, "environment", "Dockerfile"), 0o755); err != nil {
		t.Fatal(err)
	}
	installRVStub(t, rvStub{build: func(tag, dir string) (string, error) {
		t.Error("the image was built")
		return "", os.ErrInvalid
	}})
	if err := runReverify([]string{root}, 1, nil, 0); err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Errorf("err = %v, want the read error", err)
	}
}

// TestReverifyBuildsWhatItChecked checks that the build gets the checked text
// on stdin. Podman would otherwise prefer a Containerfile next to the
// Dockerfile, and match a short golang name to a private image.
func TestReverifyBuildsWhatItChecked(t *testing.T) {
	dir := ownTask(t)
	log := scriptedDocker(t, "cat >> \"$0.stdin\"")
	if _, err := rvBuildImage("tag", dir); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, log); !strings.HasSuffix(got, " -f - "+filepath.Join(dir, "environment")+"\n") {
		t.Errorf("docker ran with %q, want the Dockerfile from stdin", got)
	}
	want := "FROM docker.io/library/" + strings.TrimPrefix(pinnedFrom, "FROM ") + taskDockerfileSteps
	if got := mustRead(t, filepath.Join(filepath.Dir(log), "docker.stdin")); got != want {
		t.Errorf("built from\n%s\nwant\n%s", got, want)
	}
	// A file changed after the first check must not be built either.
	mustWrite(t, filepath.Join(dir, "environment", "Dockerfile"), "FROM internal/api:latest\n")
	if _, err := rvBuildImage("tag", dir); err == nil || !strings.Contains(err.Error(), "refusing to build") {
		t.Errorf("err = %v, want a refusal", err)
	}
}

// TestReverifyStopsOnTooMuchOutput gives a build and a trial that print without
// end. Both must stop at the limit, and the trial's container must be removed:
// stopping the docker client leaves it running.
func TestReverifyStopsOnTooMuchOutput(t *testing.T) {
	old := maxDockerOutput
	maxDockerOutput = 1 << 20
	t.Cleanup(func() { maxDockerOutput = old })
	log := scriptedDocker(t, `case "$1" in build|run) exec yes "line of output" ;; esac`)

	if _, err := rvBuildImage("tag", ownTask(t)); err == nil || !strings.Contains(err.Error(), "printed more than 1 MB") {
		t.Errorf("build: err = %v, want the output limit", err)
	}
	out, err := rvContainer("image", "/suite/task", "", "true")
	if err == nil || !strings.Contains(err.Error(), "printed more than 1 MB") {
		t.Errorf("trial: err = %v, want the output limit", err)
	}
	if out != "" {
		t.Errorf("trial returned %d bytes with the error", len(out))
	}
	if got := mustRead(t, log); !strings.Contains(got, "rm -f prospect-rvc-") {
		t.Errorf("docker ran with %q, want the container removed", got)
	}
}

// TestReverifyStopsOnTimeout checks the other way runDocker stops a command.
func TestReverifyStopsOnTimeout(t *testing.T) {
	scriptedDocker(t, "exec sleep 60")
	if _, err := runDocker(50*time.Millisecond, "", "run"); !errors.Is(err, errDockerStopped) || !strings.Contains(err.Error(), "ran for more than 50ms") {
		t.Errorf("err = %v, want the time limit", err)
	}
}

// TestReverifyLogMemory reads a log of nothing but line breaks, which takes many
// times its own size when it is split into a slice first.
func TestReverifyLogMemory(t *testing.T) {
	log := strings.Repeat("\n", 4<<20) + "--- FAIL: TestX" + strings.Repeat("x", 4<<20) + "\n--- FAIL: TestX (" + strings.Repeat("é", 4<<20)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	witness, missing := failureWitness(log, []string{"TestX"})
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Errorf("reading a %d MB log allocated %d MB", len(log)>>20, used>>20)
	}
	if len(missing) > 0 || len(witness) > maxWitnessLine || !utf8.ValidString(witness) {
		t.Errorf("witness has %d bytes, missing %q, want one shortened line", len(witness), missing)
	}
}

// TestReverifySoloRunsKeepNoLogs checks that many solo runs don't add up in
// memory, and that a connection error in any of them is still found.
func TestReverifySoloRunsKeepNoLogs(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"tests/test.sh": "go test ./x -run '^(TestA|TestB)$' -count=1\n"})
	long := strings.Repeat("x", 1<<20)
	installRVStub(t, rvStub{solo: func(image, dir, supportDir, testSh string) (string, string, string, string, error) {
		if strings.Contains(testSh, "TestB") {
			return "0", "0", long, long + "\ndial tcp: lookup db\n", nil
		}
		return "0", "0", long, long, nil
	}})
	_, connErr, failBoth, err := soloWitnesses("image", dir, "", []string{"TestA", "TestB"})
	if err != nil || connErr != "dial tcp" || len(failBoth) != 2 {
		t.Errorf("connErr has %d bytes, failBoth %q, err %v, want only the matched text", len(connErr), failBoth, err)
	}
}

// TestReverifyHitLimitIsAnError covers a trial whose script went on after the
// container hit a limit. The verdict must not blame the task.
func TestReverifyHitLimitIsAnError(t *testing.T) {
	scriptedDocker(t, `printf 'RVBASE=0 RVFIX=0\n--BASELOG--\n--FIXLOG--\n\nRVLIMIT=memory\n'`)
	if _, err := rvContainer("image", "/task", "", "true"); err == nil || !strings.Contains(err.Error(), "hit its limit (memory)") {
		t.Errorf("err = %v, want the memory limit", err)
	}
	scriptedDocker(t, "exit 137")
	if _, err := rvContainer("image", "/task", "", "true"); err == nil || !strings.Contains(err.Error(), "memory limit") {
		t.Errorf("killed container: err = %v, want the memory limit", err)
	}
}

// TestReverifyLimitsInContainer goes past both limits in a real container. It
// needs Docker with cgroup v2.
func TestReverifyLimitsInContainer(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	dir := ownTask(t)
	image, err := rvBuildImage(sanitizeTag("limits"), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rvRemoveImage(image) })
	if out, err := rvContainer(image, dir, "", "echo fine; df -k /logs | tail -1"); err != nil || !strings.Contains(out, "65536") {
		t.Errorf("ordinary run: %q, %v, want a 64 MB /logs and no error", out, err)
	}
	if _, err := rvContainer(image, dir, "", "exit 3"); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("failing script: err = %v, want its exit status", err)
	}
	if _, err := rvContainer(image, dir, "", `bash -c 'x=$(head -c 5000000000 /dev/zero | tr "\0" x)'`); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Errorf("5 GB in memory: err = %v, want the memory limit", err)
	}
	if _, err := rvContainer(image, dir, "", "bash -c 'for i in $(seq 4200); do sleep 3 & done; wait' 2>/dev/null"); err == nil || !strings.Contains(err.Error(), "process") {
		t.Errorf("4200 processes: err = %v, want the process limit", err)
	}
}

// TestReverifyTrialLimits checks that a trial gets the limits and that its logs
// folder isn't on the host.
func TestReverifyTrialLimits(t *testing.T) {
	args := strings.Join(rvRunArgs("trial", "image", "/task", "", "true"), " ")
	for _, want := range []string{" --memory=4g ", " --memory-swap=4g ", " --pids-limit=4096 ", " --tmpfs /logs:size=64m "} {
		if !strings.Contains(args, want) {
			t.Errorf("rvRunArgs = %q, missing %q", args, want)
		}
	}
	if strings.Contains(args, ":/logs ") {
		t.Errorf("rvRunArgs = %q, mounts a host folder on /logs", args)
	}
}

// ownTask writes a task with a Dockerfile as mine writes it.
func ownTask(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"environment/Dockerfile":  pinnedFrom + taskDockerfileSteps,
		"environment/repo/go.mod": "module example.com/x\n",
		"tests/test.sh":           "",
		"solution/solve.sh":       "",
	})
	return dir
}

// scriptedDocker puts a docker first on PATH that logs its arguments and then
// runs script. It returns the log's path.
func scriptedDocker(t *testing.T, script string) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	mustWrite(t, filepath.Join(bin, "docker"), "#!/bin/sh\necho \"$@\" >> '"+log+"'\n"+script+"\n")
	if err := os.Chmod(filepath.Join(bin, "docker"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}
