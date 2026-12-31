# Changelog

## [v0.3.0](https://github.com/ARMeeru/prospect/compare/v0.2.3...v0.3.0) - 2026-12-31

### Features and improvements
- feat(reverify): flag hunks of the fix that the graded tests don't notice by @suvvvv in https://github.com/ARMeeru/prospect/pull/102
### Bug fixes
- fix: keep long commit messages whole in the instruction by @ARMeeru in https://github.com/ARMeeru/prospect/pull/108
### Documentation
- docs: drop the August 2026 survey numbers by @ARMeeru in https://github.com/ARMeeru/prospect/pull/107
### Maintenance
- ci: give the container tests 15 minutes by @ARMeeru in https://github.com/ARMeeru/prospect/pull/103

## [v0.2.3](https://github.com/ARMeeru/prospect/compare/v0.2.2...v0.2.3) - 2026-12-24

### Security
- fix(reverify): build only prospect's own Dockerfiles and limit each run by @ARMeeru in https://github.com/ARMeeru/prospect/pull/101
### Documentation
- docs: sort the Echo tasks by hints and add reporting rules by @ARMeeru in https://github.com/ARMeeru/prospect/pull/97
- docs: add Haiku 5.5 and Sonnet 5.6 results on the Echo suite by @ARMeeru in https://github.com/ARMeeru/prospect/pull/99

## [v0.2.2](https://github.com/ARMeeru/prospect/compare/v0.2.1...v0.2.2) - 2026-12-24

### Bug fixes
- fix(deleak): name the function the change is in, not git's hunk hint (#12) by @Beehtrix in https://github.com/ARMeeru/prospect/pull/14
- fix(score): refuse a folder that mixes agents or models by @ARMeeru in https://github.com/ARMeeru/prospect/pull/93
- fix(mine): keep tasks with the same title apart by @ARMeeru in https://github.com/ARMeeru/prospect/pull/94
- fix(issues): stop when a GitHub lookup fails by @ARMeeru in https://github.com/ARMeeru/prospect/pull/95
### Documentation
- docs: update the Echo datasheet for the v0.2.1 suite by @ARMeeru in https://github.com/ARMeeru/prospect/pull/85
- docs: list two Echo tasks whose tests ask for more than the issue by @ARMeeru in https://github.com/ARMeeru/prospect/pull/87
- docs: list the Echo tasks whose tests go beyond the instruction by @ARMeeru in https://github.com/ARMeeru/prospect/pull/88
- docs: link the Echo suite download by @ARMeeru in https://github.com/ARMeeru/prospect/pull/89
- docs: tell readers to keep model runs in their own folder by @ARMeeru in https://github.com/ARMeeru/prospect/pull/91
- docs(readme): say what a task checks and how to read a score by @ARMeeru in https://github.com/ARMeeru/prospect/pull/96

## [v0.2.1](https://github.com/ARMeeru/prospect/compare/v0.2.0...v0.2.1) - 2026-12-23

### Bug fixes
- fix(mine): take the pull request number from the end of the subject by @ARMeeru in https://github.com/ARMeeru/prospect/pull/79
- fix(issues): run the leak checks on linked issue text by @ARMeeru in https://github.com/ARMeeru/prospect/pull/80
### Documentation
- docs: say that the Echo tasks can't be downloaded yet by @ARMeeru in https://github.com/ARMeeru/prospect/pull/82
### Maintenance
- ci: run the README quickstart on Docker by @ARMeeru in https://github.com/ARMeeru/prospect/pull/77
- ci: skip slow checks that a pull request can't affect by @ARMeeru in https://github.com/ARMeeru/prospect/pull/81

## [v0.2.0](https://github.com/ARMeeru/prospect/compare/v0.1.3...v0.2.0) - 2026-12-23

### Features and improvements
- feat(suite): record the prospect version in each stage record by @ARMeeru in https://github.com/ARMeeru/prospect/pull/62
- feat(mine): pin the task base image by digest by @ARMeeru in https://github.com/ARMeeru/prospect/pull/66
- feat(cli): add help and version, and say what a first run needs by @ARMeeru in https://github.com/ARMeeru/prospect/pull/68
### Bug fixes
- fix(reverify): verify a task when a panic hides its other tests by @ARMeeru in https://github.com/ARMeeru/prospect/pull/67
- fix: escape text from suites and repositories in output and reports by @ARMeeru in https://github.com/ARMeeru/prospect/pull/69
- fix(issues): use the right linked issue and keep its whole text by @ARMeeru in https://github.com/ARMeeru/prospect/pull/70
- fix(score): refuse a folder with no trials by @ARMeeru in https://github.com/ARMeeru/prospect/pull/71
### Documentation
- docs(cli): say that --env values are stored in plain text by @ARMeeru in https://github.com/ARMeeru/prospect/pull/63
- docs: hide the contributing note in the PR template by @ARMeeru in https://github.com/ARMeeru/prospect/pull/64
- docs: add a quickstart and the rebuilt Echo results by @ARMeeru in https://github.com/ARMeeru/prospect/pull/72

## [v0.1.3](https://github.com/ARMeeru/prospect/compare/v0.1.2...v0.1.3) - 2026-12-22

### Security
- fix!: limit what a suite or repo from someone else can do by @ARMeeru in https://github.com/ARMeeru/prospect/pull/59

## [v0.1.2](https://github.com/ARMeeru/prospect/compare/v0.1.1...v0.1.2) - 2026-12-22

### Security
- fix: refuse suites that can reach files outside them by @ARMeeru in https://github.com/ARMeeru/prospect/pull/58
### Bug fixes
- fix(mine): record added tests that already pass on base by @ARMeeru in https://github.com/ARMeeru/prospect/pull/36
- fix(emit): drop trailers and template headings from instructions by @ARMeeru in https://github.com/ARMeeru/prospect/pull/37
- fix(reverify): mark host failures as infra-error by @ARMeeru in https://github.com/ARMeeru/prospect/pull/51
- fix(reverify): run the full trial budget and add a flaky verdict by @ARMeeru in https://github.com/ARMeeru/prospect/pull/52
- fix(deleak): keep test directives within sentence boundaries by @rajvveer in https://github.com/ARMeeru/prospect/pull/53
- fix(reverify): require a witness for every fail-to-pass test on every trial by @ARMeeru in https://github.com/ARMeeru/prospect/pull/56
### Documentation
- docs(datasheets): record the 2026-12-18 echo rebuild and re-audit by @ARMeeru in https://github.com/ARMeeru/prospect/pull/43
- docs(contributing): stop saying unsigned PRs can be squashed by @ARMeeru in https://github.com/ARMeeru/prospect/pull/55

## [v0.1.1](https://github.com/ARMeeru/prospect/compare/v0.1.0...v0.1.1) - 2026-12-19

### Security
- fix(scripts): take the dogfood token from the environment only by @ARMeeru in https://github.com/ARMeeru/prospect/pull/33
- fix(mine): drop credentials from the recorded origin URL by @ARMeeru in https://github.com/ARMeeru/prospect/pull/34
### Bug fixes
- mine: ship test fixtures with the tests, not the solution by @suvvvv in https://github.com/ARMeeru/prospect/pull/15
- fix(reverify): give the base run the support files the fix adds by @ARMeeru in https://github.com/ARMeeru/prospect/pull/35
- fix(gitx): grade only `Test*` and `Fuzz*` functions a new commit adds (#9) by @Beehtrix in https://github.com/ARMeeru/prospect/pull/13
### Documentation
- docs: add contributing guide, PR template and issue forms by @ARMeeru in https://github.com/ARMeeru/prospect/pull/27
- docs: label task-quality reports from the issue form by @ARMeeru in https://github.com/ARMeeru/prospect/pull/28
- docs: drop claims the repo can't back up by @ARMeeru in https://github.com/ARMeeru/prospect/pull/31
- docs: add a code of conduct by @ARMeeru in https://github.com/ARMeeru/prospect/pull/32
- docs: map the build pipeline in the contributor guide by @ARMeeru in https://github.com/ARMeeru/prospect/pull/39
### Maintenance
- style: gofmt the remaining files and check formatting in CI by @ARMeeru in https://github.com/ARMeeru/prospect/pull/30
- ci: group GitHub release notes by pull request label by @ARMeeru in https://github.com/ARMeeru/prospect/pull/40
- ci: keep a release PR open and publish on merge with tagpr by @ARMeeru in https://github.com/ARMeeru/prospect/pull/41

## [v0.1.0](https://github.com/ARMeeru/prospect/commits/v0.1.0) - 2026-12-12

- Phase 1: build, score, metadata unification by @ARMeeru in https://github.com/ARMeeru/prospect/pull/1
- docs(datasheets): record echo container re-verification by @ARMeeru in https://github.com/ARMeeru/prospect/pull/2
- docs(readme): note what the failure witness misses by @ARMeeru in https://github.com/ARMeeru/prospect/pull/16
- docs(datasheets): list known problems in the echo tasks by @ARMeeru in https://github.com/ARMeeru/prospect/pull/17
- ci: add CI workflow, Dependabot config and security policy by @ARMeeru in https://github.com/ARMeeru/prospect/pull/24
- Ignore generated suite and scorecards by @Rewaskc02-lang in https://github.com/ARMeeru/prospect/pull/23
- fix!: require --allow-host-exec and harden task emission by @ARMeeru in https://github.com/ARMeeru/prospect/pull/25
