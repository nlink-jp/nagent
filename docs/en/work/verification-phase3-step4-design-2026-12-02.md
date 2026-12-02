# Findings of the independent pass on Phase 3 step 4's design (§16), and their handling (2026-12-02)

> Scope: design §16's first draft (budget, breaker and notification, d25e656)
> Held against: RFP §2 (cost and stopping, Telemetry), §4 and §7, the development plan's Phase 3 step 4, design §10, §11, §12.7, §14 and §15, the code, the organization's rules and knowledge
> Method: one independent verifier, one pass (ADR-029). The verifier only read. Findings were triaged before being applied to the design, never applied automatically; what was the user's to decide was asked (Q16-5 to Q16-7)

Two high, eight medium, eleven low, two info. The grounds of the heavy findings (starting in turn, calls with zero usage never recorded, `SetUsageHook` being replaced) were checked in the code. The share J9 asks to measure could not be told from the local records (11 runs, 1 denial); it is counted in the check on the machine.

| # | Severity | Finding | Handling |
|---|---|---|---|
| J1 | High | One count of failures in a row for the whole worker never rises for a broken task, since discovery and tasks start in turn | Decided by the user (Q16-7): counted per runbook; any one runbook reaching the limit stops the whole worker (§16.3) |
| J2 | High | A notification command whose file is somewhere the model can write runs outside the sandbox, at a time an attacker can choose | An absolute path, owner and mode, outside the writable roots and the runbook set are checked; on failure it is not used. Read only from the machine's configuration (§16.4) |
| J3 | Medium | Relying on usage records, a child runs uncounted with no transcript or `logDead`; `SetUsageHook` is replaced, not added to | Counted at the model client's seam (`newModelClient`), apart from the records (§16.2) |
| J4 | Medium | The file-search sub-agent records its sum once at its end, so "over by the last call at most" does not hold | Counted at the seam, so round by round; held by a test (§16.2, §16.9) |
| J5 | Medium | Calls with zero usage are not recorded, so `unmetered` cannot be counted; servers leave out `total_tokens`; a paid destination outside was assumed free | Counted at the seam, the amount `max(Total, the sum of the buckets)`. Decided by the user (Q16-6): loopback is counted and told, a destination outside stops (§16.2) |
| J6 | Medium | When the worker falls, the run's usage never reaches the day's total, and no mark guards against counting twice | A `counted` mark per run, added by both `finish` and `Cleanup`, in `runFiles` (§16.2) |
| J7 | Medium | `breaker.json` has two writers with no lock and no re-read; with `desired` staying `running`, `resume` has no effect | Only the worker writes it. `resume` leaves a request file and signals `SIGUSR1`, or takes the lock and writes directly when the worker is not running; read every tick; `worker.state` written (§16.3, §10.3) |
| J8 | Medium | Putting a run cut at `daily_tokens` back uncounted retries it without end, side effects and all; the ledger has no such transition | Decided by the user (Q16-5): a task starts only with at least its `tokens_per_run` left and is never cut (§16.2, §16.5) |
| J9 | Medium | "One denial counts one" was set without measuring how often legitimate runs have denials | The local records could not give a rate (11 runs, 1 denial). Counted in the check on the machine, the default revisited (§16.3, §16.9) |
| J10 | Medium | The tests would not fail on missing wiring, the three places of denial, injection markers or the alternating case | Added (§16.9) |
| J11 | Low to medium | Putting `--overrule` in a notification invites overturning unread | The next command is `ledger show <id>` only (§16.4) |
| J12 | Low to medium | The reason is not a closed vocabulary, so text from whoever can write `child.json` reaches a notification | Matched against the known codes, `unspecified` otherwise; runbook names and ids checked for shape (§16.4) |
| J13 | Low to medium | Started synchronously within the tick, a notification makes the heartbeat stale; nothing stops one when the worker ends | One at a time in its own goroutine; a time limit for osascript too; the process group stopped when the worker ends (§16.4) |
| J14 | Low | Missing and non-existent reasons in the count lists, the denials' sources, undeclared tools, the sandbox's refusals, `start_failed` while the binary is missing | Lists corrected; denials named as the three places that call `telemetry.Approval(…, "denied", …)` (§16.3) |
| J15 | Low | "`daily_runs` is a count only the worker writes" is wrong; broken contents read as 0 | §16.10 corrected; a broken or unreadable count file reads closed (all three; §16.2) |
| J16 | Low | A clock set back or a time zone change gives the day's budget back | A record whose day is later than today is not counted afresh (all three; §16.2) |
| J17 | Low | Nowhere to keep `budget`'s "once a day" | Each kind's day sent in `notify.json`; the gathering hour is wall clock (§16.4) |
| J18 | Low | What a spec without a cap, or with 0, means | Stops without calling (`token_cap`; §16.2) |
| J19 | Low | More writers of `child.json` in the child lose updates; the stop reason in two places | One mutex; the stop reason only in `child.json` (§16.2) |
| J20 | Low | Costs not in tokens (grounding, MCP), and an attack eating the day's budget through evaluations | Written as limits; the `web_search` count recorded (§16.2, §16.10) |
| J21 | Low | The notification was measured with a different `ProcessType` from the worker's; a machine that has not allowed it was not | The check on the machine on the worker's path; a test notification from `preflight` (§16.4, §16.9) |
| J22 | Low | The day of the upgrade (that day's usage usable twice; small limits going straight to a trip) | `status` puts each runbook's recent usage beside its limit; the CHANGELOG says so (§16.2, §16.8) |
| J23 | Info | §11.2, §11.6 and §10.3 disagreed with §16 | Corrected |
