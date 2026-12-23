package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const usageLine = "usage: prospect <build|mine|reverify|deleak|issues|dedup|audit|migrate|score> ..."

// commands maps subcommand names to their entry points. Usage errors print
// and exit 2 inside the command; runtime errors return and exit 1 in main.
var commands = map[string]func(args []string) error{
	"build":    cmdBuild,
	"mine":     cmdMine,
	"reverify": cmdReverify,
	"deleak":   cmdDeleak,
	"issues":   cmdIssues,
	"dedup":    cmdDedup,
	"audit":    cmdAudit,
	"migrate":  cmdMigrate,
	"score":    cmdScore,
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usageLine)
		os.Exit(2)
	}
	cmd, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, usageLine)
		os.Exit(2)
	}
	if err := cmd(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// parseHoisted parses flags that may appear before or after positional
// arguments (flag.Parse stops at the first non-flag argument, so flags are
// hoisted in front). valueFlags names the flags that consume the following
// argument; boolean flags and -flag=value forms never do. Returns the
// positional arguments.
func parseHoisted(fs *flag.FlagSet, args []string, valueFlags map[string]bool) []string {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") && a != "--" {
			name := strings.TrimLeft(a, "-")
			takesValue := !strings.Contains(name, "=") && valueFlags[name]
			if takesValue && i+1 < len(args) {
				fs.Parse([]string{a, args[i+1]})
				i++
			} else {
				fs.Parse([]string{a})
			}
			continue
		}
		pos = append(pos, a)
	}
	fs.Parse(pos)
	return fs.Args()
}

const envHelp = "test env var KEY=VALUE (repeatable); stored in plain text in every task and in suite.json, never pass a secret"

const baseImageDigestHelp = "sha256:<64 hex> digest of golang:1.26-alpine to build tasks from; without it mine asks Docker Hub"

// digestFlag is a --base-image-digest value. Parsing refuses anything that is
// not a digest, an empty string included, before the command does any work.
type digestFlag string

func (d *digestFlag) String() string { return string(*d) }

func (d *digestFlag) Set(v string) error {
	if !isImageDigest(v) {
		return errors.New("want sha256: followed by 64 lowercase hex characters")
	}
	*d = digestFlag(v)
	return nil
}

// image returns the full reference for mineConfig.BaseImage, or "" when the
// flag was not given.
func (d digestFlag) image() string {
	if d == "" {
		return ""
	}
	return baseImageTag + "@" + string(d)
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	out := fs.String("out", "", "output directory for the task suite")
	since := fs.String("since", "", "only commits after this date (YYYY-MM-DD)")
	limit := fs.Int("limit", 0, "max test-touching commits to examine (0 = all)")
	public := fs.Bool("public", false, "origin is public (open-book); recorded in instance metadata")
	issueRepo := fs.String("issue-repo", "", issueRepoHelp)
	skip := fs.String("skip", "", "comma-separated stages to skip (mine,reverify,deleak,issues,dedup)")
	jobs := fs.Int("jobs", 2, "concurrent reverify builds/trials")
	allowHostExec := fs.Bool("allow-host-exec", false, "confirm the repo is trusted: mine runs its build and tests on this machine")
	var envs kvList
	fs.Var(&envs, "env", envHelp)
	var baseDigest digestFlag
	fs.Var(&baseDigest, "base-image-digest", baseImageDigestHelp)
	pos := parseHoisted(fs, args, map[string]bool{"out": true, "since": true, "limit": true, "skip": true, "jobs": true, "env": true, "issue-repo": true, "base-image-digest": true})
	if len(pos) < 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: prospect build <repo> --out <dir> --allow-host-exec [--since DATE] [--limit N] [--public] [--issue-repo OWNER/REPO] [--skip stage,...] [--env KEY=VALUE]... [--base-image-digest sha256:...]")
		os.Exit(2)
	}
	skips := map[string]bool{}
	for _, s := range strings.Split(*skip, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		known := false
		for _, st := range buildStages {
			if s == st {
				known = true
				break
			}
		}
		if !known {
			fmt.Fprintf(os.Stderr, "error: unknown stage %q in --skip\n", s)
			os.Exit(2)
		}
		skips[s] = true
	}
	if !skips["mine"] && !*allowHostExec {
		fmt.Fprintln(os.Stderr, "error:", errHostExec)
		os.Exit(2)
	}
	env := envFlags(envs)
	return runBuild(buildConfig{
		Repo: pos[0], Out: *out, Since: *since, Limit: *limit,
		Public: *public, Skip: skips, Env: env, Jobs: *jobs, IssueRepo: *issueRepo,
		AllowHostExec: *allowHostExec, BaseImage: baseDigest.image(),
	})
}

func cmdMine(args []string) error {
	fs := flag.NewFlagSet("mine", flag.ExitOnError)
	since := fs.String("since", "", "only commits after this date (YYYY-MM-DD)")
	limit := fs.Int("limit", 0, "max test-touching commits to examine (0 = all)")
	out := fs.String("out", "mined", "output directory for Harbor tasks")
	emitUnverified := fs.Bool("emit-unverified", false, "also emit tasks that failed verification")
	probeOnly := fs.Bool("probe-only", false, "discovery + compile probe only (funnel survey)")
	allowHostExec := fs.Bool("allow-host-exec", false, "confirm the repo is trusted: mine runs its build and tests on this machine")
	var envs kvList
	fs.Var(&envs, "env", envHelp)
	var baseDigest digestFlag
	fs.Var(&baseDigest, "base-image-digest", baseImageDigestHelp)
	pos := parseHoisted(fs, args, map[string]bool{"since": true, "limit": true, "out": true, "env": true, "base-image-digest": true})
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "error: repo path required")
		os.Exit(2)
	}
	if !*allowHostExec {
		fmt.Fprintln(os.Stderr, "error:", errHostExec)
		os.Exit(2)
	}
	cfg := mineConfig{
		Repo: pos[0], Since: *since, Limit: *limit, Out: *out,
		Env: envFlags(envs), EmitUnverified: *emitUnverified, ProbeOnly: *probeOnly,
		AllowHostExec: *allowHostExec, BaseImage: baseDigest.image(),
	}
	return mine(cfg)
}

// envFlags parses repeated --env KEY=VALUE flags. A value prospect can't
// write safely into a task is a usage error.
func envFlags(envs kvList) map[string]string {
	env := map[string]string{}
	for _, kv := range envs {
		if i := strings.Index(kv, "="); i > 0 {
			env[kv[:i]] = kv[i+1:]
		}
	}
	for _, k := range sortedKeys(env) {
		if err := checkEnv(k, env[k]); err != nil {
			fmt.Fprintln(os.Stderr, "error: --env:", err)
			os.Exit(2)
		}
	}
	return env
}

func cmdReverify(args []string) error {
	fs := flag.NewFlagSet("reverify", flag.ExitOnError)
	jobs := fs.Int("jobs", 2, "concurrent builds/trials")
	var publics kvList
	fs.Var(&publics, "public", "root whose instances have public origin (repeatable)")
	pos := parseHoisted(fs, args, map[string]bool{"jobs": true, "public": true})
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "error: at least one tasks root required")
		os.Exit(2)
	}
	pub := map[string]bool{}
	for _, p := range publics {
		pub[filepath.Clean(p)] = true
	}
	return runReverify(pos, *jobs, pub)
}

func cmdDeleak(args []string) error {
	fs := flag.NewFlagSet("deleak", flag.ExitOnError)
	repo := fs.String("repo", "", "source repo path (for symbol extraction)")
	repoName := fs.String("name", "", "repo display name for instructions")
	pos := parseHoisted(fs, args, map[string]bool{"repo": true, "name": true})
	if len(pos) < 1 || *repo == "" {
		fmt.Fprintln(os.Stderr, "usage: prospect deleak <tasks-root> --repo <repo-path> [--name <display-name>]")
		os.Exit(2)
	}
	if *repoName == "" {
		*repoName = filepath.Base(*repo)
	}
	return runDeleak(pos[0], *repo, *repoName)
}

const issueRepoHelp = "allow gh to read pull requests and issues from github.com/OWNER/REPO"

func cmdIssues(args []string) error {
	fs := flag.NewFlagSet("issues", flag.ExitOnError)
	repo := fs.String("issue-repo", "", issueRepoHelp)
	pos := parseHoisted(fs, args, map[string]bool{"issue-repo": true})
	if len(pos) != 1 || *repo == "" {
		fmt.Fprintln(os.Stderr, "usage: prospect issues <tasks-root> --issue-repo OWNER/REPO")
		os.Exit(2)
	}
	return runIssues(pos[0], *repo)
}

func cmdDedup(args []string) error {
	fs := flag.NewFlagSet("dedup", flag.ExitOnError)
	fs.Parse(args)
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: prospect dedup <tasks-root>")
		os.Exit(2)
	}
	return runDedup(fs.Arg(0))
}

func cmdScore(args []string) error {
	fs := flag.NewFlagSet("score", flag.ExitOnError)
	suiteRoot := fs.String("suite", "", "tasks root the jobs were run against")
	prices := fs.String("prices", "", "prices.json for cost accounting (optional)")
	out := fs.String("out", "scorecard", "output file prefix (<prefix>.md, <prefix>.json)")
	pos := parseHoisted(fs, args, map[string]bool{"suite": true, "prices": true, "out": true})
	usage := func() {
		fmt.Fprintln(os.Stderr, "usage: prospect score --suite <tasks-root> LABEL=<jobs-dir> [LABEL=<jobs-dir> ...] [--prices prices.json] [--out prefix]")
		os.Exit(2)
	}
	if *suiteRoot == "" || len(pos) < 1 {
		usage()
	}
	seen := map[string]bool{}
	var sweeps []sweepInput
	for _, p := range pos {
		i := strings.Index(p, "=")
		if i <= 0 || i == len(p)-1 {
			usage()
		}
		label, dir := p[:i], p[i+1:]
		if seen[label] {
			fmt.Fprintf(os.Stderr, "error: duplicate sweep label %q\n", label)
			os.Exit(2)
		}
		seen[label] = true
		sweeps = append(sweeps, sweepInput{Label: label, Dir: dir})
	}
	return runScore(*suiteRoot, sweeps, *prices, *out)
}

func cmdMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	fs.Parse(args)
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: prospect migrate <tasks-root>")
		os.Exit(2)
	}
	return runMigrate(fs.Arg(0))
}

func cmdAudit(args []string) error {
	fs := flag.NewFlagSet("audit", flag.ExitOnError)
	origin := fs.String("origin", "", "origin substring that must never appear in agent transcripts (e.g. repo slug)")
	pos := parseHoisted(fs, args, map[string]bool{"origin": true})
	if len(pos) < 1 || *origin == "" {
		fmt.Fprintln(os.Stderr, "usage: prospect audit <jobsdir> --origin <repo-slug>")
		os.Exit(2)
	}
	return runAudit(pos[0], *origin)
}

type kvList []string

func (k *kvList) String() string { return strings.Join(*k, ",") }
func (k *kvList) Set(v string) error {
	*k = append(*k, v)
	return nil
}
