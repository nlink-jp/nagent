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
| M2 | Which identifier a TCC dialog along the child chain attaches to | Not measured. It leaves a record for the `nagent` identifier that cannot be removed, so it waits for the user's consent | — |

## What the design takes from this

- **A child treats `SIGTERM` as the same cancel as `SIGINT`** (M3a, M3c). `nagent worker exec`, on `SIGTERM`, cancels the running turn, stops the shell command's group, closes the transcript and ends. A `SIGTERM` from the worker is then enough to clean up.
- **`descendants` is needed as the backstop for `SIGKILL`** (M3b). When `awake_cap`'s 10 seconds or `stop`'s 30 pass and `SIGKILL` is sent, the worker stops the shell commands left behind. The MCP servers ended by themselves once stdin closed, but a server might not (inferred), so they are recorded too.
- M1 is as the design says. On battery and in DarkWake it stays "inferred" until measured on a machine that can (§10.5).

## What was left behind

- The measurement created project entries for the scratch project in the state directory (work directories and risk-judgement records; the work directories of the runs ended by `SIGTERM` and `SIGKILL` stayed, since no cleanup ran). Recursive deletion is not done here, so they were not removed and were reported to the user.
