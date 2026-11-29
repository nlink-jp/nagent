# nagent documentation

## Planning and design

- [RFP](nagent-rfp.md) — the canonical specification
- [Architecture](architecture.md) — components, their contracts, decisions
- [Detailed design](design.md) — configuration and backends, import, the settlement table, telemetry, tests
- [Development plan](development-plan.md) — the steps and their completion criteria

Working material in Japanese only (the coverage table, the settlement tables, verification records, issue drafts) is in [`../work/`](../work/appendix/coverage-table.ja.md) and is not part of this mirror.

## User manual

- [`manual.md`](manual.md) — one book an operator reads from the start:
  installing, the first session, the screen and keys, attachments, approval,
  balancing approval against safety, sessions, directories outside the
  project, one-shot runs, instruction files and trust, MCP, skills and
  hooks, the configuration reference, audit logging, the safety model and
  its limits, and appendices (commands, tools, files, environment
  variables, troubleshooting, glossary). Updated in the same commit as any
  change an operator can see.

## Reference

Current behaviour. Evergreen — updated in place as the code changes.

Feature references (the README links here; one domain per file):

- [`reference/interface.md`](reference/interface.md) — TUI, plain REPL,
  one-shot, keys, slash commands, completion, `/settings`, theme and
  UI language
- [`reference/tools.md`](reference/tools.md) — every built-in tool and
  the design decision behind it
- [`reference/attachments.md`](reference/attachments.md) —
  @-references: files, images, documents, audio/video, the GCS route
- [`reference/approval.md`](reference/approval.md) — MITL gates,
  auto-approve, the per-tool policy, sandbox, startup safety,
  untrusted-content isolation
- [`reference/sessions.md`](reference/sessions.md) — transcripts,
  resume, state layout, compaction, `/usage`, agent memory
- [`reference/integration.md`](reference/integration.md) — project
  instruction files, MCP servers, skills
- [`reference/configuration.md`](reference/configuration.md) — install,
  the config file, precedence, flags, telemetry, content filters,
  endpoints

Project references:

- [`reference/architecture.md`](reference/architecture.md) — package
  layout, the turn loop, the two confinement boundaries, persistence,
  and failure behaviour in one table

## Architecture decision records

- [`ADR-0001`](adr/0001-gem-agent-and-lagent-are-the-starting-points.md) — gem-agent and lagent are the starting points, pinned by commit (**Accepted**)
