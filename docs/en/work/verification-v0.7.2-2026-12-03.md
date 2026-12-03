# The independent pre-release passes over v0.7.2 (the autonomous-runs reference and manual chapter 18): findings and handling (2026-12-03)

> Subject: the changes after v0.7.1 (c0b081c): three operator messages fixed (f1e23df), design §17.8 (a62046d), the autonomous-runs reference `reference/worker` and manual chapter 18 (8a3ffe8); with them a26067c (cmd's tests run with a home and a TMPDIR of their own), which came after v0.7.1's pass 2 and had not been independently checked
> Checked against: the code and the approved design (§16 and §17 included)
> How: one independent verifier per pass (ADR-029). The verifier was told not to report what the §17.1 line and §12.7 accept as remaining, and not asked for new protections

## Pass 1 (c0b081c to 8a3ffe8, and a26067c; one verifier; high 1, medium 3)

`go vet ./...`, `gofmt -l` and `make docs-check` passed; `go test ./...` failed on one cmd test (H1). f1e23df's fixes were right and §17.8's list matched the code. Of 14 mutants 9 were caught and 5 survived (M4). Chapter 18's "how you know it worked" messages matched cmd's and uitext's strings word for word, and the en and ja contents did not differ.

| # | Weight | Finding | Handling |
|---|---|---|---|
| H1 | High | The manual's sample runbook was rewritten with `can`, so the test that reads it still expected the old tools list, and `go test ./...` failed | Fixed (9445428). The expectation is built from the `can` list. A mutant changing the sample's tools is caught |
| M1 | Medium | After a26067c, the tests' `go build` downloaded a Go module cache into the fake home each run and left it read-only in the temporary directory (about 673MB a run), fetching modules every time | Fixed (88236df). `GOENV`, `GOPATH`, `GOMODCACHE` and `GOCACHE` are pinned to their real values before the home is replaced. What was left was removed with the user's consent |
| M2 | Medium | The reference said `can` and `tools` giving the same tools give the same fingerprint, but the fingerprint includes the file's bytes | Fixed (2979d4a) |
| M3 | Medium | The reference said how to write a model set is in the configuration reference, which does not have it | Fixed (2979d4a). It points to the manual's 15.3 |
| M4 | Low | The test held the budget notices' next steps only by substrings (`set.toml`, `[budget].`, `nagent worker runbooks`, the runs notice) | Fixed (3131e16). The five survivors are caught |
| L1 | Low | 18.12 and appendix D said the records are removed after 90 and 30 days, unconditionally (they are removed when the next child starts, and by the running worker every hour; nothing is removed after `uninstall`) | Fixed (2979d4a) |
| L2 | Low | 18.8's steps for changing `[breaker].consecutive` lacked the check and the `reload` | Fixed (2979d4a) |
| L3 | Low | Appendix A and the configuration reference's `worker` row lacked `runbooks confirm`, `approve --overrule` and `reject --reason` | Fixed (2979d4a) |
| L4 | Low | 18.9's table for reading `status` was not in the order it prints | Fixed (2979d4a), with rows for `version:` and the reminder that it runs only while you are logged in |
| L5 | Low | 18.4 and 18.13's causes of an unconfirmed runbook lacked a change to an intake perspective's `model_set` | Fixed (2979d4a) |
| L6 | Low | The reference said "a thinking block (`<think>` and the like)"; only `<think>` is removed | Fixed (2979d4a) |
| L7 | Low | The reference and design §15.6 said an evaluation stopped by `pause` is not counted, but `pause` does not stop a running child; so did a code comment | Fixed: the reference (2979d4a); the design in §17.8, and the comment (07f65a8) |
| L8 | Low | The reference's states-and-controls table left out that `resume` writes `desired` when the worker is not registered | Fixed (2979d4a) |
| I1 | Info | The reference's table of how a run ends lacked an evaluation child's reasons (`evaluator_no_answer`, `decided`, `runbook_changed`) | Added (2979d4a; fixed further by pass 2's N1) |
| I2 | Info | CHANGELOG's [Unreleased] did not mention the reference and chapter 18 | Added under "Added" (2979d4a) |

## Pass 2 (the fixes from 8a3ffe8 to 2979d4a; one verifier; no high or medium)

`go vet ./...`, `go test -count=1 ./...`, `gofmt -l` and `make docs-check` passed. The tests changed nothing in the real home or `~/Library/LaunchAgents`, and the `nagent-cmd-test-*` in the temporary directory did not grow. Of 23 mutants 21 were caught and 2 survived (N3). Each step's "how you know it worked" in chapter 18 is what cmd and uitext actually print.

| # | Weight | Finding | Handling |
|---|---|---|---|
| N1 | Low | The paragraph on an evaluation child's reasons said `awake_cap`, `exit_<n>` and `cancelled` mean what they mean in the table above, but for an evaluation child they differ (150 seconds a perspective; `exit_<n>` is an end before any model call and is not counted; `cancelled` is the operator deciding the entry while it is evaluated) | Fixed (6e19b36). An evaluation child's reasons are a table of their own |
| N2 | Low | The comment fixed in 07f65a8 put `cancelled` among what is evaluated again | Fixed (290e2e0) |
| N3 | Low | The pinning test read the names it checks from the code's list, so mutants dropping `GOENV` or `GOCACHE` from it survived | Fixed (e17dd55). The test names them itself; both are caught |
| N4 | Info | 251 empty `nagent-read-scratch-*` in the temporary directory | Looked into: made by test runs from 11/30 to 12/3; the tests after a26067c leave none (the count was the same before and after `go test ./...`). Removed with the user's consent |

## Found and fixed after pass 2 (not independently checked)

- **The go command's telemetry child** (e17dd55): mutating for N3 showed `nagent-cmd-test-*` (20KB each) left after short test runs. A telemetry child started by the tests' go command wrote under the test home after it was removed. The test home's go telemetry is off; a mutant that leaves it on is caught.
- **The characterization's file to compare** (1cfc97d): a regression from a26067c. The `.got.txt` a mismatched characterization leaves for the reader was written to `os.TempDir()`, which had become the tests' own TMPDIR and was removed when they ended. It goes to the system's TMPDIR, read before TestMain; a mutant writing to the tests' TMPDIR is caught.

These two were checked only by their author's mutants; no third pass was run (one needs the user's consent). In cleaning up, 13 directories and 251 empty directories the tests and verifiers left in the temporary directory were removed one by one, with the user's consent.
