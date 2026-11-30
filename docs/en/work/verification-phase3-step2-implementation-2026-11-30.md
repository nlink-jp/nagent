# Findings of the pre-release independent verification of the Phase 3 step 2 implementation, and their handling (2026-11-30)

> Translated from the Japanese original ([verification-phase3-step2-implementation-2026-11-30.ja.md](../../ja/work/verification-phase3-step2-implementation-2026-11-30.ja.md)), which is the record.

> Reviewed: the diff from the approval of design §11 (5c83463) to the end of the implementation and the check on the machine (1171b90). The second pass: the diff that fixed the first pass's findings (1171b90 to 6182f56)
> Checked against: design §11 (with the F1–F15 fixes and decisions Q1–Q6), §9, §10; ADR-0002, ADR-0003; the Phase 3 step 2 measurements; RFP §2, §5
> Method: the first pass was split between two independent reviewers (A: the supervisor core — loading runbooks, the ledger, the process table, the dispatcher; B: the child's path, the controls, configuration, telemetry, docs). The second pass was one reviewer on the fix diff only. Each was one pass (ADR-029). The reviewers were told not to touch this machine's launchd or the installed worker. Findings were triaged before fixing, never applied automatically
> Handling: first pass 20 findings (1 high), second pass 10 (none high) plus points on tests and docs. All fixed. Each fixed finding got a test that fails with the fix removed, and removing it was checked (except A12; see below)

## First pass

### A: the supervisor core (13 findings, 1 high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| A1 | High | A tick while the idle runbook itself runs ends the idle period, and the count starts again when it ends, so it loops all day (against F11) | Fixed. The idle runbook's own run does not end the period |
| A2 | Medium | A backgrounded command drops out of the record once the shell that started it ends, and cannot be stopped; what a normally ended run leaves is not stopped | Fixed. A record stays while its process lives, and a group leader's while its group has a member; what is recorded is stopped at the end of every run too (refined further by C2, C3, C5) |
| A3 | Medium | Every ledger add reads the whole ledger, so a discovery of 100 tasks holds the tick for tens of seconds | Fixed. An ingest takes one lock and one read (`AddMany`) |
| A4 | Medium | The run is taken out of `worker/children` before it is ingested, so a crash mid-ingest loses the rest | Fixed. It is rewritten after ingest and the ledger are settled (refined further by C6) |
| A5 | Medium | A timed task that fails to start stays "running" for its schedule, and later fires are missed; a fire that cannot be queued is dropped silently | Fixed. Entries that have failed for good leave the index; a fire that cannot be queued is recorded as missed (`ledger_full`, `ledger_error`) |
| A6 | Low–medium | If the worker dies right after starting a child, before recording it, the child stays and the task runs again | Fixed. The child writes itself to `child.json` first thing, and the cleanup stops it from there (refined further by C1) |
| A7 | Low | The reason `max_turns` is never recorded | Fixed. The child writes it to `child.json` (for discoveries too, C10) |
| A8 | Low | The cleanup's ingest trusts `feeds` from `spec.json` on disk; ids go into paths unchecked | Fixed. The loaded runbook's `feeds` are used, and ids are checked |
| A9 | Low | The ledger is written before the lock is taken; an unreadable ledger leaves the index nil, and writing to it panics on every restart | Fixed. Initialising runs after the lock; the index always exists |
| A10 | Low | A discovery naming its `source` "time" makes a task runbook's schedule look busy | Fixed. Timed entries are told by a mark only the time trigger sets (`timed`) |
| A11 | Low | A run directory with a leftover temporary file cannot be removed, and pruning then removes too much; half-written ledger entries stay | Fixed. The known names' temporary files are removed too; half-written entries go after a day (narrowed by C7) |
| A12 | Low | After a child ends, a signal could reach a reused process group; something holding the output pipe makes the wait endless | Fixed. The start time is checked before signalling, and the wait is bounded (5 s). The moment cannot be made in a test; checked by reading the code |
| A13 | — | Test gaps (a tick during idle, a failed start, pruning, a cancel across a restart, an orphan, an interrupted ingest) | Filled |

### B: the commands, the child's path, docs (7 findings, none high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| B1 | Medium | The operator's approve, reject, cancel and retry leave nothing in the audit log | Fixed. `ledger.state`, and `intake.evaluation` for each review verdict (without the reason's text) |
| B2 | Medium | Several §11.15 properties have no test (MCP, `[directories]`, `never` in the policy file and `.nagent.toml`, on-request advertising, `SIGTERM`); one check was vacuous | Fixed. Child-process tests with a fake MCP server played by the test binary; the task's text is checked to arrive nonce-wrapped |
| B3 | Low–medium | A newline in a title or summary can forge rows of the ledger list | Fixed. Shown on one line |
| B4 | Low | `status` and `approve` judge by the runbook set on disk, not the one the worker loaded | Fixed. They say so, and `approve` suggests a reload |
| B5 | Low | Tools a child can never run are accepted when declared, and the docs do not say | Fixed. Refused at declaration, listed in the manual |
| B6 | Low | Notify says it told a hand-run worker even when the signal failed | Fixed |
| B7 | Low | The child does not check its spec's body | Fixed (reworked by C8: the whole spec's hash on the command line) |

Docs: the manual's "they write only `project` and `add_dirs`" said too much (the session's work directory and the temporary places are writable too). Fixed.

## Second pass (the fix diff only; none high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| C1 | Medium | A6's fix does not find a discovery or idle child, which has no ledger entry | Fixed. The run id is recorded before the start, and a child whose parent has gone stops itself |
| C2 | Medium | What a shell that ends within a second put in the background is not seen by the look every second | Fixed. A shell command is recorded the moment it starts; anything else (what an MCP server backgrounds) relies on the look, as the design now says |
| C3 | Low | The record keeps stale entries it never uses, and the cap drops the oldest | Fixed. Only live processes and group leaders (while the group lives) are kept, leaders first |
| C4 | Low | An ingest marks keys seen even for entries that did not go in, so they count as duplicates later | Fixed |
| C5 | Low | The group rule can reach the worker's own group if a child joins it | Fixed. Groups are stopped only through their recorded leader, never the caller's own |
| C6 | Low | With no runbook set loaded, a left discovery's report is dropped | Fixed. Looked for at start and at every reload, waiting until a set loads |
| C7 | Low | An entry that fails to read only for now can be pruned | Fixed. Only entries with no `entry.json`, or one that is not JSON |
| C8 | Low | The body hash sits in the file it protects, and the tools and the rest are not covered | Fixed. The whole spec's hash is passed on the command line |
| C9 | Low | The audit's "from" state can be stale and attribute the worker's move to the operator | Fixed. Only the move the call itself made is reported |
| C10 | Low | A discovery stopped at `max_turns` does not say so | Fixed |

The points on tests (no test for A2's stop at the end, the orphan test passing under the old rule, a test relying on a fixed wait, the child's side of `child.json`, initialising under the lock) were filled too. The outdated design text (§11.4, §11.5, §10.10) was fixed, and §11.17 sums up what changed.

Verification ends with the second pass (a third needs the maintainer's consent).

## The v0.3.1 fix (the review gate)

After v0.3.0 was released, an automated security review found that an entry failed under review because its runbook vanished went back to the queue on `ledger retry` and ran without passing review. It was fixed (d95f061), and the fix diff had one independent pass: nothing high or medium, three low findings, all fixed.

| # | Severity | Finding | Handling |
|---|---|---|---|
| D1 | Low | Retry chooses where the entry goes from a copy read outside the lock (harmless: the check before a start stops it) | Fixed. Decided from the entry reread under the lock. The race cannot be made in a test; checked by the code's shape |
| D2 | Low | Design §11.10's table lacks queued → review, review → failed and queued → failed | Fixed |
| D3 | Low | No test retries an approved entry, an entry whose approval was cleared, or retries from the command | Added |

The fix diff (d95f061 to eb56ee6) had a second pass: nothing high or medium, two low findings, both fixed.

| # | Severity | Finding | Handling |
|---|---|---|---|
| E1 | Low | The new Retry no longer checks the transition table (`allowed`); the result is the same today | Fixed. It checks the table |
| E2 | Low | The tests' setup discards errors, so a failed setup could turn a case into another one | Fixed. Setup errors stop the test |

Verification ends with the second pass.
