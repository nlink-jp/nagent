# Addendum M checked on the machine (2026-12-23)

> The record of the checks in design §31.15. No paid model was used.

## 1. How

- Apple M2 Max, macOS 27.3; `qwen/qwen4-35b-a3b` on a local server (LM Studio).
- The real worker was not touched: the configuration, the runbook set and the state were made in a separate home directory, and the worker ran without being registered with launchd.
- Three runbooks: a task that runs a command waiting 30 seconds, a discovery that reports one task, and the task that takes it, with the review after the evaluators on (`operator_review`).

## 2. Results

| Checked | Result |
|---|---|
| A tool call taking 30 seconds shows in `status --json` while it runs | It did: `shell_exec` as one item without `outcome`; when it ended `ms` was 30055 and `outcome` was `ok` |
| A discovered task waits for the evaluators while evaluated, and for the operator once passed | It did (`evaluator` 1, then `operator` 1) |
| Calling `status --json` every 5 seconds on end | 0.03 to 0.06 seconds a call, while two runs of runbooks and one evaluation went on. The worker used 2.0 seconds of CPU in 9 minutes 42 seconds |
| `--expect` with the old fingerprint after the runbook was confirmed anew | Refused, exit code 3. An empty value: 1. The present fingerprint passed and the task ran |
| Approving from a `/worker` screen left open | Refused, and the screen was read again. The entry stayed in `review` |
| `since` goes on across a restart of the worker | It did (an unconfirmed runbook's condition) |
| The breaker after three failures in a row | `breaker_tripped` gave the three times, run ids and reasons |

## 3. Found and fixed

- For one second an answer said `review` held 0 entries while 1 waited for evaluation. The two counts were made from different moments; both now come from one listing, and a test was added (design §31.18).

## 4. Not checked

- That `status --json` brings up no macOS access dialog with a runbook set declaring a directory under `~/Documents`. A test with the set made unreadable shows that it does not read the set.
- A worker registered with launchd: the registration is the real worker's, so it was not used.
