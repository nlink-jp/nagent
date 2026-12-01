# Issue drafts for the older runtimes

> Translated from the Japanese original ([README.ja.md](../../../ja/work/issues/README.ja.md)). The drafts it lists are the English text as filed.

> Status: filed on 2026-11-30 (after the operator had checked the wording; detailed design §8, the operator's decision "issues only")
> How they were found: in the side-by-side reading that built nagent's Phase 1 settlement tables (appendix). I checked them in the code on 2026-11-30

| File | Filed at | Title |
|---|---|---|
| [lagent-argserror.md](lagent-argserror.md) | [nlink-jp/lagent#2](https://github.com/nlink-jp/lagent/issues/2) | ArgsError is set by the OpenAI client but never read, so a tool runs with nil arguments |
| [gem-agent-footer-cap.md](gem-agent-footer-cap.md) | [nlink-jp/gem-agent#5](https://github.com/nlink-jp/gem-agent/issues/5) | search_files / list_tree lose the credential-skip footer when the output cap is hit |
| [gem-agent-autocompact-restart.md](gem-agent-autocompact-restart.md) | [nlink-jp/gem-agent#6](https://github.com/nlink-jp/gem-agent/issues/6) | Auto-compaction switched off after repeated failures stays off after /clear and in new sessions |

## Found in step 5

> Status: filed on 2026-11-30 (after the operator had checked the wording)
> How it was found: on 2026-11-30, by a background security review of the commits that moved lagent's features over in nagent's step 5. Confirmed that the same shape remains at lagent's HEAD (30686f6)

| File | Filed at | Title |
|---|---|---|
| [lagent-mcp-instructions-newline.md](lagent-mcp-instructions-newline.md) | [nlink-jp/lagent#3](https://github.com/nlink-jp/lagent/issues/3) | A server's instructions can add lines of their own to the runtime-facts message |

The other finding from the same review (putting the reason for a reference that could not be attached outside the data tags) does not apply to lagent. lagent's reason texts are all fixed sentences decided by the runtime (the errors in `internal/mention/mention.go`), and they do not quote file contents. In nagent, the errors of document extraction (docext) can quote contents, so it was fixed (d5e42ad).

## Found in step 7

> Status: filed on 2026-11-30 (after the operator had checked the wording)
> How it was found: on 2026-11-30, when lagent's tests were reconciled in nagent's step 7 (`../test-reconciliation.md`). Confirmed that the same shape remains at gem-agent's HEAD (0b5de93)

| File | Filed at | Title |
|---|---|---|
| [gem-agent-settings-autocompact-source.md](gem-agent-settings-autocompact-source.md) | [nlink-jp/gem-agent#7](https://github.com/nlink-jp/gem-agent/issues/7) (fixed in gem-agent da1c77a) | /settings credits the configuration for auto_compact after the runtime switched it off |

## Found in step 11

> Status: filed on 2026-11-30 (after the operator had checked the wording)
> How they were found: on 2026-11-30, by nagent's independent pre-release verification (`../verification-implementation-2026-11-30.md`). Confirmed that the same shape remains at lagent's HEAD (10237de) and gem-agent's HEAD (29b88f9)

| File | Filed at | Title |
|---|---|---|
| [lagent-null-arguments.md](lagent-null-arguments.md) | [nlink-jp/lagent#4](https://github.com/nlink-jp/lagent/issues/4) | A tool call whose arguments are `null` runs on the tool's defaults |
| [lagent-response-unbounded.md](lagent-response-unbounded.md) | [nlink-jp/lagent#5](https://github.com/nlink-jp/lagent/issues/5) | A streamed response from the server can grow without bound |
| [lagent-empty-nudge-sticks.md](lagent-empty-nudge-sticks.md) | [nlink-jp/lagent#6](https://github.com/nlink-jp/lagent/issues/6) | The nudge after an empty response rides every later round of the turn |
| [lagent-recent-calls-newlines.md](lagent-recent-calls-newlines.md) | [nlink-jp/lagent#7](https://github.com/nlink-jp/lagent/issues/7) | A command with newlines can add lines to the round question's recent calls |
| [gem-agent-librarian-param-names.md](gem-agent-librarian-param-names.md) | [nlink-jp/gem-agent#8](https://github.com/nlink-jp/gem-agent/issues/8) | An MCP tool's parameter names can add lines to the librarian catalogue |

## Found in Phase 3 step 2

> Status: filed on 2026-11-30 (after the operator had checked the wording)
> How they were found: on 2026-11-30, in nagent's Phase 3 step 2, a background security review found the worker commands writing outside text to the terminal; looking for the same path led to `sessions`. Confirmed that the same shape remains at gem-agent's HEAD (15071ef) and lagent's HEAD (e2f4e39)

| File | Filed at | Title |
|---|---|---|
| [gem-agent-sessions-preview-inert.md](gem-agent-sessions-preview-inert.md) | [nlink-jp/gem-agent#9](https://github.com/nlink-jp/gem-agent/issues/9) | `gem-agent sessions` writes each session's first message to the terminal as it came |
| [lagent-sessions-preview-inert.md](lagent-sessions-preview-inert.md) | [nlink-jp/lagent#8](https://github.com/nlink-jp/lagent/issues/8) | `lagent sessions` writes each session's first message to the terminal as it came |

## Found in Phase 3 step 2b

> Status: filed on 2026-12-01, after the operator checked the wording
> How they were found: on 2026-11-30, the independent pass on nagent's design §12 found that the runbook set could be written by a session whose project contained it (G1). Listing the entries of the same kind led to the configuration and state directories, whose protection came from gem-agent and lagent. Confirmed in the code at gem-agent's HEAD (1cbbb21) and lagent's HEAD (414e0fe). The write-after-swap and link-name issues came from nagent v0.3.2's pre-release pass and the automated review of its fixes, measured in nagent and confirmed in the same code

| File | Filed at | Title |
|---|---|---|
| [gem-agent-own-places-writable.md](gem-agent-own-places-writable.md) | [nlink-jp/gem-agent#11](https://github.com/nlink-jp/gem-agent/issues/11) | Under auto-approval, a session whose project contains ~/.config/gem-agent can rewrite gem-agent's own configuration and state |
| [lagent-own-places-writable.md](lagent-own-places-writable.md) | [nlink-jp/lagent#10](https://github.com/nlink-jp/lagent/issues/10) | Under auto-approval, a session whose project contains ~/.config/lagent can rewrite lagent's own configuration and state |
| [gem-agent-write-after-swap.md](gem-agent-write-after-swap.md) | [nlink-jp/gem-agent#10](https://github.com/nlink-jp/gem-agent/issues/10) | A file write judged as an ordinary project file can land in .git/hooks or .claude when a directory on the way is swapped for a link before it runs |
| [lagent-write-after-swap.md](lagent-write-after-swap.md) | [nlink-jp/lagent#9](https://github.com/nlink-jp/lagent/issues/9) | A file write judged as an ordinary project file can land in .git/hooks or .claude when a directory on the way is swapped for a link before it runs |
| [gem-agent-link-name-judged-by-target.md](gem-agent-link-name-judged-by-target.md) | [nlink-jp/gem-agent#12](https://github.com/nlink-jp/gem-agent/issues/12) | Under auto-approval, an AGENTS.md (or .claude file) kept as a link to an ordinary project file can be rewritten without asking |
| [lagent-link-name-judged-by-target.md](lagent-link-name-judged-by-target.md) | [nlink-jp/lagent#11](https://github.com/nlink-jp/lagent/issues/11) | Under auto-approval, an AGENTS.md (or .claude file) kept as a link to an ordinary project file can be rewritten without asking |

The text is in English, because the repositories are public and third-party users read them too. The drafts here are the filed originals; their Japanese translations are listed at [../../../ja/work/issues/README.ja.md](../../../ja/work/issues/README.ja.md).
