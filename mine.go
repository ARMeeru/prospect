package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type mineConfig struct {
	Repo      string
	Since     string
	Limit     int
	Out       string
	Env       map[string]string
	ProbeOnly bool // discovery + compile probe only; no behavioral runs, no emission
	// AllowHostExec confirms that the user trusts the repository: mine builds
	// and runs its tests on this machine, as the user, with the user's env.
	AllowHostExec bool
	// BaseImage is the full image reference for the tasks' FROM line. When
	// empty, mine asks Docker Hub for the current digest of baseImageTag.
	BaseImage string
}

// errHostExec is returned when mine is asked to run without AllowHostExec.
var errHostExec = errors.New("mine builds and runs the repository's tests on this machine, as you, with your environment; only do that for a repository you trust and cloned yourself, and pass --allow-host-exec to confirm")

type resultRow struct {
	Kind     string `json:"kind"`
	Base     string `json:"base_sha"`
	Fix      string `json:"fix_sha"`
	Subject  string `json:"subject"`
	PR       int    `json:"pr"`
	Compiles bool   `json:"compiles"`
	BeforeOK bool   `json:"before_passes"`
	AfterOK  bool   `json:"after_passes"`
	Verified bool   `json:"verified"`
	Emitted  bool   `json:"emitted"`
	// BasePassing lists added tests that already pass on base. They are
	// still graded, as regression guards.
	BasePassing []string `json:"base_passing_tests,omitempty"`
	Skip        string   `json:"skip,omitempty"`
}

func mine(cfg mineConfig) error {
	if !cfg.AllowHostExec {
		return errHostExec
	}
	for _, k := range sortedKeys(cfg.Env) {
		if err := checkEnv(k, cfg.Env[k]); err != nil {
			return fmt.Errorf("--env: %w", err)
		}
	}
	repo, err := filepath.Abs(cfg.Repo)
	if err != nil {
		return err
	}
	if _, err := git(repo, "rev-parse", "HEAD"); err != nil {
		return fmt.Errorf("not a git repo: %s", cfg.Repo)
	}
	// Look up the base image before anything is emitted or written, so that a
	// failure leaves nothing behind. A probe emits no tasks and needs none.
	baseImage := cfg.BaseImage
	if baseImage == "" && !cfg.ProbeOnly {
		if baseImage, err = resolveBaseImage(); err != nil {
			return fmt.Errorf("resolve %s: %w; to skip the lookup, pass its digest with --base-image-digest sha256:...", baseImageTag, err)
		}
	}
	repoName := filepath.Base(repo)
	repoURL := publicRepoURL(strings.TrimSpace(must(git(repo, "config", "--get", "remote.origin.url"))))

	// Git fills a missing time from the local clock. Use the same explicit
	// cutoff for discovery and suite.json, leaving full timestamps alone.
	if day, err := time.Parse(time.DateOnly, cfg.Since); err == nil {
		cfg.Since = day.Format(time.RFC3339)
	}
	cands, err := discover(repo, cfg.Since, cfg.Limit)
	if err != nil {
		return err
	}
	mineable := 0
	for i := range cands {
		if cands[i].skipReason == "" {
			mineable++
		}
	}
	fmt.Printf("discovered %d candidates (%d mineable)\n", len(cands), mineable)

	ci, ciErr := parseCI(repo)
	if ciErr != nil {
		fmt.Printf("ci parse: %v (continuing without services)\n", ciErr)
	}
	if ci != nil {
		for _, k := range sortedKeys(ci.Env) {
			if err := checkEnv(k, ci.Env[k]); err != nil {
				fmt.Printf("ci env: skipping %v\n", err)
				delete(ci.Env, k)
			}
		}
	}
	var started *startedEnv
	if ci != nil && len(ci.Services) > 0 {
		st := &startedEnv{}
		// Remove the service containers on Ctrl-C too, also while they start.
		defer cleanupOnSignal(st)()
		if err := ci.startServices(st); err != nil {
			fmt.Printf("services: %s (continuing without)\n", printable(err.Error()))
		} else {
			started = st
			fmt.Printf("services up: %s\n", printable(ci.Source))
		}
	}

	finalEnv := map[string]string{}
	if ci != nil {
		for k, v := range ci.Env {
			finalEnv[k] = v
		}
	}
	for k, v := range cfg.Env {
		finalEnv[k] = v
	}
	if started != nil {
		for k, v := range started.Final {
			finalEnv[k] = v
		}
	}

	os.MkdirAll(cfg.Out, 0o755)
	if err := checkSuiteRoot(cfg.Out); err != nil {
		return err
	}
	mf, err := loadManifest(cfg.Out)
	if err != nil {
		return err
	}
	if mf == nil {
		mf = &suiteManifest{}
	}
	mf.Schema = manifestSchema
	if !cfg.ProbeOnly {
		// Only a task already here can keep an old FROM line, so look before
		// this run emits any. Without a base_image, an earlier run did not pin or
		// stopped before it saved suite.json.
		earlier, err := holdsTask(cfg.Out)
		if err != nil {
			return err
		}
		if earlier && mf.BaseImage != baseImage {
			// Quoted: suite.json may come from someone else.
			was := fmt.Sprintf("suite.json records base image %.100q", mf.BaseImage)
			if mf.BaseImage == "" {
				was = "no base image is recorded for the tasks already here"
			}
			fmt.Printf("warning: %s and this run uses %s; tasks this run does not emit again keep their old FROM line\n", was, baseImage)
		}
		mf.BaseImage = baseImage
	}
	mf.RepoName = repoName
	mf.RepoURL = repoURL
	mf.RepoPath = repo
	mf.Since = cfg.Since
	mf.Limit = cfg.Limit
	if len(cfg.Env) > 0 {
		mf.Env = cfg.Env
	}
	var rows []resultRow
	emitted := 0
	verified := 0
	compiled := 0
	usedPrefixes := make(map[string]bool)

	for i := range cands {
		cand := &cands[i]
		if cand.skipReason != "" {
			rows = append(rows, resultRow{Kind: string(cand.Kind), Base: cand.BaseSHA, Fix: cand.FixSHA, Subject: cand.Subject, PR: cand.PRNumber, Skip: cand.skipReason})
			continue
		}
		fmt.Printf("[%d/%d] %s %s\n", i+1, len(cands), cand.Kind, printable(cand.Subject))

		wtBase, cleanBase, err := worktreeAt(repo, cand.BaseSHA)
		if err != nil {
			cand.skipReason = "worktree: " + err.Error()
			rows = append(rows, resultRow{Subject: cand.Subject, Skip: cand.skipReason})
			continue
		}
		wtFix, cleanFix, err := worktreeAt(repo, cand.FixSHA)
		if err != nil {
			cleanBase()
			cand.skipReason = "worktree: " + err.Error()
			rows = append(rows, resultRow{Subject: cand.Subject, Skip: cand.skipReason})
			continue
		}

		row := resultRow{Kind: string(cand.Kind), Base: cand.BaseSHA, Fix: cand.FixSHA, Subject: cand.Subject, PR: cand.PRNumber}
		func() {
			defer cleanBase()
			defer cleanFix()
			if cand.Kind == fixPair {
				// Fixtures too, so the base fails because of the bug and
				// not because test data is missing.
				overlay := append(append([]string{}, cand.TestFiles...), cand.FixtureFiles...)
				if err := checkoutFiles(wtBase, cand.FixSHA, overlay); err != nil {
					row.Skip = "overlay: " + err.Error()
					return
				}
			}
			if ok, why := compileCheck(wtBase, cand.Pkgs); !ok {
				row.Skip = "compile-coupled: " + why
				return
			}
			row.Compiles = true
			compiled++
			if cfg.ProbeOnly {
				row.Skip = "probe-only"
				fmt.Printf("  probe-compile ✓\n")
				return
			}
			// verifier lint: reference tests asserting on error/message TEXT
			// reject semantically-correct fixes that word things differently
			// (the confirmed over-specific class). Nominate, don't reject.
			if flagged := lintMessageAssertions(repo, *cand); len(flagged) > 0 {
				cand.VerifierLint = flagged
				fmt.Printf("  lint: message-assertion tests in %s\n", printable(strings.Join(flagged, ", ")))
			}
			if failing, passing := splitBasePassing(wtBase, cand.Pkgs, cand.TestNames, finalEnv); len(passing) > 0 && len(failing) > 0 {
				cand.BasePassing, row.BasePassing = passing, passing
				fmt.Printf("  regression guards, already pass on base: %s\n", strings.Join(passing, ", "))
			}
			row.BeforeOK, _ = runGoTest(wtBase, cand.Pkgs, cand.TestNames, finalEnv)
			row.AfterOK, _ = runGoTest(wtFix, cand.Pkgs, cand.TestNames, finalEnv)
			row.Verified = !row.BeforeOK && row.AfterOK
			if row.Verified {
				verified++
				cand.BaseImage = baseImage
				cand.reserveID(usedPrefixes)
				path, err := emitTask(cfg.Out, repo, repoName, repoURL, *cand, finalEnv)
				if err != nil {
					fmt.Printf("  emit failed: %s\n", printable(err.Error()))
					row.Skip = "emit: " + err.Error()
					return
				}
				row.Emitted = true
				emitted++
				fmt.Printf("  ✓ verified → %s\n", filepath.Base(path))
			} else {
				why := "base passes (not fail-before)"
				if row.BeforeOK == false && row.AfterOK == false {
					why = "fix commit does not pass (env or flake)"
				}
				row.Skip = why
				fmt.Printf("  ✗ %s\n", why)
			}
		}()
		rows = append(rows, row)
	}

	if err := writeReports(cfg, repoName, rows, len(cands), mineable, compiled, verified, emitted); err != nil {
		return err
	}
	mf.setStage("mine", "ok", "", map[string]int{
		"candidates": len(cands), "mineable": mineable, "compiled": compiled,
		"verified": verified, "emitted": emitted,
	})
	if mf.Totals == nil {
		mf.Totals = map[string]int{}
	}
	mf.Totals["emitted"] = emitted
	if err := mf.save(cfg.Out); err != nil {
		return err
	}
	fmt.Printf("\nDone: %d candidates, %d compiled, %d verified, %d emitted → %s\n", len(cands), compiled, verified, emitted, cfg.Out)
	return nil
}

// splitBasePassing runs each test on base on its own and splits them into
// those that fail and those that already pass. A test that passes on base
// can't show the fix happened, but it still guards against wrong fixes. With
// a single test there is nothing to split; the combined base run decides.
func splitBasePassing(dir string, pkgs, names []string, env map[string]string) (failing, passing []string) {
	if len(names) < 2 {
		return names, nil
	}
	for _, n := range names {
		if ok, _ := runGoTest(dir, pkgs, []string{n}, env); ok {
			passing = append(passing, n)
		} else {
			failing = append(failing, n)
		}
	}
	return failing, passing
}

func writeReports(cfg mineConfig, repo string, rows []resultRow, total, mineable, compiled, verified, emitted int) error {
	rj, _ := json.MarshalIndent(rows, "", "  ")
	os.WriteFile(filepath.Join(cfg.Out, "results.json"), rj, 0o644)
	var b strings.Builder
	fmt.Fprintf(&b, "# prospect — %s\n\n", repo)
	fmt.Fprintf(&b, "| total | mineable | compiled | verified | emitted |\n|---|---|---|---|---|\n| %d | %d | %d | %d | %d |\n\n", total, mineable, compiled, verified, emitted)
	b.WriteString("| kind | pr | verified | note | subject |\n|---|---|---|---|---|\n")
	for _, r := range rows {
		note := r.Skip
		if r.Verified {
			note = "✓"
		}
		// The note and the subject come from the mined repository.
		fmt.Fprintf(&b, "| %s | %d | %t | %s | %s |\n", r.Kind, r.PR, r.Verified, printable(oneLine(note)), printable(oneLine(r.Subject)))
	}
	return os.WriteFile(filepath.Join(cfg.Out, "summary.md"), []byte(b.String()), 0o644)
}

// publicRepoURL turns the origin remote into the URL a suite records in
// suite.json and each task's source link. Userinfo, query and fragment are
// dropped, since a clone URL can carry a token or password there and the
// suite is meant to be shared. A remote that isn't a URL with a host, such as
// a local path, gives "".
func publicRepoURL(raw string) string {
	if strings.HasPrefix(raw, "git@") {
		raw = "https://" + strings.Replace(strings.TrimPrefix(raw, "git@"), ":", "/", 1)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return strings.TrimSuffix(strings.TrimRight(u.String(), "/"), ".git")
}

func must(s string, err error) string {
	if err != nil {
		return ""
	}
	return s
}
