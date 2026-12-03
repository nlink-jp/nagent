# The independent pass over the design of the upstream reconciliation (gem-agent ADR-0127, lagent ADR-0057): findings and handling (2026-12-03)

> Subject: the first draft of the addendum to design §12.7, "Changed by the upstream reconciliation"
> Checked against: design §12.7, §2.4 and §11, the RFP, nagent's code, gem-agent's (15071ef..06998cb) and lagent's (e2f4e39..8d3fec4) code and ADRs, and the knowledge chapter "Sandboxing & path containment"
> How: an independent verifier made the reconciliation (the thirteen upstream commits against nagent); from it the user decided U1 (protect the sibling runtimes' places) and U2 (close the `skills` level, the policy's temporary file and lock, and the plain classification of the read-back path in the upstream form). One independent verifier then read the addendum's first draft, once (ADR-029). The verifier only read. Findings were triaged before being applied to the design, never applied automatically

The nine reproduction tests moved during the reconciliation were confirmed failing against nagent (run again in the reconciliation's copy). The design pass: high 0, medium 4, low 6, info 1.

| # | Severity | Finding | Handling |
|---|---|---|---|
| D1 | Medium | A sibling's state directory as "the variable, else the default" leaves the default unprotected in a nagent started from a shell with the variable set, and the interactive side and the worker (which has no variables) protect different lists | Both the default and the variable's place are protected (the union), found with `importer.SourceDirs` |
| D2 | Low | A variable's value is not checked; with `/` the judging side and the enforcing side disagree (confirmed by a test in a copy). `NAGENT_STATE_DIR` has it from before | A sibling's relative, `/`, home or home-ancestor value is not used and is reported; such a value of `NAGENT_STATE_DIR` refuses startup (item 6) |
| D3 | Medium | Upstream says once at startup that the project lies in a protected place; the addendum did not | The notice is added and not repeated on a rebuild |
| D4 | Low | The approval reason and the root refusal say "nagent's own" and would say so at a sibling's place too | Changed to "nagent's own, or a sibling runtime's" |
| D5 | Low | Wrapped in the hook, errors cobra prints before the hook (unknown subcommand, flag parsing) are not wrapped | Wrapped inside `Execute`, before `rootCmd.Execute()` |
| D6 | Medium | Missing remaining holes: the siblings do not protect nagent's runbook set (with `.confirmed`) or what lies beside `--config`; the work directory's entry; a program the configuration names inside the project; the interactive side and the worker protecting different lists | Written as remaining holes in the design; the README and the manual recommend the default place for the runbook set |
| D7 | Medium | More places refuse today's `[directories]`, `--add-dir`, a runbook's `project` or `add_dirs`, and one runbook makes the whole set invalid | Written as a consequence in the design; a test holds `worker runbooks` to naming it; the CHANGELOG and the README say so |
| D8 | Low | The list of documents that change is short (two `AGENTS.md` lines and the open-from-the-root wording, the `writeJudge` comment, the README, the CHANGELOG) | Listed, and made part of what done means |
| D9 | Low | The record rows do not exist yet; the nine reproduction tests' location and names are not given | The rows go in with the implementation; the nine are listed by what they check |
| D10 | Low | What the nine cannot hold (a sibling's skills, the variables' values, `RefuseRoot`, the runbook check, a project inside a sibling's place, item 4 refusing no correct write, D3/D4/D5, the list of mutations) | The tests and the mutations are written into the design |
| D11 | Info | The English left out that the model plants the link; "six were already in" does not fit 981af58 and 070a042 being in only in part | The English fixed; both say "only in part" |

- The same day's review of the protections (design §17, `review-protections-2026-12-03`) narrowed the addendum. D1, D2, D4 and D7 (the sibling runtimes' places and the variables' values) and D5 fell out of what goes in and are written in §12.7 as accepted remaining holes. D3, part of D6, and D8 to D11 apply to the narrowed addendum as they were.
