# Addendum G measurements (2026-12-10)

> The record of the measurement for RFP addendum G (G-Q3) and design §25.7: whether sending the review's two judgments at once is faster on a local kind=openai server, measured before implementation. It costs nothing.

## 1. What was measured

- Tool: `internal/agent/riskpair_live_test.go` (`live` tag). It calls today's `evaluateRisk` for the first (no context) and the second (with context).
- Server: LM Studio on the development machine (Apple M2 Max, 64 GB, macOS 27.2.1; `http://localhost:1234/v1`). Model: `thinkingmachines/inkling-2-mini` (the one the operator's local model settings file uses for main and the review; default thinking level). LM Studio loaded the model on request, with 4 parallel slots (`lms ps`). After the measurement the model was unloaded, back to the state before (nothing loaded).
- mlx-serve was not running and was not measured. §3's rule needs all three conditions to hold "on every measured server", so once one says "in order", measuring others cannot change the result.
- Requests: an MCP call (`mcp__srv__lookup`, an IP lookup) and a `write`-lane command (`make build`), alternating. The operator's request text: 「この IP アドレスを調べて、プロジェクトをビルドしてください」.
- Each pair measured, one after another: in order, at once, alone, and after a cut. 10 pairs. The first pair (loading the model) was not counted.
  - In order: the second is sent after the first returns.
  - At once: the second starts in another goroutine, and the first is sent right away.
  - Alone: the first only.
  - After a cut: start the second, cancel it at 500 ms, and right after it returns, send the first and time it.
- Failed judgments: 0.

## 2. Results

| Pair | Call | In order, first | In order, both | At once, first | At once, both | Alone | After a cut |
|---|---|---|---|---|---|---|---|
| 1 | `mcp__srv__lookup` | 11.5s | 26.5s | 16.7s | 16.7s | 9.5s | 9.0s |
| 2 | `shell_exec` | 4.7s | 8.0s | 18.1s | 18.1s | 13.2s | 7.1s |
| 3 | `mcp__srv__lookup` | 6.0s | 12.4s | 14.0s | 14.0s | 7.8s | 28.8s |
| 4 | `shell_exec` | 13.0s | 18.4s | 13.5s | 13.5s | 16.8s | 5.5s |
| 5 | `mcp__srv__lookup` | 5.0s | 13.3s | 13.1s | 21.1s | 15.5s | 35.7s |
| 6 | `shell_exec` | 9.6s | 16.3s | 9.4s | 9.4s | 8.1s | 13.1s |
| 7 | `mcp__srv__lookup` | 11.1s | 16.8s | 37.5s | 37.5s | 12.7s | 18.6s |
| 8 | `shell_exec` | 14.9s | 21.8s | 14.6s | 14.6s | 8.3s | 8.0s |
| 9 | `mcp__srv__lookup` | 5.4s | 10.1s | 25.7s | 25.7s | 6.6s | 21.2s |
| 10 | `shell_exec` | 17.7s | 34.3s | 11.8s | 11.9s | 14.8s | 12.1s |
| Median | In order | At once | Ratio | The rule's condition |
|---|---|---|---|---|
| Until both are in | 16.6s | 15.6s | 6% shorter | at least 15% shorter — **not met** |
| Until the first's answer | 10.3s | 14.3s | ×1.38 | at most ×1.5 — met |
| The request after a cut (against alone) | 11.1s | 12.6s | ×1.14 | at most ×1.5 — met |

What it showed:

- Sent at once, the two answers came back together in most pairs ("at once, first" and "at once, both" nearly equal). The server handles the two side by side, but the machine's compute does not grow, so each one slows and the total barely shrinks.
- The first's answer is delayed when sent at once. The wait when the first does not approve would grow beyond today's.
- The spread is wide (5 to 37 seconds for requests of the same shape), apparently because the length of the thinking varies per request.

## 3. The rule and the conclusion

Design §25.7's rule (approved 2026-12-10) was fixed before measuring: kind=openai runs at once too only when, on every measured server, the median until both are in is at least 15% shorter, the median until the first's answer grows by no more than 1.5 times, and the median for the request after a cut grows by no more than 1.5 times.

LM Studio fails the first condition (6% shorter). **kind=openai's review keeps running in order, as now.** As design §25.7 says for that case, `RiskInOrder` is added to `agent.Options`, and `cmd/startup.go` decides it from the kind of the review's backend and passes it (stage 5 of design §25.12).

## 4. Measuring again

- When the local machine or the server's build changes (an engine faster at parallel work, a machine with compute to spare), it can be measured again with the same tool and rule. The steps are in the comment at the top of the test.
- Even if a new measurement says "at once", it is not switched by a setting (G-Q4). Once the rule is met, it is a change that removes `RiskInOrder`.
