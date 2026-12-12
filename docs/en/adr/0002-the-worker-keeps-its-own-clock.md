# ADR-0002: The worker decides times itself, and leaves launchd only to keep it running

| Field | Value |
|-------|-------|
| Status | **Accepted** (the work done on a tick is amended in part by [ADR-0007](0007-a-call-from-outside-is-a-signal-the-worker-judges.md)) |
| Date | 2026-11-30 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The design of Phase 3 step 1 (the resident process and the scheduler and triggers). RFP §7 says launchd's and sleep's behaviour is measured on the machine before it is designed |

## Context

Phase 3's digital worker starts runbooks at set times or intervals (RFP §2). On macOS there are two ways to start something at a set time: leave it to launchd's timers (`StartCalendarInterval`, `StartInterval`), or have a resident process read the time and decide itself.

This Mac was measured on 2026-11-30 ([Phase 3 step 1 measurements](../work/measurements-phase3-step1.md)):

- `StartInterval` does not count time asleep. A 60-second job ran once 60 s of awake time had passed (S4). "Every 6 hours" written this way is not every 6 hours of wall time.
- `StartCalendarInterval` folds the fires slept through into one run on waking (S3). How many were missed is not kept.
- launchd's periodic runs can be coalesced and delayed to save power, and a fire while the same job is running is dropped, with no way to learn of it afterwards (S5; the org's knowledge base).
- Go's monotonic clock does not advance during sleep (S1). Sleeping on one long timer until the next time is late by the time asleep.
- launchd's `KeepAlive`, on the other hand, restarted a process that ended every time: 10 s after its previous start, so a process that had been running a while was restarted at once (L1, L3, L6, L7).

## Decision

- Time triggers are decided by the resident `nagent worker` from the wall clock. launchd's timers are not used.
- It ticks at a short interval of 1 s and compares the wall clock with the schedule on every tick.
- Each fire is recorded as on time, late, missed or paused. Missed fires are kept with their count, and whether a catch-up runs follows a rule (design §10.4).
- launchd is left only to keep the process running with `KeepAlive` (design §10.2).

## Consequences

- Missed fires and delays are recorded instead of vanishing. The operator can see "what did not happen, and when" in `nagent worker status` and the telemetry.
- nagent evaluates the schedules (cron fields and intervals) itself, which is more to build and test. It is built so a fake clock can test it.
- Nothing happens while the worker is not running (logged out, stopped); when it starts again it records what was missed in between.
- A 1-second tick is worse for power than launchd's timers. The work done on a tick is held to reading the desired-state file, writing the heartbeat, resolving the binary's link and comparing times. Whether the tick itself is coalesced and delayed to save power was not measured; a delay shows in each fire's record as `late`.

## Alternatives considered

- **Leave it to launchd's timers**: less to build, but as measured above, intervals are not wall-clock intervals and misses and delays are not kept. Not taken.
- **Turn off launchd's coalescing with `LegacyTimers = true`**: fewer delays (documented), but how sleep is handled and that dropped fires leave no record would stay the same (inferred). Not taken.
- **Use the organization's task-clock**: a tool with the same idea (evaluate cron itself, record planned against actual). Depending on another process means the worker's state (stopped, previous run still going) and its fires cannot be decided in one place. The idea is taken, the tool is not.

## References

- [Phase 3 step 1 measurements](../work/measurements-phase3-step1.md)
- [Design §10](../design.md)
- RFP §2 (autonomous mode), §7 (resident process)
- The org's knowledge base: containers-and-infra, "launchd periodic jobs can be delayed or dropped, and there is no way to observe it"
