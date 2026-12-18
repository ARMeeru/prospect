# Contributing to prospect

Thanks for helping. This is what I check when I review a pull request.

## Before you start

If you want to take an open issue, comment on it first so two people don't work on the same thing. A small fix (a typo, a one-line bug) can go straight to a pull request without an issue.

Everyone taking part in the project follows the [Code of Conduct](CODE_OF_CONDUCT.md).

Security problems go through [private reporting](https://github.com/ARMeeru/prospect/security/advisories/new), never a public issue or PR. See [SECURITY.md](SECURITY.md).

## Running the tests

You need Go 1.26 (the version in `go.mod`) and `git` on your PATH. Docker is not needed for the tests.

```bash
go vet ./...
go test ./...         # full run, takes a few seconds
go test -short ./...  # skips the tests that start subprocesses
```

The full run builds a small git repository from `fixture_test.go` and runs `go build` and `go test` inside it. The fixture uses its own git config, so your global signing and hook settings don't affect it.

The container re-verification tests are skipped unless you ask for them. They need a running Docker daemon and pull `golang:1.26-alpine`:

```bash
PROSPECT_DOCKER_TESTS=1 go test -run TestReverify ./...
```

CI runs these tests in a separate job on every pull request, since Docker is available on the Ubuntu runners.

`mine` and `build` refuse to run without `--allow-host-exec`, because they run the mined repository's tests on your machine. That flag is only for running the CLI by hand. The test suite doesn't need it.

## What a pull request needs

### A test that fails without your change

If I revert your change and every test still passes, the test isn't covering it. Before you open the PR, revert the change locally, run the test, and confirm it fails. Then put the change back and confirm it passes. Name that test in the PR description.

### Your local test output

Fork PRs from first-time contributors don't run CI until I approve the run, so the checks list on your PR may be empty for a while. That's expected. Paste the output of `go vet ./...` and `go test ./...` into the PR so I can review without waiting.

### Golden files, when output changes

`mine_golden_test.go` compares mine output byte for byte against `testdata/golden/mine/`. Any change to emitted bytes, or to `fixture_test.go` (the fixture's commit SHAs are pinned), changes the goldens. Regenerate them with:

```bash
PROSPECT_UPDATE_GOLDEN=1 go test -run TestMineFixtureGolden ./...
```

Then say in the PR why the output changed.

### A correct description

Every claim in the PR description should hold when I check it against the code. If the change alters behaviour a user would notice, say so. Use `Fixes #N` only when the PR fully fixes the issue, and `Refs #N` when it fixes part of it.

## AI-written code

AI-written code is welcome, as long as you have run the tests yourself and can explain every line.

## Commits and pull request titles

PR titles follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), for example `fix(reverify): remove the trial container on timeout`. The title becomes the commit message on `main` when I squash.

`main` only accepts signed commits. Sign your commits, or I squash the PR, which GitHub signs for you. An unsigned PR isn't blocked. `git commit --signoff` adds a `Signed-off-by` line and does not sign anything.

To sign with an SSH key you already use for GitHub:

```bash
git config --global gpg.format ssh
git config --global user.signingkey ~/.ssh/id_ed25519.pub
git config --global commit.gpgsign true
```

Then add the same public key on GitHub under Settings, SSH and GPG keys, as a signing key (it's a separate entry from the authentication key). To sign commits already on your branch:

```bash
git rebase --exec 'git commit --amend --no-edit -S' main
git push --force-with-lease
```

Rebase on `main` only when there's a conflict. I squash or merge either way.

## Things that are easy to miss in the code

- Every subcommand parses flags with `parseHoisted`. A new flag that takes a value has to be added to that command's `valueFlags` map, or it will swallow the next argument as a positional.
- The scoring arithmetic in `score.go` is frozen (the rules are in its header comment), and `TestScoreParityWithPython` pins its numbers. Changes there need an issue and a discussion first.
- Run `gofmt` on the Go files you change. CI fails a pull request with unformatted files.
