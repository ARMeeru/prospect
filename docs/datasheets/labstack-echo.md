# Suite datasheet: labstack/echo

Mined task instances for coding-agent evaluation, generated from the public fix history of [labstack/echo](https://github.com/labstack/echo) by [prospect](https://github.com/ARMeeru/prospect).

This version describes the 47-task suite built on 2026-12-23. It replaces the 16-task suite first mined on 2026-08-28: the same 16 tasks are in it, plus 31 from commits made since.

The task files aren't available to download yet. A suite you build yourself can differ from this one, because prospect reads the text of linked issues from GitHub during the build.

## Provenance

| | |
|---|---|
| Source repository | labstack/echo at `v5.5.0` (`fc23d5b`) |
| Source license | MIT |
| Mine window | commits after 2025-12-01; the fixes date from 2025-12-12 to 2026-12-11 |
| Built | 2026-12-23, prospect at commit `aecdabb` |
| Base image | `golang:1.26-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe` |
| Instance license | instances derive from MIT-licensed public commits; the generating tool is Apache-2.0 |

## Funnel

| stage | count |
|---|---|
| test-touching candidates in window | 79 |
| compile-probe survivors | 49 |
| verified instances emitted | 47 |
| effective clusters (dedup) | 20 |
| bug-report class (instruction from linked issue) | 8 |

The clusters are uneven: 17 of the 47 instances share one cluster and 6 share another. Read results by cluster.

## Verification status

- Every instance's reference tests ran against the pre-fix source (must fail) and the post-fix source (must pass) on the host when the suite was mined.
- Container re-verification: 47 of 47 instances container-verified on 2026-12-23, with 3 trials each, or 5 for the 6 concurrency-prone ones.
- Every instance has a failure witness, a `--- FAIL` line for each graded test that fails before the fix. In `fix-pr3113` and `fix-pr3157` a panic stops the full run, so one witness in each comes from running that test alone. A witness rules out a build error, but it doesn't show why the test failed.
- 15 instances also grade tests that already pass on the starting code. They are listed as `base_passing_tests` in each task's `meta.json`.
- Harbor check: five instances (`fix-pr3184`, `fix-pr3210`, `fix-pr3250`, `fix-pr3256` and `fix-pr3261`), mined again from the same commit, ran in Harbor 0.31.0 on 2026-12-23 with 3 trials each. The `oracle` agent passed all 15 trials and the `nop` agent failed all 15. The other 42 haven't been run in Harbor.

## Known problems

18 of the 47 instructions are only the commit title plus the standard boilerplate, so the agent has to guess what the tests expect ([#11](https://github.com/ARMeeru/prospect/issues/11)). Five instructions (`fix-pr3244`, `fix-pr3245`, `fix-pr3246`, `fix-pr3252` and `fix-pr3261`) are partly in Chinese, and for the first three the title is all there is. `deleak` flags 21 instructions that name a changed function or repeat a verb from the fix; nobody has classified those by hand.

Suvarna Sanapathi reviewed the first 16 tasks with taskvet on 2026-12-12 and audited a rebuild of them again on 2026-12-18. Their tests and reference solutions are byte for byte the same in this suite, so the findings below still apply. Each one was re-checked at the time by running the task in its container or by reading its tests. Nobody has reviewed the other 31 tasks this way.

| task | problem | issues |
|---|---|---|
| `fix-pr0-security-static-middleware-fix-bowser-tr` | The `href` change at `middleware/static.go:125` has no test. Without it the graded test passes, but the subfolder link on `/assets` is `subfolder/` instead of `/assets/subfolder`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr2877-context-json-should-not-send-status-code` | The test wants the exact error text `... interface or unwrap to *echo.Response`, which the instruction doesn't give. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-add-is-method` | The test expects `Is` to ignore the message and to match the `ErrNotFound` sentinel, which has a different type. The instruction says neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fix-proxy-panic-when-balancer-has-no-tar` | The test wants an `*echo.HTTPError` with status 502 and a call to `config.ErrorHandler`. Returning the existing `ErrBadGateway` fails. The instruction states neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr2629-fix-binder-include-field-name-in-form-st` | One of the four wrap sites is tested. The changes at `bind.go` lines 253, 261 and 279 can be left out, one at a time or all together, and the errors on those paths then lose the field name. `%v` passes in place of `%w`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr0-fix-middleware-reset-contentlength-after` | Only a 2-byte body is tested, so setting Content-Length to 0 or 2 passes. | none |
| `fix-pr3047-implicitly-registered-group-routes-shoul` | `mw0Called` is set to true before the request, so its assert can't fail. Deleting the two implicit `RouteNotFound` registrations passes. `changed_symbols` names `newAddRouteError`, which the fix doesn't change. | [#12](https://github.com/ARMeeru/prospect/issues/12), [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr2994-fix-middleware-proxy-append-realip-to-x-` | The test wants one `X-Forwarded-For` line joined with `, `, so a fix using `Header.Add` fails, and the instruction doesn't say which is wanted. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Only a static path is tested, so setting `Pattern = URL.Path` passes. | none |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | 3 of the 4 graded tests pass on the starting code. Graded tests run without `-race`, so the race test can't fail on a race. | none |

The reviews also found leaked commit trailers, template placeholders, text cut out mid-sentence, a fixture that shipped only with the solution and graded benchmarks. Those are fixed in this suite ([#3](https://github.com/ARMeeru/prospect/issues/3), [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#9](https://github.com/ARMeeru/prospect/issues/9)). The commit text in `fix-pr2994`, `fix-pr3023` and `fix-pr3133` is still shortened to 1200 bytes, now at the end of a sentence.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so base-commit dates are in each task's metadata for per-model windowing.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body with test-authoring directives stripped, or from the linked issue for the 8 bug-report instances), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
