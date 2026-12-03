# Review of the protections nagent added (2026-12-03)

> How it began: as the implementation of the upstream reconciliation (gem-agent ADR-0127, lagent ADR-0057) started, the user asked whether excessive protection had led to over-engineering, and decided to review it, including what has shipped and the user's own decisions
> Scope: the protections nagent added itself (design §10 to §16, §12.7) and the §12.7 addendum not yet built. Protections inherited from gem-agent and lagent (nonce wrapping, inert output, the approval ladder, the sandbox lanes, persistent names and so on) are out of scope (the user's choice)
> How: an independent worker made an inventory of facts only (for each protection: what it prevents, the harm's preconditions and their basis, where it is stopped, the code size, the effect on use, the history, the remaining holes), with no assessment in it. The assessment followed, and the user decided on the proposals. What was decided is design §17

## The inventory in numbers

| Area | Design section | Count | Implementation lines (approx.) | Test lines (approx.) |
|---|---|---|---|---|
| Resident worker and scheduler | §10 | 11 | 811 | 929 |
| Runbook set, children, ledger | §11 | 25 | 1,719 | 1,801 |
| Drafting runbooks from the TUI | §12 | 15 | 973 | 1,480 |
| Protected places and the landing judgment | §12.7 | 5 | 531 | 1,077 |
| The session `--continue` resumes | §13 | 3 | 160 | 376 |
| The model sets children use | §14 | 5 | 291 | 536 |
| Binding to confirmed fingerprints | §14.13 | 6 | 471 | 1,008 |
| Evaluation at intake | §15 | 20 | 1,380 | 1,438 |
| Budget, breaker, notification | §16 | 11 | 1,054 | 1,631 |
| Total (built) | | 101 | about 7,390 | about 10,280 |
| §12.7 addendum (not built) | | 8 | 0 | 0 |

Lines were taken per function with `go/parser` and added per protection (by eye where only part of a large function is the protection). For comparison, since before Phase 3 (v0.1.4) non-test Go grew by 19,461 lines and tests by 18,116.

## Assessment

- **Most were sound.**
  - Robustness: cleaning up children and their descendants, the lock, handling the clock.
  - The worker's core safety: only declared tools, confirmed runbooks, the evaluation at intake, the budget.
  - Fixes for harm measured on the machine (a key file read by the read lane's `cat`; a write landing in a protected place through a swap between the judgment and the write).
- **The excess came in one shape**: a check whose harm needs narrow preconditions, or the operator's own configuration, hardened again at every review finding.
  - The notification command's placement check grew through eight findings (three of them commit security reviews) to links, hard links, directories, system files and path shapes. Hooks and MCP commands, which also run outside the sandbox, have no placement check.
  - The upstream reconciliation's addendum was growing, through its design pass, toward the sibling runtimes' places, checking variables' values, and refusing startup on the state directory's variable.
- **The measures against forged files in the state directory** do not stop the writer already accepted there, an MCP server outside the sandbox. They mean something as robustness against accidental damage, so they stay, with a line drawn against hardening them further.

## Decided (design §17; the user's decision, 2026-12-03)

| # | What | Why |
|---|---|---|
| 1 | The notification command's placement check is removed (reading only `config.toml`, an absolute path, no shell, and the environment and time limits stay) | Held to the level of hooks and MCP commands. The harm needs the operator to point at a script the model can write. Replaces Q16-8 and Q16-9 |
| 2 | The §12.7 upstream-reconciliation addendum is narrowed (the sibling runtimes' places, the plain classification of the read-back path, errors before the hook and the variables' values withdrawn and written as accepted remaining holes) | The siblings are to be archived, and protecting them leaves a lasting cost of refusing existing configurations and runbooks. The rest need narrow preconditions or values the operator sets |
| 3 | `daily_runs` may be left out | The token cap stops the same harm; on a local server returning no usage it can be written as a cap |
| 4 | The line is written into the design (forged state files stop at today's measures; a program the operator's configuration names is held to the level of hooks; a finding with narrow preconditions is set against the accepted level before it is fixed) | Stops protections piling up on findings of the same shape |

## Unchanged, to be looked at again with use

- How the breaker counts (a single denial counts as one). How often a legitimate run is denied has not been measured (J9).
- The cost of confirming runbooks (everything confirmed again at each fingerprint version). Considered separately if the operator finds it heavy.

## A gap found

- The child's output caps (stdout 1 MiB, stderr 256 KiB) have no test. Added in this revision's implementation.
