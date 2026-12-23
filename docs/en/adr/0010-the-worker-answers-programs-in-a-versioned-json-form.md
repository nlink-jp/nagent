# ADR-0010: the worker answers other programs in a versioned JSON form

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-23 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | RFP addendum M (the worker's state in a form other programs can read) and its design §31 |

## Context

The worker's state comes out only as prose for people. A program that reads the prose breaks each time a sentence is reworded. Reading the files of the state directory would give the content, but their form is internal to nagent and changes between versions.

A separate app, nagent-worker-gui, is planned to show the worker's problems and what waits for a person, and to let the operator approve from there (RFP approved 2026-12-23). It is the first reader outside nagent. Unless it is settled what is promised and what is not, a reader leans on whatever is at hand, and nagent can no longer change it.

The record behind the prose has a problem too. The heartbeat holds finished sentences, so what is happening cannot be told without matching text. nagent's own `/worker` screen cuts sentences by their leading words as well.

## Decision

1. **What is promised is the form of the `--json` answers**, given by `worker status`, `worker ledger`, `worker ledger show` and `worker events`. The files of the state directory, the audit log's items and the prose output are not promised.
2. **The form carries one integer version, `schema`**. Adding fields and codes does not raise it. Removing one, or changing a meaning or a value's type, does. A reader ignores fields it does not know, and handles a code it does not know by its level (`level`).
3. **A condition is made as a code and values where it arises, and the sentence is made from it**. No notice is made as a sentence only.
4. **What is not known is answered as not known**. An old worker, a worker that does not answer, an audit log turned off and a record that cannot be read are not mixed with "nothing there".
5. **Text from outside can be told apart by the form**. A string field holds only nagent's own words or an identifier of a fixed shape.
6. **nagent does the judging**. What is a problem, whether a rejection can be overruled and whether an approval may go through are not copied into readers. A reader acts through nagent's commands.

## Consequences

- Wording and the form of internal files can change without notice, as before.
- Removing a field or changing its meaning takes a new version and telling the readers. A test against a sample keeps it from happening unnoticed.
- Whoever adds a notice settles its code, level and values, and puts it in the reference document.
- Since adding does not raise the version, readers will meet codes they do not know. The level still says whether one is a problem.

## Alternatives considered

- **Promise the state directory**: needs no new output, but the internal form could no longer change, and readers would copy judgments such as "is it answering". Not taken.
- **Freeze the prose output**: wording could no longer be fixed, and it does not fit switching languages. Not taken.
- **Push over a connection kept open (a socket)**: arrives at once, but gives the worker a new entrance and the question of who may connect. Calling every few seconds is enough. Not taken.
- **Raise the version on additions too**: each nagent upgrade would make readers unusable. Not taken (RFP M-Q2).

## References

- RFP addendum M (`docs/en/nagent-rfp.md`)
- [Detailed design §31](../design.md)
- [Measuring `status`'s time](../work/measurements-worker-status-2026-12-23.md)
- [ADR-0007](0007-a-call-from-outside-is-a-signal-the-worker-judges.md)
