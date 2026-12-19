# Suite datasheet: labstack/echo

Mined task instances for coding-agent evaluation, generated from the public fix history of [labstack/echo](https://github.com/labstack/echo) by [prospect](https://github.com/ARMeeru/prospect).

## Provenance

| | |
|---|---|
| Source repository | labstack/echo, commit history on `master` |
| Source license | MIT |
| Mine window | commits after 2025-12-01 (post-training-cutoff windowing; see contamination note) |
| Mined | 2026-08-28, prospect at commit `ea848df` |
| Instance license | instances derive from MIT-licensed public commits; the generating tool is Apache-2.0 |

## Funnel

| stage | count |
|---|---|
| test-touching candidates in window | 40 |
| compile-probe survivors | 18 |
| verified instances emitted | 16 |
| effective clusters (dedup) | 11 |
| bug-report class (instruction from linked issue) | 0 |

## Verification status

- Fail-before/pass-after: every instance's reference tests were run against the pre-fix source (must fail) and the post-fix source (must pass), at mine time on the host.
- Failure witness: recorded per instance; the base-direction failure is a `--- FAIL: <expected test>` line, which rules out a build error. It doesn't rule out an environment problem such as a missing fixture.
- Container re-verification: complete. 16 of 16 instances container-verified (2026-12-18). The suite was rebuilt for this run with prospect at commit `ffa98ae` from Echo at `e552b4d`, the last commit on or before 2026-08-28; it gives the same 16 instances in 11 clusters as the original mine. This rebuild includes the support-file check from [#35](https://github.com/ARMeeru/prospect/pull/35), which discarded nothing.

The failure witness accepts any `--- FAIL` from a graded test ([#4](https://github.com/ARMeeru/prospect/issues/4)). On 2026-12-12 that let security-static pass on missing fixtures. In the 2026-12-18 rebuild its fixtures ship with the tests, and the starting code fails on the bug itself.

## Known problems

Suvarna Sanapathi reviewed the 16 tasks with taskvet on 2026-12-12, and re-audited the 2026-12-18 rebuild with taskvet 0.19.0 (`--runs 2`). Each finding below was re-checked by running the task in its container or by reading its tests, and the findings that didn't hold up are left out. The re-audit covered which parts of each fix the tests need, flaky results and files only the solution brings; it found no flaky task, and no task where the reference fails, the starting code passes or the tests need a file only the solution has. It left out instruction cleanup and graded tests that already pass on the starting code, so those rows are from 2026-12-12.

| task | problem | issues |
|---|---|---|
| `fix-pr0-security-static-middleware-fix-bowser-tr` | Fixed in the 2026-12-18 rebuild: `_fixture/dist` now ships with the tests, so a correct code fix can pass, and the starting code fails on the bug. Still open: the `href` change at `middleware/static.go:125` has no test. Without it the graded test passes, but the subfolder link on `/assets` is `subfolder/` instead of `/assets/subfolder`. | [#3](https://github.com/ARMeeru/prospect/issues/3) (fixed) |
| `fix-pr2877-context-json-should-not-send-status-code` | The test wants the exact error text `... interface or unwrap to *echo.Response`, which the instruction doesn't give. 2 of the 4 graded tests pass on the starting code. | [#10](https://github.com/ARMeeru/prospect/issues/10), [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-add-is-method` | The test expects `Is` to ignore the message and to match the `ErrNotFound` sentinel, which has a different type. The instruction says neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fix-proxy-panic-when-balancer-has-no-tar` | The test wants an `*echo.HTTPError` with status 502 and a call to `config.ErrorHandler`. Returning the existing `ErrBadGateway` fails. The instruction states neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr2629-fix-binder-include-field-name-in-form-st` | One of the four wrap sites is tested. The changes at `bind.go` lines 253, 261 and 279 can be left out, one at a time or all together, and the errors on those paths then lose the field name; confirmed again on 2026-12-18. `%v` passes in place of `%w`. The instruction has a leaked `Co-Authored-By` line. | [#7](https://github.com/ARMeeru/prospect/issues/7) |
| `fix-pr0-fix-middleware-reset-contentlength-after` | Only a 2-byte body is tested, so setting Content-Length to 0 or 2 passes. | none |
| `fix-pr3047-implicitly-registered-group-routes-shoul` | `mw0Called` is set to true before the request, so its assert can't fail. Deleting the two implicit `RouteNotFound` registrations passes. `changed_symbols` names `newAddRouteError`, which the fix doesn't change. | [#12](https://github.com/ARMeeru/prospect/issues/12) |
| `fix-pr3023-perf-json-pooled-buffer-json-deserialize` | Only `TestDefaultJSONCodec_Decode_RejectsTrailingData` fails on the starting code. The instruction has a leaked trailer and text cut out mid-sentence. The graded benchmarks were in the `-run` list on 2026-12-12; the 2026-12-18 rebuild no longer lists them. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#9](https://github.com/ARMeeru/prospect/issues/9) (fixed), [#10](https://github.com/ARMeeru/prospect/issues/10) |
| `fix-pr2994-fix-middleware-proxy-append-realip-to-x-` | The instruction has PR-template placeholders and stops mid-sentence. The test wants one `X-Forwarded-For` line joined with `, `, so a fix using `Header.Add` fails, and the instruction doesn't say which is wanted. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr2599-fix-middleware-static-don-t-double-unesc` | The instruction has a leaked trailer and text cut out mid-sentence. The path-traversal test passes on the starting code. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#10](https://github.com/ARMeeru/prospect/issues/10) |
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Only a static path is tested, so setting `Pattern = URL.Path` passes. | none |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | 3 of the 4 graded tests pass on the starting code, and `test.sh` runs without `-race`, so Go's race detector is off for the race test. | [#10](https://github.com/ARMeeru/prospect/issues/10) |

Across the suite, 10 of the 16 instructions are only the commit title plus the standard boilerplate ([#11](https://github.com/ARMeeru/prospect/issues/11)). On 2026-12-12 every solution overlay also carried copies of the graded `_test.go` files; the 2026-12-18 rebuild doesn't. The rate-limiter, gzip-encoding, body-dump and static-404 tasks had no confirmed problem.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so base-commit dates are in each task's metadata for per-model windowing.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body, test-authoring directives stripped), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
