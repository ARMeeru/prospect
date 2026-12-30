# Suite datasheet: gofiber/fiber

Mined task instances for coding-agent evaluation, generated from the public fix history of [gofiber/fiber](https://github.com/gofiber/fiber) by [prospect](https://github.com/ARMeeru/prospect).

These numbers are from 2026-08-28 and haven't been checked since. Bugs fixed since then may have let in tasks that can't be solved ([#3](https://github.com/ARMeeru/prospect/issues/3)) or that were verified on a failure unrelated to the fix ([#4](https://github.com/ARMeeru/prospect/issues/4)), so don't rely on the counts. There is no plan to rebuild this suite.

## Provenance

| | |
|---|---|
| Source repository | gofiber/fiber, commit history on `master` |
| Source license | MIT |
| Mine window | commits after 2025-12-01 (post-training-cutoff windowing; see contamination note) |
| Mined | 2026-08-28, prospect at commit `ea848df` |
| Instance license | instances derive from MIT-licensed public commits; the generating tool is Apache-2.0 |

## Funnel

| stage | count |
|---|---|
| test-touching candidates in window | 488 |
| compile-probe survivors | 322 |
| verified instances emitted | 203 |
| effective clusters (dedup) | 24 |
| bug-report class (instruction from linked issue) | 1 |

## Verification status

- Fail-before/pass-after: every instance's reference tests were run against the pre-fix source (must fail) and the post-fix source (must pass), at mine time on the host.
- Failure witness: recorded for the 24 container-verified instances; the base-direction failure is a `--- FAIL: <expected test>` line, which rules out a build error. It doesn't rule out an environment problem such as a missing fixture.
- Container re-verification: complete for a 24-instance cluster sample (one representative per cluster, hash-picked): 24 of 24 container-verified. The remaining 179 instances are cluster-mates of verified representatives; raw counts below are mine-time verified.

## Contamination and leakage

- Mined inside a post-cutoff window; contamination is a property of the model-instance pair, so compare a model's cutoff with the date of each task's fix. `meta.json` has the commit IDs (`base` and `fix`), and the git history has their dates.
- Source repo is public: instances are open-book by policy (`origin_visibility: public`). Default agent egress allows fetching the origin. Use for within-agent regression and pipeline work, not cross-vendor ranking.

## What the tasks are

Each instance is a specified change: instruction (from the fix commit body, test-authoring directives stripped), container image of the pre-fix code, hidden reference tests, and the human's fix as the reference solution. Harbor task format, verifiable with `prospect reverify`.
