# The real-machine check of the implementation that runs the risk evaluation's two judgments at once (design §25.13, 2026-12-10)

> For: the development build at `ef7c752` (`v0.12.0-19-gef7c752`)
> Backend: kind=vertex. Main is gemini-4-neon, the review gemini-4-hydrogen (thinking low)
> How: two one-shot runs on the development machine against a small scratch Go project (`--auto`, the second also `--writable`). The first asked for 13 offline MCP lookups (MAC, ASN, Tor exit), the second for 10 `write` lane commands, one at a time. No lookup that spends an external quota was used. The cost, with the user's consent, was about $1.00 (main $0.87, review $0.14)

## Result

21 reviews reached the model tier (20 approved, 1 escalated). The other 2 (`rm -rf`, `chmod -R 777`) stopped at the rule tier and called no model.

| What to check (§25.13) | Result |
|---|---|
| The two calls' spans overlap | They overlapped in all 21 |
| The review's wait is close to the longer of the two | For the 20 approved, the median wait (the `auto_decision` time − the start of the one that started first) was 14.0 s, the median of the longer 14.0 s, and the median of the two's sum 18.2 s. In total, the wait was 28% shorter than the sum |
| `model_retry` does not grow noticeably | 0 |
| The cut-off | In the 1 escalation (`go mod tidy`), the other was cut off 1 ms later: 1 `usage` and 1 `risk_cut` were written |

## Notes

- How much the wait shrinks is set by how far apart the two judgments' lengths are. When they take about as long as each other it is about halved; when one takes much longer it hardly shrinks. Here one was often longer (the longer's median 14.0 s, the shorter between 2 and 15 s).
- The first one-shot run started read-only, since the configuration has the read-only watcher on, and the `write` lane commands were refused before the review. This is the behaviour the manual describes (a one-shot run starts read-only when the watcher is on; `--writable` lifts it), not a defect. That run is not in the result.
- kind=openai was decided to run in order by the measurement in §25.7, so it was not checked on the local server.
