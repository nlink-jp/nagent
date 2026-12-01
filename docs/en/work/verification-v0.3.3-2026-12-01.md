# Findings of the pre-release independent verification of v0.3.3, and their handling (2026-12-01)

> Translated from the Japanese original ([verification-v0.3.3-2026-12-01.ja.md](../../ja/work/verification-v0.3.3-2026-12-01.ja.md)), which is the record.

> Reviewed: v0.3.2 (b867825) to 0a3a990 — bringing the manual in line with the implementation, three code defects, and the implementation of design §13 (which session `--continue` resumes)
> Checked against: design §13 (approved), §12.7, the CHANGELOG's [Unreleased], gem-usage-lens's README at 1a73047 (read only; ADR-025)
> Method: an independent reviewer at each stage, one pass each (ADR-029). The reviewers only read; where they measured, they placed a temporary test file and removed it by its full path. Findings were triaged before fixing, never applied automatically
> Handling: each fixed finding got a test that fails with the fix removed, and removing it was checked (a removal that did not build was not counted, and was redone in a form that builds). The fixes after the second pass (c4f8105, 0a3a990) did not go through an independent pass (a third needs the maintainer's consent)

## The manual audit (three reviewers, v0.3.2's manual, reference and README against the code)

About 45 findings (none high; the most misleading was that Esc stops a turn). Fixed in both languages in parts: §1–§7, §8–§14, §15 to the appendices with the reference and README (89e81bf, eed4887, 0bcf9f8, 7584aa8). Three code defects fixed: a file named with `..` always asked (80b7cbb), links in a protected place read only to 4,096 entries (43fc82b, from the automated review), `preflight` missing from `nagent worker --help` (46644bf). Two behaviours the design had not decided were decided by the user: `-c` passes over one-shot and worker runs (implemented as §13), and hooks run in the worker's runs too (documented as the specification). The thin description of import was rewritten on the user's remark (1a93a01, 36e8319).

An independent check of the rewritten documents found 9 points (overstatements; no wrong behaviour). All fixed (66e5f27).

## The check of design §13 (one reviewer)

F1–F9. F1 (`/clear` opens a transcript too), F2, F4 (report a cut listing first), F6, F7 and F9 were applied to the design. F3 (the worker's transcripts fill the listing's cap, after which `-c` refuses for good; they are never removed) and F5 (`/learn` counts an unattended denial as the operator's) are defects already in v0.3.2, fixed on the user's decisions (the worker's transcripts go under `worker/` and are removed after 90 days; unattended denials are recorded `unattended` and `/learn` does not count them). F8 (writing interactive explicitly) was rejected with the reason. On the user's remark, gem-usage-lens was checked: existing transcripts are not moved (it keys by path, so a moved file would be counted twice), new ones are found by its recursive walk, and nothing is lost if it ingests within 90 days. The user set the retention at 90 days.

## First pass (the whole diff, v0.3.2 to e0a92fb; one reviewer each for code and documents)

### A: code (8 findings, none high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| F1 | Medium (measured) | The sweep read only the first 10,000 entries, so a project running more than about 111 children a day kept growing | Fixed: every name is read (02d033a) |
| F2 | Medium (measured) | The credential retry after a kernel refusal recorded `operator` in an unattended run | Fixed: one `decisionSource` for both (77052d0) |
| F3 | Low (measured) | A `worker/` swapped for a link was followed by the sweep | Fixed: opened without following, files handled relative to it |
| F4 | Low (measured) | The sweep racing `--resume` removed the resumed conversation | Fixed: lock, check it is the same file, remove while locked; the resume checks too |
| F5 | Low | Worker transcripts from before v0.3.3 are still resumed by `-c`; their first request identifies them | On the user's decision, left counted as interactive and documented in the manual and CHANGELOG |
| F6 | Low | The project's own `worker/` was not a direct candidate; past 10,000 projects it could be missed | Fixed: the candidate is back (it had been removed as "redundant") |
| F7 | Low | `/learn` judged by the whole transcript's origin, reading `-c -p`'s unattended stretch and skipping an attended `--resume` | Fixed: read by stretch at each `resumed` record (2ef3b0e) |
| F8 | Info | An unknown origin had no mark; a worker run continued with `--resume` is removed after 90 days too | The mark shows it as written (f0e5c3e); the latter is in the manual |

### B: documents (9 findings, none high)

The removal condition overstated, "a cron job never becomes what `-c` brings back" overstated, the CHANGELOG silent on pre-v0.3.3 records, the §8.2 listing example's order and alignment, Appendix F on a cut listing, a worker run continued with `--resume` being removed, AGENTS.md wrong, differences from the design (no tests for `/clear` or for the worker child's path), Appendix D. All fixed (3d1d074, f0e5c3e). That `/clear` opens an interactive transcript is held by the characterization reference `clear.txt` (checked to fail when `/clear` writes an origin); the worker child's path got a test that starts a real child.

## Second pass (the fix diff, e0a92fb to 3d1d074; one reviewer; none high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | Medium (measured) | Reading by stretch made one-shot transcripts count toward the "read N sessions" `/learn` shows and records (a regression the fix brought) | Fixed: only transcripts with an attended stretch count (c4f8105) |
| 2 | Low (measured) | A resume writing and closing between the sweep's judgement and its lock had the transcript removed | Fixed: judged old again under the lock (0a3a990) |
| 3 | Low (measured) | A transcript replaced by a link was refused as "removed while it was being opened" | Fixed: refused saying it is a link (0a3a990) |
| 4 | Low (measured) | A resume meeting the sweep's short lock fails "in use" | Accepted: it is a transcript about to be removed, and the failure is the safe one |
| 5 | Low | `/learn` now reads one-shot transcripts whole | Accepted: correctness is unchanged |
| 6 | Info | A worker run continued interactively with `--resume` is not read by `/learn` | Written in design §13.5 |
| 7 | Info | An unknown origin's mark is not stripped of control characters | Accepted: as the other listed fields are, and nagent writes the header itself |

Verification stops at the second pass.

## Mutation checks

More than 60 removals were tried across §13 and its fixes; all were caught but one. The sweep's "regular files only" check is not caught when removed, because a FIFO is then refused at the lock (macOS refuses to lock a FIFO) and a directory at the unlink; it was kept as an explicit guard. One removal was built wrong and reported missed (re-judging age under the lock changed to `< 0`, which left the judgement working since the written time is after the sweep's "now"); redone by removing the judgement, it was caught. The test placing links beyond the cap passed with the cap restored at first (5,000 entries) and was strengthened to 12,000 entries and ten links.

## Remaining gaps

- Transcripts written before v0.3.3 have no origin, the worker's included; until an interactive session starts after updating, `-c` may resume an old worker run (the user's decision; documented with how to tell them apart).
- A project already past the listing's cap stays past it until old records are removed by hand (manual, Appendix F).
- `/learn` reads pre-v0.3.3 records as before.
- Links two or more levels inside a protected place, and MCP servers (from v0.3.2).
