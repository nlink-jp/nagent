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

## The real-machine check (§27.15, the development build v0.14.0-21-g410d3fb at 410d3fb, with the operator's consent)

To leave the real configuration and state alone, a directory under the home was made and the development build run as launchd's worker by a plist giving it as HOME (the job's name the same; the Homebrew build's job was taken out for the time. The real plist was not touched; its SHA-256 compared the same afterwards). The configuration is the set `local` (LM Studio, google/gemma-4-26b-a4b) only. The runbooks are a `discovery` that can be called from outside (`min_interval = "2m"`, listing the project's files only) and the `task` it feeds, written by hand and confirmed with `nagent worker runbooks confirm`. No paid model was called. The real worker has no runbook set, so no work stopped while it was out.

- **Terminal**: `fire find --source term` printed `started` and the run's id and exited with 0. The child was `done` in 11 seconds.
- **ssh**: called after logging in to this machine over ssh (the host key recorded in a file of the check, not the real `~/.ssh/known_hosts`): `held (min_interval)`, 0. Started at the tick the interval ended, `done`. The signal reached the worker from outside the login session.
- **cron**: one line running for one minute was put in the operator's empty crontab, and after the result it was emptied again with `crontab -r`. `held (min_interval)`, 0; started when the interval ended, `done`.
- **`min_interval`**: called with `--wait` within the interval: `held (min_interval)`, waited, started at the tick the interval ended (2 min 1 s after the previous start), printed only the `done` line and exited with 0. No answer of the child is printed. Another call meanwhile was `folded`, and `trigger.fired` came once with `calls: 2`. A fire from outside has the call's time as `Scheduled`, so this one, after 89 seconds, is `late` (as §27.5's "What is handed to Fire" says).
- **Repeated during a run**: the first `started`, the second during the run `held (previous_running)`, the third `folded`. After the run ended, both started once together at the tick `min_interval` ended.
- **While paused**: `refused (paused)`, 3, during `pause`. A tag of the wrong shape: 1, no call written. A runbook that is not there (`no_runbook`) and one that cannot be called (`not_external`): the caller read them first and wrote nothing, 3.
- **`WatchPaths` and sleep**: called from a temporary launchd job watching a file (its plist in the check's directory, none in `~/Library/LaunchAgents`): `started`, 0. The operator put the machine to sleep (asleep at 15:39:24, DarkWake 15:39:29–15:39:49, awake at 15:41:32), and a watcher that saw the clock jump on waking touched the file. The call at 15:41:33 was `held (waking)`, and at 15:42:32, 60 seconds after waking, it started once, `done`. No call came during the DarkWake.
- No defect found.
- Cleanup: the watching job was taken out, and the Homebrew build's job put back with the original plist (v0.14.0; nothing added to the real state directory or configuration). The crontab stays empty.

