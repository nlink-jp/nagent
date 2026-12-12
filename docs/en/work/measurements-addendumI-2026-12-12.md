# Addendum I's measurement (2026-12-12)

> The record of RFP addendum I (I.4, "to measure before the design"). Whether a call from outside reaches the worker as a signal, measured on this Mac before the design for each context the caller runs in. When calls come in the middle of sleep and just after waking was measured too. No model was called, so nothing was paid.
> Grounds are written as in step 1's measurement (`measurements-phase3-step1.md`): "measured" was measured on this day, "guess" was not.

## 1. What was measured

- Machine: the development machine (macOS 27.2, arm64, on AC power). The logged-in user's `gui/<uid>` domain.
- Tool: two modes added to `tools/workerprobe` (`make workerprobe`).
  - `usr1`: takes `SIGUSR1` as the worker does, and writes a line for each one with the kernel's sleep and wake times (`kern.sleeptime`, `kern.waketime`). On a 5-second tick it also records breaks for sleep (jumps of the wall clock).
  - `send`: runs `/bin/launchctl kill SIGUSR1 gui/<uid>/<label>` as nagent's worker control does (`Kill` in `internal/worker/launchd.go`), and records the exit code, the output and `launchctl managername` (the caller's context).
- The receiving side was a job with the measuring label `jp.nlink.nagent-workerprobe.usr1`. The plist was placed in a working location and loaded with `launchctl bootstrap gui/<uid>`; nothing was placed in `~/Library/LaunchAgents`. Nothing was sent to the real worker (`jp.nlink.nagent.worker`).
- The contexts that sent:
  - Claude Code's shell (started from the desktop app)
  - a shell entered over ssh into this machine (localhost). The host key went into a known_hosts in the working location; `~/.ssh` was not changed
  - cron (one every-minute entry, removed once it had arrived)
  - another launchd job (one that sends once at `RunAtLoad`)
  - an every-minute launchd job (an empty dictionary for `StartCalendarInterval`)
  - a launchd job with `WatchPaths`. Another every-minute job adds a line to the watched file
- Sleep: the user put the machine to sleep from the Apple menu's "Sleep" and woke it about 5 minutes later.

## 2. Results

### 2.1 Whether the signal arrives

| # | Context that sent | `managername` | launchctl's exit code | Received | Grounds |
|---|---|---|---|---|---|
| X1 | Claude Code's shell | Aqua | 0 | yes | measured |
| X2 | a shell over ssh | Background | 0 | yes | measured |
| X3 | cron | Background | 0 | yes | measured |
| X4 | another launchd job | Aqua | 0 | yes | measured |
| X5 | an every-minute launchd job | Aqua | 0 | yes | measured |
| X6 | a `WatchPaths` job | Aqua | 0 | yes | measured |

- From sending to receiving took under 50 ms each time (the difference between the sender's record time and the receiver's).
- During the measurement launchctl returned 0 for 13 sends, and the receiver recorded 13; none was lost.
- The `WatchPaths` job also ran once when it was loaded (12:41:27). The watched file had been created just before loading. Whether it runs at load depends on how new the file is was not checked.
- The every-minute job's first fire was at 12:42:05, not 12:42:00 (launchd's periodic runs are coalesced and delayed; step 1's S5).
- ssh and cron run in the `Background` context, yet naming `gui/<uid>/<label>` reached the job.

### 2.2 When there is no one to receive

| # | Target | Exit code | Output | Grounds |
|---|---|---|---|---|
| X7 | a label not registered | 113 | `Could not find service "…" in domain for user gui: 503` | measured |
| X8 | registered, with no process running (a job that ran once and ended with 0) | 3 | `No process to signal.` | measured |

- A worker that ended with 0 on `stop` and waits while still registered with launchd has the same shape as X8 (guess; not measured on the real worker).
- Not logged in (no `gui/<uid>` domain) was not measured. A LaunchAgent runs only while the user is logged in (step 1's K3).

### 2.3 In the middle of sleep and just after waking

The sequence, from `pmset -g log` and the kernel's records:

| Time | Event | Grounds |
|---|---|---|
| 12:42:37 | entering sleep (`pmset`; the kernel's `kern.sleeptime` is 12:42:40) | measured |
| 12:42:51 to 12:43:19 | DarkWake (24 seconds from 12:42:52 in `pmset`; the kernel woke at 12:42:51.50 and slept again at 12:43:19) | measured |
| 12:43:00.69 | during the DarkWake, the every-minute job ran and sent. The job adding a line to the file ran too, and the `WatchPaths` job sent at 12:43:00.92. The receiver took both | measured |
| 12:43:19 to 12:47:46 | asleep. The every-minute fires of 12:44 to 12:47 did not run in this time | measured |
| 12:47:46.82 | wake (the kernel's `kern.waketime`) | measured |
| 12:47:46.93 | the every-minute job ran once and sent (0.11 seconds after waking). The 4 missed fires were folded into this one (as step 1's S3) | measured |
| 12:47:47.10 | the `WatchPaths` job sent (on the file having changed) | measured |
| 12:47:48.21 | the receiver's 5-second tick first noticed the break for sleep (4 min 33 s). The signal had already been taken at 12:47:46.97 | measured |

## 3. What was learned

- **The signal arrives whatever context the caller runs in** (X1 to X6). Even in the `Background` context of ssh and cron, naming `gui/<uid>/<label>` reaches it. Addendum I's "even without the signal, the worker reads calls on its 1-second tick" turns out to be unneeded as a guard against contexts the signal does not reach.
  - Still, reading only on the signal leaves a call behind when it is made without a signal (the call file written directly) or when the worker restarts before the signal is sent. Whether to read on the tick is decided in the design, for this reason.
- **No one to receive can be told by the exit code** (X7, X8). 113 is not registered; 3 is registered but not running. This can be part of I-Q4's judgment, "exit with a non-zero code when a call cannot be taken". The output's wording may change with the OS version, so the judgment is made on the exit code (guess; not measured across versions).
- **Calls come during a DarkWake too** (12:43:00). The every-minute job and `WatchPaths` both ran during the DarkWake. An outside watcher built on launchd sends calls during a waking of some 20 seconds in the middle of sleep. That falls under design §10.4's "start no new fire until 60 seconds after waking".
- **Just after waking, the calls that piled up come within a second** (12:47:46.93). launchd's every-minute job folds the missed fires into one run just after waking, and `WatchPaths` follows. The signal arrives before the worker notices the break for sleep.

## 4. For the design to decide (questions the measurement raised)

Not decided here. The design writes the option chosen and why.

- **A call within 60 seconds of waking**: how to treat a call that comes during a DarkWake or just after waking.
  - (a) Put it in the held slot (I-Q3's one) and start it after the 60 seconds. If the DarkWake goes back to sleep, it waits until 60 seconds after the next waking.
  - (b) Refuse it and return, as I-Q4 does. The caller has every call just after waking refused.
  - Whether to record the difference between the call's time and the start's time.
- **Whether to read on the tick**: now that the signal is known to arrive, whether to keep reading on the 1-second tick as a requirement, or read only on the signal and at start.
- **I-Q4's judgment**: whether "the worker is not running" is told by launchctl's exit code (113, 3), by the heartbeat (`worker/heartbeat`), or by both. Today `status` judges by the heartbeat and `launchctl print` (design §10.3).

## 5. Cleanup

- The measuring launchd jobs (`usr1`, `sender`, `cal`, `touch` and `watch` under `jp.nlink.nagent-workerprobe.`): each removed with `launchctl bootout` (0 left).
- cron: there was no crontab before the measurement. The measuring entry was added, removed with `crontab -r` once its arrival was confirmed (there is no crontab after the measurement either).
- ssh: the host key went into a known_hosts in the working location. `~/.ssh` was not changed.
- The real worker: nothing was sent to it, and it keeps running.
