package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

func TestIsTestName(t *testing.T) {
	for name, want := range map[string]bool{
		"Test":       true,
		"Fuzz":       true,
		"TestGreet":  true,
		"Test_x":     true,
		"TestÜber":   true,
		"FuzzParse":  true,
		"Testable":   false,
		"Fuzzy":      false,
		"Benchmark1": false,
		"helperTest": false,
		"TestX[T":    false,
		"Test'x'":    false,
		"Test x":     false,
		"":           false,
	} {
		if got := isTestName(name); got != want {
			t.Errorf("isTestName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestIsPkgPath(t *testing.T) {
	for p, want := range map[string]bool{
		".":                 true,
		"middleware":        true,
		"internal/v2.x_y~z": true,
		"a/-b":              true,
		"../x":              false,
		"a/../b":            false,
		"/abs":              false,
		"a//b":              false,
		"a/./b":             false,
		"a b":               false,
		"a;b":               false,
		"a$b":               false,
		"a'b":               false,
		"...":               false,
		"a/.../b":           false,
	} {
		if got := isPkgPath(p); got != want {
			t.Errorf("isPkgPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestCheckEnv(t *testing.T) {
	ok := map[string]string{
		"A":       "a b",
		"_X1":     `$HOME "q" \n`,
		"DB_URL":  "postgres://localhost:5432/db?x=1&y=$2",
		"UNICODE": "ünï",
		"EMPTY":   "",
	}
	for k, v := range ok {
		if err := checkEnv(k, v); err != nil {
			t.Errorf("checkEnv(%q, %q) = %v, want nil", k, v, err)
		}
	}
	bad := [][2]string{
		{"1A", "x"}, {"A-B", "x"}, {"A B", "x"}, {"", "x"}, {"A=B", "x"},
		{"A", "line\nnext"}, {"A", "tab\t"}, {"A", "del\x7f"}, {"A", "\xff"},
	}
	for _, kv := range bad {
		if err := checkEnv(kv[0], kv[1]); err == nil {
			t.Errorf("checkEnv(%q, %q) = nil, want an error", kv[0], kv[1])
		}
	}
}

// TestDockerEnvLine pins the escaping. Each value was checked to reach a
// container unchanged with a real image build when this was written.
func TestDockerEnvLine(t *testing.T) {
	for v, want := range map[string]string{
		"a b":              `ENV K="a b"` + "\n",
		"$HOME and ${X}":   `ENV K="\$HOME and \${X}"` + "\n",
		`say "hi"`:         `ENV K="say \"hi\""` + "\n",
		`C:\path\n`:        `ENV K="C:\\path\\n"` + "\n",
		"":                 `ENV K=""` + "\n",
		"x=1&y=$2#comment": `ENV K="x=1&y=\$2#comment"` + "\n",
	} {
		if got := dockerEnvLine("K", v); got != want {
			t.Errorf("dockerEnvLine(K, %q) = %q, want %q", v, got, want)
		}
	}
}

func TestEmitTaskRejectsUnsafeInputs(t *testing.T) {
	good := candidate{Kind: fixPair, Subject: "fix: thing", TestNames: []string{"TestThing"}, Pkgs: []string{"."}, TestFiles: []string{"thing_test.go"}}
	cases := map[string]struct {
		cand candidate
		env  map[string]string
	}{
		"test name":    {func() candidate { c := good; c.TestNames = []string{"Test'x'"}; return c }(), nil},
		"package path": {func() candidate { c := good; c.Pkgs = []string{"a;b"}; return c }(), nil},
		"test file":    {func() candidate { c := good; c.TestFiles = []string{"../escape_test.go"}; return c }(), nil},
		"fixture file": {func() candidate { c := good; c.FixtureFiles = []string{"../testdata/escape.txt"}; return c }(), nil},
		"env name":     {good, map[string]string{"A B": "x"}},
		"env value":    {good, map[string]string{"A": "x\ny"}},
	}
	for what, tc := range cases {
		// A task dir left by an earlier run must not survive a rejection.
		out := t.TempDir()
		stale := filepath.Join(out, tc.cand.id(), "tests")
		if err := os.MkdirAll(stale, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stale, "test.sh"), []byte("old\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := emitTask(out, "", "repo", "", tc.cand, tc.env); err == nil {
			t.Errorf("%s: emitTask accepted unsafe input", what)
		}
		if ents, _ := os.ReadDir(out); len(ents) != 0 {
			t.Errorf("%s: %d entries left in the suite after rejecting", what, len(ents))
		}
	}
}

func TestRvRunArgsMountsTaskFilesReadOnly(t *testing.T) {
	args := rvRunArgs("prospect-rvc-1", "prospect-rv-x", "/suite/task", "/tmp/logs", "/tmp/support", "true")
	joined := strings.Join(args, " ")
	for _, want := range []string{"--name prospect-rvc-1", "/suite/task/tests:/tests:ro", "/suite/task/solution:/solution:ro", "/tmp/logs:/logs ", "/tmp/support:/support:ro"} {
		if !strings.Contains(joined, want) {
			t.Errorf("rvRunArgs = %q, missing %q", joined, want)
		}
	}
	if joined := strings.Join(rvRunArgs("n", "t", "/suite/task", "/tmp/logs", "", "true"), " "); strings.Contains(joined, "/support") {
		t.Errorf("rvRunArgs without support files = %q, mounts /support", joined)
	}
}

func TestReverifyTrialPrivileges(t *testing.T) {
	for _, support := range []string{"", "/tmp/support"} {
		args := rvRunArgs("trial", "image", "/task", "/logs", support, "true")
		if i := slices.Index(args, "--security-opt=no-new-privileges"); i < 0 || i >= slices.Index(args, "image") {
			t.Errorf("missing no-new-privileges before image in %q", args)
		}
	}
}

func TestServiceRunArgs(t *testing.T) {
	svc := service{Name: "db", Image: "postgres:16", ContainerPort: 5432, Env: map[string]string{"POSTGRES_DB": "test"}}
	args, err := serviceRunArgs("prospect-db-1", 40000, svc)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.Index(args, "-p"); i < 0 || args[i+1] != "127.0.0.1:40000:5432" {
		t.Errorf("serviceRunArgs = %q, want the port published on 127.0.0.1 only", args)
	}
	if args[len(args)-1] != "postgres:16" {
		t.Errorf("serviceRunArgs = %q, want the image last", args)
	}
	for _, image := range []string{"--name", "-x", "postgres 16", "", "ghcr.io/x/y:1;z"} {
		svc.Image = image
		if _, err := serviceRunArgs("n", 1, svc); err == nil {
			t.Errorf("serviceRunArgs accepted image %q", image)
		}
	}
	for _, image := range []string{"postgres", "docker.io/library/redis:7-alpine", "ghcr.io/o/r@sha256:abc123"} {
		svc.Image = image
		if _, err := serviceRunArgs("n", 1, svc); err != nil {
			t.Errorf("serviceRunArgs rejected image %q: %v", image, err)
		}
	}
}

func TestMineRequiresAllowHostExec(t *testing.T) {
	out := filepath.Join(t.TempDir(), "suite")
	err := mine(mineConfig{Repo: t.TempDir(), Out: out, Env: map[string]string{}})
	if !errors.Is(err, errHostExec) {
		t.Fatalf("mine without AllowHostExec = %v, want errHostExec", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("mine created %s before refusing", out)
	}
}

// TestMineReemitStartsFromEmptyTaskDir re-mines into a suite where
// solution/overlay was replaced by a symlink; the second run must write a
// fresh task directory.
func TestMineReemitStartsFromEmptyTaskDir(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildFixtureRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	cfg := mineConfig{Repo: repo, Out: out, Env: map[string]string{}, AllowHostExec: true}
	if err := mine(cfg); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-clamp-negative-counts-to-zero")
	overlay := filepath.Join(task, "solution", "overlay")
	victim := t.TempDir()
	if err := os.RemoveAll(overlay); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, overlay); err != nil {
		t.Fatal(err)
	}
	if err := mine(cfg); err != nil {
		t.Fatal(err)
	}
	if ents, _ := os.ReadDir(victim); len(ents) != 0 {
		t.Errorf("re-emit wrote %d entries outside the task directory", len(ents))
	}
	if fi, err := os.Lstat(overlay); err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		t.Errorf("solution/overlay after re-emit: %v, %v; want a real directory", fi, err)
	}
}

// TestMineGradesOnlyRealTests mines a fix whose test file adds a benchmark,
// a helper with "Test" inside its name, and a raw string holding a line that
// looks like a test declaration. Only the real test may be graded. The run
// also passes an env value with a "$" to check the Dockerfile keeps it.
func TestMineGradesOnlyRealTests(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	root := filepath.Join(t.TempDir(), "realtests")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(date string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=Fixture Author", "GIT_AUTHOR_EMAIL=fixture@example.com",
			"GIT_COMMITTER_NAME=Fixture Author", "GIT_COMMITTER_EMAIL=fixture@example.com",
			"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	write("go.mod", "module example.com/realtests\n\ngo 1.24\n")
	write("double.go", "package realtests\n\nfunc Double(n int) int { return n }\n")
	run("", "init", "-q", "-b", "main")
	run("2026-02-01T10:00:00 +0000", "add", "-A")
	run("2026-02-01T10:00:00 +0000", "commit", "-q", "-m", "chore: init module")
	write("double.go", "package realtests\n\nfunc Double(n int) int { return 2 * n }\n")
	write("double_test.go", "package realtests\n\nimport \"testing\"\n\nconst sample = `\nfunc Test'quoted'(t *testing.T) {}\n`\n\nfunc newTestdataPath() string { return sample }\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Fatal(newTestdataPath())\n\t}\n}\n\nfunc BenchmarkDouble(b *testing.B) {\n\tfor i := 0; i < b.N; i++ {\n\t\tDouble(i)\n\t}\n}\n")
	run("2026-02-02T10:00:00 +0000", "add", "-A")
	run("2026-02-02T10:00:00 +0000", "commit", "-q", "-m", "fix: double the input")

	out := filepath.Join(t.TempDir(), "suite")
	if err := mine(mineConfig{Repo: root, Out: out, Env: map[string]string{"K": "a $b"}, AllowHostExec: true}); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(out, "fix-pr0-fix-double-the-input")
	m, err := loadMeta(task)
	if err != nil {
		t.Fatalf("task not emitted: %v", err)
	}
	if !slices.Equal(m.TestNames, []string{"TestDouble"}) {
		t.Errorf("test_names = %q, want [TestDouble]", m.TestNames)
	}
	testSh, err := os.ReadFile(filepath.Join(task, "tests", "test.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(testSh), "-run '^(TestDouble)$'") {
		t.Errorf("test.sh does not grade exactly TestDouble:\n%s", testSh)
	}
	df, err := os.ReadFile(filepath.Join(task, "environment", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(df), `ENV K="a \$b"`+"\n") {
		t.Errorf("Dockerfile does not quote the env value:\n%s", df)
	}
}

func TestMineRejectsUnsafeEnvFlag(t *testing.T) {
	out := filepath.Join(t.TempDir(), "suite")
	err := mine(mineConfig{Repo: t.TempDir(), Out: out, Env: map[string]string{"A": "x\ny"}, AllowHostExec: true})
	if err == nil || !strings.Contains(err.Error(), "--env") {
		t.Fatalf("mine with a newline in --env = %v, want an --env error", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("mine created %s before refusing", out)
	}
}

// TestCLIRefusesWithoutAllowHostExec runs the mine and build commands in a
// child process, because a usage error exits inside the command. The other
// CLI tests start the same child: with PROSPECT_TEST_CLI set it runs main.
func TestCLIRefusesWithoutAllowHostExec(t *testing.T) {
	if line, ok := os.LookupEnv("PROSPECT_TEST_CLI"); ok {
		if v := os.Getenv("PROSPECT_TEST_VERSION"); v != "" {
			readBuildInfo = func() (*debug.BuildInfo, bool) {
				return &debug.BuildInfo{Main: debug.Module{Version: v}}, true
			}
		}
		os.Args = []string{"prospect"}
		if line != "" {
			os.Args = append(os.Args, strings.Split(line, "\x1f")...)
		}
		main()
		os.Exit(0)
	}
	for _, sub := range []string{"mine", "build"} {
		out := filepath.Join(t.TempDir(), "suite")
		cmd := exec.Command(os.Args[0], "-test.run=^TestCLIRefusesWithoutAllowHostExec$")
		cmd.Env = append(os.Environ(), "PROSPECT_TEST_CLI="+strings.Join([]string{sub, t.TempDir(), "--out", out}, "\x1f"))
		msg, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(msg), "--allow-host-exec") {
			t.Errorf("%s without the flag: err %v, output %q; want exit 2 naming --allow-host-exec", sub, err, msg)
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Errorf("%s created %s before refusing", sub, out)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIRefusesWithoutAllowHostExec$")
	cmd.Env = append(os.Environ(), "PROSPECT_TEST_CLI="+strings.Join([]string{"mine", t.TempDir(), "--allow-host-exec", "--env", "A=x\ty"}, "\x1f"))
	msg, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(string(msg), "--env") {
		t.Errorf("mine with a tab in --env: err %v, output %q; want exit 2 naming --env", err, msg)
	}
}

func TestEnvFlagHelpSaysValuesAreStored(t *testing.T) {
	const want = "test env var KEY=VALUE (repeatable); stored in plain text in every task and in suite.json, never pass a secret"
	for _, sub := range []string{"mine", "build"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCLIRefusesWithoutAllowHostExec$")
		cmd.Env = append(os.Environ(), "PROSPECT_TEST_CLI="+sub+"\x1f-h")
		msg, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(msg), want) {
			t.Errorf("%s -h: err %v, output %q; want the --env help to say %q", sub, err, msg, want)
		}
	}
}
