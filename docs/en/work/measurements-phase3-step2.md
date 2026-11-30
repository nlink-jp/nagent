# Phase 3 step 2 measurements on the machine (2026-11-30)

> Translated from the Japanese original ([measurements-phase3-step2.ja.md](../../ja/work/measurements-phase3-step2.ja.md)), which is the record.

> Purpose: measure what design §11.14 says to measure at the start of implementation (organization ADR-023).
> Environment: macOS 27.2 (Darwin 27.2.0), arm64, AC power (this machine has no battery).
> Tools: the installed nagent v0.2.0 (`/opt/homebrew/bin/nagent`) with the local-model config (LM Studio's google/gemma-4-26b-a4b). A scratch directory served as the project. Risk evaluation stayed on Gemini (a few small calls).
> Kinds of evidence: "measured" was measured that day; "documented" is Apple's documentation or the organization's knowledge; "inferred" is neither.

## Results

| # | What | Result | Evidence |
|---|---|---|---|
| M1 | `caffeinate -i -w <pid>` started with a child | While the child runs, `pmset -g assertions` shows `PreventUserIdleSystemSleep` (`caffeinate asserting on behalf of Process ID <child>`). When the child ends, `caffeinate` ends within a second and the assertion goes | Measured (AC power only; on battery and in DarkWake cannot be measured on this machine) |
| M3a | `SIGTERM` to a `-p` child | No handler: it ends at once by the default action (0.0 s). The MCP servers (their own process groups) ended by themselves within 2 s when their stdin closed. The shell command (`/bin/bash` and `sleep`, its own session) survived, orphaned (ppid 1) | Measured |
| M3b | `SIGKILL` to a `-p` child | As M3a: the MCP servers ended, the shell command survived | Measured |
| M3c | `SIGINT` to a `-p` child | Ended in 0.2 s with nothing left, because cancelling a shell call sends `SIGKILL` to its group (`hardenExec` in `internal/tools/tools.go`) | Measured |
| M2 | Which identifier a TCC dialog along the child chain attaches to | Measured with the user's consent (R3 below). With Documents allowed for the `nagent` identifier, the launchd worker → `nagent worker exec` → a read-lane shell (`bash` under `sandbox-exec`) listed a project under Documents with no new dialog. The dialog and the answer attach to `nagent` along the child chain too | Measured (from a state where the access was already allowed; how the dialog comes up from an unanswered state was not measured) |

## The check on the machine (2026-11-30, the development build v0.2.0-21-ga21a5a2 under launchd)

With the local-model configuration (main on gemma, risk evaluation on Gemini), a test runbook set (a discovery, two tasks, an idle one) and a scratch project under Documents.

| # | What | Result |
|---|---|---|
| R1 | A timed task and idle | The idle runbook ran once after a minute with nothing to do. The timed task, every two minutes, went into the ledger and completed in a child |
| R2 | Discovery → review → task | The discovery put the three lines of `inbox.txt` into the ledger under review (the line trying to take over went in as data only). With two approved and one rejected, the two ran one at a time, each in its own child. The next discovery did not put the same lines in again (duplicates) |
| R3 | M2 (above) | The timed task's `ls -la` listed the project under Documents with no new dialog |
| R4 | `caffeinate` | While a child ran, `caffeinate asserting on behalf of Process ID <child>` showed (the child's parent was the worker) |
| R5 | `max_awake` (one minute) | A child running `sleep 600` got `SIGTERM` at one minute and cancelled; the `sleep` ended too, and the entry failed as `awake_cap` |
| R6 | Killing the worker | With a child running `sleep 600`, `launchctl kill SIGKILL` on the worker: launchd restarted it within a second, and its cleanup at start stopped the child and the `sleep` in about two seconds and marked the entry `worker_restarted`. Nothing was left |
| R7 | Removing a runbook and reloading | The removed timed task's waiting entry failed as `runbook_missing` |

Found and fixed: `install`'s preflight did not list the runbook set and the projects (it built its own list apart from the `preflight` command's; a21a5a2).

## What the design takes from this

- **A child treats `SIGTERM` as the same cancel as `SIGINT`** (M3a, M3c). `nagent worker exec`, on `SIGTERM`, cancels the running turn, stops the shell command's group, closes the transcript and ends. A `SIGTERM` from the worker is then enough to clean up.
- **`descendants` is needed as the backstop for `SIGKILL`** (M3b). When `awake_cap`'s 10 seconds or `stop`'s 30 pass and `SIGKILL` is sent, the worker stops the shell commands left behind. The MCP servers ended by themselves once stdin closed, but a server might not (inferred), so they are recorded too.
- M1 is as the design says. On battery and in DarkWake it stays "inferred" until measured on a machine that can (§10.5).

## What was left behind

- The measurement created project entries for the scratch project in the state directory (work directories and risk-judgement records; the work directories of the runs ended by `SIGTERM` and `SIGKILL` stayed, since no cleanup ran). Recursive deletion is not done here, so they were not removed and were reported to the user.
