# Findings of the pre-release independent verification of v0.3.2 (G1, protected places), and their handling (2026-12-01)

> Translated from the Japanese original ([verification-v0.3.2-2026-12-01.ja.md](../../ja/work/verification-v0.3.2-2026-12-01.ja.md)), which is the record.

> Reviewed: the first pass, the diff of the G1 fix (ae877b4 to 51bd0ee). The second pass, the diff that fixed the first pass's findings (51bd0ee to a60d4f4)
> Checked against: design §12.7 (with the restated G1 scope), decision Q12-5, ADR-0002, gem-agent ADR-0072 and ADR-0099
> Method: one independent reviewer per pass, one pass each (ADR-029). The reviewers measured with `sandbox-exec` on the real kernel and did not change the repository. The automated security review's points on each commit were triaged the same way. Findings were triaged before fixing, never applied automatically
> Handling: first pass 8 findings (1 high), second pass 7 (none high). Part of the first pass's #7 (memory writes) was rejected as the specification. #3 was fixed in v0.3.2 on the user's decision. All others were fixed. Each fixed finding got a test that fails with the fix removed, and removing it was checked (a removal that does not build was not counted)

## First pass (the diff of 51bd0ee)

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | High (measured) | A place reached through a link has only its resolved target protected; the link itself can be replaced inside a writable root (dotfiles' `~/.config/nagent -> ~/dotfiles/nagent`, nagent run in `~/.config`) | Fixed. The link entries on the way are denied with `literal` (7c2674d). The automated reviews added links inside links and a relative `--config` (b7da7ee), and applying `..` physically (fa51718). Widened by the second pass's #1 and #6 |
| 2 | Medium | `policy.toml` and `risk-rules.md` beside `--config` are not places | Fixed (7c2674d) |
| 3 | Medium | A directory on the way can be replaced by a link after the judgement and before the write (a race between the two) | Fixed in v0.3.2 on the user's decision. Measured, the write landed in `.claude/` and `.git/hooks` as well as in a place (a gap older than G1). The write judges its landing again, inside the directory it opened once (a6a59a2). Issue drafts for gem-agent and lagent were written (not filed) |
| 4 | Low (measured) | The work directory was re-allowed after the persistent-name denials, so `AGENTS.md` and hooks of a project inside the work directory were writable | Already fixed when found, after the automated review (8d12b17). Refusing a relative `[worker].runbooks` is in the same commit |
| 5 | Low | A write root holding the runbook set stops the start; the worker's runbook checks do not see the places | Fixed. A configured root is passed over with a note, `--add-dir` stops; the runbook checks get the places (7c2674d) |
| 6 | Low | The lanes cannot create the directories on the way to a set not yet made, so git operations in the repository holding it can fail halfway | Documented: such git operations go in the `operator` lane (manual §6.4) |
| 7 | Low (docs) | README's "from any session" overstates (memory writes can be answered by the model tier); the manual names neither `NAGENT_STATE_DIR` nor `--config`'s set; a `roots.go` comment | The README memory point was rejected: under auto-approval a memory write is the operator's (`memoryWrite` in `autoapprove.go`). The others were fixed |
| 8 | Low (tests) | No tests for places behind links, the files beside `--config`, or a write entering a place through a link; the e2e test reads the operator's real configuration | Filled; the tests have a HOME of their own |

The startup cost (`rootBaseContext` runs twice per start) was left as it is: under a millisecond, by estimate.

## The automated security review on each commit

| Commit | Finding | Handling |
|---|---|---|
| 51bd0ee | The re-allow order (the same as the first pass's #4); a relative runbook set | Fixed (8d12b17) |
| 7c2674d | Links inside links; a relative `--config` | Fixed (b7da7ee) |
| b7da7ee | `..` folded lexically | Fixed (fa51718), with a test against the kernel's resolution |
| a6a59a2 | (a) A landing name that is a link is judged by where it leads | Fixed (a60d4f4). Measured, `AGENTS.md`, `.claude/settings.json` and a runbook kept as links to an ordinary file were Safe even at the decision before the call (an older gap). The name a write replaces is judged too, and the stricter verdict stands. Issue drafts for gem-agent and lagent were written (not filed) |
| a6a59a2 | (b) A landing judged Review is let through | Rejected: a write inside the roots is judged Safe, the operator's or Block, so it does not arise |
| a6a59a2 | (c) The target comparison folds case | Kept: only on a case-sensitive volume (not the default), where a write the operator approved for a guarded file lands on a name differing only in case, which the guarded-name rules treat as the same file |
| a60d4f4 | The target is where a link leads, not the name replaced | Fixed (c301985); the same as the second pass's #5 |
| c301985 | A write whose path did not resolve at the decision gets no re-check | Fixed (bbfdc07): every write gets it |

## Second pass (51bd0ee to a60d4f4; none high)

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | Medium (measured) | A state directory or `--config` file that is itself a link does not have the link protected (the places were built from resolved names) | Fixed: built from the names nagent reads (71ac570) |
| 2 | Low (measured) | `MkdirAll` before the judgement makes directories where a swapped link leads; a refused write left a directory in `.git/hooks` | Fixed: the deepest existing directory is opened and judged, and the missing ones are made after the answer, one at a time inside the one held (33cac54) |
| 3 | Low (measured, `-race`) | A late re-check reads the tool table while an MCP reload changes it; a concurrent map read and write ends the process | Fixed: the table is behind `toolsMu` (64f7885). The test works under `-race` only (`make test` does not run `-race`) |
| 4 | Low | A call abandoned during the judgement still writes | Fixed: the cancellation is checked after the judgement (33cac54) |
| 5 | Low | The target is where a link leads, not the name replaced | Fixed (c301985) |
| 6 | Low (measured) | A link elsewhere directly inside a place (a dotfiles manager's per-file links) leaves its target unprotected | Fixed: one level is read, and each such link and its target are places (71ac570). Deeper links are the remaining gap, written in design §12.7; step 2b adds the default runbook set by name |
| 7 | Low (docs) | The claim behind #1, the manual heading stronger than its body, the design's `local.toml` | Fixed (71ac570) |

Verification stops at the second pass. The fixes after it (c301985 to 64f7885) did not go through an independent pass (a third needs the maintainer's consent). Each fix was checked with a test that fails when it is removed (20 removals around the re-check, all caught).

## Remaining gaps

- MCP servers run outside the sandbox and can write the protected places too (said in the README).
- The target of a link elsewhere two or more levels inside a place.
- (c) above, on a case-sensitive volume.
