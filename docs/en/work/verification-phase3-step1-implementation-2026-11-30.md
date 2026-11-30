# Findings of the independent pre-release pass on the Phase 3 step 1 implementation, and their handling (2026-11-30)

> Translated from the Japanese original ([verification-phase3-step1-implementation-2026-11-30.ja.md](../../ja/work/verification-phase3-step1-implementation-2026-11-30.ja.md)), which is the record.

> Reviewed: the diff from just after the decisions of detailed design §10 were recorded (b608510) to where the implementation and the checks on the real machine were finished (4a20d79). The second pass reviewed the diff that fixed the first pass's findings (4a20d79 to ed5ebaa)
> Checked against: detailed design §10, ADR-0002, the Phase 3 step 1 measurements on the real machine
> Method: the first pass was split between two independent reviewers (A: the core of internal/worker; B: commands, install, plist, api_key_file, sandbox, telemetry, docs). The second pass had one reviewer on the fixing diff only. Each stops after one pass (ADR-029). Findings were triaged before fixing, never applied automatically
> Handling: 23 findings in the first pass (1 high), 8 in the second (no high). All fixed

## First pass

### A: the core of internal/worker (14 findings, no high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| A1 | Medium | `Next` builds 400 days of scheduled times every second (with a cron that fires every minute, 7 ms and 2.4 MB per call) | Fixed (ff66b3d). It stops at the first match |
| A2 | Medium | When the counting cap is reached, the rest is dropped uncounted, and the catch-up fires an old scheduled time | Fixed (ff66b3d). The next tick continues the count, and the catch-up fires the newest scheduled time |
| A3 | Medium | A cron step that is too large makes `ParseCron` panic | Fixed (ff66b3d). A step larger than the field's range is an error |
| A4 | Medium | When the wall clock is moved forward it records `asleep`, and when moved back the schedule waits without saying anything | Fixed (ff66b3d). `clock_changed` when the kernel was not asleep. When it goes back, the heartbeat and `status` say so |
| A5 | Low–medium | A scheduled time that comes during the wait to change versions is recorded as `paused` and lost | Fixed (ff66b3d). Schedules are not evaluated during the wait |
| A6 | Low–medium | `status` shows the previous process's heartbeat as the current one's | Fixed (bd5a168) |
| A7 | Low | The start time from `ps` changes with the language and time zone, so it does not match when the operation comes from another shell | Fixed (bd5a168). `LC_ALL=C`, `TZ=UTC` |
| A8 | Low | `Held` takes the lock for an instant, so a worker started at that instant cannot take it | Fixed (bd5a168). It does not take the lock; it judges by the pid and start time |
| A9 | Low | A scheduled time held back by the wait after waking becomes `on_time`. A worker started right after waking does not wait | Fixed (ff66b3d) |
| A10 | Low | `"5/1"` becomes 5 alone (cron means 5 to 59) | Fixed (ff66b3d) |
| A11 | Low | The missed reason `stopped` is decided from the start of the period alone | Fixed (ff66b3d). Revised again in the second pass's 4 |
| A12 | Low | When launchd cannot be queried, the worker is taken as unregistered. `resume` on a worker that does not respond says "running". A worker run by hand is not stopped when `desired` cannot be written | Fixed (bd5a168). Revised again in the second pass's 2 |
| A13 | Medium (tests) | The table's "wait to change versions" row has no test | Fixed (bd5a168) |
| A14 | Low (tests) | The length of the wait after waking is not checked. The success path of a hand `stop` is not exercised. Some tests depend on timing. `no_such_time`, `Next` and the cap are not tested | Fixed (ff66b3d, bd5a168) |

### B: commands, settings, docs (9 findings, 1 high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| B1 | High | `api_key_file` is accepted even where the read lane can read it (a `.ssh` outside the home, an escape with `../`, a keys directory that is a link to a dotfile). The read lane's `cat` could read the key | Fixed (3d9fdce, bb7eca9). The real file the path resolves to must be in a credentials directory under the real home. Tests check that the decision never disagrees with the real read lane profile |
| B2 | Medium | When the login shell keeps something running in the background, `install` hangs | Fixed (818d8dd) |
| B3 | Medium | The preflight job is left behind after Ctrl-C, a failed start, or `uninstall` | Fixed (818d8dd) |
| B4 | Medium | A hand-typed `preflight` grants the permission to the terminal, not the worker, yet the docs read as if it did | Fixed (818d8dd). Even typed by hand, it runs as a launchd job |
| B5 | Medium | No way back after pressing "Don't Allow" (design §10.7 asks for one) | Fixed (818d8dd, ed5ebaa) |
| B6 | Low | `install` and `uninstall` drop launchd's errors, or take them as unregistered | Fixed (818d8dd) |
| B7 | Low | Even when the preflight job ends early, it waits 2 minutes and blames the permission check | Fixed (818d8dd) |
| B8 | Low | `install` checks the settings with the shell's environment variables present. It is silent when the worker cannot read the settings | Fixed (818d8dd) |
| B9 | Low | The docs write as if replacing the version with `brew upgrade` had been measured | Fixed (ed5ebaa). They say it was measured by repointing the link, and `brew upgrade` itself is checked at release |

## Second pass (the fixing diff only; no high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | Medium | With a hard link, a key file that has another name the read lane can read is accepted | Fixed. The opened file must have exactly 1 name |
| 2 | Medium | When launchd cannot be queried and launchd's worker holds the lock, the worker is taken as run by hand. When `desired` cannot be written, `stop` wrongly says it succeeded (a regression the first pass's fix brought in) | Fixed. When launchd cannot be queried, running by hand is not inferred from the lock |
| 3 | Low | A FIFO in keys makes reading the settings hang | Fixed. It is opened without waiting, and refused if it is not a regular file |
| 4 | Low | If the worker was stopped at any time in the period, the whole period is `stopped` | Fixed. `stopped` only when the stopped time is half the period or more |
| 5 | Low | An interval shorter than 1 minute is ignored silently, while the next scheduled time is still shown | Fixed. The heartbeat says so, and no next scheduled time is shown |
| 6 | Low | The docs overstate that every link is refused (in fact, links that end where the read lane can read are refused) | Fixed |
| 7 | Low | The display of the way back after "Don't Allow" compares paths as strings, and misses with a home that has a link | Fixed. Compared by pathid |
| 8 | Low (tests) | The `Next` test does not check the cost, and the leap-day branch checks nothing | Fixed. The number of allocations is checked |

Each fixed finding got a test that fails when the fix is removed (except the findings on docs). The pass stops at the second round (a third needs the maintainer's approval).
