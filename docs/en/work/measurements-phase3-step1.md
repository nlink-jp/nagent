# Phase 3 step 1 measurements on the machine (2026-11-30)

> Translated from the Japanese original ([measurements-phase3-step1.ja.md](../../ja/work/measurements-phase3-step1.ja.md)), which is the record.

> Purpose: before designing the resident process and the scheduler and triggers, measure on this Mac how launchd, sleep, a locked screen, protected folders (TCC) and the keychain behave (RFP §7, development plan Phase 3 step 1, org ADR-023).
> Environment: macOS 27.2 (Darwin 27.2.0), arm64, on AC power. The logged-in user's session (the `gui/<uid>` domain).
> Tool: `tools/workerprobe` (`make workerprobe`), signed with the same Developer ID as nagent, identifier `jp.nlink.nagent-workerprobe`. The plists were kept in a working directory and loaded with `launchctl bootstrap gui/<uid>`; nothing was placed in `~/Library/LaunchAgents`.
> Evidence: "measured" was measured that day, "documented" is Apple's documentation or the org's knowledge base, "inferred" is neither.

## Results

| # | What | Result | Evidence |
|---|---|---|---|
| L1 | A `KeepAlive = true` job that crashes | Restarted 10.0 s after the previous start (all four times 10.0 s) | measured |
| L2 | `KeepAlive = {SuccessfulExit = false}` and exit code 0 | Not restarted (started once) | measured |
| L3 | Killed with `kill -9` | Restarted 10 s after the previous start | measured |
| L4 | `launchctl bootout` | SIGTERM arrives and the process ends itself | measured |
| L6 | `KeepAlive = {SuccessfulExit = false}` and exit code 75 | Restarted, 10.0 s after the previous start (both times) | measured (added after the independent pass) |
| L7 | `kill -9` after about 25 s of running (`KeepAlive = {SuccessfulExit = false}`) | Restarted within the same second. The 10-second restart interval counts from the previous start, so a process that has been running a while is restarted at once | measured (same) |
| L5 | The environment launchd gives | Only `HOME`, `LOGNAME`, `PATH`, `SHELL`, `SSH_AUTH_SOCK`, `TMPDIR`, `USER` and the like. `PATH` is `/usr/bin:/bin:/usr/sbin:/sbin`, without `/opt/homebrew/bin`. No `LANG`. The parent is launchd (ppid 1) | measured |
| B1 | Delete the running binary's file and point the symlink at a new one (the shape of `brew upgrade` and `brew cleanup`) | The process keeps running. The next restart starts the new file behind the link | measured |
| B2 | Overwrite the running binary in place | Killed at once (`last exit reason = OS_REASON_CODESIGNING`) | measured |
| K1 | While the screen is locked (about 2.5 min) | The job did not stop; the 10-second checks went on (12 of them). It could open a file in the home directory and read the value of a login-keychain (file-based) item. The item was made with `security add-generic-password` and read with `/usr/bin/security`, a tool on that item's ACL. A program not on the ACL would be expected to get a dialog; that was not measured | measured |
| K2 | The data-protection keychain | Apparently unreadable while the screen is locked (notarytool's credentials failed with `No Keychain password item found` and worked again once unlocked; putting it down to the data-protection keychain was an inference at the time) | org record (2026-08-25); not measured here |
| K3 | While logged out | A LaunchAgent runs only in a logged-in user's session | documented (launchd.plist(5), Daemons and Services Programming Guide); not measured here |
| S1 | Sleep (2 min 41 s) | The resident job stops and carries on after waking. Go's monotonic clock does not advance during sleep (4 min 15 s against 6 min 58 s of wall time) | measured |
| S2 | Going into and out of sleep | `pmset`'s Sleep was at 17:13:33, the kernel's `kern.sleeptime` at 17:14:04, and between them a DarkWake (17:13:41–17:14:01) ran launchd jobs (the every-minute job started at 17:14:01) | measured |
| S6 | Does the resident job run during a DarkWake | It did: between `pmset`'s Sleep (17:13:33) and the kernel going to sleep (17:14:04) there were three 10-second checks (17:13:33, 17:13:48, 17:13:58) | measured (same; the log reread) |
| S3 | `StartCalendarInterval` (every minute) across sleep | The minutes slept through (two) run once, on waking | measured |
| S4 | `StartInterval` (60 s) | Does not count time asleep: runs once 60 s of awake time have passed (16 s before sleep + 45 s after waking) | measured |
| S5 | launchd's periodic runs | Can be coalesced and delayed to save power; a fire while the same job is running is dropped, with no way to learn of it afterwards | org knowledge base (containers-and-infra) |
| T1 | Reading a protected folder (Documents) without permission, from under launchd | A consent dialog appears and the read does not return until it is answered. The subject TCC prompts for is the binary's signing identifier (TCC's log: `identifier=jp.nlink.nagent-workerprobe`) | measured |
| T2 | Nobody answers (Desktop) | Did not return for 3 min 53 s, with no timeout before then (it returned `operation not permitted` when the operator pressed "Don't Allow"). Whether there is a timeout after a longer wait was not measured | measured |
| T3 | After one denial | No dialog; `operation not permitted` in 30 ms | measured |
| T4 | Removing the records | `tccutil reset <service> <identifier>` does not accept the identifier of a binary that is not an app bundle (`No such bundle identifier`); `tccutil reset` without one clears every app's records | measured |

## What follows for the design (handled in design §10)

- Time triggers are not left to launchd's timers: the worker reads the wall clock and decides itself (S3, S4, S5). Fires missed in sleep are recorded by the worker, which decides what to do with them.
- The worker's children do not get launchd's environment as it is (L5): the worker sets `PATH` and the language for them.
- The plist names the binary's stable path (for Homebrew `/opt/homebrew/bin/nagent`), never the file inside the Cellar (B1, B2).
- "Stopped" is held by ending with exit code 0, which launchd does not restart (L2). A worker that was killed can, once restarted, read that it was stopped and end again (L1, L3).
- Touching a protected folder for the first time stops the caller for as long as nobody answers (T1, T2). Both a way to grant access while someone is there and a timeout on the children are needed.
- The worker runs during a DarkWake too (S2). Decide whether to keep heavy work from starting in a short DarkWake, or to hold sleep off while work runs.

## Cleanup

- The measurement launchd jobs: all removed with `launchctl bootout` (0 left).
- The keychain test item (`nagent-workerprobe`): deleted.
- TCC records: two "Don't Allow" records for `jp.nlink.nagent-workerprobe` (Documents, Desktop) remain. As T4 shows, `tccutil` has no way to remove them without clearing other apps' records. They deny a measurement identifier and affect nothing else; if they appear under Files and Folders in System Settings, the operator can remove them there.
