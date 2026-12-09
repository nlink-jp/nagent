# Findings of the independent verification of the session-title design (§26), and how they were handled (2026-12-10)

> Covers: the draft of design §26 (0d11d7e: the title holder, `/title` and `--title`, automatic titling, the listing and resume, the footer, the window title, the settings, ADR-0006, the test design)
> Checked against: RFP addendum H (approved, H-Q1 to H-Q8), the measurement record `measurements-addendumH-2026-12-10.md`, the code (v0.13.0, d7b6c4a)
> Method: one independent verifier, stopped after one round (ADR-029). The verifier only read: no model was called and no terminal window was opened. Each finding was checked against the code and triaged before it was applied to the design; none was applied automatically. What the user must decide is in design §26.14's points for decision

4 medium, 10 low, and small points (7, gathered into one). None high. All 15 were taken.

The verifier did not find:

- A way for text the runtime did not write (a model answer, a tool result, a hand-edited transcript) to become a sequence that drives the terminal by way of the title. `inert.String` removes BEL, ESC, the 8-bit ST (0x9C) and the other C1 controls, and replaces invalid UTF-8, so the `OSC 0` can neither be ended early nor have a sequence slipped in.

These facts the design states were checked by the verifier and held:

- Every item of the RFP's H.2 and H-Q1 to H-Q8 maps to some part of the design.
- Sequences: `OSC 0` ended by `BEL` (Bubble Tea's `SetWindowTitle` uses `BEL` too); saving with `CSI 22;0 t` and, on exit, an empty title followed by `CSI 23;0 t`, written only when something was saved. This matches the measurement record's §2.4.
- Code: the record kinds `Load` reads, `describe`'s 64 lines and 72 characters, reading the history after the flock on resume, answering `/jobs` ahead of `slashOutput`, `StartTurn` counting in `runners` and sending `TurnDone`, `Inject`, `clipLines`, the inerted project path, `emptyFlag` and `readOnlyOverride`, how the summary client and `logUsage`/`tally.add` are used, and that there is no `[session]` table yet.
- The en and ja §26 agreed in every number and statement compared.

## Findings and handling

| # | Weight | Section | Finding | Handling |
|---|---|---|---|---|
| 1 | medium | §26.5, §26.3 | `/clear` does not cancel automatic titling in flight (`clear` cancels neither `tuiCtx` nor `sess.ctx`). An answer returning after `Reset` would give the previous conversation's title to the new session, and its records would enter the new transcript | Taken. The holder gets a generation and a generation context; `Reset` advances the generation and cancels. An old generation's answer is used neither for the title nor for any record. Tests added |
| 2 | medium | §26.3, §26.8, §26.10 | `TestOnlyTheIngressesMakeTextInert` (`internal/archtest/inert_test.go`) limits the files that may use `internal/inert` to two. As designed, `make check` fails. The second inerting at the window title is a print-site sanitizer, which gem-agent ADR-0093 §2 rules out | Taken. `NormalizeTitle` goes into `internal/session/title.go`, and the reason for allowing it goes into ADR-0006. The repeated inerting at the window title and the footer is removed; the footer's callback is wrapped at the TUI's ingress |
| 3 | medium | §26.6 | `describe` is also called from `List`, `Latest` (`--continue`), `Find`/`FindByPrefix` (`--resume`, the worker's budget) and the `riskbook` aggregation. Adding a whole-file read would read every record of the project at each `--continue` | Taken. `describe` is unchanged; only `nagent sessions` calls `LastTitle` |
| 4 | medium | §26.5, §26.13 | After compaction the history's first message is `SummaryMessage` (`internal/agent/compact.go`), which the three prefixes do not exclude. Its fixed text would be sent as "the operator's first message" | Taken. The compaction stand-in (told by its attachment kind) and notice messages are added to what is left out, with tests. §26.13's wording is corrected |
| 5 | low–medium | §26.3 | The two ways where `/clear` cannot open a new transcript go on in the same transcript. Clearing the title there lets an automatic title be written after a title set by hand, overriding it in the listing and on resume | Taken. `Reset` is called only once a new transcript is open. Test added |
| 6 | low | §26.2, §26.8, §26.13 | Bubble Tea v1.3.10 recovers panics in `Update`, `View` and commands, and `Run` returns `ErrProgramPanic` | Taken. `Restore` is stated to run when `Run` returns an error too; the limit is narrowed to a panic on nagent's own goroutines and SIGKILL |
| 7 | low | §26.3, §26.7 | `--title`'s `Set` runs before `prog.Run`. Calling `prog.Send` directly there waits, since v1's `Send` waits for `Run` | Taken. The announcement goes through `surface` |
| 8 | low | §26.4 | A value of spaces only, or over 80 characters, is refused only at `Set`, after the transcript is made and hooks and MCP have started | Taken. The flag-resolving function checks `NormalizeTitle` and the length |
| 9 | low | §26.5 | A call with an empty answer costs tokens but records no usage | Taken. Every call that got an answer is recorded |
| 10 | low | §26.5 | `sess.ctx` is not cancelled when plain ends | Taken. `runPlain` makes a context it cancels and waits for on exit |
| 11 | low | §26.15 | Under the default profiles "the title before" is the terminal's default, so a restore cannot be told apart. Neither the title inside tmux being restored nor the `/clear` sequence (an empty title mid-session, a new title, exit) was measured | Taken. The check writes a title first, and both are added |
| 12 | low | §26.5 | What "the first answer" is when it holds only tool calls with empty text is not decided | Taken. The first answer with non-empty text |
| 13 | low | §26.14 point 2 | The larger effect is that every untitled record from before this release makes one call when resumed | Taken. Stated in point 2 and in the manual's cost note |
| 14 | low | §26.8 | `/clear`'s empty title leaves the title inside tmux empty and iTerm2 at its default | Taken. An empty title followed by the restore, clearing the mark so the next title saves again. Added to the real-machine check |
| 15 | small | several | The order of the footer's marks (`⚡auto`, background work, read-only); what `usageEvent` does not send (main and the file-search child); how setting keys are added (struct fields and `trackedKeys`); the listing's timing guide being outside the measurement record; "leaves the title in every terminal" measured in two terminals only; no test that plain writes no window title | Taken. All corrected |
