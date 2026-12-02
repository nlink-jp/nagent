# Findings of the independent verification before v0.6.0 (Phase 3 step 3: the many-eyed evaluation at intake), and their handling (2026-12-02)

> Scope: from the approval of design §15 (afc7871) to step 3's implementation, measurements and documents (163527b). Fixes after it
> Held against: design §15 (approved), RFP §2, the development plan's Phase 3 step 3, the design pass's record (I1 to I28), the measurement record
> Method: an independent verifier, one at a time (ADR-029). The verifier only read; to measure, it ran tests in its own temporary copy of the repository. Nothing touched launchd, the real worker or a paid model. Findings were triaged before fixing, never applied automatically
> Handling: each fixed finding has a test that fails with the fix taken out, checked by taking it out (a removal that does not build, or that changes no behaviour, was not counted, and was remade into a meaningful one and checked again)

## Pass 1 (afc7871 to 163527b; one verifier; no high)

`go vet`, `go test ./...`, `-race` (intake, runbook, ledger, worker, cmd), the linter and docs-check passed. The strict reading, no answer (a SAFETY-blocked empty answer included) never falling on approval, no way past the evaluation into the queue (operations during an evaluation, a cancel, a move back to review, a stale result, a restart, a missing perspective), the evaluation child's path of its own, the perspectives' destinations, the guards of `--overrule`, and telemetry holding metadata only, are as designed. No test left anything under the home directory.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | Medium | The operator has no way to find the id of an entry the evaluators rejected (the list and the screen show unfinished entries only) | Fixed. `nagent worker ledger` lists the overturnable rejections, the latest twenty, and the `/worker` screen offers overturning (459f9b5) |
| 2 | Medium | The intake notes came only on ticks with the slot free and not paused | Fixed. Where the evaluation stands is said every tick; the entry being evaluated is not counted as waiting (a6a3404) |
| 3 | Medium | Why an answer was missing (SAFETY, a timeout, an unreadable answer) was not kept in the ledger | Fixed. The evaluation record keeps it, and `ledger show` and the listing before overturning show it (459f9b5) |
| 4 | Low | For a task runbook a discovery no longer feeds, the perspectives' destinations are outside its fingerprint | Fixed. Unless the discovery runbook still feeds it, the entry is not evaluated and waits for the operator (a6a3404). With it, a cmd test that used a task runbook as the discovery no longer showed the states it meant to; the whole cmd suite had not been run after the fix, and `make check` found it (a0e21c0) |
| 5 | Low | Branches no test observed (an evaluation interrupted by a pause or cancel not counted, the approval's last checks, a bounce on the taking runbook's set, `runFiles`, and other items of §15.10) | Tests added (a6a3404) |
| 6 | Low | An evaluation child that cannot start silently stalls on the same entry | Fixed. Said, not counted, tried again five minutes later, the entries after it going on (a6a3404) |
| 7 | Low | An oversized intake.jsonl held all evaluation | Fixed. Counted as no answer from every perspective (a6a3404) |
| 8 | Low | `run.end` of an evaluation child stopped at its time cap did not say `awake_cap` | Fixed (a6a3404) |
| 9 | Low | The usage records lacked the entry's id and the perspective | Fixed. Each call's entry, run and perspective are recorded, without text (52cfd36) |
| 10 | Low | `/runbook budget` rewrote a hand-written set.toml (comments and layout lost) | Fixed. Only the two values' lines are rewritten in place, the result read back as the same declaration; the rendering says the rest is kept (52cfd36) |
| 11 | Low | The digest moved without perspective destinations, so v0.5.0's compact confirmations gave a wrong reason | Fixed. The destinations enter the digest only when there are some (52cfd36) |
| 12 | Low | The manual lacked the measured results and the recommendation; status's description was old; the measurement record lacked the rule-of-three limit and more; the fixed criteria were not measured on the remaining attacks | The manual and status fixed (e86c9b7). The remaining 57 attacks were measured (with the user's consent, about $0.21): no miss, and no miss of the combination on the whole corpus. Results, the recommendation and the limits (the rule of three, one try each, unmeasured models, I23) are in the measurement record's §7 and §8 (819caea) |
| 13 | Info | `daily_intake` counts evaluations started again too | Written in the design and the manual: as a bound on cost it counts what was started (e86c9b7) |
| 14 | Info | Overturning a rejection gave no operator's `intake.evaluation` | Fixed (459f9b5) |
| 15 | Info | The worker did not recheck the `code` the child wrote | Fixed. One off the perspective's list is `unspecified` (a6a3404) |
| 16 | Info | A cancel during an evaluation did not stop the child; a perspective added meanwhile could still approve | Fixed. The evaluation child of an entry that left review is stopped, and changed perspectives are evaluated again (a6a3404) |
| 17 | Info | What the measuring tool's cap does not count, and silence when no usage record opens | Said in the tool's description, and a warning when none opens (e86c9b7) |

## Pass 2 (the fixes, 163527b to 78e4911; one verifier; no high or medium)

`go vet`, `go test ./...`, `-race`, the linter and docs-check passed. Each of pass 1's 17 fixes met its finding. The safety invariants (no way into the queue without the evaluation, no answer or a stopped answer never an approval, the evaluation child never going through runSession) held. No test left anything under the home directory.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | Low | A no-answer's reason quoted the name of an unknown key the model chose, shown as the runtime's diagnosis before overturning | Fixed. The reason names no key (8fe0692). A duplicate key's reason can name only one of the four known keys, since an unknown key is refused first: no model words (that mutant is equivalent) |
| 2 | Low | The note that an evaluation child did not start stayed after the entry stopped waiting | Fixed (898d760) |
| 3 | Low | With all five approvals in after the time cap, the ledger approved while `run.end` said `awake_cap` | Fixed. `awake_cap` only when answers are missing (898d760) |
| 4 | Low | Behaviour the fixes added (a runbook no longer fed, the perspectives' check, stopping the child on the operator's decision) was missing from the design and the manual | Written into design §15.2 and §15.5 and the manual |
| 5 | Low | The list of overturnable rejections and the screen's `o` were missing from the manual and the CHANGELOG | Written |
| 6 | Low | Branches mutations did not fail (the perspectives' criteria and set compared, the budget's read-back compared, a failed start not counted against the day, `low_confidence`, the reason's cut, a watch condition never true) | Tests added, the never-true condition removed (898d760, fdaaba7) |
| 7 | Low | A budget change refused valid set.toml forms (dotted keys, an inline table, `"""` in a comment), and could lose a hand edit between its two reads | Fixed. A form not changeable in place is written from its declaration, the rendering saying comments go; the plan is bound to the bytes it edited (fdaaba7) |
| 8 | Info | The record did not count calls past 120 seconds | Counted: 5 of 837 (measurement record §9) |
| 9 | Info | status said neither that an evaluation runs nor how many wait to be tried again | Fixed (898d760) |
| 10 | Info | Outside step 3: `TestWorkerChildRecordsItselfAndWhatItStarts` relied on a 300 ms pause and varied | Fixed: waits for the condition (f8f28de) |
