# prospect

Turns your Go repository's fix history into benchmark tasks for coding agents, saved in [Harbor](https://github.com/harbor-framework/harbor) format.

prospect looks for commits that add Go test or fuzz functions. For a change that includes both code and tests, it checks out the parent, adds the tests and checks whether they compile. It keeps the task if the graded run fails before the change and passes after it. Each task includes the starting code, an instruction, hidden tests and a reference solution.

[Try it on five Echo tasks](#quickstart) or [download the 47-task suite](https://github.com/ARMeeru/prospect/releases/tag/suite-echo-2026-12-23). You can run the download in Harbor without mining a repository.

## Why

If you're deciding which coding agent to use on your team, you can ask each one to make the same changes your team made and grade them with the tests you wrote. Review the tasks first. A test can require something the instruction never mentions, or let an incomplete fix pass.

## Results

The current example suite is [labstack/echo](https://github.com/labstack/echo) at v5.5.0, rebuilt on 2026-12-23 with every stage:

| stage | count |
|---|---|
| non-merge commits touching Go test files since 2025-12-01 UTC | 107 |
| candidates with new test or fuzz functions | 79 |
| eligible for the compile probe | 73 |
| compile-probe survivors | 49 |
| emitted, failing before the fix and passing after it | 47 |
| container-verified | 47 |
| clusters | 20 |

All 47 build from a pinned base image. For 18 tasks the only description is a commit title. In a [review of the instructions and hidden tests](docs/datasheets/labstack-echo.md#instructions-and-hidden-tests), two AI models classified 24 tasks as described, 17 as underspecified and 6 as borderline. In each of those 23 underspecified or borderline tasks, at least one fix that followed the instruction failed a hidden test. The 24 described tasks are in 12 clusters and were sorted by reading only.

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

Tasks connected by shared test files count as one cluster in the analysis. Fiber's 203 instances formed about 24 clusters. Sharing a file doesn't mean two tests check the same behaviour, and separate files don't guarantee independent observations.

Every instance above passed the host check, which looks at the exit code of `go test`. Container re-verification also looks for a `--- FAIL` line from a graded test on the old code. In this survey, container re-verification covered Echo (16 of 16), pgx (30 of 31, one discarded) and a 24-instance sample of Fiber. The [datasheets](docs/datasheets) have the details.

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
go install github.com/ARMeeru/prospect@latest
```

Put `GOBIN` on your `PATH`, or use `$(go env GOPATH)/bin` if `GOBIN` is unset. To build from a checkout, run `go build -o prospect .` and use `./prospect`.

Mining compiles and runs the repository's tests on your machine, as you, so only mine a repository you trust.

## Quickstart

Start in an empty directory. This builds a small suite from Echo v5.5.0 and checks it in Harbor. It needs the tools above, including Docker Compose. Leave out `--issue-repo` if you don't use `gh`. Check `suite/suite.json` for skipped stages.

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

Keep `-k 3`. The [download](https://github.com/ARMeeru/prospect/releases/tag/suite-echo-2026-12-23) uses one trial per task to check the controls in Harbor. `prospect score` needs two passing trials per task, so with that setup even a perfect agent scores zero.

To compare a model with the controls, replace `AGENT` and `MODEL` with names your Harbor agent accepts. Use a fresh output directory for each run. The comparison goes to `comparison.md` and `comparison.json`.

```bash
harbor run -p ./suite -a AGENT -m MODEL -k 3 -n 2 -o ./jobs/model-a -y -q
prospect score --suite ./suite --out comparison ORACLE=./jobs/oracle NOP=./jobs/nop MODEL_A=./jobs/model-a
```

Four clusters are enough to check the setup. Comparing models takes a larger suite. A [workflow](.github/workflows/quickstart.yml) checks the two controls on Docker on an amd64 GitHub runner in about 20 minutes.

The quickstart also passed on podman on an arm64 laptop, with `-e podman` added to both `harbor` commands and a `docker` wrapper for `prospect` that calls podman with SELinux labels off.

## Reading a scorecard

- Give each agent or model its own directory. `score` stops when it finds two in one. v0.2.1 and earlier add them up, so a model that shares a directory with `oracle` gets credit for the reference fix. Runs of the same agent and model still count together, and extra attempts make two passes easier to reach.
- A cluster passes when more than half its scored tasks pass. A tie fails. A task with no rewards drops out of the vote. The scorecard says when tasks have one reward or none; check that and the exceptions before comparing runs. Two or more detected rate limits void a sweep.
- Comparisons pair clusters scored in both runs. If different tasks are missing from the same cluster, the votes can cover different work. Use the same suite and trial count for every agent and investigate missing results before interpreting the comparison.

## Commands

`prospect help` lists the commands.

```bash
prospect build /path/to/repo --out ./suite --allow-host-exec   # all stages; issues only with --issue-repo OWNER/REPO
prospect mine /path/to/repo --out ./mined --allow-host-exec [--since 2025-12-01] [--limit 90] [--probe-only] [--env KEY=VALUE ...] [--base-image-digest sha256:...]
prospect reverify ./mined --jobs 2 [--hunks 20]  # re-verify emitted artifacts in their containers; --hunks also checks hunks of each fix
prospect deleak ./mined --repo /path/to/repo --name repo  # strip test-authoring directives, flag leak suspects
prospect issues ./mined --issue-repo OWNER/REPO  # rewrite instructions from linked GitHub issues
prospect dedup ./mined                       # cluster instances sharing reference tests
prospect score --suite ./suite SONNET=/jobs/a OPUS=/jobs/b  # cluster-weighted scorecard; each path is the folder given to harbor run -o
prospect migrate ./mined                     # lift schema-1 task metadata to schema 2
prospect audit <harbor-jobs-dir> --origin <repo-slug>  # leak audit for closed-book suites
```

`--env` values are written in plain text to every task (`task.toml`, Dockerfile) and to `suite.json`. A secret passed this way ships with every copy of the suite.

Every task builds from `golang:1.26-alpine`, pinned by digest when the suite is mined. `mine` and `build` ask Docker Hub for the current digest and record the full reference in `suite.json` as `base_image`. If the lookup fails they stop before writing any task. `--base-image-digest sha256:...` skips the lookup and uses the digest you give. To move a suite to a newer image, mine it again into an empty directory: a task that the new run does not emit keeps its old `FROM` line. Suites mined before pinning stay unpinned. The packages installed with `apk add` are not pinned, so their versions can still differ between two builds.

`build` skips the issues stage unless you pass `--issue-repo OWNER/REPO`. The standalone `issues` command requires the same flag. Choose the repository yourself. Both commands use your `gh` login on github.com and check the task sources against that repository before fetching PRs and issues. Issue text becomes part of the suite, so review it before sharing. A failed lookup stops the build. To carry on from there, run the same command with `--skip mine,reverify`.

Use a fresh output directory when changing the suite or time window. An earlier run can leave tasks behind. A plain `--since` date means 00:00 UTC. In v0.2.1 and earlier, git filled in the current local time, so use a full timestamp such as `2025-12-01T00:00:00Z` with those versions.

Record the prospect and Harbor versions, suite, model settings and trial count with each result. The optional `scripts/dogfood-run.sh` is specific to Claude Code. It records the tool commit, Harbor version and a hash of the task Dockerfiles. For private suites, run `prospect audit` explicitly. The script skips that check for directory names it associates with public repositories.

## What it measures (and doesn't)

Most instructions describe a change using the fix commit's own words. When a pull request links a usable issue and you run the `issues` stage, the agent gets the issue text instead. That can require diagnosing a symptom. The August survey had 12 such tasks out of 294 emitted, and the current Echo suite has 11 out of 47.

The compile probe filters out changes whose new tests need an API the old code lacks. The remaining tasks measure whether an agent can satisfy the selected tests on that snapshot. Inspect both the instructions and the tests before using scores to choose a model.

An agent may have seen public fixes in training or may look them up. Use `--public` for public repositories. A private repository only gives you a closed-book evaluation if the agent cannot retrieve the fix. The visibility label records your choice. Nothing enforces it.

Every test the fix adds is graded. Those that already pass on the old code can't show the fix happened; they stay as regression guards and are listed as `base_passing_tests` in `meta.json` and `results.json`. Graded tests run without `-race`. A race report depends on goroutine scheduling, so a task could pass one run and fail the next, and verification needs the same result on the host, in reverify and in every trial. Reverify runs three trials (five for concurrency-prone tasks) and marks a task `container-verified` only if the old code fails and the fix passes in every trial; mixed results are `flaky` and are not container-verified. Fixes that only a race-enabled run catches aren't measured.

The graded tests come from the fix commit, and they can pass without part of the fix ([#45](https://github.com/ARMeeru/prospect/issues/45)). `reverify --hunks N` (and `build --hunks N`) checks for that. For each `container-verified` task, it puts back up to N hunks of the fix, one at a time, and runs the graded tests in a fresh container. A hunk is a block of lines the fix changes in a non-test `.go` file. It is listed under `untested_hunks` in `meta.json` and `reverify.json` when the tests pass without it as many times as the task has trials, and `go build ./...` still passes. If the whole solution already fails `go build ./...`, that step is skipped and `hunk_check` has `build_unchecked`. That only says the tests don't notice the hunk: a clean-up that changes no behaviour gives the same result, and the task stays in the suite either way. Hunks that only change comments or spacing are skipped, and a hunk without which the graded tests don't compile can't be tested alone. `hunk_check` counts these, and the hunks it couldn't check: a container error or a limit, a file that wasn't the solution's before the hunk went back or was replaced while test.sh ran, or a failing run when test.sh doesn't name the packages it grades. So a task with nothing flagged looks different from one that was never checked. Each hunk costs at least one container run, so the check is off unless you pass `--hunks`, and a run without it, like a check that fails, keeps the recorded results.

## Caveats

- `mine` and `build` compile and run the mined repository's tests on your machine, as you, with your environment, so they refuse to start without `--allow-host-exec`. Only mine a repository you trust, from a clone you made yourself: a checkout someone else prepared can also run code through its git hooks and config. Running these stages in a container is planned.
- `deleak` copies the fix commits into a temporary repository and reads them there, so commands set in the original repository's git config don't run. That relies on git's own protections, so use a git release from May 2024 or later.
- `reverify` runs the scripts that ship with each task, in a container with internet access. A container is not a strong sandbox, so only run it on suites from people you trust, in a folder nobody else can write to. It refuses a suite that has a Dockerfile prospect didn't write. Each run gets 4 GB of memory and 4096 processes. With cgroup v2, a task that hits a limit is reported as `infra-error`.
- `harbor run` builds each task's Dockerfile itself, without that check, and an agent such as Claude Code runs inside the task's container with your API key or token. Only run suites from people you trust there too.
- A task's test script reports its own result. A suite's author can make any task come out `container-verified`, so rely on that verdict only for suites you built yourself.
- Instances sharing reference tests are clustered by `prospect dedup`; treat clusters, not raw counts, as units of evidence.
- Service containers are parsed from the repo's GitHub Actions workflows. Tests that need services declared only in docker-compose (a mailpit instance, say) may stay unverified.
- The failure witness is a `--- FAIL` line in every trial for each test that fails before the fix and passes after it. It doesn't show why a test failed. If a panic stops the run before a test prints its line, reverify runs that test alone and takes the line from that run, provided the test also passes alone with the fix. A line from a solo run doesn't show that the test would have failed in the full run. Reverify puts the non-Go files the fix adds (fixtures, templates, static assets) in place before the base run and discards the task if the base then passes, so a missing file can't pass for the bug, but a base that fails for some other reason still does ([#4](https://github.com/ARMeeru/prospect/issues/4)). A task whose graded tests only pass with those support files present is discarded too: the files ship only with the solution, so a correct code fix can't pass it ([#29](https://github.com/ARMeeru/prospect/issues/29)). A review of the Echo suite on 2026-12-12 found one such task: the test fixtures went only into the reference solution, so a correct code fix still fails, and the old code failed because the fixtures were missing ([#3](https://github.com/ARMeeru/prospect/issues/3)). The other six suites haven't been re-checked yet, so the 292 may include tasks like it ([#5](https://github.com/ARMeeru/prospect/issues/5)).
- The undiagnosed failure from our own runs (one concurrency-heavy fix passed on the host and failed in the container on both alpine and debian) is documented rather than hidden. Verification is strict; when in doubt it throws instances out.

## License

[Apache-2.0](LICENSE)
