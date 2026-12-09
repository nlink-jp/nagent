# Findings of the independent pre-release verification of the implementation that runs the risk evaluation's two judgments at once (design §25), and how they were handled (2026-12-10)

> For: `64578f4^..a866a60` (splitting a judgment's request from its call, the ladder that starts both together, the `RiskInOrder` wiring, the TUI retry line, `-race` in `make check`, the docs)
> Checked against: design §25 (approved), ADR-0005
> How: one independent verifier, stopped after one pass (ADR-029). The verifier only read, and called no paid model. It ran `go test -race -count=3` on the new tests. The findings were checked in the code and triaged before being fixed; nothing was applied automatically

1 medium, 2 low. None high. The medium and one low were fixed; the other low was judged to need no change.

The verifier checked these and found them right:

- No case decides differently from running in order. `riskPasses` is the exact negation of the old escalation test, and a confidence of 0.8 passes. A failure building the second takes the in-order path (G-Q2). `judgeFailed` always receives the operator's `ctx`.
- No goroutine is left (a channel of capacity 1, received from on every path). State read from both goroutines is never written after construction, or is under a lock or atomic.
- `RiskInOrder` reads the kind of the review's use, and a use that rides another copies that use's profile, so it is right in both cases. `agent.New` is called in two places, and the file-search child does not auto-approve.
- Each of the 10 mutations of design §25.9 is caught by a test.
- The en and ja documents say the same.

| # | Severity | Finding | Handling |
|---|---|---|---|
| V1 | Medium | `risk_cut` was written whenever the second returned an error: also when it finished before the cut but its answer could not be read (both `usage` and `risk_cut` remain, against §25.6), when it failed on its own before the cut (a misconfigured judge writes `risk_cut` every time, inflating the cut-off count), and on the operator's cancel (§25.4's table has "—" for the second) | Fixed to write it only when the second was still running at the cut and the operator had not cancelled. Each backend chooses its error's form, so it is told apart by whether the answer had already arrived, not by the error. A test was added for each of the three cases, and the mutations back to the old condition, without the operator's cancel and without the arrived answer were each checked to be caught. The sessions reference now says when it is not written |
| V2 | Low | The first half of `TestRiskInOrderRunsTheSecondAfterTheFirst` does not prove the order: it passes when both run at once too | Added a case that holds the first until the second arrives, ended by a deadline. In order, the second is never asked and the result is "interrupted"; at once, it is approved. Checked that a mutation ignoring `RiskInOrder` is caught |
| V3 | Low | The outcome comparison does not look at the `auto_decision` record (§25.9) | Judged to need no change. The record is built at the call site (in `agent.go`, after `decideAuto`) from the decision's values and values that do not change after construction alone. The decision's values are compared over 50 pairs |
