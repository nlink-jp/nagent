# Architecture: nagent

> Date: 2026-11-30
> Status: Approved (2026-11-30)
> Parent: [nagent-rfp.md](nagent-rfp.md) (approved 2026-11-30)
> Children: [design.md](design.md), [development-plan.md](development-plan.md)
> Appendices (working material): [coverage table](work/appendix/coverage-table.md), [settlement table: agent, session, llm](work/appendix/settlement-agent-session-llm.md), [settlement table: tools, config, screen, cmd](work/appendix/settlement-tools-config-ui.md), [agentkit verification findings](work/appendix/verification-agentkit-2026-11-29.md), [design verification findings and their handling](work/appendix/verification-design-2026-11-30.md)
> Measured at: gem-agent 97eb24f (v0.110.1), lagent 8c9ad65

## 1. Where it lives and its overall shape

```
nagent (one Go module, one binary, macOS arm64)
│
├─ cmd/                    startup, flags, subcommands, import, worker control
│
├─ Interactive surface (Phase 2)
│   ├─ internal/tui, repl, uitext, banner, diagram, termimg   the screen
│   └─ internal/mention                                          @ attachments
│
├─ Agent core (Phase 2)
│   ├─ internal/agent      loop, approval ladder (rule tier + model tier), compaction, round limit
│   ├─ internal/tools      built-in tools (each declares per call whether it mutates)
│   ├─ internal/session    transcript (JSONL)
│   └─ internal/memory, skills, instructions, hooks, trustpin, riskbook
│
├─ Backends (Phase 2)
│   ├─ internal/backend    resolving profiles and assigning them to uses (main, risk, summary, librarian)
│   ├─ internal/llm        neutral types and the Backend interface
│   ├─ internal/llm/vertex  genai (gem-agent's Vertex, moved over)
│   └─ internal/llm/openai  OpenAI-compatible (lagent's OpenAI client, moved over)
│
├─ Safety layers (Phase 2)
│   └─ internal/sandbox, risk, policy, approve, bounded, pathid, inert, ignore, statedir, workdir
│
├─ Connections outward (Phase 2)
│   ├─ internal/mcp, mcpfilter     MCP client (nlink-jp/mcp)
│   ├─ internal/mediastore, docext  GCS relay (Vertex profiles only), Office extraction
│   └─ internal/telemetry           three destinations (OTLP, Cloud Logging, local log)
│
├─ internal/importer        nagent import (Phase 2)
│
└─ Digital worker (Phase 3)
    ├─ internal/worker/supervisor  the resident supervisor (scheduler, triggers, ledger, intake evaluation)
    ├─ internal/worker/runbook     loading the runbook set and checking its declarations
    ├─ internal/worker/ledger      the ledger
    ├─ internal/worker/intake      per-viewpoint evaluators and how they combine
    └─ internal/worker/launch      starting discovery and task sessions as child processes
```

- **Starting code**: gem-agent 97eb24f is the base (differences settle on gem-agent). From lagent come the features only it has and the backend implementation (internal/llm/openai).
- **No library for the shared part**: everything lives under `internal/`. A safety fix reaches every use in one commit and one release (RFP §3).
- **Dependencies**: gem-agent's go.mod is carried over as it is. lagent added no dependency of its own (it writes its OpenAI-compatible transport with the standard library).

## 2. Components and the RFP items each carries

| Component | RFP item it carries |
|---|---|
| cmd (flags, subcommands, slash commands) | §2 Commands, "the union of both, under the same names" |
| internal/backend | §2 Configuration, "backend profiles", "unset follows gem-agent's assignment rule", "show which use runs on which backend" |
| internal/llm/vertex, openai | §2 External Dependencies; §3 "the contents are moved, not rewritten" |
| internal/agent, tools, session and the rest of the core | §2 Commands, "interactive and one-shot use"; §3 "differences settle on gem-agent" |
| Safety layers | §1 (one set of safety layers); §2 "evaluation during execution" |
| internal/importer | §2 "nagent import"; §3 "resuming old transcripts is out of scope" |
| The notice for old project configuration (a startup stage in cmd) | The operator's decision (design stage, 2026-11-30), supplementing RFP §2's import |
| internal/telemetry (three destinations) | §2 Telemetry |
| internal/worker/* | §2 "fully autonomous mode"; §4 Phase 3 |
| The coverage table (appendix) and the test that pins it | §4 Phase 1 "the coverage table"; Phase 2's completion criteria |
| The settlement table (design §5 and the appendices) | §3 "differences settle on gem-agent"; §4 Phase 1 "the settlement table" |

## 3. Each component's contract

### 3.1 internal/backend (profiles and uses)

- **Contract**: reads and checks the `[backend.<name>]` profiles, from the model settings file `config.toml` names (design §23.2). It assigns a profile, a model and a thinking level to each of four uses: the main model (main), risk evaluation (risk), summarisation (summary) and the tool librarian (librarian).
  - The assignment rule is gem-agent's current rule, carried over as it is (gem-agent ADR-0082, 0083).
  - A use with nothing written uses the same as main; only librarian uses the same as risk.
  - A use with any item written becomes a slot of its own, and a thinking level left unwritten becomes the model's default (design §2.2).
- **Contract**: shows each use's assignment in the same form at startup, in `/settings`, in the transcript header and in telemetry, together with where each value came from (the model settings file, a flag, the default; nothing is read from the environment — design §23.5).
- **Never returns**: a silent switch. When the named profile cannot be reached, it does not fall back to another one. As with gem-agent's `[model].risk`, evaluation fails closed (gem-agent ADR-0082).
- **Thinking level**: the configuration vocabulary is gem-agent's (minimal, low, medium, high, xhigh) plus `none` and `max` for kind=openai (design §21.3). `default`, as in gem-agent, is accepted only by the flag and the slash command. On a kind=openai profile the backend maps the level to reasoning_effort (design §2.3).

### 3.2 internal/llm (neutral types and the two backends)

- **Contract**: holds the union of both runtimes' `llm` types. The JSON tags are based on gem-agent's, and the field only lagent has (`args_error`) is added with `omitempty`.
- **Contract**: `Backend` keeps `ChatStream(ctx, system, messages, tools, onText)`, the shape both runtimes have today. What only one backend has (Vertex's thought signatures, the safety filter's block reason and web grounding; the OpenAI-compatible request and response trace) is held as a property of that backend.
- **Contract**: a call whose arguments are not a JSON object (`ArgsError`) does not run its tool, and the reason goes back to the model. lagent's type comment promised this but the code did not do it; it is fixed as a defect (settlement row B-llm-02).

### 3.3 The core (agent, tools, session)

- **Contract**: the loop, the approval ladder, compaction, the round limit, the declared purpose and saved results behave as in gem-agent, on a local backend too (the operator's decision: lagent's local-LLM-driven differences also settle on gem-agent).
- **Contract**: the improvements lagent made, by measurement, to the text the model sees go into every backend (the operator's decision). There are three: pointing to request_directory when a path outside the roots is refused; telling the model about a reference that could not be attached; and attaching an image path written without `@`.
- **Contract**: defects found are built on the correct side.
  - Read `ArgsError` (a lagent defect).
  - Keep the note that credential files were not read when output is capped (a gem-agent defect; lagent fixed it on 2026-09-13 in e6e8f47, and the fix was not ported back).
  - Restore auto-compaction switched off by failures to its configured value on `/clear` and in a new session (a gem-agent defect; it contradicts gem-agent's own comment on Restart).
- **Contract**: the transcript format is based on gem-agent's, and the header and usage records gain each use's profile name and kind.

### 3.4 Safety layers

- **Contract**: gem-agent's three Seatbelt lanes, credential judgment, approval policy, hooks and trust pins are used as they are. Product-specific values (state directory, environment-variable prefix, protected configuration file names, probe file names) become `nagent`.
- **Contract**: the list of protected project configuration files keeps `.gem-agent.toml` and `.lagent.toml` beside `.nagent.toml`. The older runtimes may open the same project, and today's rule (lane.go) that every runtime protects the others' configuration files is carried over.
- **Never returns**: a substitute mechanism for Linux (gem-agent ADR-0115).

### 3.5 internal/importer (nagent import)

- **Contract**: copies the following from gem-agent or lagent to nagent's locations, once: configuration, memory, trust pins, approval policy, risk rules, machine-wide instruction files (`~/.config/<old>/AGENTS.md` and the rest), machine-wide skills, and the persistent-file snapshots (`persistent.json`, `added-persistent.json`).
- **Contract**: lists what it copied and what it did not (with reasons). `--dry-run` lists without writing.
- **Never returns**:
  - A write to the old directories. It only reads them.
  - Importing old transcripts. They stay where they are and are not resumed by nagent.
  - Overwriting an existing nagent file. An item that would overwrite is not copied and is listed.
  - A write to project files. A project's `.nagent.toml` is created only when the operator asks in that project (`nagent import --project`).

### 3.6 The notice for old project configuration

- **Contract**: at startup, if the project has `.gem-agent.toml` or `.lagent.toml` and no `.nagent.toml`, one line says so. It carries the fact ("this project has an old configuration, and nagent does not read it") and the command to run next (`nagent import --project`).
- **Never returns**: the old file's contents taking effect. It is not read (the operator's decision).

### 3.7 internal/telemetry (three destinations)

- **Contract**: writes events of one shape to three destinations: OTLP, Cloud Logging and the local log. Each destination is enabled on its own (RFP §2). gem-agent's `[telemetry]` is carried across by import.
- **Contract**: metadata only. Prompts, model responses, file contents and thoughts are never written to any destination (gem-agent ADR-0035). For the audit trail, however, the argument summary (for a shell call, the command line) and the declared purpose are written, clipped. This too is gem-agent's current specification (ADR-0035 §3; design §6.2).
- **Contract**: telemetry never hurts the runtime. Writes to the local log are bounded, and a failed write is counted, not fatal. Startup is not delayed.
- **The local log**: daily JSONL under `~/.local/state/nagent/telemetry/`, mode 0600, with a size cap and a retention period, on by default.

### 3.8 The digital worker (Phase 3; only boundaries and types are decided here)

```
launchd (a LaunchAgent; restarts it if it dies)
  └─ nagent worker (the resident supervisor)
       ├─ scheduler and triggers (time, state, discovery)
       ├─ ledger (in the state directory)
       ├─ intake evaluation (per-viewpoint evaluators → one rejection rejects)
       │
       ├─ child process: discovery session (read-only, only the tools the runbook allows)
       └─ child process: task session (new for each task, only the tools the runbook allows, no human = deny)
```

- **The supervisor runs no tools**: only the discovery and task child processes run tools. A child takes the same path as today's `-p` run: the sandbox, the approval ladder and the deny gate (deny when no human is present; gem-agent ADR-0053) are used as they are. The tools a runbook allows enter the same policy layer as today's `--allow`.
- **Ingested text is data**: the supervisor puts discovery results through the evaluators before they enter the ledger. A task child receives them as nonce-wrapped data, in the shape of gem-agent ADR-0055, which treats piped input as data. Only runbooks are passed as instructions.
- **The control surface**: `nagent worker status|pause|resume|stop`, able to stop it from any state.
- Each step's detailed design is added at the start of that Phase 3 step (RFP §4).

## 4. Decisions

1. **gem-agent is the base, and lagent's local-LLM-driven differences also settle on gem-agent** (the operator's decision, 2026-11-30). Every change a lagent operator will see is listed in design §5.2 and goes into the migration guide.
   - In at least three places the judgment loosens. First, with `--auto` the model judges every Review call, where lagent judged only shell writes. Second, a read-only session leaves MCP calls to the model's judgment. Third, at the round limit, a progress judgment can keep an unattended run going.
   - For that reason, when the risk-evaluation use is assigned to a kind=openai profile, the startup display says so, because the local models measured as the judge approved MCP writes they should not have (lagent ADR-0032; gem-agent measured the same with a light no-thinking model). A profile of this kind points at a server on this machine or at a hosted endpoint alike, and no other model on it has been measured, so the note says that too (design §21.2). It does not stop anything: the line is part of the per-use assignment display (§3.1), not a new control.
2. **lagent's text improvements go into every backend** (the operator's decision). For a gem-agent operator, the text the model reads changes in those situations only.
3. **Defects in the older runtimes are built on the correct side in nagent, and the older runtimes get issues only** (the operator's decision). The issue drafts are in design §8, and none is filed until the operator has checked its wording.
4. **Old project configuration is noticed, not read** (the operator's decision).
5. **No library**: for the reason agentkit was withdrawn (a missed version bump remains a path).
6. **Phase 3 separates the supervisor and execution by process**: if the supervisor dies, the state of a task in progress is still in the ledger; if a task child dies, the supervisor survives. Each task starts with a fresh context, and each child gets its own sandbox profile.

## 5. Out of scope

- Linux and WSL (gem-agent ADR-0115), GUI, RAG and vector memory, data analysis (RFP §3)
- Resuming old transcripts; reading old project configuration
- New features in Phase 2. The exceptions are only these:
  - The telemetry local log and the added events (RFP §4)
  - The defect fixes in §3.3
  - What changes shape for the merge: backend profiles, `nagent import` (including `--project` and the notice of old environment variables), the notice for old project configuration, the per-use assignment display, and `[backend.*].trace` (lagent's `LAGENT_LLM_TRACE` made a profile item). Each comes from RFP §2's import and backend profiles, or from the operator's decisions (2026-11-30).
- Archiving the older runtimes, amending their records and fixing their defects; gem-usage-lens and agent-report following along (RFP §4 "Dependencies")
- A `version` subcommand. With gem-agent as canonical, `nagent version` becomes the first message. The version is shown by `--version`, which both runtimes have.
