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
- Container re-verification: complete. 16 of 16 instances container-verified (2026-12-12). The suite was re-mined for this run with prospect at commit `0bcaa6b`, limited to fix commits on or before 2026-08-28; it gives the same 16 instances in 11 clusters as the original mine.

The failure witness accepts any `--- FAIL` from a graded test ([#4](https://github.com/ARMeeru/prospect/issues/4)). For security-static that failure comes from missing fixtures, so 16 of 16 overstates how many tasks are sound; see Known problems.

## Known problems

Suvarna Sanapathi reviewed the 16 tasks with taskvet on 2026-12-12. Each finding below was re-checked by running the task in its container or by reading its tests, and the findings that didn't hold up are left out. None of these are fixed in the published suite yet.

| task | problem | issues |
|---|---|---|
| `fix-pr0-security-static-middleware-fix-bowser-tr` | A correct code fix still fails, because the graded test reads `_fixture/dist` and only the reference solution adds it. The starting code fails for the same reason, so the witness doesn't reflect the bug. The `href` change at `middleware/static.go:125` has no test. | [#3](https://github.com/ARMeeru/prospect/issues/3), [#4](https://github.com/ARMeeru/prospect/issues/4) |
| `fix-pr2877-context-json-should-not-send-status-code` | The test wants the exact error text `... interface or unwrap to *echo.Response`, which the instruction doesn't give. 2 of the 4 graded tests pass on the starting code. | [#10](https://github.com/ARMeeru/prospect/issues/10), [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-add-is-method` | The test expects `Is` to ignore the message and to match the `ErrNotFound` sentinel, which has a different type. The instruction says neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr0-fix-proxy-panic-when-balancer-has-no-tar` | The test wants an `*echo.HTTPError` with status 502 and a call to `config.ErrorHandler`. Returning the existing `ErrBadGateway` fails. The instruction states neither. | [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr2629-fix-binder-include-field-name-in-form-st` | One of the four wrap sites is tested. The changes at `bind.go` lines 253, 261 and 279 can be left out, and `%v` passes in place of `%w`. The instruction has a leaked `Co-Authored-By` line. | [#7](https://github.com/ARMeeru/prospect/issues/7) |
| `fix-pr0-fix-middleware-reset-contentlength-after` | Only a 2-byte body is tested, so setting Content-Length to 0 or 2 passes. | none |
| `fix-pr3047-implicitly-registered-group-routes-shoul` | `mw0Called` is set to true before the request, so its assert can't fail. Deleting the two implicit `RouteNotFound` registrations passes. `changed_symbols` names `newAddRouteError`, which the fix doesn't change. | [#12](https://github.com/ARMeeru/prospect/issues/12) |
| `fix-pr3023-perf-json-pooled-buffer-json-deserialize` | The graded benchmarks are in the `-run` list and never run. Only `TestDefaultJSONCodec_Decode_RejectsTrailingData` fails on the starting code. The instruction has a leaked trailer and text cut out mid-sentence. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#9](https://github.com/ARMeeru/prospect/issues/9), [#10](https://github.com/ARMeeru/prospect/issues/10) |
| `fix-pr2994-fix-middleware-proxy-append-realip-to-x-` | The instruction has PR-template placeholders and stops mid-sentence. The test wants one `X-Forwarded-For` line joined with `, `, so a fix using `Header.Add` fails, and the instruction doesn't say which is wanted. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#11](https://github.com/ARMeeru/prospect/issues/11) |
| `fix-pr2599-fix-middleware-static-don-t-double-unesc` | The instruction has a leaked trailer and text cut out mid-sentence. The path-traversal test passes on the starting code. | [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#10](https://github.com/ARMeeru/prospect/issues/10) |
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Only a static path is tested, so setting `Pattern = URL.Path` passes. | none |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | 3 of the 4 graded tests pass on the starting code, and `test.sh` runs without `-race`, so Go's race detector is off for the race test. | [#10](https://github.com/ARMeeru/prospect/issues/10) |

Across the suite, 10 of the 16 instructions are only the commit title plus the standard boilerplate ([#11](https://github.com/ARMeeru/prospect/issues/11)), and every solution overlay also carries copies of the graded `_test.go` files. The rate-limiter, gzip-encoding, body-dump and static-404 tasks had no confirmed problem.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so base-commit dates are in each task's metadata for per-model windowing.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body, test-authoring directives stripped), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
