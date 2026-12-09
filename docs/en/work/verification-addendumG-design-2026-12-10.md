# Findings of the independent verification of the design for running the risk evaluation's two judgments at once (§25), and how they were handled (2026-12-10)

> For: the draft of design §25 (the ladder that starts both together, the cut-off, what the operator sees, the kind=openai measurement, ADR-0005, the test design)
> Checked against: RFP addendum G (approved), the code (c74737c after v0.12.0; the code is the same as v0.12.0), gem-agent ADR-0081
> How: one independent verifier, stopped after one pass (ADR-029). The verifier only read, and called no paid model. It ran `go test -race ./internal/agent/` on today's code. The findings were checked in the code and triaged before being applied to the design; nothing was applied automatically. What the user should decide went into the points for decision in design §25.12

2 medium, 5 low, 4 nits. None high. All 11 were taken.

The verifier found none of these paths:

- A path by which context creates an approval.
- A path by which a memory write, an operator-only action, a Block or an `"always"` call reaches the model.
- A path by which the operator's cancel shows as a failure or goes to the gate.

The verifier checked these facts the design states, and they held:

- The ladder's shape; failed calls are not recorded (unparseable answers are); the second's input does not contain the first's answer; `stripPurpose` does not change the map.
- `logRecord` and the log's lock; `judgeFailed`'s once-only notice; the backends and model names, which are not written after construction.
- The review's own backend has no observer. The usage hook (`onUsage`) fires for main calls only, so the file-search child's unlocked counters are not touched. The retry recorder and the meter are read atomically, and `Meter.Add` takes a lock.
- The cancel arrives promptly on both backends, during the wait to retry and mid-stream alike. The connection health check (31 s and 15 s) only matters when nothing was canceled.
- Every row of §25.4's table holds with the new ladder. `judgeFailed` gets the operator's `ctx`, so a cut-off's error never reaches the notice.
- `auto_decision` is written after the ladder returns, and the ladder waits for the second, so it always comes after the two `risk` records. The riskbook aggregate reads only `auto_decision` and `gate_decision`.
- With today's code, `go test -race ./internal/agent/` finds no race and takes about 8 seconds of test time (about 14 seconds on the wall clock). No `cmd` test appears to answer the review (stage 1 confirms it).
- The English and Japanese §25 match in substance. ADR-0005 is the next free number.

| # | Severity | Finding | Handling |
|---|---|---|---|
| F1 | medium | The plan for fixing the fake models covers only how answers are picked. Telling the second apart by a body heading (`instructionLabel`) is fooled by the `riskdesc_test.go` test that plants `operator instruction (this turn): …` in a description. About 40 helper uses across 11 files read requests by position; `calltimes_test.go` checks the records' order; `mockBackend` shares a queue with main and has no lock | They now tell the judgments apart by the system prompt's addendum (`riskEvalContextAddendum`, `riskEvalReadOnlyAddendum`). Tests relying on the order of requests or records are listed in stage 1 and fixed in stage 3. The records' order check accepts the two `risk` records in either order (§25.2, §25.9, §25.12) |
| F2 | medium | The records' form does not change, but the meaning of the `risk` usage records does (two means the first approved, the first one is the first judgment). G.1's field proportions rest on that reading. "What agent-report reads does not change" is too strong. A cut-off leaves no trace, and a diagnostic record without amounts is an option | Written as a dependency. The diagnostic record `risk_cut` (`model` and `call_ms`) became the recommendation; `auto_decision` does not change (§25.6, point for decision 1) |
| F3 | low | A failure building the second reaches `judgeFailed` even when the first does not approve, which does not match G-Q2 (it does not happen in practice) | If building the second fails, only the first is asked, and the failure counts only when the first approves (§25.3) |
| F4 | low | "The status line's thought can switch" is false: the TUI drops thoughts while a tool runs. Instead, one call's chunk clears the other's retry line, and a cut-off second's retry line lingers through the tool's run and dialogs. Vertex records a retry before waiting, so a record can remain for a retry that never happens | Corrected. Clearing the retry line on `ToolDone` and `ApprovalRequest` was added to what is built. The remaining record is written down (§25.1, §25.4, §25.11) |
| F5 | low to medium | The measurement's rule has no margin, so a server that handles one request at a time (at once ≈ in order) becomes "at once" by noise, which G-Q3's reasoning calls a loss. Whether the server keeps generating a canceled request is not measured | At once only when at least 15% shorter, and the request after a cut-off is measured. Stricter than G-Q3's wording, so it became point for decision 3 (§25.7, §25.12) |
| F6 | low | A second that finished before the cut-off is counted by the meter and can reach a worker child's cap (running in order it would not have been called). The statistics' count grows too | Written into the limits (§25.11) |
| F7 | low | The "no goroutine is left" test does not reliably catch the wait-removed mutation. There is no mutation passing `cut` to `judgeFailed` | The second is held until the test releases it. The mutation was added (§25.9) |
| F8 | nit | Vertex retries 429s; concurrent requests can raise the retries | Written in §25.5; §25.13 looks at the `model_retry` count |
| F9 | nit | The file-search child does not use auto-approve, so passing `RiskInOrder` there changes nothing | Not passed there (§25.7) |
| F10 | nit | `autoBackend` returns a fixed answer, not a queue. The statistics count zero-token calls (whose records are not written) | Text corrected (§25.2, §25.4) |
| F11 | nit | No record measures the review's wait directly; how it is worked out should be said | Written as the `auto_decision` time − (the time of the record that started first − its `call_ms`) (§25.13) |
