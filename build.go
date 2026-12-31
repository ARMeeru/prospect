package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// buildStages is the fixed pipeline order.
var buildStages = []string{"mine", "reverify", "deleak", "issues", "dedup"}

type buildConfig struct {
	Repo      string
	Out       string
	Since     string
	Limit     int
	Public    bool
	Skip      map[string]bool
	Env       map[string]string
	Jobs      int
	Hunks     int
	IssueRepo string
	// AllowHostExec is passed to mine; see mineConfig.
	AllowHostExec bool
	// BaseImage is passed to mine; see mineConfig.
	BaseImage string
}

// runBuild executes mine → reverify → deleak → issues → dedup, recording
// every stage in suite.json. Stages after mine refuse to run when the
// manifest does not show mine ok (from this run or an earlier one).
// Unavailable tooling records a skip instead of failing the build: reverify
// needs Docker, issues needs an authenticated gh.
func runBuild(cfg buildConfig) error {
	if cfg.IssueRepo != "" {
		if err := validateIssueRepo(cfg.IssueRepo); err != nil {
			return err
		}
	}
	repo, err := filepath.Abs(cfg.Repo)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(cfg.Out)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	if err := checkSuiteRoot(out); err != nil {
		return err
	}
	mf, err := loadManifest(out)
	if err != nil {
		return err
	}
	if mf == nil {
		mf = &suiteManifest{Schema: manifestSchema, RepoName: filepath.Base(repo)}
	}
	mf.RepoPath = repo
	mf.Public = cfg.Public
	if err := mf.save(out); err != nil {
		return err
	}

	stageOK := func(name string) bool {
		m, _ := loadManifest(out)
		if m == nil {
			return false
		}
		st := m.stage(name)
		return st != nil && st.Status == "ok"
	}
	// A build that resumes from mined tasks keeps the record of every stage
	// that already ran on them, with the version that ran it. After a new
	// mine run those records are out of date.
	resumed := cfg.Skip["mine"] && stageOK("mine")
	skipStage := func(name, note string) {
		if resumed && stageOK(name) {
			fmt.Printf("-- %s skipped: %s (keeping the earlier result)\n", name, note)
			return
		}
		recordStage(out, name, "skipped", note, nil)
		fmt.Printf("-- %s skipped: %s\n", name, note)
	}

	for _, name := range buildStages {
		if cfg.Skip[name] {
			skipStage(name, "skipped by --skip")
			continue
		}
		if name != "mine" && !stageOK("mine") {
			skipStage(name, "prerequisite mine not satisfied")
			continue
		}
		fmt.Printf("== %s\n", name)
		var err error
		switch name {
		case "mine":
			err = mine(mineConfig{Repo: repo, Since: cfg.Since, Limit: cfg.Limit, Out: out, Env: cfg.Env, AllowHostExec: cfg.AllowHostExec, BaseImage: cfg.BaseImage})
		case "reverify":
			if dockerOK() != nil {
				skipStage(name, "docker unavailable")
				continue
			}
			pub := map[string]bool{}
			if cfg.Public {
				pub[filepath.Clean(out)] = true
			}
			err = runReverify([]string{out}, cfg.Jobs, pub, cfg.Hunks)
		case "deleak":
			err = runDeleak(out, repo, repoDisplayName(out))
		case "issues":
			if cfg.IssueRepo == "" {
				skipStage(name, "no --issue-repo supplied")
				continue
			}
			if ghAuthOK() != nil {
				skipStage(name, "gh not authenticated")
				continue
			}
			err = runIssues(out, cfg.IssueRepo)
		case "dedup":
			err = runDedup(out)
		}
		if err != nil {
			recordStage(out, name, "failed", err.Error(), nil)
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	if mf, _ := loadManifest(out); mf != nil {
		if mf.Totals == nil {
			mf.Totals = map[string]int{}
		}
		if st := mf.stage("dedup"); st != nil && st.Status == "ok" {
			mf.Totals["instances"] = st.Counts["instances"]
			mf.Totals["clusters"] = st.Counts["clusters"]
		}
		if err := mf.save(out); err != nil {
			return err
		}
	}
	cut, err := cutInstructions(out)
	if err != nil {
		return err
	}
	if len(cut) > 0 {
		fmt.Printf("text cut at %d bytes, so the instruction may lack something the tests check:\n  %s\n", instructionBodyLimit, strings.Join(cut, "\n  "))
	}
	fmt.Printf("build complete → %s\n", out)
	return nil
}

// cutInstructions returns the names of the tasks in root whose commit message
// or issue text was cut.
func cutInstructions(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m, err := loadMeta(filepath.Join(root, e.Name()))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if m.InstructionCut {
			names = append(names, printable(e.Name()))
		}
	}
	return names, nil
}

// ghAuthOK reports whether the gh CLI is present and authenticated.
func ghAuthOK() error {
	return exec.Command("gh", "auth", "status", "--hostname", "github.com").Run()
}
