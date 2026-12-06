# Independent verification of the design for RFP addendum E (§20): findings and handling (2026-12-06)

> Subject: the draft of design §20 and ADR-0004 (RFP addendum E: background work and alarms)
> Checked against: RFP addendum E (approved), the code, the organization's knowledge, the project's CLAUDE.md and AGENTS.md
> Method: one independent verifier, one pass (ADR-029). The verifier only read. Findings were checked in the code and sorted before being applied to the design; none was applied automatically. What needed the user's decision was added to the points for decision in design §20.20

High 1, medium 7, low 12. The code facts the design cited (two readers of `turnInput`, `/clear` running inside input handling, how plain is chosen and the reader shared with approval, the output-save rules, `hardenExec` and `proctree`, the order of `lateNotices`, `session.Load` skipping unknown kinds) were checked by the verifier and held.

| # | Severity | Finding | Handling |
|---|---|---|---|
| E1 | High | Starting a notice turn at once while waiting for input lets a typing user's characters become an approval answer (300ms grace, opens with allow selected, single letters `y` and `a`; confirmed in code) | Hold while the box holds text or for 6 seconds after the last keystroke. A notice turn's dialogs open with deny selected and take no single-key answers (§20.4) |
| E2 | Medium | If `RunNotices` resets `liftDeclined`, lift questions can be raised as often as the chain allows | Not reset in notice turns (§20.5, ADR-0004) |
| E3 | Medium | Notice turns bypass `liveSession.turn`, missing the prefix recomposition after a grant | A `noticeTurn` entry added to `liveSession` (§20.5) |
| E4 | Medium | No way to record descendants; the record file written after starting; `setsid` handling not written as a departure | Recorded by the watch (reusing `worker.Descendants`) and written before starting. Added as point for decision 6 (§20.8) |
| E5 | Medium | Interactive sessions take only the interrupt, so closing the terminal or logging out runs no cleanup (confirmed in `cmd/root.go`) | Take `SIGHUP` and `SIGTERM` and run the cleanup; today's shell_exec children's hole fixed with it (§20.12) |
| E6 | Medium | `/clear` reconnects MCP and rotates the work directory; continued MCP jobs can be lost and what a job wrote itself cannot be read | Told in the question and written as limits (§20.11, §20.18) |
| E7 | Medium | An output tail line `> …` can look like the operator's input; wrapped lines carry no mark | Wrap first and mark every line (§20.3) |
| E8 | Medium | Holding after interruption or failure departs from the RFP without saying so; `SlashTurn` and `/riskbook learn` send an error-free `TurnDone` even when interrupted (confirmed in code) | Added as point for decision 5; interruption reported through `TurnDone` (§20.4) |
| E9 | Low–medium | A foreground "always allow" and learned rules pass an hour-long background job without a question | Unchanged: under the same grant `nohup … &` already works, so nothing new is allowed. Written as a limit (§20.18) |
| E10 | Low | Changing `max_jobs` on `/settings` changes the declaration | Not on `/settings` (§20.14) |
| E11 | Low | No handling of notices when the hook blocks the text, or of `lateNotices` | Back to the hold; `lateNotices` go in first (§20.5) |
| E12 | Low | The old conversation's operator text still goes after `/clear` | Cleared on `/clear`; nothing goes in the new conversation (§20.5, ADR-0004) |
| E13 | Low | Held notices on `/clear`, the split between body and attachments, `Ref` appearing outside the wrapping | Included in the question and dropped on stop; body holds runtime values only, and so does `Ref` (§20.3, §20.11) |
| E14 | Low | Summaries treat notices as the user's words (`renderTranscriptAt`) | Written as `[runtime notice …]` and added to the summarizer's instructions (§20.3, ADR-0004) |
| E15 | Low | No `Round(0)` in clock comparisons; the example text contradicts "not inferred" | Written; example fixed (§20.7) |
| E16 | Low | No test of the approval-wait notice; RFP conditions when plain is TUI-only; gathering one tick; `HeadTail` opens its file only past the cap; no tests of approval, policy and learning | All added (§20.7, §20.8, §20.13, §20.16) |
| E17 | Low | The record file's reading, place and sweep lock; its name when `/clear` changes the id | Through `os.Root`, no links followed, 64 KiB cap, lock and recheck; named by the nagent process (§20.12) |
| E18 | Low | Moving across work directories by absolute path; the order of removing the empty directory | Moved through `os.Root`, removed after the move (§20.11) |
| E19 | Low | Ctrl+C in an empty box ends the session and stops background work more often | Ends on the second press while there is background work; Ctrl+D too (§20.12) |
| E20 | Low | The session list's heading becomes `note from nagent: …` | Never chosen as the heading (§20.11) |

Stopping point: every finding could be fixed within the design, and none required rebuilding it. No second verification is run (one would need the user's consent).
