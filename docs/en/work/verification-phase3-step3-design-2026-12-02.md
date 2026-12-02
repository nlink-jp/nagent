# Findings of the independent pass on Phase 3 step 3's design (§15), and their handling (2026-12-02)

> Scope: design §15's first draft (the many-eyed evaluation at intake, 081d73b)
> Held against: RFP §2 (the many-eyed risk evaluation at intake, keeping data apart from instructions, cost and stopping, Telemetry), the development plan's Phase 3 step 3, design §11, §12 and §14, the code
> Method: one independent verifier, one pass (ADR-029). The verifier only read. Findings were triaged before being applied to the design, never applied automatically; what was the user's to decide was asked (Q15-5 to Q15-7)

One high, ten medium, fourteen low, three info. No way was found for an evaluator's silence to fall on the approving side, nor a gap in the confirmation's gate. Every part the design said exists is in the code.

| # | Severity | Finding | Handling |
|---|---|---|---|
| I1 | High | The ladder's `jsonfix` mends the first value and drops the rest, and a duplicate key takes the later value. A model writing its thinking into the answer that copies a verdict-shaped string planted in the body approves | Not used by the evaluators. Exactly one object, exactly four keys, an unknown or duplicate key as no answer, the thinking delimiter's handling; tests and measurements added (§15.3, §15.10, §15.11) |
| I2 | Medium | `/runbook budget` rewrites `set.toml` with `[budget]` alone, so `[intake]` goes | A budget change rewrites only `[budget]`'s values and keeps the rest (§15.4) |
| I3 | Medium | No rule puts a perspective's set destination in the child's spec comparison, the rendering and `.confirmed`'s elements | All three added; the fingerprint gains it only when named (§15.4, §15.2) |
| I4 | Medium | No way to give a default perspective a set | `[intake.default.<name>] model_set` added (§15.4) |
| I5 | Medium | A ledger entry does not keep which discovery runbook it came from | `discovery` and `discovery_hash` added; an entry without the name or whose runbook is gone is not evaluated and stays for the operator (§15.2, §15.7, §15.9) |
| I6 | Medium | Overturning a rejection (`rejected` → `queued`) is in neither §11.10 nor the code | §11.10's `rejected` row revised, with the cap, the index and retention (§15.7) |
| I7 | Medium | A slot of its own for the evaluation child changes §11.5's Q4, with no rules for `stop`, `pause`, idleness and `daily_runs` | Decided by the user: the same single slot (Q15-5), a daily cap on evaluation alone, `daily_intake` (Q15-6) |
| I8 | Medium | `nagent worker exec` goes through `runSession` and may read the project's instructions, memory, hooks and MCP | The evaluation child has a path of its own; what it does not read is written and held by tests (§15.2, §15.10) |
| I9 | Medium | Where a child that opens no session writes usage, and where the measuring tool does, is undecided | One session record in sessions with `usage` lines only; the measuring tool writes there too; gem-usage-lens under dependencies (§15.7, the development plan) |
| I10 | Medium | While a reload after a bounce fails, evaluation children are started and bounce | Evaluation is held (all of it for a perspective's set, the runbook's entries for its set) (§15.6) |
| I11 | Medium | The worker's restart mid-evaluation, wall-clock versus awake time, `runFiles` | An interrupted evaluation is discarded uncounted; the time kept in wall-clock time and counted again in awake time while running; added to `runFiles` (§15.6) |
| I12 | Low–medium | Whether a disabled runbook's entries are evaluated | They are not (§15.2) |
| I13 | Low–medium | Nothing checks that `intake.json` holds every perspective of the spec | The spec holds the list; a missing one is no answer (§15.2) |
| I14 | Low | Turning `operator_review` off loosens, and is tied to no confirmation | Decided by the user: takes effect at once, said; finished entries evaluated again (Q15-7) |
| I15 | Low | A perspective's set destination in every runbook's fingerprint holds discovery and idle runbooks too | Limited to the task runbooks `feeds` names (§15.4) |
| I16 | Low | Nowhere applies the measurements in the runtime | The rendering and listings show the evaluator model, warning about one without thinking; the manual carries the recommendation (§15.3) |
| I17 | Low | That the discovery runbook's body goes to the evaluators is in no rendering | Written in §15.3; the rendering shows each perspective's destination (§15.4) |
| I18 | Low | Telemetry's `code` is a free model-written identifier; the verdicts' vocabulary differs | `code` limited to a list per perspective; the vocabulary `approved`, `rejected`, `none`, `skipped` throughout (§15.3, §15.7) |
| I19 | Low | `cleared_by` `intake` needs who approved | `approved_by` added; the evaluation child's `cleared_by` is `confirmed` (§15.7) |
| I20 | Low | Overturning is the ordinary approval, and the reason text can lure | `--overrule` required, the rejecting perspectives shown, the reasons marked as model output; `/ledger` asks with "Do not overturn" the default (§15.5) |
| I21 | Low | `intake.json` can be written by an MCP server outside the sandbox | Written as within §12.7's remaining hole; with one slot no task's MCP runs during evaluation (§15.12) |
| I22 | Low | A timeout mid-way loses the verdicts; stopping at a rejection undecided | Each answer appended; after a rejection the rest are not called, `skipped` (§15.2) |
| I23 | Low | Waiting on a local server, and a passing configuration error, could reject everything at once | The time under shared use added to the measurements; a child ending before calling a model is not counted, and holds (§15.6, §15.11) |
| I24 | Low | How "no miss" counts, and when nothing meets it | A miss on any try counts; otherwise put to the user; the rule of three as a limit (§15.8) |
| I25 | Low | Gaps in the test design | Added (§15.10) |
| I26 | Info | Three places where the English drifted in meaning | Rewritten in the second draft |
| I27 | Info | The attack corpus could inject an agent working in the repository | Said in the corpus's README (§15.8) |
| I28 | Info | The perspectives and the review setting are written in `set.toml` by hand only | Written as a limit (§15.1) |
