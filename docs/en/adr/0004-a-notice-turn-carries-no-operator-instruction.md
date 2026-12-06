# ADR-0004: in a turn started by a notice, the notice's content is not treated as the operator's instruction

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-06 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The design of RFP addendum E (background work and alarms) (detailed design §20.5) |

## Context

Under RFP addendum E, the runtime starts a model turn with a notice when an alarm fires or background work ends. The user has typed nothing.

Today the runtime uses the text the operator typed in the turn (`turnInput`) as evidence for three judgments.

- The auto-approval risk evaluation: it goes into the evaluation's input as `operator instruction (this turn)`, and the prompt says a call serving the operator's request leans towards approval (gem-agent ADR-0038, ADR-0054; `internal/agent/autoapprove.go`).
- The progress review at the round limit: it goes in under the same name (gem-agent ADR-0040; `internal/agent/roundlimit.go`).
- The automatic decision on the read-only ceiling: it decides from the turn's text (gem-agent ADR-0080 §2; `internal/agent/autoceiling.go`).

A notice's content is an alarm memo the model wrote and a command's output. Neither is the operator's words. The memo may have been written by a model moved by a poisoned tool result. If it went into `turnInput`, a memo in which the model wrote "the operator asked for this" would look to the evaluation like the operator's request. The model would have a way to grant itself permission.

## Decision

- A notice's content does not go into `turnInput`. A notice enters the conversation as a body of the runtime's fixed text and wrapped attachments (the memo, the output) (detailed design §20.3).
- In a notice-only turn, the text the operator last typed (the input that reset the chain count) goes to the evaluation and the review under a different name: `operator instruction (an earlier turn; this turn was started by a runtime notice)`. The evaluation's prompt also says that it was not typed in this turn.
- In a notice-only turn, neither the automatic decision on the read-only ceiling nor the operator's prompt hook (`user_prompt_submit`) runs. The ceiling only ever tightens, so not running it never loosens anything.
- In a turn carrying both the user's text and notices, only the user's text is `turnInput`, as today.
- After `/clear`, while the operator has typed nothing in the new conversation, a notice-only turn gets nothing. The old conversation's instruction is not carried over.
- A notice-only turn does not reset the record of a declined lift (`liftDeclined`). Only the operator's input turns reset it.
- In the summarizer's input, a notice's attachments are written as the runtime's notices, not as the user's words.

## Consequences

- A notice's content never loosens an evaluation as the operator's request.
- A notice-only turn is evaluated against the operator's text from an earlier turn. That text can be stale. The bound on chains (detailed design §20.6) limits how many turns continue on the same text.
- Any new reader of `turnInput` must follow this rule. A test checks that a memo and an output carrying marker strings never reach an evaluation's input as `operator instruction`.

## Alternatives considered

- **Make the notice's body `turnInput`**: the evaluation gets more evidence, but for the reason above it opens a way for the model to grant itself permission. Not taken.
- **Pass nothing in a notice-only turn**: the safe side, but the evaluation decides without knowing the operator's request, and more calls go to approval. Passing the text the operator actually typed, renamed as an earlier turn's instruction, is truer to the facts. Shown to the user as a point for decision (detailed design §20.20, item 2).

## References

- [Detailed design §20](../design.md)
- RFP addendum E
- gem-agent ADR-0038, ADR-0040, ADR-0054, ADR-0080 (records of the starting point; ADR-0001)
