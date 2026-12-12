# The findings of the independent verification of the design for calls from outside (§27), and how they were handled (2026-12-12)

> Subject: the draft of design §27 (handing a call over, the worker's judgment and the held call, just after waking, `--wait` and the exit codes, the tag and telemetry, where it shows, ADR-0007, the test design)
> Checked against: RFP addendum I (approved, I-Q1 to I-Q7), the measurement record `measurements-addendumI-2026-12-12.md`, the code (v0.14.0, 9ff1c67), design §10.3, §10.4, §11.3, §11.10, §11.11, §12.7, §14.13 and §16, nagent's ADRs, the organization's knowledge and working records
> How: one independent verifier, one pass, then stop (ADR-029). The verifier only read and changed no file. The findings were checked in the code and sorted before being applied to the design; none was applied automatically. What the user should decide went into design §27.14's points for decision

1 high, 5 medium, 7 low. All 13 were taken.

The verifier checked these facts the design gives and found them right.

- Every code fact in §27.2: the tick's flow and reading `reload` only on `SIGUSR1`, `Tick`'s order of judgment and `wakeGate`, how `Fire` branches and its `Key`, `Running`'s 3 conditions, `checker.trigger`, `Timed` and `RunsUnapproved`, the declaration being in the runbook's hash, `ledger.New`, `look`, `responding`, `starting` and `Notify`, `status`'s recent fires, `propose_runbook`'s 4 keys.
- No code splits the ledger on `Source == "time"`. Making a `task` entry from outside `Timed` makes `stopUnconfirmed`, `timedUnapproved` and `Running` work as for a time entry.
- §27 contradicts none of RFP I.2's items, I-Q1 to I-Q7 or I.3's out of scope. The use of the measurement's X1 to X8, the DarkWake's 24 seconds and the 0.11 seconds after waking is right.
- Exactly one of the caller's removal and the worker's taking succeeds. Exit code 1 matches `cmd/root.go`. ADR number 0007 is free.

## Findings and how they were handled

| # | Weight | Section | Finding | Handling |
|---|---|---|---|---|
| 1 | high | §27.5, §27.7, §27.4 | `RunbookDispatcher.Fire` returns nothing, and a discovery fire waits in memory in `waiting`. Through the stops inside `Fire` (runbook gone, stopped, `heldReason`, a ledger error), `dropWaiting`, `startNext`'s drops and the worker ending, it vanishes after `fired` without starting. There is also the path of crashing after `.taken` and before `.state`. `--wait` never ends and `.state` is never cleaned up | Taken. A way to write the whereabouts with a table of paths, the cleanup at start and a 24-hour cutoff were added, with tests and a mutation |
| 2 | medium | §27.5 | The `Fire` struct has no call id, tag or count of folded calls, yet the ledger's `Key`, the link to the run and `trigger.fired`'s attributes use them | Taken. `Calls` and `Source` were added to `Fire` |
| 3 | medium | §27.5 | `LastFired` is the scheduled time, and advances even for a fire only recorded. A call just after a make-up fire would start within the interval, and a time during a pause would stop a call | Taken. It counts from the wall time handed to `Fire`, and what was not handed does not count |
| 4 | medium (high, depending on how it is built) | §27.5 | An entry for a runbook with no schedule in `schedule.json` would count from an empty `LastEval` and `Anchor` once `cron` or `every` is added later, and keep emitting `missed` for a long time | Taken. A separate file, `handed.json`; `schedule.json` is not changed. A test was added |
| 5 | medium | §27.5, §27.6 | `gated` is raised inside `Tick`. Judging in the signal branch or before `Tick` would start a call just after waking at once | Taken. Placed in the tick's body, after `Tick` and before `Step`. A test was added |
| 6 | medium | §27.5 | Judgment 8 lacks spent tokens, records that cannot be read (J15) and `NeverStarts`. The note on judgments 1 to 8 (the same as a time fire's `paused` and `missed`) is not accurate either | Taken. Judgment 8 was widened and the note corrected |
| 7 | low to medium | §27.11 | Of I.4's done-when conditions, there are no tests for the tag not entering the child or for `kind = external` in `trigger.fired` | Taken. Added |
| 8 | low | §27.4, §27.5 | Writing `.state` through a temporary file and rename is not written | Taken. Written as `writeAtomic` |
| 9 | low | §27.4 | `ReadDesired` follows links and does not check for a regular file; "at the level of `desired`" is not the fact. `os.Root` follows links inside the root even with `O_NOFOLLOW` | Taken. The wording was corrected, and opening by path and checking with `Lstat` and `SameFile` was written |
| 10 | low | §27.3 | The confirmation's diff calls a change to the declaration only "the declaration", without naming `external` | Taken. A line naming it is added, with a test |
| 11 | low | §27.10 | ADR-0002's consequences limit the tick's work. Adding a directory read needs ADR-0007 to cite or amend it | Taken. ADR-0007 amends it in part, and ADR-0002 gains one line |
| 12 | low | §27.7, §27.4 | The limit of `--wait` without `--timeout`, and the exit code at the limit of 64, are not written | Taken. Why there is no limit, and 3 (`too_many_calls`), were written |
| 13 | low | §27.8 | Recent fires show up to 8 `trigger.` lines, so calls every minute push fire and run lines out | Taken. Call lines are counted apart, up to 3 |
