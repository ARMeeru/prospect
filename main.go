package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type command struct {
	name    string
	summary string // one line, printed by help
	run     func(args []string) error
}

// commands lists the subcommands in the order a user meets them, which is the
// order help prints them in. Usage errors print and exit 2 inside the command;
// runtime errors return and exit 1 in main.
func commands() []command {
	return []command{
		{"build", "Run mine, reverify, deleak, issues and dedup into one suite", cmdBuild},
		{"mine", "Write a task for each fix whose new tests fail before it and pass after", cmdMine},
		{"reverify", "Run each task's tests in its container and record the verdict", cmdReverify},
		{"deleak", "Strip requests to write tests from instructions and flag possible leaks", cmdDeleak},
		{"issues", "Replace instructions with the text of linked GitHub issues", cmdIssues},
		{"dedup", "Group tasks that share reference test files", cmdDedup},
		{"score", "Score Harbor job runs against a suite", cmdScore},
		{"audit", "Check agent transcripts for references to the origin repository", cmdAudit},
		{"migrate", "Upgrade schema-1 task metadata to schema 2", cmdMigrate},
		{"help", "Print this list", cmdHelp},
		{"version", "Print the version of prospect", cmdVersion},
	}
}

func main() {
	if len(os.Args) < 2 {
		printHelp(os.Stderr)
		os.Exit(2)
	}
	name := os.Args[1]
	switch name {
	case "-h", "--help":
		name = "help"
	case "--version":
		name = "version"
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		if err := c.run(os.Args[2:]); err != nil {
			// An error can quote a suite, a jobs directory or git output.
			fmt.Fprintln(os.Stderr, "error:", printable(err.Error()))
			os.Exit(1)
		}
		return
	}
	fmt.Fprintf(os.Stderr, "error: unknown command %q\nRun 'prospect help' for the list of commands.\n", os.Args[1])
	os.Exit(2)
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, "prospect turns a Go repository's fix history into benchmark tasks for coding agents and scores the runs.\n\nCommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-8s  %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, "\nRun 'prospect <command> -h' to see a command's flags.\n")
}

func cmdHelp([]string) error {
	printHelp(os.Stdout)
	return nil
}

func cmdVersion([]string) error {
	fmt.Println(prospectVersion())
	return nil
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
	since := fs.String("since", "", "commits from this timestamp (YYYY-MM-DD starts at midnight UTC)")
	limit := fs.Int("limit", 0, "max test-touching commits to examine (0 = all)")
	public := fs.Bool("public", false, "origin is public (open-book); recorded in instance metadata")
	issueRepo := fs.String("issue-repo", "", issueRepoHelp)
	skip := fs.String("skip", "", "comma-separated stages to skip (mine,reverify,deleak,issues,dedup)")
	jobs := fs.Int("jobs", 2, "concurrent reverify builds/trials")
	hunks := fs.Int("hunks", 0, hunksHelp)
	allowHostExec := fs.Bool("allow-host-exec", false, "confirm the repo is trusted: mine runs its build and tests on this machine")
	var envs kvList
	fs.Var(&envs, "env", envHelp)
	var baseDigest digestFlag
	fs.Var(&baseDigest, "base-image-digest", baseImageDigestHelp)
	pos := parseHoisted(fs, args, buildValueFlags)
	if len(pos) < 1 || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: prospect build <repo> --out <dir> --allow-host-exec [--since DATE] [--limit N] [--public] [--issue-repo OWNER/REPO] [--skip stage,...] [--hunks N] [--env KEY=VALUE]... [--base-image-digest sha256:...]")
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
		Public: *public, Skip: skips, Env: env, Jobs: *jobs, Hunks: *hunks, IssueRepo: *issueRepo,
		AllowHostExec: *allowHostExec, BaseImage: baseDigest.image(),
	})
}

func cmdMine(args []string) error {
	fs := flag.NewFlagSet("mine", flag.ExitOnError)
	since := fs.String("since", "", "commits from this timestamp (YYYY-MM-DD starts at midnight UTC)")
	limit := fs.Int("limit", 0, "max test-touching commits to examine (0 = all)")
	out := fs.String("out", "mined", "output directory for Harbor tasks")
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
		Env: envFlags(envs), ProbeOnly: *probeOnly,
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

// buildValueFlags and reverifyValueFlags are the flags of build and reverify
// that take a value, for parseHoisted.
var (
	buildValueFlags    = map[string]bool{"out": true, "since": true, "limit": true, "skip": true, "jobs": true, "hunks": true, "env": true, "issue-repo": true, "base-image-digest": true}
	reverifyValueFlags = map[string]bool{"jobs": true, "hunks": true, "public": true}
)

// hunksHelp describes --hunks, which reverify and build take.
const hunksHelp = "most hunks of each fix to put back one at a time, to see whether the graded tests notice (0 skips the check)"

func cmdReverify(args []string) error {
	fs := flag.NewFlagSet("reverify", flag.ExitOnError)
	jobs := fs.Int("jobs", 2, "concurrent builds/trials")
	hunks := fs.Int("hunks", 0, hunksHelp)
	var publics kvList
	fs.Var(&publics, "public", "root whose instances have public origin (repeatable)")
	pos := parseHoisted(fs, args, reverifyValueFlags)
	if len(pos) < 1 {
		fmt.Fprintln(os.Stderr, "error: at least one tasks root required")
		os.Exit(2)
	}
	pub := map[string]bool{}
	for _, p := range publics {
		pub[filepath.Clean(p)] = true
	}
	return runReverify(pos, *jobs, pub, *hunks)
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
		fmt.Fprintln(os.Stderr, "usage: prospect score --suite <tasks-root> LABEL=<jobs-dir> [LABEL=<jobs-dir> ...] [--prices prices.json] [--out prefix]\n<jobs-dir> is the directory given to harbor run -o, which holds the job directories")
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
