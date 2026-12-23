# Suite datasheet: labstack/echo

Mined task instances for coding-agent evaluation, generated from the public fix history of [labstack/echo](https://github.com/labstack/echo) by [prospect](https://github.com/ARMeeru/prospect).

This version describes the 47-task suite built on 2026-12-23 with prospect v0.2.1. It replaces the 16-task suite first mined on 2026-08-28: the same 16 tasks are in it, plus 31 from commits made since.

The task files aren't available to download yet. A suite you build yourself can differ from this one, because prospect reads the text of linked issues from GitHub during the build.

Four tasks have a new ID since the first build of this suite, because v0.2.0 and earlier could take an issue number for the pull request:

| old ID | new ID |
|---|---|
| `fix-pr2599-...` | `fix-pr3006-...` |
| `fix-pr2629-...` | `fix-pr3005-...` |
| `fix-pr3235-...` | `fix-pr3238-...` |
| `fix-pr3047-...` | `fix-pr0-implicitly-registered-group-routes-shoul` |

## Provenance

| | |
|---|---|
| Source repository | labstack/echo at `v5.5.0` (`fc23d5b`) |
| Source license | MIT |
| Mine window | commits after 2025-12-01 00:00 UTC; the fixes date from 2025-12-12 to 2026-12-11 |
| Built | 2026-12-23, prospect v0.2.1 |
| Base image | `golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe` |
| Instance license | instances derive from MIT-licensed public commits; the generating tool is Apache-2.0 |

## Funnel

| stage | count |
|---|---|
| test-touching candidates in window | 79 |
| compile-probe survivors | 49 |
| verified instances emitted | 47 |
| effective clusters (dedup) | 20 |
| bug-report class (instruction from linked issue) | 11 |

The clusters are uneven: 17 of the 47 instances share one cluster and 6 share another. Read results by cluster.

## Verification status

- Every instance's reference tests ran against the pre-fix source (must fail) and the post-fix source (must pass) on the host when the suite was mined.
- Container re-verification: 47 of 47 instances container-verified on 2026-12-23, with 3 trials each, or 5 for the 6 concurrency-prone ones.
- Every instance has a failure witness, a `--- FAIL` line for each graded test that fails before the fix. In `fix-pr3113` and `fix-pr3157` a panic stops the full run, so one witness in each comes from running that test alone. A witness rules out a build error, but it doesn't show why the test failed.
- 15 instances also grade tests that already pass on the starting code. They are listed as `base_passing_tests` in each task's `meta.json`.
- Harbor check: all 47 instances ran in Harbor 0.31.0 with podman on 2026-12-23, once with each agent. The `oracle` agent passed all 47 and the `nop` agent failed all 47.

## Known problems

18 of the 47 instructions are only the commit title plus the standard boilerplate, so the agent has to guess what the tests expect ([#11](https://github.com/ARMeeru/prospect/issues/11)). Five instructions (`fix-pr3244`, `fix-pr3245`, `fix-pr3246`, `fix-pr3252` and `fix-pr3261`) are partly in Chinese, and for the first three the title is all there is. The leak checks flag 20 instructions that name a changed function or use a verb such as `bind` or `inline`; nobody has classified those by hand. Ten tasks without a pull request number are marked `unclassified`, although their instruction is the commit text ([#84](https://github.com/ARMeeru/prospect/issues/84)).

Suvarna Sanapathi reviewed the first 16 tasks with taskvet on 2026-12-12 and audited a rebuild of them again on 2026-12-18. Their tests and reference solutions are byte for byte the same in this suite, so the findings below still apply. The instructions of `fix-pr3005` and `fix-pr3006` have changed since then: they now have the text of the linked issue. Each finding was re-checked at the time by running the task in its container or by reading its tests. Nobody has reviewed the other 31 tasks this way. The last two rows came up when two models tried five of those 31.

| task | problem | issues |
|---|---|---|
| `fix-pr0-security-static-middleware-fix-bowser-tr` | The `href` change at `middleware/static.go:125` has no test. Without it the graded test passes, but the subfolder link on `/assets` is `subfolder/` instead of `/assets/subfolder`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr2877-context-json-should-not-send-status-code` | The test wants the exact error text `... interface or unwrap to *echo.Response`, which the instruction doesn't give. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-add-is-method` | The test expects `Is` to ignore the message and to match the `ErrNotFound` sentinel, which has a different type. The instruction says neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fix-proxy-panic-when-balancer-has-no-tar` | The test wants an `*echo.HTTPError` with status 502 and a call to `config.ErrorHandler`. Returning the existing `ErrBadGateway` fails. The instruction states neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr3005-fix-binder-include-field-name-in-form-st` | One of the four wrap sites is tested. The changes at `bind.go` lines 253, 261 and 279 can be left out, one at a time or all together, and the errors on those paths then lose the field name. `%v` passes in place of `%w`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr0-fix-middleware-reset-contentlength-after` | Only a 2-byte body is tested, so setting Content-Length to 0 or 2 passes. | none |
| `fix-pr0-implicitly-registered-group-routes-shoul` | `mw0Called` is set to true before the request, so its assert can't fail. Deleting the two implicit `RouteNotFound` registrations passes. `changed_symbols` names `newAddRouteError`, which the fix doesn't change. | [#12](https://github.com/ARMeeru/prospect/issues/12), [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr2994-fix-middleware-proxy-append-realip-to-x-` | The test wants one `X-Forwarded-For` line joined with `, `, so a fix using `Header.Add` fails, and the instruction doesn't say which is wanted. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Only a static path is tested, so setting `Pattern = URL.Path` passes. | none |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | 3 of the 4 graded tests pass on the starting code. Graded tests run without `-race`, so the race test can't fail on a race. | none |
| `fix-pr3222-fix-ip-handle-zoned-ipv6-proxy-peers-322` | The tests want the zone removed from the returned address (`fe80::1`, where the starting code returns `fe80::1%eth0`). The issue only asks for the client address from `X-Forwarded-For`. A fix that makes the issue's example pass still fails. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr3239-fix-middleware-honor-accept-encoding-q-v` | One of the 12 graded tests is about `Accept-Encoding`, the subject of the issue. The others check things it doesn't mention, such as responses that are already compressed and `Content-Length`. A fix that gives the right result for every row of the issue's table still fails. | [#11](https://github.com/ARMeeru/prospect/issues/11) |

The reviews also found leaked commit trailers, template placeholders, text cut out mid-sentence, a fixture that shipped only with the solution and graded benchmarks. Those are fixed in this suite ([#3](https://github.com/ARMeeru/prospect/issues/3), [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#9](https://github.com/ARMeeru/prospect/issues/9)). The commit text in `fix-pr2994`, `fix-pr3023` and `fix-pr3133` is still shortened to 1200 bytes, now at the end of a sentence.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so compare a model's cutoff with the date of each task's fix. `meta.json` has the commit IDs (`base` and `fix`), and the git history has their dates.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body with test-authoring directives stripped, or from the linked issue for the 11 bug-report instances), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
