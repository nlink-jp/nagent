# Measuring how long `nagent worker status` takes (2026-12-23)

> The record of RFP addendum M's step "before the design, measure `status`'s time with a full ledger" (M.4). Measured to set a time target for `status --json`, which is called every few seconds.

## 1. How it was measured

- nagent v0.19.0, Apple M2 Max, macOS 27.3. `/usr/bin/time -p nagent worker status`, 5 times per condition.
- `NAGENT_STATE_DIR` pointed at made-up state directories.
  - Ledger: an `entry.json` of about 900 bytes and a `body` of 2,000 bytes per entry. 5,000 entries (4,980 finished and 20 at review), or 0.
  - Audit log: today's and yesterday's file at 15 MiB each (`tool.call` lines), or none. The default limit for a day is 16 MiB.
- The real state directory and worker were not touched.

## 2. Results (real time, seconds)

| Ledger | Audit log | Range of 5 runs |
|---|---|---|
| 0 entries | none | 0.03 |
| 5,000 entries | none | 0.28–0.31 |
| 0 entries | 15 MiB × 2 | 0.09 |
| 5,000 entries | 15 MiB × 2 | 0.34–0.39 |

- Asking launchd and running `ps` each took under 0.01 s.
- With 5,000 entries the user time was 0.08 s; most of the rest looks like opening a file per entry (a guess).

## 3. What it shows

- Nearly all the time goes to reading every ledger entry. Reading a full ledger every 5 seconds keeps about 6% of real time busy.
- If `status --json` reads neither the ledger nor the audit log, it should come close to the 0.03 s of the empty case. The target was set at 0.1 s (design §31.5).

## 4. Not measured

- The time to read a runbook set: the machine has none. In the design, `status --json` does not read the runbook set.
- The time with a cold file cache. Called over and over, it is warm.

## 5. Measured after the implementation (2026-12-23)

`status --json` as implemented, on the same machine and the same made-up ledger (5,000 entries), without an audit log and without a runbook set. The worker ran in a state directory apart from the real one.

| Case | Spread of 5 runs (seconds) |
|---|---|
| The worker answers | 0.03 |
| The worker does not answer (the whole ledger is read) | 0.28–0.29 |
| For comparison, the prose `status` (3 runs) | 0.29–0.32 |

Within the target of 0.1 seconds: not reading the ledger's entries is what does it.
