package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// streams runs cmd and returns stdout and stderr apart, with the exit code.
func streams(t *testing.T, cmd *exec.Cmd) (stdout, stderr string, exit int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		exit = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), exit
}

// helpText is what `prospect help` prints.
func helpText(t *testing.T) string {
	t.Helper()
	stdout, stderr, exit := streams(t, cliCommand("help"))
	if exit != 0 || stderr != "" || stdout == "" {
		t.Fatalf("help: exit %d, stdout %q, stderr %q; want exit 0 and text on stdout only", exit, stdout, stderr)
	}
	return stdout
}

func TestCLIHelp(t *testing.T) {
	help := helpText(t)
	for _, arg := range []string{"--help", "-h"} {
		stdout, stderr, exit := streams(t, cliCommand(arg))
		if exit != 0 || stderr != "" || stdout != help {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want what help prints", arg, exit, stdout, stderr)
		}
	}
	first, _, _ := strings.Cut(help, "\n")
	if !strings.Contains(first, " Go ") {
		t.Errorf("first line %q does not say it is for Go", first)
	}
	if !strings.Contains(help, "prospect <command> -h") {
		t.Errorf("help does not say how to see a command's flags:\n%s", help)
	}

	var listed []string
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+) +\S.*$`).FindAllStringSubmatch(help, -1) {
		listed = append(listed, m[1])
	}
	// The order a user meets them.
	want := []string{"build", "mine", "reverify", "deleak", "issues", "dedup", "score", "audit", "migrate", "help", "version"}
	if !slices.Equal(listed, want) {
		t.Errorf("help lists %q with a description, want %q", listed, want)
	}
	for _, c := range commands() {
		if strings.TrimSpace(c.summary) == "" || strings.Contains(c.summary, "\n") {
			t.Errorf("%s: description %q, want one line", c.name, c.summary)
		}
		line := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(c.name) + ` +` + regexp.QuoteMeta(c.summary) + `$`)
		if !line.MatchString(help) {
			t.Errorf("help has no line for %s: %q\n%s", c.name, c.summary, help)
		}
	}
}

func TestCLIUsageErrors(t *testing.T) {
	help := helpText(t)
	stdout, stderr, exit := streams(t, cliCommand())
	if exit != 2 || stdout != "" || stderr != help {
		t.Errorf("no argument: exit %d, stdout %q, stderr %q; want exit 2 and the help on stderr", exit, stdout, stderr)
	}
	for _, name := range []string{"frobnicate", "--frobnicate", ""} {
		stdout, stderr, exit := streams(t, cliCommand(name, "help"))
		if exit != 2 || stdout != "" || !strings.Contains(stderr, `unknown command "`+name+`"`) || !strings.Contains(stderr, "prospect help") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 2 naming it and pointing to prospect help", name, exit, stdout, stderr)
		}
	}
}

func TestCLIRuntimeErrorExitsOne(t *testing.T) {
	stdout, stderr, exit := streams(t, cliCommand("mine", t.TempDir(), "--allow-host-exec", "--out", filepath.Join(t.TempDir(), "suite")))
	if exit != 1 || stdout != "" || !strings.HasPrefix(stderr, "error: not a git repo") {
		t.Errorf("mine outside a repository: exit %d, stdout %q, stderr %q; want exit 1 and the error", exit, stdout, stderr)
	}
}

func TestCLIVersion(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		stdout, stderr, exit := streams(t, cliCommand(arg))
		if exit != 0 || stderr != "" || stdout != prospectVersion()+"\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %q", arg, exit, stdout, stderr, prospectVersion()+"\n")
		}
		// A test binary has no version of its own to tell apart from a
		// fixed string, so also give the child a release build's.
		cmd := cliCommand(arg)
		cmd.Env = append(cmd.Env, "PROSPECT_TEST_VERSION=v9.8.7")
		stdout, stderr, exit = streams(t, cmd)
		if exit != 0 || stderr != "" || stdout != "v9.8.7\n" {
			t.Errorf("%s of v9.8.7: exit %d, stdout %q, stderr %q", arg, exit, stdout, stderr)
		}
	}
}

// TestCLIRefusesEmitUnverified covers a flag that was accepted and never read.
func TestCLIRefusesEmitUnverified(t *testing.T) {
	out := filepath.Join(t.TempDir(), "suite")
	stdout, stderr, exit := streams(t, cliCommand("mine", t.TempDir(), "--allow-host-exec", "--out", out, "--emit-unverified"))
	if exit != 2 || stdout != "" || !strings.Contains(stderr, "flag provided but not defined: -emit-unverified") {
		t.Errorf("exit %d, stdout %q, stderr %q; want a usage error naming the flag", exit, stdout, stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("mine created %s before refusing", out)
	}
	stdout, stderr, exit = streams(t, cliCommand("mine", "-h"))
	if exit != 0 || !strings.Contains(stderr, "-probe-only") || strings.Contains(stdout+stderr, "emit-unverified") {
		t.Errorf("mine -h: exit %d, stdout %q, stderr %q; want the flags without emit-unverified", exit, stdout, stderr)
	}
}
