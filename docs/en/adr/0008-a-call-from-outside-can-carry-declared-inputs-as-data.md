# ADR-0008: A call from outside can carry declared inputs, as data

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-16 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | RFP addendum K (passing reference data with a call from outside) and its design, §29 |

## Context

[ADR-0007](0007-a-call-from-outside-is-a-signal-the-worker-judges.md) made a call from outside a signal with no content, and kept held calls only in the worker. Even for work that needs one number, the caller and the runbook both have to build an inbox directory and a mark for what has been handled. If the caller writes to one fixed file name, the content of a folded call is lost when the next one overwrites it.

It was measured on 2026-12-16 ([the injection measurement](../work/measurements-addendumK-2026-12-16.md), [the drafts measurement](../work/measurements-addendumK-drafts-2026-12-16.md)):

- On the local model, how often the child followed instructions planted in outside text did not differ between text handed over with the call and text the child read with `read_file`. What decides it is the model, not the way it is handed over. Quiet plants got through often on the local model either way.
- So ADR-0007's "write the content to a file and have the runbook read it" is not safer than handing it over with the call.

There are three things to decide: what can be handed over, how the child receives it, and how long material that was taken is kept.

## Decision

1. **Only inputs the runbook declares can be handed over**. A runbook declares names and types (`integer`, `choice`, `id`, `file`, `text`) in `[[trigger.input]]`. The worker refuses, before starting anything, what is not declared and what does not fit its type. The declaration is part of the runbook, so when it changes the runbook does not run until the operator confirms it again.
2. **Values are handed over as data and never enter the instructions**. Each input becomes its own wrapped attachment, numbers included. No substitution into the runbook's body (replacing `{{issue}}`) is built. The child's instructions say only the declared names, types and descriptions, and whether each has a value.
3. **Calls with different inputs are not folded, and material that was taken survives a restart**. They are lined up per runbook in the order they came and started one by one. However often the worker restarts, one call makes only one source of runs, and when it cannot be told whether a call was started, it is not started and counts as failed (a `task`'s retries within `max_attempts` stay as now). It is dropped on `pause`, the breaker, `stop`, `uninstall`, and a change to the runbook that makes it no longer fit the declaration.
4. **Inputs given to a `task` do not go through the evaluation at intake**. They are treated as a file the child reads with its own tools. For a `task` that takes `text`, the save and confirmation screens and the list say by name that it is not reviewed.

Decisions 1 and 2 amend ADR-0007's decision 2, and decision 3 amends its decision 4. **For a call without inputs, ADR-0007 holds as it is**. Its decisions 1 (no port is opened) and 3 (the worker decides whether to take a call) do not change.

## Consequences

- Work that takes a number or a text can be written without building an inbox. A start and its material are one to one.
- One more entrance for untrusted text is added beside the discovery result. The entrance is limited to what the operator declared, and what reads it is a child with only the declared tools. That a model follows instructions inside a `text` cannot be prevented (design §29.17). Taking the values that decide the target as a narrow type is the job of the operator and the guide.
- Material that was taken stays in the worker's state directory. When the child uses it in a tool's arguments, it also appears in telemetry's `tool.call`. Secrets are not to be passed as inputs.
- A runbook with a required input is for calls from outside only. Neither time nor the ledger can start it.

## Alternatives considered

- **Keep having it written to a file**: the measurement found no difference in safety. Mix-ups and overwriting remain. Not taken.
- **Substitution into the body**: an outside value would be on the side of the instructions, and the approval judgment would read it as the operator's. Not taken.
- **Hand over one free text (`--message`)**: passing even one number becomes a text, and the model has to read the target out of it. No type can narrow it. Not taken.
- **Put a `task`'s inputs through the evaluation at intake too**: the evaluation is built to judge whether to do a "request for work" a discovery found. An input is material for work the operator decided on. The same text read with `read_file` is not evaluated, so the two entrances would be treated differently. Not taken (RFP K-Q2).
- **Drop calls with inputs when the worker ends, too**: after being taken, material would vanish just because nagent was updated. The problem of an old signal (ADR-0007) does not apply to a call that has its material inside. Not taken.

## References

- RFP addendum K (`docs/en/nagent-rfp.md`)
- [Design §29](../design.md)
- [Addendum K's injection measurement](../work/measurements-addendumK-2026-12-16.md)
- [Addendum K's drafts measurement](../work/measurements-addendumK-drafts-2026-12-16.md)
- [ADR-0007](0007-a-call-from-outside-is-a-signal-the-worker-judges.md)
