package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// realResolveBaseImage is what mine calls outside tests.
var realResolveBaseImage = resolveBaseImage

// TestMain keeps every mine run in this package off the network. The stub
// returns the plain tag, which is what the golden files hold.
func TestMain(m *testing.M) {
	resolveBaseImage = func() (string, error) { return "golang:1.26-alpine", nil }
	os.Exit(m.Run())
}

var (
	digestA = "sha256:" + strings.Repeat("0123456789abcdef", 4)
	digestB = "sha256:" + strings.Repeat("fedcba9876543210", 4)
	pinnedA = "golang:1.26-alpine@" + digestA
	pinnedB = "golang:1.26-alpine@" + digestB
)

const (
	hubTokenURL    = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/golang:pull"
	hubManifestURL = "https://registry-1.docker.io/v2/library/golang/manifests/1.26-alpine"
	ociIndex       = "application/vnd.oci.image.index.v1+json"
	dockerList     = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// stubResolve replaces the base image lookup for one test and counts calls.
func stubResolve(t *testing.T, image string, err error) *int {
	t.Helper()
	calls := new(int)
	old := resolveBaseImage
	resolveBaseImage = func() (string, error) { *calls++; return image, err }
	t.Cleanup(func() { resolveBaseImage = old })
	return calls
}

// noLookup fails the test if anything asks for the base image.
func noLookup(t *testing.T) {
	t.Helper()
	old := resolveBaseImage
	resolveBaseImage = func() (string, error) {
		t.Error("the base image was looked up")
		return "", errors.New("unexpected lookup")
	}
	t.Cleanup(func() { resolveBaseImage = old })
}

type hubRequest struct {
	method, url string
	header      http.Header
	deadline    time.Time
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fakeHub sends requests for the two Docker Hub hosts to local handlers and
// fails any other host, so the real URLs are exercised without the network.
func fakeHub(t *testing.T, token, manifest http.HandlerFunc) *[]hubRequest {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			token(w, r)
		} else {
			manifest(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	var seen []hubRequest
	base := http.DefaultTransport
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		deadline, _ := r.Context().Deadline()
		seen = append(seen, hubRequest{r.Method, r.URL.String(), r.Header.Clone(), deadline})
		if r.URL.Host != "auth.docker.io" && r.URL.Host != "registry-1.docker.io" {
			return nil, errors.New("unexpected host " + r.URL.Host)
		}
		fwd := r.Clone(r.Context())
		fwd.URL.Scheme, fwd.URL.Host, fwd.Host = "http", strings.TrimPrefix(srv.URL, "http://"), ""
		return base.RoundTrip(fwd)
	})
	t.Cleanup(func() { http.DefaultTransport = base })
	return &seen
}

func goodToken(w http.ResponseWriter, _ *http.Request) {
	io.WriteString(w, `{"token":"anon-token","access_token":"anon-token","expires_in":300}`)
}

func manifestReply(mediaType, digest string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", mediaType)
		if digest != "" {
			w.Header().Set("Docker-Content-Digest", digest)
		}
	}
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		// A digest on a failed request must not be used.
		w.Header().Set("Content-Type", ociIndex)
		w.Header().Set("Docker-Content-Digest", digestA)
		w.WriteHeader(code)
		io.WriteString(w, `{"token":"anon-token"}`)
	}
}

func TestLookupBaseImage(t *testing.T) {
	for name, mediaType := range map[string]string{"OCI index": ociIndex, "Docker manifest list": dockerList} {
		t.Run(name, func(t *testing.T) {
			seen := fakeHub(t, goodToken, manifestReply(mediaType, digestA))
			start := time.Now()
			got, err := realResolveBaseImage()
			if err != nil || got != pinnedA {
				t.Fatalf("lookup = %q, %v; want %q", got, err, pinnedA)
			}
			if len(*seen) != 2 {
				t.Fatalf("requests = %+v, want a token and a manifest request", *seen)
			}
			tok, man := (*seen)[0], (*seen)[1]
			if tok.method != "GET" || tok.url != hubTokenURL {
				t.Errorf("token request = %s %s", tok.method, tok.url)
			}
			if len(tok.header) != 0 {
				t.Errorf("token request carries headers %v, want an anonymous request", tok.header)
			}
			if man.method != "HEAD" || man.url != hubManifestURL {
				t.Errorf("manifest request = %s %s", man.method, man.url)
			}
			if len(man.header) != 2 || man.header.Get("Authorization") != "Bearer anon-token" {
				t.Errorf("manifest headers = %v, want only Accept and the anonymous token", man.header)
			}
			for _, want := range []string{ociIndex, dockerList} {
				if !strings.Contains(man.header.Get("Accept"), want) {
					t.Errorf("Accept = %q, want it to list %s", man.header.Get("Accept"), want)
				}
			}
			// One 15 second limit for both requests together.
			if d := tok.deadline.Sub(start); d < 14*time.Second || d > 16*time.Second {
				t.Errorf("token request deadline is %v after the start, want 15s", d)
			}
			if !man.deadline.Equal(tok.deadline) {
				t.Errorf("manifest deadline %v differs from token deadline %v", man.deadline, tok.deadline)
			}
		})
	}
}

func TestLookupBaseImageFailures(t *testing.T) {
	hex := strings.TrimPrefix(digestA, "sha256:")
	// A header folded onto a second line reaches the client as one value.
	folded := func(w http.ResponseWriter, _ *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: " + ociIndex + "\r\nDocker-Content-Digest: " + digestA + "\r\n RUN echo evil\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		buf.Flush()
	}
	bigToken := func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"padding":"`+strings.Repeat("x", 100<<10)+`","token":"anon-token"}`)
	}
	body := func(s string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, s) }
	}
	good := manifestReply(ociIndex, digestA)
	cases := []struct {
		name            string
		token, manifest http.HandlerFunc
		want            string
	}{
		{"token 401", status(401), good, "401"},
		{"token 500", status(500), good, "500"},
		{"token not JSON", body("<html>"), good, "token"},
		{"no token", body(`{}`), good, "no token"},
		{"token response too large", bigToken, good, "token"},
		{"manifest 404", goodToken, status(404), "404"},
		{"manifest 429", goodToken, status(429), "429"},
		{"no digest header", goodToken, manifestReply(ociIndex, ""), "digest"},
		{"uppercase", goodToken, manifestReply(ociIndex, "sha256:"+strings.ToUpper(hex)), "digest"},
		{"short", goodToken, manifestReply(ociIndex, "sha256:"+hex[1:]), "digest"},
		{"long", goodToken, manifestReply(ociIndex, digestA+"0"), "digest"},
		{"other algorithm", goodToken, manifestReply(ociIndex, "sha512:"+hex), "digest"},
		{"no algorithm", goodToken, manifestReply(ociIndex, hex), "digest"},
		{"trailing text", goodToken, manifestReply(ociIndex, digestA+"\nRUN echo evil"), "digest"},
		{"second line", goodToken, folded, "digest"},
		{"OCI image manifest", goodToken, manifestReply("application/vnd.oci.image.manifest.v1+json", digestA), "manifest.v1"},
		{"Docker image manifest", goodToken, manifestReply("application/vnd.docker.distribution.manifest.v2+json", digestA), "manifest.v2"},
		{"schema 1 manifest", goodToken, manifestReply("application/vnd.docker.distribution.manifest.v1+prettyjws", digestA), "prettyjws"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fakeHub(t, tc.token, tc.manifest)
			got, err := realResolveBaseImage()
			if err == nil || got != "" || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("lookup = %q, %v; want an error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestLookupBaseImageTimesOut(t *testing.T) {
	var release chan struct{}
	hang := func(next http.HandlerFunc, stall func(http.ResponseWriter)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if stall != nil {
				stall(w)
			}
			// Answer in the end, so a lookup without a limit fails the test
			// instead of hanging it.
			select {
			case <-release:
			case <-time.After(3 * time.Second):
			}
			next(w, r)
		}
	}
	startBody := func(w http.ResponseWriter) {
		io.WriteString(w, `{"token":`)
		w.(http.Flusher).Flush()
	}
	good := manifestReply(ociIndex, digestA)
	for name, h := range map[string][2]http.HandlerFunc{
		"token":      {hang(goodToken, nil), good},
		"token body": {hang(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `"t"}`) }, startBody), good},
		"manifest":   {goodToken, hang(good, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			release = make(chan struct{})
			fakeHub(t, h[0], h[1])
			t.Cleanup(func() { close(release) })
			got, err := lookupBaseImage(100 * time.Millisecond)
			if !errors.Is(err, context.DeadlineExceeded) || got != "" {
				t.Errorf("lookup = %q, %v; want the deadline to pass", got, err)
			}
		})
	}
}

func TestIsImageDigest(t *testing.T) {
	if !isImageDigest(digestA) {
		t.Errorf("refused %q", digestA)
	}
	for _, bad := range []string{
		"", digestA + "\n", "\n" + digestA, digestA + " ", " " + digestA,
		digestA + "\nRUN echo evil", "x" + digestA, digestA + "a", digestA[:len(digestA)-1],
		"sha256:" + strings.Repeat("A", 64), "sha256:" + strings.Repeat("g", 64), pinnedA,
	} {
		if isImageDigest(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

// pinnedTasks checks that every task under root starts FROM image and returns
// how many there are.
func pinnedTasks(t *testing.T, root, image string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "*", "environment", "Dockerfile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if first, _, _ := strings.Cut(mustRead(t, f), "\n"); first != "FROM "+image {
			t.Errorf("%s starts %q, want FROM %s", f, first, image)
		}
	}
	return len(files)
}

func recordedBaseImage(t *testing.T, root string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(mustRead(t, filepath.Join(root, "suite.json"))), &m); err != nil {
		t.Fatal(err)
	}
	s, _ := m["base_image"].(string)
	return s
}

func TestMinePinsBaseImage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildFixtureRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	calls := stubResolve(t, pinnedA, nil)
	if err := mine(mineConfig{Repo: repo, Out: out, Env: map[string]string{}, AllowHostExec: true}); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Errorf("base image looked up %d times, want once", *calls)
	}
	if n := pinnedTasks(t, out, pinnedA); n != 3 {
		t.Errorf("%d tasks, want 3", n)
	}
	if got := recordedBaseImage(t, out); got != pinnedA {
		t.Errorf("base_image = %q, want %q", got, pinnedA)
	}
}

func TestMineLookupFailureWritesNothing(t *testing.T) {
	out := filepath.Join(t.TempDir(), "suite")
	boom := errors.New("registry is down")
	stubResolve(t, "", boom)
	err := mine(mineConfig{Repo: buildUnreadAssetRepo(t), Out: out, Env: map[string]string{}, AllowHostExec: true})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "--base-image-digest sha256:") {
		t.Errorf("mine = %v, want the lookup error and how to pass the digest", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("mine created %s", out)
	}
}

func TestMineBaseImageSkipsLookup(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	noLookup(t)
	out := filepath.Join(t.TempDir(), "suite")
	image := "mirror.example/golang:1.26-alpine@" + digestB
	if err := mine(mineConfig{Repo: buildUnreadAssetRepo(t), Out: out, Env: map[string]string{}, AllowHostExec: true, BaseImage: image}); err != nil {
		t.Fatal(err)
	}
	if n := pinnedTasks(t, out, image); n != 1 {
		t.Errorf("%d tasks, want 1", n)
	}
	if got := recordedBaseImage(t, out); got != image {
		t.Errorf("base_image = %q, want %q", got, image)
	}
}

func TestProbeOnlyLeavesBaseImageAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build subprocesses")
	}
	noLookup(t)
	repo := buildUnreadAssetRepo(t)

	fresh := filepath.Join(t.TempDir(), "suite")
	if err := cmdMine([]string{repo, "--probe-only", "--allow-host-exec", "--out", fresh}); err != nil {
		t.Fatal(err)
	}
	if got := recordedBaseImage(t, fresh); got != "" {
		t.Errorf("base_image = %q after a probe, want none", got)
	}

	used := t.TempDir()
	if err := (&suiteManifest{Schema: manifestSchema, BaseImage: pinnedA}).save(used); err != nil {
		t.Fatal(err)
	}
	printed := captureStdout(t, func() {
		for _, image := range []string{"", pinnedB} {
			if err := mine(mineConfig{Repo: repo, Out: used, Env: map[string]string{}, AllowHostExec: true, ProbeOnly: true, BaseImage: image}); err != nil {
				t.Fatal(err)
			}
		}
	})
	if got := recordedBaseImage(t, used); got != pinnedA {
		t.Errorf("base_image = %q after a probe, want %q kept", got, pinnedA)
	}
	if strings.Contains(printed, "warning") {
		t.Errorf("probe warned:\n%s", printed)
	}
}

func captureStdout(t *testing.T, run func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = old }()
	run()
	return mustRead(t, f.Name())
}

// mineWarnings mines with cfg and returns the warning lines it printed.
func mineWarnings(t *testing.T, cfg mineConfig) (warnings []string) {
	t.Helper()
	cfg.Env, cfg.AllowHostExec = map[string]string{}, true
	printed := captureStdout(t, func() {
		if err := mine(cfg); err != nil {
			t.Fatal(err)
		}
	})
	for _, line := range strings.Split(printed, "\n") {
		if strings.HasPrefix(line, "warning:") {
			warnings = append(warnings, line)
		}
	}
	return warnings
}

func TestRemineWarnsOnDifferentBaseImage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildUnreadAssetRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	run := func(image string) []string {
		return mineWarnings(t, mineConfig{Repo: repo, Out: out, BaseImage: image})
	}
	if w := run(pinnedA); len(w) != 0 {
		t.Errorf("first mine warned: %q", w)
	}
	if w := run(pinnedA); len(w) != 0 {
		t.Errorf("re-mine with the same image warned: %q", w)
	}
	if w := run(pinnedB); len(w) != 1 || !strings.Contains(w[0], pinnedA) || !strings.Contains(w[0], pinnedB) {
		t.Errorf("re-mine with another image printed %q, want one warning naming both", w)
	}
	if got := recordedBaseImage(t, out); got != pinnedB {
		t.Errorf("base_image = %q, want %q", got, pinnedB)
	}
}

// suiteWith writes a suite.json recording base, with the count an earlier run
// that emitted one task leaves. The directory name holds glob characters.
func suiteWith(t *testing.T, base string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "suite[1]*")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &suiteManifest{Schema: manifestSchema, BaseImage: base, Totals: map[string]int{"emitted": 1}}
	if err := m.save(out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRemineWarnsOnUnpinnedSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build subprocesses")
	}
	repo := buildUnreadAssetRepo(t)
	for name, probe := range map[string]bool{"as mined": false, "after a probe": true} {
		t.Run(name, func(t *testing.T) {
			// A suite from a build that did not pin: a task and no base_image.
			out := suiteWith(t, "")
			writeRVTask(t, out, "task-a", &Meta{Schema: metaSchema, InstanceID: "task-a", Base: testSHA, Fix: testSHA})
			if probe {
				mineWarnings(t, mineConfig{Repo: repo, Out: out, ProbeOnly: true})
			}
			// The filter leaves this run nothing to emit, so the old task stays.
			w := mineWarnings(t, mineConfig{Repo: repo, Out: out, Since: "2030-01-01", BaseImage: pinnedA})
			if len(w) != 1 || !strings.Contains(w[0], "no base image is recorded") || !strings.Contains(w[0], pinnedA) || strings.Contains(w[0], "records base image") {
				t.Errorf("re-mine of an unpinned suite printed %q, want one warning saying so and naming %s", w, pinnedA)
			}
		})
	}
}

// suite.json may come from someone else, so what it records must not reach the
// terminal as is.
func TestRemineWarningQuotesRecordedBaseImage(t *testing.T) {
	repo := buildUnreadAssetRepo(t)
	for name, tc := range map[string]struct{ recorded, shown string }{
		"control characters": {"evil\n\x1b[31mRED\x1b[0m", `"evil\n\x1b[31mRED\x1b[0m"`},
		"too long":           {strings.Repeat("x", 500), `"` + strings.Repeat("x", 100) + `"`},
	} {
		t.Run(name, func(t *testing.T) {
			out := suiteWith(t, tc.recorded)
			writeRVTask(t, out, "task-a", &Meta{Schema: metaSchema, InstanceID: "task-a", Base: testSHA, Fix: testSHA})
			printed := captureStdout(t, func() {
				if err := mine(mineConfig{Repo: repo, Out: out, Env: map[string]string{}, AllowHostExec: true, Since: "2030-01-01", BaseImage: pinnedA}); err != nil {
					t.Fatal(err)
				}
			})
			if strings.IndexFunc(printed, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) >= 0 {
				t.Errorf("printed a raw control character: %q", printed)
			}
			want := "\nwarning: suite.json records base image " + tc.shown + " and this run uses " + pinnedA + ";"
			if strings.Count(printed, "warning:") != 1 || !strings.Contains(printed, want) {
				t.Errorf("printed %q, want one warning line containing %q", printed, want)
			}
		})
	}
}

func TestRemineDoesNotWarnWhenNoTaskIsLeft(t *testing.T) {
	repo := buildUnreadAssetRepo(t)
	for name, base := range map[string]string{"another image recorded": pinnedB, "no image recorded": ""} {
		t.Run(name, func(t *testing.T) {
			out := suiteWith(t, base)
			// Neither of these is a task.
			writeTree(t, out, map[string]string{"results.json": "[]", "notes/readme.txt": "x\n"})
			w := mineWarnings(t, mineConfig{Repo: repo, Out: out, Since: "2030-01-01", BaseImage: pinnedA})
			if len(w) != 0 {
				t.Errorf("warned with no task left: %q", w)
			}
			if got := recordedBaseImage(t, out); got != pinnedA {
				t.Errorf("base_image = %q, want %q", got, pinnedA)
			}
		})
	}
}

func TestRemineDoesNotWarnWithoutEarlierTasks(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildUnreadAssetRepo(t)
	// Each of these leaves a suite.json with no base_image and no task.
	for name, leave := range map[string]func(t *testing.T, out string){
		"probe": func(t *testing.T, out string) {
			mineWarnings(t, mineConfig{Repo: repo, Out: out, ProbeOnly: true})
		},
		"failed lookup in build": func(t *testing.T, out string) {
			stubResolve(t, "", errors.New("registry is down"))
			if err := runBuild(buildConfig{Repo: repo, Out: out, Jobs: 1, AllowHostExec: true, Env: map[string]string{}}); err == nil {
				t.Fatal("build succeeded without a base image")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "suite")
			leave(t, out)
			if got := recordedBaseImage(t, out); got != "" {
				t.Fatalf("precondition: base_image = %q", got)
			}
			if w := mineWarnings(t, mineConfig{Repo: repo, Out: out, BaseImage: pinnedA}); len(w) != 0 {
				t.Errorf("first mine that emits a task warned: %q", w)
			}
		})
	}
}

func TestBaseImageDigestFlag(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	noLookup(t)
	repo := buildUnreadAssetRepo(t)
	commands := map[string]struct {
		run  func([]string) error
		rest []string
	}{
		"mine":  {cmdMine, nil},
		"build": {cmdBuild, []string{"--skip", "reverify,deleak,dedup"}},
	}
	for name, c := range commands {
		for _, order := range []string{"before", "after"} {
			t.Run(name+"/"+order, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "suite")
				flag := []string{"--base-image-digest", digestA}
				args := slices.Concat([]string{repo, "--allow-host-exec", "--out", out}, c.rest)
				if order == "before" {
					args = slices.Concat(flag, args)
				} else {
					args = slices.Concat(args, flag)
				}
				if err := c.run(args); err != nil {
					t.Fatal(err)
				}
				if n := pinnedTasks(t, out, pinnedA); n != 1 {
					t.Errorf("%d tasks, want 1", n)
				}
				if got := recordedBaseImage(t, out); got != pinnedA {
					t.Errorf("base_image = %q, want %q", got, pinnedA)
				}
			})
		}
	}
}

// cliCommand is prospect with args, run in a child process, because a usage
// error exits inside the command. See TestCLIRefusesWithoutAllowHostExec.
func cliCommand(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIRefusesWithoutAllowHostExec$")
	cmd.Env = append(os.Environ(), "PROSPECT_TEST_CLI="+strings.Join(args, "\x1f"))
	return cmd
}

// runCLI runs a command with stdout and stderr in one string.
func runCLI(args ...string) (output string, exit int, err error) {
	msg, err := cliCommand(args...).CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(msg), ee.ExitCode(), nil
	}
	return string(msg), 0, err
}

func TestBaseImageDigestFlagRefusesBadValues(t *testing.T) {
	// A real repository, so that an accepted value would get as far as a task.
	repo := buildUnreadAssetRepo(t)
	for _, value := range []string{
		"", "latest", digestA + "\n", digestA + "\nRUN echo evil",
		strings.ToUpper(digestA), digestA[:len(digestA)-1], pinnedA,
	} {
		for _, sub := range []string{"mine", "build"} {
			out := filepath.Join(t.TempDir(), "suite")
			msg, exit, err := runCLI(sub, repo, "--allow-host-exec", "--out", out, "--base-image-digest", value)
			if err != nil || exit != 2 || !strings.Contains(msg, "base-image-digest") {
				t.Errorf("%s with %q: exit %d, %v, output %q; want exit 2 naming the flag", sub, value, exit, err, msg)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("%s with %q: created %s before refusing", sub, value, out)
			}
		}
	}
}

func TestBaseImageDigestFlagHelp(t *testing.T) {
	for _, sub := range []string{"mine", "build"} {
		msg, exit, err := runCLI(sub, "-h")
		if err != nil || exit != 0 || !strings.Contains(msg, baseImageDigestHelp) {
			t.Errorf("%s -h: exit %d, %v, output %q; want %q", sub, exit, err, msg, baseImageDigestHelp)
		}
	}
}

func TestBuildPinsBaseImage(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go build/test subprocesses")
	}
	repo := buildUnreadAssetRepo(t)
	out := filepath.Join(t.TempDir(), "suite")
	calls := stubResolve(t, pinnedA, nil)
	cfg := buildConfig{Repo: repo, Out: out, Jobs: 1, AllowHostExec: true, Skip: map[string]bool{"reverify": true}, Env: map[string]string{}}
	if err := runBuild(cfg); err != nil {
		t.Fatal(err)
	}
	if n := pinnedTasks(t, out, pinnedA); n != 1 || *calls != 1 {
		t.Errorf("%d tasks and %d lookups, want 1 and 1", n, *calls)
	}
	// The stages after mine rewrite suite.json.
	if got := recordedBaseImage(t, out); got != pinnedA {
		t.Errorf("base_image = %q, want %q", got, pinnedA)
	}

	noLookup(t)
	cfg.Skip["mine"] = true
	if err := runBuild(cfg); err != nil {
		t.Fatal(err)
	}
	if got := recordedBaseImage(t, out); got != pinnedA {
		t.Errorf("base_image = %q after build without mine, want %q", got, pinnedA)
	}
}

func TestBuildStopsOnLookupFailure(t *testing.T) {
	out := filepath.Join(t.TempDir(), "suite")
	boom := errors.New("registry is down")
	stubResolve(t, "", boom)
	err := runBuild(buildConfig{Repo: buildUnreadAssetRepo(t), Out: out, Jobs: 1, AllowHostExec: true, Env: map[string]string{}})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "--base-image-digest sha256:") {
		t.Errorf("build = %v, want the lookup error and how to pass the digest", err)
	}
	if n := pinnedTasks(t, out, ""); n != 0 {
		t.Errorf("%d tasks emitted", n)
	}
	mf, err := loadManifest(out)
	if err != nil || mf == nil || mf.stage("mine") == nil || mf.stage("mine").Status != "failed" || mf.BaseImage != "" {
		t.Errorf("suite.json = %+v, %v; want mine failed and no base image", mf, err)
	}
}

func TestSuiteWithoutBaseImageStaysWithoutOne(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "suite.json"), `{"schema":1,"repo_name":"old","public":false,"stages":[{"name":"mine","status":"ok"}]}`)
	writeRVTask(t, root, "task-a", &Meta{Schema: metaSchema, InstanceID: "task-a", Base: testSHA, Fix: testSHA})
	if err := runDedup(root); err != nil {
		t.Fatal(err)
	}
	mf, err := loadManifest(root)
	if err != nil || mf == nil || mf.stage("dedup") == nil || mf.BaseImage != "" {
		t.Fatalf("suite.json = %+v, %v", mf, err)
	}
	if raw := mustRead(t, filepath.Join(root, "suite.json")); strings.Contains(raw, "base_image") {
		t.Errorf("a stage added base_image:\n%s", raw)
	}
}

// TestReverifyPinnedBaseImageBuilds asks Docker Hub for the digest and builds
// from the answer. It needs the network and Docker.
func TestReverifyPinnedBaseImageBuilds(t *testing.T) {
	if os.Getenv("PROSPECT_DOCKER_TESTS") != "1" {
		t.Skip("set PROSPECT_DOCKER_TESTS=1 to run container re-verification")
	}
	start := time.Now()
	image, err := realResolveBaseImage()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("resolved %s in %v", image, time.Since(start).Round(time.Millisecond))
	digest, ok := strings.CutPrefix(image, "golang:1.26-alpine@")
	if !ok || !isImageDigest(digest) {
		t.Fatalf("image = %q, want golang:1.26-alpine@sha256:...", image)
	}
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "Dockerfile"), "FROM "+image+"\nRUN go version > /built-from-pinned-base\n")
	out, err := exec.Command("docker", "build", "--rm", "-q", dir).Output()
	if err != nil {
		var ee *exec.ExitError
		errors.As(err, &ee)
		t.Fatalf("docker build: %v: %s", err, ee.Stderr)
	}
	lines := strings.Fields(string(out))
	if len(lines) == 0 {
		t.Fatal("docker build printed no image ID")
	}
	t.Cleanup(func() { exec.Command("docker", "rmi", lines[len(lines)-1]).Run() })
}
