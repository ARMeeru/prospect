# Suite datasheet: labstack/echo

Mined task instances for coding-agent evaluation, generated from the public fix history of [labstack/echo](https://github.com/labstack/echo) by [prospect](https://github.com/ARMeeru/prospect).

This version describes the 47-task suite built on 2026-12-23 with prospect v0.2.1. It replaces the 16-task suite first mined on 2026-08-28: the same 16 tasks are in it, plus 31 from commits made since.

You can [download the tasks](https://github.com/ARMeeru/prospect/releases/tag/suite-echo-2026-12-23) as one archive with a README. A suite you build yourself can differ from this one, because prospect reads the text of linked issues from GitHub during the build.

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

Some tests ask for more than the instruction says; those tasks are listed under [Instructions and hidden tests](#instructions-and-hidden-tests). 18 of the 47 instructions are only the commit title plus the standard boilerplate. Five instructions (`fix-pr3244`, `fix-pr3245`, `fix-pr3246`, `fix-pr3252` and `fix-pr3261`) are partly in Chinese, and for the first three the title is all there is. The leak checks flag 20 instructions that name a changed function or use a verb such as `bind` or `inline`. [Reading all 47](#hints-in-the-instructions) found a strong hint in 13 of those 20, a partial one in 3 and none in 4. Another 7 instructions have a strong hint that the checks didn't flag. Ten tasks without a pull request number are marked `unclassified`, although their instruction is the commit text ([#84](https://github.com/ARMeeru/prospect/issues/84)).

Suvarna Sanapathi reviewed the first 16 tasks with taskvet on 2026-12-12 and audited a rebuild of them again on 2026-12-18. Their tests and reference solutions are byte for byte the same in this suite, so the findings below still apply. The instructions of `fix-pr3005` and `fix-pr3006` have changed since then: they now have the text of the linked issue. Each finding was re-checked at the time by running the task in its container or by reading its tests. Nobody has reviewed the other 31 tasks this way.

| task | problem | issues |
|---|---|---|
| `fix-pr0-security-static-middleware-fix-bowser-tr` | The `href` change at `middleware/static.go:125` has no test. Without it the graded test passes, but the subfolder link on `/assets` is `subfolder/` instead of `/assets/subfolder`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr3005-fix-binder-include-field-name-in-form-st` | One of the four wrap sites is tested. The changes at `bind.go` lines 253, 261 and 279 can be left out, one at a time or all together, and the errors on those paths then lose the field name. `%v` passes in place of `%w`. | [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr0-fix-middleware-reset-contentlength-after` | Only a 2-byte body is tested, so setting Content-Length to 0 or 2 passes. | none |
| `fix-pr0-implicitly-registered-group-routes-shoul` | `mw0Called` is set to true before the request, so its assert can't fail. Deleting the two implicit `RouteNotFound` registrations passes. `changed_symbols` names `newAddRouteError`, which the fix doesn't change. | [#12](https://github.com/ARMeeru/prospect/issues/12), [#45](https://github.com/ARMeeru/prospect/issues/45) |
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Only a static path is tested, so setting `Pattern = URL.Path` passes. | none |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | 3 of the 4 graded tests pass on the starting code. Graded tests run without `-race`, so the race test can't fail on a race. | none |

The reviews also found leaked commit trailers, template placeholders, text cut out mid-sentence, a fixture that shipped only with the solution and graded benchmarks. Those are fixed in this suite ([#3](https://github.com/ARMeeru/prospect/issues/3), [#7](https://github.com/ARMeeru/prospect/issues/7), [#8](https://github.com/ARMeeru/prospect/issues/8), [#9](https://github.com/ARMeeru/prospect/issues/9)). The commit text in `fix-pr2994`, `fix-pr3023` and `fix-pr3133` is still shortened to 1200 bytes, now at the end of a sentence.

## Instructions and hidden tests

A correct fix for what the instruction asks can still fail if the hidden tests check something else. On 2026-12-23 two AI models, Claude Opus 5.6 and Claude Fable 5.2, each sorted all 47 tasks by the same written rule. Only assertions that fail on the starting code counted. A behaviour counted as described if it is in the instruction, follows from it for the same function and kind of input, or is settled by the code in the repository or by a standard the instruction names.

They agreed on 43 tasks. The other four (`fix-pr0-fill-c-request-pattern-field-with-route-`, `fix-pr2994`, `fix-pr3184` and `fix-pr3223`) have the stricter verdict, after a fix that follows the instruction was run and failed.

| group | tasks | clusters |
|---|---|---|
| described | 24 | 12 |
| borderline: the most obvious fix passes, another reasonable one fails | 6 | 4 |
| underspecified: the most obvious fix fails or has to guess | 17 | 12 |

For each borderline and underspecified task, at least one fix that follows the instruction was run against the hidden tests, and it failed on a point listed here. The described group was sorted by reading only. Opus had already seen other models' results on five of the tasks, and Fable knew that `fix-pr3222` and `fix-pr3239` were suspect. In `fix-pr3129`, which is in the described group, treating every backslash as a slash fails an assertion that already passes on the starting code.

Underspecified ([#11](https://github.com/ARMeeru/prospect/issues/11)):

| task | what the tests want that the instruction doesn't say |
|---|---|
| `fix-pr0-add-is-method` | Match the `ErrNotFound` sentinel, which has a different type, and ignore the message. The instruction is only `add/Is_method`. |
| `fix-pr0-fix-proxy-panic-when-balancer-has-no-tar` | Treat a target without a URL like a missing target, and answer 502 through `config.ErrorHandler`. |
| `fix-pr0-security-static-middleware-fix-bowser-tr` | Put the request path in the links of the folder listing (`/assets/readme.md`, where the starting code has `readme.md`). |
| `fix-pr2877-context-json-should-not-send-status-code` | The exact error text `... interface or unwrap to *echo.Response`. |
| `fix-pr3087-fix-middleware-prevent-bodylimit-bypass-` | Reject a negative limit. |
| `fix-pr3133-fix-router-share-route-syntax-across-rou` | `Remove` must refuse a path whose parameter name isn't the one registered for that method. |
| `fix-pr3145-fix-bind-honor-openapi-date-date-time-an` | `date-time-local` must reject a timezone, but the issue asks to read it as RFC3339, which requires one. The tests also want a `date` format. |
| `fix-pr3184-fix-commit-response-status-before-flushi` | Flush once when `Flush` itself triggers the `Before` callbacks. A plain deferred flush does it twice. |
| `fix-pr3200-fix-preserve-v5-proxy-client-identity-af` | Work out the client IP once and reuse it for every retry. |
| `fix-pr3211-fix-middleware-retain-partially-written-` | Return `io.ErrShortWrite` when a write is cut short without an error. |
| `fix-pr3220-fix-middleware-harden-redirect-url-const` | Reject `%` in the host. The tests also keep a leading `//` in the path, which the `sanitizeURI()` call proposed in the issue removes. |
| `fix-pr3221-fix-middleware-preserve-escaped-paths-in` | Keep escaped paths in forward mode too. The issue is about redirect mode. |
| `fix-pr3222-fix-ip-handle-zoned-ipv6-proxy-peers-322` | Remove the zone from the returned address (`fe80::1`, where the starting code returns `fe80::1%eth0`). The issue only asks for the client address from `X-Forwarded-For`. |
| `fix-pr3238-fix-bind-reject-unsupported-map-value-ty` | `Bind` must still read a JSON body after the path or query step returns the new error. |
| `fix-pr3239-fix-middleware-honor-accept-encoding-q-v` | Handle responses that are already compressed, `Content-Length` and flushing. One of the 12 graded tests is about `Accept-Encoding`, the subject of the issue. |
| `fix-pr3243-fix-commit-response-on-flush-pass-throug` | Clear `Content-Encoding`, `Content-Length` and `Content-Disposition` in the error handlers, and forward 1xx statuses without committing the response. |
| `fix-pr3256-delay-the-jsonp-prefix-until-serializati` | Write nothing when the writer can't flush, and return `io.ErrShortWrite` when the prefix is cut short. |

Borderline:

| task | a reasonable fix that fails |
|---|---|
| `fix-pr0-fill-c-request-pattern-field-with-route-` | Setting `Pattern` in `Echo.serveHTTP`. The test calls the router directly. |
| `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat` | Moving `AllowN` under the lock but still reading the clock twice. |
| `fix-pr2994-fix-middleware-proxy-append-realip-to-x-` | Using `Header.Get`, which returns only the first of several `X-Forwarded-For` lines. |
| `fix-pr3210-fix-middleware-reject-negative-recover-s` | Checking the size before the package default is applied. |
| `fix-pr3223-fix-bind-skip-empty-scalar-header-values` | Returning an error for a header without values. The issue asks which of the two is preferred. |
| `fix-pr3261-fix-context-defer-stream-status-until-th` | Restoring `Content-Type` after a read error but not after a panic. |

Described:

- `fix-pr0-fix-middleware-reset-contentlength-after`
- `fix-pr0-fix-rate-limiter-disallows-fractional-ra`
- `fix-pr0-fix-static-preserve-matched-handler-404s`
- `fix-pr0-handle-errors-in-body-dump-middleware`
- `fix-pr0-implicitly-registered-group-routes-shoul`
- `fix-pr3005-fix-binder-include-field-name-in-form-st`
- `fix-pr3006-fix-middleware-static-don-t-double-unesc`
- `fix-pr3023-perf-json-pooled-buffer-json-deserialize`
- `fix-pr3056-fix-middleware-match-gzip-content-encodi`
- `fix-pr3094-fix-rfc9457-do-not-mutate-a-shared-probl`
- `fix-pr3113-fix-router-keep-escaped-colon-and-parame`
- `fix-pr3129-static-harden-dot-segment-check-for-back`
- `fix-pr3157-fix-router-grow-pathvalues-for-contexts-`
- `fix-pr3160-fix-router-removing-a-route-with-a-custo`
- `fix-pr3213-fix-bind-match-request-media-type-case-i`
- `fix-pr3244-fix-bind-3244`
- `fix-pr3245-fix-cors-3245`
- `fix-pr3246-fix-rewrite-3246`
- `fix-pr3247-fix-context-clear-pathvalues-backing-arr`
- `fix-pr3250-fix-server-clone-tlsconfig-in-starttls-i`
- `fix-pr3252-fix-context-clear-cached-query-parameter`
- `fix-pr3260-fix-middleware-recognize-x-gzip-content-`
- `fix-pr3270-fix-router-let-remove-handle-routenotfou`
- `fix-pr3271-fix-router-list-head-in-allow-when-autoh`

The bug-report tasks came out worst: 8 of the 11 are underspecified, most of them because the pull request went further than the issue. Of the 18 title-only tasks, 10 are described.

All 47 tasks stay in the suite. [Reporting model results](#reporting-model-results) says which groups to score.

## Hints in the instructions

Many of these instructions are commit messages, and a commit message often explains the fix as well as the problem. On 2026-12-24 Claude Opus 5.6 and Claude Fable 5.2 each compared all 47 instructions with the reference fixes, using one written rule and without seeing each other's answers. A hint is anything that gives away part of the fix beyond the behaviour the task asks for: where to change the code, how to change it, or a cause that a user couldn't see from outside. With a strong hint, someone could write the core of the fix mostly without finding the cause. A partial hint leaves real work.

They agreed on 40 tasks, and the other seven have the higher of the two levels. Opus had already seen model results on five of the tasks.

| hint | tasks | clusters | in the described group |
|---|---|---|---|
| strong | 20 | 10 | 11 |
| partial | 10 | 7 | 4 |
| none | 17 | 10 | 9 |

Strong:

- `fix-pr2994-fix-middleware-proxy-append-realip-to-x-`
- `fix-pr3005-fix-binder-include-field-name-in-form-st`
- `fix-pr3006-fix-middleware-static-don-t-double-unesc`
- `fix-pr3023-perf-json-pooled-buffer-json-deserialize`
- `fix-pr3056-fix-middleware-match-gzip-content-encodi`
- `fix-pr3133-fix-router-share-route-syntax-across-rou`
- `fix-pr3157-fix-router-grow-pathvalues-for-contexts-`
- `fix-pr3160-fix-router-removing-a-route-with-a-custo`
- `fix-pr3184-fix-commit-response-status-before-flushi`
- `fix-pr3220-fix-middleware-harden-redirect-url-const`
- `fix-pr3221-fix-middleware-preserve-escaped-paths-in`
- `fix-pr3222-fix-ip-handle-zoned-ipv6-proxy-peers-322`
- `fix-pr3223-fix-bind-skip-empty-scalar-header-values`
- `fix-pr3238-fix-bind-reject-unsupported-map-value-ty`
- `fix-pr3243-fix-commit-response-on-flush-pass-throug`
- `fix-pr3247-fix-context-clear-pathvalues-backing-arr`
- `fix-pr3250-fix-server-clone-tlsconfig-in-starttls-i`
- `fix-pr3252-fix-context-clear-cached-query-parameter`
- `fix-pr3270-fix-router-let-remove-handle-routenotfou`
- `fix-pr3271-fix-router-list-head-in-allow-when-autoh`

Partial:

- `fix-pr0-fix-time-of-check-time-of-use-bug-in-rat`
- `fix-pr0-implicitly-registered-group-routes-shoul`
- `fix-pr3087-fix-middleware-prevent-bodylimit-bypass-`
- `fix-pr3094-fix-rfc9457-do-not-mutate-a-shared-probl`
- `fix-pr3113-fix-router-keep-escaped-colon-and-parame`
- `fix-pr3129-static-harden-dot-segment-check-for-back`
- `fix-pr3200-fix-preserve-v5-proxy-client-identity-af`
- `fix-pr3239-fix-middleware-honor-accept-encoding-q-v`
- `fix-pr3256-delay-the-jsonp-prefix-until-serializati`
- `fix-pr3261-fix-context-defer-stream-status-until-th`

In `fix-pr3220` part of the hint is wrong: it suggests `sanitizeURI()`, which the reference fix doesn't use.

## Reporting model results

These rules were written on 2026-12-24, before any model had run on the full suite. Two models had run once on five of the tasks the day before.

Give every model three attempts per task, with the same prospect, Harbor and agent versions and the same time limits. Report the tasks and clusters passed for all three groups together. In the two smaller groups, a cluster's result comes only from its tasks in that group.

| group | tasks | clusters |
|---|---|---|
| all | 47 | 20 |
| described | 24 | 12 |
| described, without a strong hint | 13 | 10 |

The first group includes tasks where a correct fix can fail. The second leaves out the 23 where that happened, but in 11 of its 24 tasks the instruction gives away most of the fix. The third is the fairest test of finding a bug and also the smallest:

- `fix-pr0-fix-middleware-reset-contentlength-after`
- `fix-pr0-fix-rate-limiter-disallows-fractional-ra`
- `fix-pr0-fix-static-preserve-matched-handler-404s`
- `fix-pr0-handle-errors-in-body-dump-middleware`
- `fix-pr0-implicitly-registered-group-routes-shoul`
- `fix-pr3094-fix-rfc9457-do-not-mutate-a-shared-probl`
- `fix-pr3113-fix-router-keep-escaped-colon-and-parame`
- `fix-pr3129-static-harden-dot-segment-check-for-back`
- `fix-pr3213-fix-bind-match-request-media-type-case-i`
- `fix-pr3244-fix-bind-3244`
- `fix-pr3245-fix-cors-3245`
- `fix-pr3246-fix-rewrite-3246`
- `fix-pr3260-fix-middleware-recognize-x-gzip-content-`

An attempt that runs out of time keeps its test result. If a setup, network or API error stopped the attempt, run it again and say how many were replaced. Two rate-limit errors void the whole run.

The groups stay as they are once results are in. If a result shows that a task is in the wrong group, report the score both ways.

Next to the scores, give the versions, the date, the model's training cutoff and whether the agent could reach the internet. Echo's fixes are public, so a model may have seen them. When comparing two models, include the interval that `prospect score` prints. Even the full suite has only 20 clusters, which is too few to rank models that score close to each other.

## Model results

Claude Haiku 5.5 and Claude Sonnet 5.6 ran on the full suite on 2026-12-24 under the rules above. A pass takes two of three attempts.

| group | Haiku tasks | Haiku clusters | Sonnet tasks | Sonnet clusters |
|---|---|---|---|---|
| all | 26 of 47 | 9 of 20 | 30 of 47 | 12 of 20 |
| described | 23 of 24 | 12 of 12 | 24 of 24 | 12 of 12 |
| described, without a strong hint | 12 of 13 | 10 of 10 | 13 of 13 | 10 of 10 |

`prospect score` finds no detectable difference in any group. For the full suite, the 95% interval for Haiku minus Sonnet is -30 to 0 points of clusters (p = 0.250). In the described groups both models passed every cluster, so there was no room for a difference to show and the interval is 0 to 0. These numbers can't rank the two models.

Of the 21 tasks Haiku failed, 20 are among the 23 where a correct fix can fail. So are all 17 that Sonnet failed. They have 16 in common.

The one described task that Haiku failed is `fix-pr3129`, in all three attempts. It treated every backslash as a slash, and one hidden test case, `/a\\b`, expects otherwise. The instruction doesn't mention that case, so the task may be in the wrong group. Without it, both models pass 23 of 23 described tasks and still every cluster. Sonnet passed it in all three attempts.

Both models ran in Claude Code 2.1.357 with Harbor 0.31.0 and podman on an arm64 laptop, two tasks at a time, with 30 minutes per attempt. The second Haiku run described below overlapped with most of Sonnet's. The tasks came from the published archive. Each image also got Claude Code and the packages it needs, and the agent could reach only `api.anthropic.com`. The `oracle` agent passed all 47 tasks in this setup. No attempt ran out of time, hit a rate limit or had to be replaced.

Anthropic gives a training cutoff of June 2026 for Haiku 5.5 and October 2026 for Sonnet 5.6, so both may have seen some of the fixes. Ten described tasks were fixed in December 2026, after both cutoffs, and each model passed all ten.

### The other 23 tasks with fuller instructions

To see how many of those failures came from the instructions, Haiku ran again on the 23 tasks outside the described group, three attempts each, with the missing behaviour added to the instruction. The tests stayed the same. It passed 19 of them, up from 3.

This is weaker evidence than the results above. Claude Opus 5.6 wrote the additions after reading the hidden tests and Haiku's failures. Claude Fable 5.2 checked them before the run, and eight were corrected. In 15 of the 23, the added text is what a complete bug report would say, and Haiku passed all 15. The other eight need details that only someone who had seen the tests would name, and it passed four.

So Echo is probably too easy to separate models like these even when its instructions are complete. The changed instructions aren't in the download.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so compare a model's cutoff with the date of each task's fix. `meta.json` has the commit IDs (`base` and `fix`), and the git history has their dates.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body with test-authoring directives stripped, or from the linked issue for the 11 bug-report instances), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
