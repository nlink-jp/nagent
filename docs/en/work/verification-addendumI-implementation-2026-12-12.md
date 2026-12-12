# Findings and handling of the release verification of the calls from outside (§27) (2026-12-12)

> Subject: the 6 commits 7699b3b..b2ea0dc (the declaration, the worker's taking and judgment, `nagent worker fire`, the display, the TUI, the docs)
> Compared with: design §27, nagent ADR-0007, RFP addendum I, CLAUDE.md, AGENTS.md
> Method: one independent verifier. The verifier changed nothing in the shared working copy and checked with probe tests in its own clone. The findings were checked in the code and sorted before they were applied; none was applied automatically. The user approved the 3 that change the design (1, 2 and 6) (design §27.17)

1 medium, 7 low. All 8 were taken.

What the verifier checked and found right:

- The order of judgment and the reason codes (§27.5, 1 to 11). The judgment's place in the tick, after `Tick` and before `Step`. With `leaving`, refusing as `restarting` without calling `Tick`.
- The caller's withdrawal (removing `.call`) and the worker's taking (renaming to `.taken`): only one succeeds. The 5 seconds and the further 5 split correctly into 3 and 6.
- Every path to an end state but finding 1's (the drops inside `fire`, `dropWaiting`, `startNext`, a failed start, `finish`, following a ledger entry, the cleanup at start).
- `min_interval` counts from the wall time in `handed.json`, does not count fires only recorded, and writes nothing to `schedule.json`.
- The tag enters neither `Spec` nor the ledger's `Key`. The reading guards (`O_NOFOLLOW`, a regular file, `SameFile`, 1 KiB, unknown fields). The limits (64, 24 hours, 256).
- The exit codes but finding 2's. The display goes through the inert streams. The declaration's checks and the confirmation's diff.

## Findings and handling

| # | Weight | Where | Finding | Handling |
|---|---|---|---|---|
| 1 | medium | `calls.go` `pruneCalls`, `setCalls` | The 24-hour cutoff reaches calls still followed. A call held for a 24-hour `min_interval`, or behind a task waiting for the next day's budget, becomes `lost`, and the run that goes on rewrites the end state to `done` | Taken (a design change, approved). The cutoff applies only to a call nothing follows any more, and an end state is never rewritten. Tests and mutations added (746ec43) |
| 2 | low | `fire.go` `fireResult` | Without `--wait`, a start that failed in the same tick exits 4, a drop 5. The design and docs said 0 or 3 | Taken (a design change, approved). The code stays; design §27.7 and the docs say so |
| 3 | low | `calls.go` `readCallFile` | A call's `runbook` is not checked for shape, and free text reaches `trigger.call` | Taken. A call whose runbook is not a runbook's name is unreadable (4faa512) |
| 4 | low | `calls.go` `callNames` | The directory is cut at 4,096 entries, so with many other entries a new call goes unseen and `PendingCalls` counts short | Taken. It is read whole, in parts, collecting only the names of the kind asked for (4faa512) |
| 5 | low | `calls.go` `takeNewCalls` | An unreadable call's `.taken` stays until the next start, which answers it | Taken. It is removed at once (4faa512) |
| 6 | low | `calls.go` `TakeCalls` | A call's age is not checked. A call left behind starts a run days later (against I-Q4) | Taken (a design change, approved). A call more than a minute old when taken is refused as `stale` (judgment 0, 8cae77d) |
| 7 | low | docs | The confirmation wording the Japanese reference quotes differs from the real one. CHANGELOG's and the design's `external (min 10m)` is `10m0s` in fact. §11.3's table did not follow §27.3. Leaving for a version change gives `restarting` | Taken. Corrected |
| 8 | low | tests | Tests §27.11 named were missing (one start at 60 s after waking, a sleep again restarting the count, fires only recorded, the protected places, a full ledger, drops of a held call other than `paused`, an end state never rewritten) | Taken. Added (c10e460; the end state in 746ec43) |

## The second pass (the fixed diff, b2ea0dc..4a0fd3a)

Another independent verifier was put on the fixed diff only (ADR-029's second). 5 low findings and 1 test gap; all were taken (ab75d29 and the docs' corrections). None was high or medium.

What the verifier checked and found right: the cutoff reaches only calls nothing follows; the end-state guard does not stop the cleanup at start's or `followCalls`' rightful writes; the `runbook` check is the caller's; `callNames` always ends and its memory is bounded; removing a link's `.taken` does not remove what it leads to; `stale` refuses no rightful call (a clock set back refuses nothing); §11.3's table matches the checks.

| # | Weight | Where | Finding | Handling |
|---|---|---|---|---|
| 1 | low | `calls.go` `followedCalls` | A ledger entry that is there but does not read is kept by `Prune` too, and the call is followed for good, never reaching an end state (a regression of the first fix) | Taken. Only an entry that reads follows a call; behind one that does not, the call is `lost` after a day. Test added |
| 2 | low | the Japanese reference | The confirmation's value is the TOML string itself (`10m`); correcting it to `10m0s` was wrong (`10m0s` is `worker runbooks`' column) | Taken. Back to `10m` |
| 3 | low | the reference's `trigger.call` | `start_failed` never appears in `trigger.call` | Taken. Removed from the list |
| 4 | low | design §27.7, §27.17, the reference | A failed start is written over `fired` later in the same tick, so 4 without `--wait` depends on when the caller reads (5 is certain) | Taken. Wording corrected |
| 5 | low | `calls.go` `settleCallsAtStart` | A `.taken` that cannot be removed (a directory with contents) is answered at the next start | Taken. At start too, a `.taken` that does not read as a call is not answered. Test added |
| — | test | `followedCalls`' `waiting` branch | Removing it passes the tests | Taken. A test of a discovery call waiting for the slot past a day not being cut off |

Each fixed branch was checked to fail the added tests when removed. No third pass was made (ADR-029: a third is by the maintainer's consent).
