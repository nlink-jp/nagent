# The independent pre-release passes over v0.7.3 (warning of a task runbook that can never start): findings and handling (2026-12-03)

> Subject: the changes after v0.7.2 (205b7fe): design §17.9 (8819039) and its implementation (6f38c27)
> Checked against: the code and the approved design (§16 and §17 included)
> How: one independent verifier per pass (ADR-029). The verifier was told not to report what the §17.1 line and §12.7 accept as remaining, and not asked for new protections

## Pass 1 (8819039 and 6f38c27; one verifier; no high or medium)

`go vet ./...`, `gofmt -l` and `make docs-check` passed. `go test -count=1 ./...` failed once on `internal/worker`'s `TestRunDeliveryStopsTheGroup` and passed when run again (a test the change does not touch; see "The test that wobbled" below). The judgement (`task` only, strictly "more than"), the five places, leaving the next-day notice, the notification going once and not again across a restart, reading an older `notify.json`, a nil set and reloading were as designed. Of 20 mutants 15 were caught and 5 survived (one changes nothing; the other four are finding 4).

| # | Weight | Finding | Handling |
|---|---|---|---|
| 1 | Low | Set right and then back to the same values, a runbook was not notified again: its record (`never_sent` in `notify.json`) stayed after it no longer qualified, and the pair set back matched it | Fixed (da27388). The record of a runbook that no longer qualifies is forgotten, as is that of a runbook gone from the set. Mutants that drop the forgetting or forget everything are caught |
| 2 | Low | Manual 18.13's "the queued task then starts" does not hold after lowering `tokens_per_run`: the runbook's fingerprint changes, and an approved task goes back to review with `runbook_changed` | Fixed (f32bbbf; fixed further by pass 2's finding 1) |
| 3 | Info | The design's next step for the notification ("raise `[budget].daily_tokens` in `set.toml`") differed from the code ("raise it with `/runbook budget`") | The design follows the code (da27388), as the budget notice says it |
| 4 | Info | Four mutants survived: dropping the runbook's version from the record's key, naming the last id, counting states other than `queued`, one record for the kind | Tests added (da27388); all four are caught |
| 5 | Info | A disabled runbook is warned of too, which the design and the docs did not say | Added to design §17.9 and the reference (da27388): enabling it would not make it start |
| 6 | Info | Manual 18.8 did not name confirming among where the warning shows | Added (f32bbbf) |

### The test that wobbled

`TestRunDeliveryStopsTheGroup`, which failed in pass 1, was looked into. When the 300 ms limit comes before the delivery script has written its background child's pid, the test waits five seconds for a file that never comes and fails: a race in the test, seen under load. The group is now checked on the second run, cancelled once the pid is written (b3c8537); the timed-out run checks it only when the pid was written. Mutants that stop only the group's leader, give the child no group of its own, or ignore the cancel are all caught.

## Pass 2 (the fixes from 6f38c27 to b3c8537; one verifier; no high or medium)

`go vet ./...`, `go test -count=1 ./...` (twice), `gofmt -l` and `make docs-check` passed. The fixed `TestRunDeliveryStopsTheGroup` did not fail in 30 runs beside the whole suite, nor in 120 runs of six binaries at once. Pass 1's findings 1, 3, 5 and 6 were resolved; the forgetting's lock order, saving only on a change, not being called while the set is nil or being reloaded, and agreeing with the renaming of an unknown runbook were checked too. Of 16 mutants 14 were caught and 2 survived (findings 2 and 3).

| # | Weight | Finding | Handling |
|---|---|---|---|
| 1 | Low | Manual 18.13's "goes back to review and starts once approved again" does not hold for a task its schedule queued (it has no approval, so it does not go back to review: it starts once the runbook is confirmed, and is stopped `unconfirmed` if the worker reads the runbook first). Saving in a session confirms the runbook | Fixed (9989418) |
| 2 | Low | A mutant that does not save the forgetting to `notify.json` survived: set right, restarted before anything else is saved, and set back, the runbook is not notified | Test added (3063953); caught |
| 3 | Low | A mutant that keeps a qualifying runbook's record only while it has a queued task survived: the record goes when its tasks go, and the next task is notified again with the same pair | Test added (3063953); caught |
| 4 | Info | 18.13's "after raising `daily_tokens` the queued task starts" waits for the next day when less than `tokens_per_run` is left of the day | Fixed (9989418) |
| 5 | Info | Set right and back while the worker is stopped or between reads, the worker does not see the change, so it does not notify again | Accepted as within the design. The `status` notice and the `nagent worker runbooks` warning still show |

## Fixed after pass 2 (not independently checked)

The fixes for pass 2's findings 1 to 4 (the tests in 3063953, the manual in 9989418) were checked only by their author's mutants (both survivors of findings 2 and 3 are caught); no third pass was run (one needs the user's consent).
