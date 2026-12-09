# ADR-0005: The risk evaluation's two judgments start together and are composed by their join

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-10 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The design of RFP addendum G (running the risk evaluation's two judgments at once; detailed design §25) |

## Context

The review behind auto-approve mode is a composition of two judgments (gem-agent ADR-0081).

- The first sees the call and the operator's standing configuration, and nothing of this turn's conversation.
- The second also sees the operator's typed request and the read-only mode.
- It approves only when both approve and both are at or above the confidence bar (§3). So context can only strip an approval, never create one (§2).

gem-agent ADR-0081 §1 made the second not run when the first escalates. nagent inherited this and ran the two in order, so a review waited for the sum of the two.

In the field records, about 97% of reviews ran the second, and the review took most of an MCP call's wait (RFP addendum G.1).

The second's input does not contain the first's answer. Running them in order only saves the second's call when the first does not approve; it is not what §2's guarantee rests on. The guarantee holds by §3's join.

## Decision

- Start the two judgments together. The join, the inputs, the prompts and the bar do not change.
- When the first does not approve (or is below the bar, or fails), conclude at that point. The second, if running, is cut off (RFP addendum G's G-Q1), and neither its answer nor its failure enters the decision or the notice (G-Q2). gem-agent ADR-0081 §1's "the second does not run" becomes "the second starts, but its answer is not used".
- The ladder waits for a cut-off second to return before concluding. The second never outlives the ladder.
- The requests are built in the calling goroutine. Only the model call, its recording and its reading run concurrently.
- A cut-off is kept in a diagnostic record, `risk_cut`, with no amount fields. `auto_decision`'s fields do not change.
- No setting to go back to the order (G-Q4).
- A local kind=openai server (G-Q3): measured before implementation ([record](../work/measurements-addendumG-2026-12-10.md)). On LM Studio, sending at once shortened the time until both are in by only 6%, and delayed the first's answer. Under detailed design §25.7's rule (at once only when at least 15% shorter), kind=openai's review keeps running in order, as now. `cmd` decides it from the kind of the review's backend and passes it to the agent as `RiskInOrder`. Vertex (kind=vertex) runs the two at once.

## Consequences

- The review's wait goes from "the sum of the two" to "the longer one". When the first does not approve, the wait is as now (the first's time).
- The decision, the reason, the `auto_decision` record, the failure notice and how a cancel is handled, as the operator sees them, are the same as when run in order.
- When the first does not approve, the second's call runs until it is cut off. Its amount is unknown and not recorded (the rule of detailed design §16.2 and §19.5, as it is). A second that finished before the cut-off is recorded, and a worker child's meter counts it.
- The number and order of `risk` usage records no longer mirror the number and order of judgments. How their readers (agent-report and others) read them is each repository's decision.
- The tests' fake models that answer the review are written for concurrent calls (they hold a lock and tell the first and second apart by the system prompt's addendum). `make check` also runs `internal/agent` with `-race`.

## Alternatives considered

- **Keep the order**: it saves the second's call, but the calls added are about 2.5% of reviews, and the review costs only about 1% of the main model. That is no reason to keep the part that takes most of the wait.
- **Let it finish and throw the answer away instead of cutting it off**: a little simpler to build, but the whole of an unused call is paid (not chosen under G-Q1).
- **A setting to go back to the order**: the results are the same, so there is no reason to switch (not chosen under G-Q4).
- **Reviewing the calls of one response together, at once**: a large effect, but it needs a design that re-judges on the operator's answers along the way. Outside this decision; to be decided separately, with field numbers.

## References

- [Detailed design §25](../design.md)
- RFP addendum G
- gem-agent ADR-0081 (the record of the starting point; ADR-0001)
