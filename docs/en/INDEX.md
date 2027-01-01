# nagent documentation

## Planning and design

- [RFP](nagent-rfp.md) — the canonical specification
- [Architecture](architecture.md) — components, their contracts, decisions
- [Detailed design](design.md) — configuration and backends, import, the settlement table, telemetry, tests
- [Development plan](development-plan.md) — the steps and their completion criteria

Working material (translated from the Japanese record; the issue drafts are the English as filed):

- [Coverage table](work/appendix/coverage-table.md), [settlement table: agent, session, llm](work/appendix/settlement-agent-session-llm.md), [settlement table: tools, config, screen, cmd](work/appendix/settlement-tools-config-ui.md)
- [Test reconciliation](work/test-reconciliation.md), [upstream fixes taken in](work/upstream-fixes.md)
- Verification records:
  - [agentkit](work/appendix/verification-agentkit-2026-11-29.md)
  - [design](work/appendix/verification-design-2026-11-30.md), [implementation](work/verification-implementation-2026-11-30.md)
  - [Phase 3 step 1 design](work/verification-phase3-step1-design-2026-11-30.md), [Phase 3 step 1 implementation](work/verification-phase3-step1-implementation-2026-11-30.md)
  - [Phase 3 step 2 design](work/verification-phase3-step2-design-2026-11-30.md), [Phase 3 step 2 implementation](work/verification-phase3-step2-implementation-2026-11-30.md)
  - [Phase 3 step 2b design](work/verification-phase3-step2b-design-2026-11-30.md)
  - [v0.3.2](work/verification-v0.3.2-2026-12-01.md), [v0.3.3](work/verification-v0.3.3-2026-12-01.md)
- [Phase 3 step 1 measurements on the machine](work/measurements-phase3-step1.md)
- [Phase 3 step 2 measurements on the machine](work/measurements-phase3-step2.md)
- [Issue drafts](work/issues/README.md)

## User manual

- [`manual.md`](manual.md) — one book an operator reads from the start:
  installing, the first session, the screen and keys, attachments, approval,
  balancing approval against safety, sessions, directories outside the
  project, one-shot runs, instruction files and trust, MCP, skills and
  hooks, the configuration reference, audit logging, the safety model and
  its limits, running the worker autonomously, and appendices (commands, tools, files, environment
  variables, troubleshooting, glossary). Updated in the same commit as any
  change an operator can see.
- [`migrating-to-v0.12.md`](migrating-to-v0.12.md) — one page an operator moving
  from v0.11 to v0.12 follows from the top: what changed, what to check before
  starting, the steps, what replaces what was done before, what is said and
  what to do, and going back.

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
- [`reference/worker.md`](reference/worker.md) — autonomous runs: the
  worker and launchd, the runbook set, children, the ledger, the
  evaluation at intake, confirmation, budget, breaker, notifications,
  telemetry, files, and the protections and their limits
- [`reference/worker-json.md`](reference/worker-json.md) — reading the
  worker's state from a program: the versioned JSON answers, the
  conditions' codes, approving what was shown

Project references:

- [`reference/architecture.md`](reference/architecture.md) — package
  layout, the turn loop, the two confinement boundaries, persistence,
  and failure behaviour in one table

## Architecture decision records

- [`ADR-0001`](adr/0001-gem-agent-and-lagent-are-the-starting-points.md) — gem-agent and lagent are the starting points, pinned by commit (**Accepted**)
- [`ADR-0002`](adr/0002-the-worker-keeps-its-own-clock.md) — the worker decides times itself, and leaves launchd only to keep it running (**Accepted**)
- [`ADR-0003`](adr/0003-declared-tools-are-the-childs-tool-set.md) — a runbook's declared tools are the child's tool set itself, and the approval ladder is not skipped (**Accepted**)
- [`ADR-0004`](adr/0004-a-notice-turn-carries-no-operator-instruction.md) — in a turn started by a notice, the notice's content is not treated as the operator's instruction (**Accepted**)
- [`ADR-0005`](adr/0005-the-two-risk-judgments-start-together.md) — the risk evaluation's two judgments start together and are composed by their join (**Accepted**)
- [`ADR-0006`](adr/0006-a-session-title-is-outside-text.md) — a session's title is treated as text from outside, and the window title is restored by an empty title followed by the restore (**Accepted**)
- [`ADR-0007`](adr/0007-a-call-from-outside-is-a-signal-the-worker-judges.md) — a call from outside is a signal with no content, and the worker decides whether to take it; amends ADR-0002 in part (**Accepted**)
- [`ADR-0008`](adr/0008-a-call-from-outside-can-carry-declared-inputs-as-data.md) — a call from outside can carry declared inputs, as data; amends ADR-0007 for calls with inputs (**Accepted**)
- [`ADR-0009`](adr/0009-a-conversation-moves-to-another-model-once-its-new-destinations-are-confirmed.md) — a conversation moves to another model once its new destinations are confirmed; revises the model binding of gem-agent ADR-0005 for nagent (**Accepted**)
- [`ADR-0010`](adr/0010-the-worker-answers-programs-in-a-versioned-json-form.md) — the worker answers other programs in a versioned JSON form; the `--json` form is promised, the state directory and the prose are not (**Accepted**)
