# ADR-0006: A session's title is treated as text from outside, and the window title is restored by an empty title followed by the restore

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-12-10 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The design (detailed design §26) of RFP addendum H (giving a session a title, and showing it in the terminal's window title) |

## Context

RFP addendum H gives an interactive session a title, shows it in the TUI's footer, and, when enabled in the settings, in the terminal's window title as well. The operator sets the title (`/title`, `--title`), or, when there is none, the model does.

- A title the model set is, like any of its answers, text that a tool result in the conversation can pull along. The record file can be edited by hand. So the title's text is treated as text from outside, whichever way it came (addendum H.3).
- nagent inerts outside text on its way to the terminal at two ingresses only (gem-agent ADR-0093): text entering the TUI at `internal/tui/inert.go`, plain's and `-p`'s output at `cmd/inertstreams.go`; `internal/archtest`'s `TestOnlyTheIngressesMakeTextInert` stops any other file from using it. Inerting again at a print site hides the absence of the other (gem-agent ADR-0093 §2).
- The title reaches the terminal at places that pass through neither ingress: the window title (the body of an `OSC` the runtime writes itself) and the `nagent sessions` listing (written straight to standard output).
- How to restore the window title on exit differed by terminal ([measurement record](../work/measurements-addendumH-2026-12-10.md)). Saving (`CSI 22;0 t`) and restoring (`CSI 23;0 t`) work in iTerm2 and tmux, not in Terminal.app. An empty title returns Terminal.app and iTerm2 to the terminal's default title. Ending without restoring leaves the title.

## Decision

- **One entrance for the title's text**: `NormalizeTitle` in `internal/session/title.go` removes the characters that drive the terminal (`inert.String`), turns tabs and newlines into spaces, collapses spaces, and sets the limit (80 characters). A title by hand, `--title`, an automatic title and a title read back from a record all go through it.
- **`internal/session/title.go` is added to what `TestOnlyTheIngressesMakeTextInert` allows**: the title reaches the window title and the listing without passing through the two ingresses, so the ingresses cannot cover it. It is tidied once, where the title's text is born, and not again at print sites (the window title, the footer, the listing). The footer's callback handed to the TUI is wrapped at the TUI's ingress like the others.
- **The window title is written with `OSC 0`**: in iTerm2 it also changes the session title shown on the tab. In Terminal.app and tmux it looked the same as `OSC 2`. It is ended by `BEL`.
- **Before the first title, save with `CSI 22;0 t`; on exit, write `OSC 0 ; BEL` (an empty title) followed by `CSI 23;0 t`**: in the measurement, without telling terminals apart, iTerm2 and tmux returned to the title before and Terminal.app to the terminal's default (the measurement record's §2.4).
- **Restore only when something was saved**: a restore with nothing saved leaves iTerm2 at its default and tmux empty. When `/clear` leaves no title, an empty title followed by the restore is written too, and the next title saves again.
- **The window title is not written by default** (addendum H's H-Q2): cases remain that cannot be restored.

## Consequences

- The title's protection sits in one place, `NormalizeTitle`. A test runs from a fake model answer to the `OSC 0` body and confirms no control character arrives.
- In Terminal.app, a title set before nagent wrote one is not restored; the window gets the terminal's default title. On a panic on nagent's own goroutines and on SIGKILL, the restoring sequence is not written and the title stays on the window. A panic Bubble Tea recovers does restore.
- Under tmux's defaults (`set-titles off`), the window title becomes the title inside tmux and does not reach the outer window. The footer is seen under tmux too.

## Alternatives considered

- **Inert at the print sites too**: hides a gap at the entrance (gem-agent ADR-0093 §2). `TestOnlyTheIngressesMakeTextInert` stops it as well.
- **Rebuild the listing and the window title to go through the existing ingresses**: the listing is a different way from plain's output ingress, and the window title is the body of the runtime's own sequence, so neither ingress fits. Tidying once where the title is born keeps the protection in one place, rather than adding ingresses.
- **Write only the restore on exit**: Terminal.app keeps the title.
- **Write only an empty title on exit**: iTerm2 and tmux lose the title before.
- **Tell terminals apart by `TERM_PROGRAM` and choose**: yields the same result as the empty title followed by the restore, plus handling for a wrong guess.
- **Write with `OSC 2` only**: iTerm2's tab title does not change, which does not fit addendum H's H-Q8 reason of telling tabs apart.

## References

- [Detailed design §26](../design.md)
- RFP addendum H
- [Measurement record](../work/measurements-addendumH-2026-12-10.md)
- gem-agent ADR-0093 (a record of the starting point; ADR-0001)
