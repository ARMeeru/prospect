# prospect

Turns your Go repository's fix history into benchmark tasks for coding agents, saved in [Harbor](https://github.com/harbor-framework/harbor) format.

Every merged commit that touched both source and tests is a small, self-contained proof of work: someone changed the code, added tests, and those tests pass. prospect walks that history, checks out the parent of each such commit, adds the tests the fix introduced, and keeps only the instances where those tests compile against the old code and actually fail on it. The fix itself becomes the reference solution. What comes out the other end is a Harbor task directory per fix, with instruction, environment, hidden tests, and reference patch, ready to run against any agent Harbor supports.

## Why

Public benchmarks tell you how agents do on someone else's tasks. That's useful for picking a model off a leaderboard and mostly useless for picking one for your codebase. If your real question is "which model handles our kind of work," the honest answer comes from testing on fixes from your own history, where the tests already exist and the correct answer is known.

## Results

The current example suite is [labstack/echo](https://github.com/labstack/echo) at v5.5.0, rebuilt on 2026-12-23 with every stage:

| stage | count |
|---|---|
| test-touching candidates since 2025-12-01 | 79 |
| compile-probe survivors | 49 |
| emitted, failing before the fix and passing after it | 47 |
| container-verified | 47 |
| clusters | 20 |

All 47 also build from a pinned base image. 18 of the instructions are only a commit title, 17 tasks have tests that want something the instruction doesn't say, and some tests are weaker than the fix they check. The [datasheet](docs/datasheets/labstack-echo.md) lists the problems we know of. You can [download the tasks](https://github.com/ARMeeru/prospect/releases/tag/suite-echo-2026-12-23).

### First survey, August 2026

These numbers come from an earlier version of prospect. They cover 292 instances from 7 repositories (294 emitted), mined in a single pass on 2026-08-28. Echo is the only suite rebuilt since then.

| repository | post-cutoff candidates | compile-probe survivors | verified instances |
|---|---|---|---|
| a private Go backend | 102 | 40 | 18 (closed-book) |
| [spiffe/spire](https://github.com/spiffe/spire) | 60 | 19 | 8 |
| [gin-gonic/gin](https://github.com/gin-gonic/gin) | 21 | 14 | 8 |
| [go-chi/chi](https://github.com/go-chi/chi) | 13 | 9 | 8 |
| [labstack/echo](https://github.com/labstack/echo) | 40 | 18 | 16 |
| [gofiber/fiber](https://github.com/gofiber/fiber) | 488 | 322 | 203 |
| [jackc/pgx](https://github.com/jackc/pgx) | 94 | 58 | 31 |
| **total** | | | **292** |

Two honesty notes on these numbers. First, instances that share reference tests measure the same thing, so they're clustered at analysis time; fiber's 203 instances are really about 24 independent observations. Second, every instance above passed mine's check on the host: the new tests compile against the old code, fail on it, and pass on the fix. That check looks only at the exit code of `go test`. Re-verification in containers also records a failure witness, a `--- FAIL` from a graded test on the old code, which rules out a build error but doesn't show why the test failed; the failure-witness caveat below covers what this misses. In this survey, container re-verification covers echo (16 of 16), pgx (30 of 31, one discarded) and a 24-instance sample of fiber; the [datasheets](docs/datasheets) have the details.

## What you need

| For | On your machine |
|---|---|
| installing prospect | Go 1.26 or newer |
| `mine`, `build` | Go, git and tar |
| `reverify` | Docker |
| `deleak` | git |
| `issues` (optional) | the GitHub CLI (`gh`), logged in |
| running the tasks | Docker and [Harbor](https://github.com/harbor-framework/harbor); tested with 0.31.0 (`uv tool install harbor==0.31.0`) |

`build` runs all the stages, and skips `reverify` or `issues` when Docker or `gh` isn't available. `mine` also uses Docker when the repository's GitHub Actions workflow declares service containers; without it, tests that need a service may stay unverified.

## Install

```bash
go install github.com/ARMeeru/prospect@latest  # installs into GOBIN, or $(go env GOPATH)/bin; put that on your PATH
go build -o prospect .                         # or build from a checkout, and run it as ./prospect
```

Mining compiles and runs the repository's tests on your machine, as you, so only mine a repository you trust.

## Quickstart

This builds a small suite from the last fixes before Echo v5.5.0 and checks it in Harbor. It needs everything in the table above. Leave out `--issue-repo` if you don't use `gh`.

```bash
git clone --branch v5.5.0 https://github.com/labstack/echo
prospect build ./echo --out ./suite --limit 6 --public --issue-repo labstack/echo --allow-host-exec

harbor run -p ./suite -a oracle -k 3 -n 2 -o ./jobs/oracle -y -q
harbor run -p ./suite -a nop -k 3 -n 2 -o ./jobs/nop -y -q
prospect score --suite ./suite ORACLE=./jobs/oracle NOP=./jobs/nop
```

`--limit 6` looks at the last six commits that touch tests; five of them become tasks, in four clusters. `oracle` applies the reference fix and `nop` changes nothing, so a sound suite passes every task with the first and none with the second:

| sweep | trials | instances | clusters |
|---|---|---|---|
| ORACLE | 15 | 5/5 | 4/4 |
| NOP | 15 | 0/5 | 0/4 |

`-k 3` matters: `score` passes a task only when at least two of its trials pass. To test a model, replace `oracle` with one of Harbor's agents, add `-m`, and give the run its own `-o` folder. `score` adds up every run it finds in a folder, so a model that shares one with `oracle` gets credit for the reference fix. Four clusters only show that the suite works; comparing models takes a larger one. A [workflow](.github/workflows/quickstart.yml) runs these commands on Docker on an amd64 GitHub runner and checks for these numbers, which takes about 20 minutes.

The quickstart also passed on podman on an arm64 laptop, with `-e podman` added to both `harbor` commands and a `docker` wrapper for `prospect` that calls podman with SELinux labels off.

## Commands

`prospect help` lists the commands.

```bash
prospect build /path/to/repo --out ./suite --allow-host-exec   # all stages; issues only with --issue-repo OWNER/REPO
prospect mine /path/to/repo --out ./mined --allow-host-exec [--since 2025-12-01] [--limit 90] [--probe-only] [--env KEY=VALUE ...] [--base-image-digest sha256:...]
prospect reverify ./mined --jobs 2          # re-verify emitted artifacts in their containers
prospect deleak ./mined --repo /path/to/repo --name repo  # strip test-authoring directives, flag leak suspects
prospect issues ./mined --issue-repo OWNER/REPO  # rewrite instructions from linked GitHub issues
prospect dedup ./mined                       # cluster instances sharing reference tests
prospect score --suite ./suite SONNET=/jobs/a OPUS=/jobs/b  # cluster-weighted scorecard; each path is the folder given to harbor run -o
prospect migrate ./mined                     # lift schema-1 task metadata to schema 2
prospect audit <harbor-jobs-dir> --origin <repo-slug>  # leak audit for closed-book suites
```

`--env` values are written in plain text to every task (`task.toml`, Dockerfile) and to `suite.json`. A secret passed this way ships with every copy of the suite.

Every task builds from `golang:1.26-alpine`, pinned by digest when the suite is mined. `mine` and `build` ask Docker Hub for the current digest and record the full reference in `suite.json` as `base_image`. If the lookup fails they stop before writing any task. `--base-image-digest sha256:...` skips the lookup and uses the digest you give. To move a suite to a newer image, mine it again into an empty directory: a task that the new run does not emit keeps its old `FROM` line. Suites mined before pinning stay unpinned. The packages installed with `apk add` are not pinned, so their versions can still differ between two builds.

`build` skips the issues stage unless you pass `--issue-repo OWNER/REPO`. The standalone `issues` command requires the same flag. Choose the repository yourself. Both commands use your `gh` login on github.com and check the task sources against that repository before fetching PRs and issues. Issue text becomes part of the suite, so review it before sharing.

Each sweep should also go through `scripts/dogfood-run.sh`, which records the tool commit, the Harbor version and a hash of the task Dockerfiles in a ledger, and audits closed-book transcripts for fetches from the private origin when `AUDIT_ORIGIN` is set.

## What it measures (and doesn't)

This is a benchmark of specified changes: "here is the change, implement it correctly on this codebase." That's the dominant real-world use of coding agents, and it's what the data measures cleanly. It is *not* a bug-diagnosis benchmark: tasks where the agent must find the bug from a symptom are a different pipeline (mining from issue reports instead of fix commits) and may come later.

Two structural facts to keep in mind. The compile probe deliberately throws away fixes where the new tests can't compile against the old interfaces, so the suite systematically excludes the hairy, architectural work where agents differ most. And instances whose tests reference the origin repo are open-book for any agent with network access, so those are marked `origin_visibility: public` and shouldn't be used for cross-vendor rankings. Instances from private repos are closed-book (the origin 404s for tokenless agents), and that's the column to trust.

Every test the fix adds is graded. Those that already pass on the old code can't show the fix happened; they stay as regression guards and are listed as `base_passing_tests` in `meta.json` and `results.json`. Graded tests run without `-race`. A race report depends on goroutine scheduling, so a task could pass one run and fail the next, and verification needs the same result on the host, in reverify and in every trial. Reverify runs three trials (five for concurrency-prone tasks) and marks a task `container-verified` only if the old code fails and the fix passes in every trial; mixed results are `flaky` and are not container-verified. Fixes that only a race-enabled run catches aren't measured.

Bug-fix diagnosis tasks do exist here, but only for repos where contributors link issues in their PRs (`Fixes #N`); the instruction then comes from the issue text instead of the fix description. 12 of the 294 instances in the August survey are in that class, and 11 of the 47 in the current Echo suite. If your team adopts issue linkage, your own mined suite grows that class automatically.

## Caveats

- `mine` and `build` compile and run the mined repository's tests on your machine, as you, with your environment, so they refuse to start without `--allow-host-exec`. Only mine a repository you trust, from a clone you made yourself: a checkout someone else prepared can also run code through its git hooks and config. Running these stages in a container is planned.
- `deleak` copies the fix commits into a temporary repository and reads them there, so commands set in the original repository's git config don't run. That relies on git's own protections, so use a git release from May 2024 or later.
- `reverify` runs the test script that ships with each task, and that script reports its own result. A suite's author can make any task come out `container-verified`, so rely on that verdict only for suites you built yourself.
- Instances sharing reference tests are clustered by `prospect dedup`; treat clusters, not raw counts, as units of evidence.
- Service containers are parsed from the repo's GitHub Actions workflows. Tests that need services declared only in docker-compose (a mailpit instance, say) may stay unverified.
- The failure witness is a `--- FAIL` line in every trial for each test that fails before the fix and passes after it. It doesn't show why a test failed. If a panic stops the run before a test prints its line, reverify runs that test alone and takes the line from that run, provided the test also passes alone with the fix. A line from a solo run doesn't show that the test would have failed in the full run. Reverify puts the non-Go files the fix adds (fixtures, templates, static assets) in place before the base run and discards the task if the base then passes, so a missing file can't pass for the bug, but a base that fails for some other reason still does ([#4](https://github.com/ARMeeru/prospect/issues/4)). A task whose graded tests only pass with those support files present is discarded too: the files ship only with the solution, so a correct code fix can't pass it ([#29](https://github.com/ARMeeru/prospect/issues/29)). A review of the Echo suite on 2026-12-12 found one such task: the test fixtures went only into the reference solution, so a correct code fix still fails, and the old code failed because the fixtures were missing ([#3](https://github.com/ARMeeru/prospect/issues/3)). The other six suites haven't been re-checked yet, so the 292 may include tasks like it ([#5](https://github.com/ARMeeru/prospect/issues/5)).
- The undiagnosed failure from our own runs (one concurrency-heavy fix passed on the host and failed in the container on both alpine and debian) is documented rather than hidden. Verification is strict; when in doubt it throws instances out.

## License

[Apache-2.0](LICENSE)
