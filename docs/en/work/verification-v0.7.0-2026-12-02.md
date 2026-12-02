# Checks and findings of the independent verification before v0.7.0 (Phase 3 step 4: budget, breaker and notification), and their handling (2026-12-02)

> Scope: from the approval of design §16 (7d7b677) to step 4's implementation and documents (c2e5e7b)
> Held against: design §16 (approved; §16.12 is what changed in the implementation), RFP §2, the development plan's Phase 3 step 4, the design pass's record (J1 to J23)
> Method: the check on the machine was made with the user's consent. Independent verifiers, one at a time (ADR-029)

## The check on the machine (§16.9; the development build at c2e5e7b; with the user's consent)

So as not to touch the real configuration and state, a directory for the check was made under the home directory, and the development build ran as launchd's worker from a plist whose HOME was that directory. The plist was made from the real one, with the program's path and its output changed and HOME added (`ProcessType = Interactive` as in the real one). The job's name was the same, and the Homebrew job was taken out for the while (it had no runbook set and started nothing). The configuration had only a local server (LM Studio, google/gemma-4-26b-a4b); no paid model was called. The runbook was one timed task every 2 minutes with `tokens_per_run = 300` (small enough for one call to pass it). `[worker.notify]` had Notification Center and a command for the check (inside the check's `~/.config/nagent`) that appended the JSON it got to a file.

- **Stopping at the cap**: every run stopped at `token_cap` after one call (about 4,100 tokens; the first took 1 minute 41 seconds to load the model, the rest 7 to 8 seconds). Passing the cap by the last call is as §16.2 says. `usage.json` held the runbook's name, kind, tokens, calls and cap, and `child.json`'s `Stopped` was `token_cap`.
- **The breaker**: three in a row tripped it at 23:12:08, and the worker went `running → paused (breaker)` (`desired` stayed `running`). `status` put the trip and its three failures (time, reason, run-id) first, and the runbook's line said "largest recent run 4121 tokens of 300 (tokens_per_run) — over".
- **The notification command**: the first failure (a `failed` with its tries used up) and the trip (`breaker`) arrived at once as JSON, holding only the closed vocabulary, fixed Japanese text and the next command, with no `--overrule`. The second and third failures were held in the gathering window (`status` said "2 notification(s) are held"). The gathering an hour later was checked only by the tests (not waited for).
- **Resuming**: with `desired` still `running`, `nagent worker resume` cleared the breaker ("the breaker (3 failures in a row of small) is cleared by the worker when it reads this"; `paused → running (resume)`; §16.3's J7 case).
- **The day's limit**: with `daily_tokens` lowered to 13,000 (12,334 used then) and a `reload`, the next task started on the 666 left ≥ 300, stopped at its own cap (`token_cap`; a task is not cut by the day), and the total, 16,428, reached the limit. The budget notice (`budget`, tokens) arrived at once; the fire at 23:16 only entered the ledger and started nothing, and the budget notice did not come twice.
- **Notification Center**: at the budget notice, the top right corner of the screen was captured: a banner under Script Editor's icon, "nagent worker / 今日はもう何も起こしません：1 日のトークンを使い切りました。/ 明日まで待つか、/runbook budget で上げてください。". It shows on the worker plist's path (`ProcessType = Interactive`; J21). The trip's moment was not captured (the watch was not yet in place).
- **Not measured**: the share of legitimate runs with a denial (J9); it cannot be counted without real work running. The breaker's default of 3 is revisited in use. A machine where Script Editor's notifications are not allowed, and Focus modes, were not measured.
- **Cleanup**: the check's job was taken out and the Homebrew job put back with its own plist (running v0.6.0; the real plist's SHA-256 the same as before). The screen capture was removed. The check's directory was removed with the user's consent, 69 files and 43 directories one by one by full path.

## Pass 1 (7d7b677 to 14e397d; one verifier; one high)

`go vet ./...`, `go test ./...`, `make docs-check` and `go test -race ./internal/worker` passed. `go test -race ./cmd` found a data race in 8 worker-child tests (K2). The verifier ran about 60 mutations in its copy and most failed as they should (the meter's wiring, the day's counts, the breaker's verdicts, the closed vocabulary, the `counted` mark, the clock set back, and more).

| # | Severity | Finding | Handling |
|---|---|---|---|
| K1 | High | The tick that tripped the breaker started one more child (`Step` read the breaker before settling the child's end) | Fixed (9c1418f): read again after settling. A test with both a queued task and an entry awaiting evaluation fails with the old order |
| K2 | Medium | The orphan watch of a child read a variable the meter's context reassigned (fails under `-race`) | Fixed (94fe612): the context is an argument. The worker-child tests pass under `-race` |
| K3 | Medium | The notification command's placement check did not refuse hard links | Fixed (80fb654): a file in the configuration directory has no other name. After a commit security review, a directory there is refused as an argument too (fb5e0dd) |
| K4 | Medium | Places mutation did not fail (whether the server is this machine, the system file's owner, taking a sent notice off the queue, and seven more) | Tests added; every mutation named fails (ccfd45d, fb5e0dd). `notifier.Stop()` in `cmd/worker.go` is not held by a test (the end of the worker's run, which no test runs) |
| K5 | Low to medium | `child.json`'s `Stopped` reached the breaker's record, telemetry and the ledger unclosed | Fixed (637466a): closed in the vocabulary as it is read |
| K6 | Low | A record dated far ahead kept the day's limit closed until that date | Fixed (0375493): two or more days ahead is unreadable |
| K7 | Low | Notification deliveries started before the worker's lock | Fixed (8e8e3df): started by the dispatcher's `Init` |
| K8 | Low | The manual said "every argument that names a file" is checked (not `env`'s PATH, not `--x=/path`) | Named in the manual and the example configuration |
| K9 | Low | Small gaps against the design (`runbooks`'s spend lines, the heartbeat's fields, the screen's unreadable count, the cleanup event's names, a test of `stop`, `worker.state` for a breaker held at start, a comment's place) | Fixed (8e8e3df, d202961); for the heartbeat's fields the design was brought to the implementation (§16.12) |
| K10 | Info | An evaluation child stopped at `unmetered` ends, after its retries, as `evaluator_unavailable`, never naming `unmetered` | It errs on the safe side (never an approval) and is left; the manual's "a server that answers without saying what it spent" covers it |
| K11 | Info | Under load, two existing timing-sensitive tests can fail | Fixed (5a00489): the single look became a wait for the condition. Before the fix, the worker package's `-race` run failed once right after a make check (not reproduced in four more runs) |

- The verifier left its copies and results in the OS temporary directory (under `$TMPDIR`); they were not removed, under the rule against recursive deletion.
