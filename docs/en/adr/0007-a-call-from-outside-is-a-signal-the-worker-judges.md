# ADR-0007: A call from outside is a signal with no content, and the worker decides whether to take it

| Field | Value |
|-------|-------|
| Status | **Accepted** ([ADR-0008](0008-a-call-from-outside-can-carry-declared-inputs-as-data.md), proposed, would amend decisions 2 and 4 for calls with inputs) |
| Date | 2026-12-12 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | RFP addendum I (starting a runbook now, on a call from outside) and its design, §27 |

## Context

What made the worker start a runbook was only time and state. To act on something that happened outside, the only way was to run a discovery runbook at a short interval, spending budget on runs where nothing had happened. RFP addendum I has `nagent worker fire <runbook>` start one now from outside tools (cron, launchd's `WatchPaths`, ssh, one's own receiver).

This Mac was measured on 2026-12-12 ([addendum I's measurement](../work/measurements-addendumI-2026-12-12.md)):

- `launchctl kill SIGUSR1 gui/<uid>/<label>` arrived from every context measured, ssh and cron (the `Background` context) included.
- launchd watchers sent calls during a DarkWake in the middle of sleep, and within a second of waking.

There are four things to decide: where calls are taken, whether they carry content, who decides whether to take one, and how what was taken is kept.

## Decision

1. **The worker opens no port**. Calls are taken through a file written into `worker/calls/` in the state directory, and `SIGUSR1`. Who can call is then the same as for today's operating commands (`pause`, `ledger approve` and so on): "the same user, outside the sandbox". The state directory is a protected place (design §12.7), so the worker's children cannot call.
2. **A call is a signal with no content**. It tells only which runbook, when, and under whose tag. The content of what happened outside is fetched by the started runbook with the tools it declares. No entrance for untrusted text is added beside the discovery result (RFP I-Q1).
3. **The worker decides whether to take a call**. It judges against the runbook set it loaded, the desired state, the breaker, the budget and the time since waking, and writes a reply. The CLI's check is guidance that tells the caller the reason early. A call written without the CLI goes through the same judgment.
4. **The held call lives only in the worker, and a call taken always reaches an end state**. A call while the runbook runs, within the minimum interval, or just after waking is held, one per runbook. When the worker ends, the held call is dropped, and the next start writes that it was dropped. An old signal is not acted on later (RFP I-Q4).

## Consequences

- What starts a runbook can be widened to anything without building the watching into nagent. Something that opens a door to the outside, such as a webhook, is the job of a receiver the operator places outside nagent.
- The caller learns from the exit code whether the call was taken and how the run ended (design §27.7). It waits up to 5 seconds for the reply (10 when the worker was in the middle of taking it).
- Processes of the same user running outside the sandbox, such as MCP servers, can call. This is the same level as today's operating commands (design §17). When called, only a runbook that declares it runs, with the tools it declares, within the budget and the minimum interval.
- **ADR-0002 is amended in part**: ADR-0002 held the tick's work to "reading the desired-state file, the heartbeat, the binary and comparing times". "Reading the calls' directory" is added to it. Reading on the tick without waiting for the signal is so that a call written without a signal, and a call made when the worker restarted before the signal, are not left behind.

## Alternatives considered

- **Take calls on a local port or a Unix socket**: who can call would have to be decided afresh, and a local port can be reached from a child inside the sandbox. Not taken.
- **A call with content (`submit`)**: outside text goes into the ledger and through the evaluators. It adds one more entrance for untrusted text. A use that wants to pass content can be built as "write a file → call → a discovery runbook reads it". Not taken (RFP I-Q1).
- **Keep the held call in a file and start it after a restart**: it would act on an old signal across the restart. Not taken.
- **Tell that no one is there from `launchctl kill`'s exit codes (113, 3)**: these cannot tell a worker run by hand or one that does not respond. As today's `status` does, it is told from the heartbeat and `launchctl print`.

## References

- RFP addendum I (`docs/en/nagent-rfp.md`)
- [Design §27](../design.md)
- [Addendum I's measurement](../work/measurements-addendumI-2026-12-12.md)
- [ADR-0002](0002-the-worker-keeps-its-own-clock.md)
