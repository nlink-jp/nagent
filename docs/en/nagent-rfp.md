# RFP: nagent — gem-agent and lagent as one, and on to an autonomous digital worker

> Generated: 2026-11-30
> Status: Approved (2026-11-30). Addendum A (creating and managing runbooks from the TUI) approved too (2026-11-30). Addendum B (the model a worker's child uses) approved too (2026-12-01). Addendum C (showing MCP servers of the same shape as one set of declarations) has its open decisions decided (2026-12-04)
> Name: nagent (the operator's decision, 2026-11-29)
> Predecessor: agentkit (extracting a shared library; withdrawn 2026-11-29. This RFP carries its measurements forward)

## 1. Problem Statement

nlink-jp has two agent runtimes with the same design: gem-agent, which runs on Vertex AI Gemini, and lagent, which runs on local LLMs. Each repository holds its own copy of the safety layers, the tools and the loop. A fix in one has been ported to the other by hand, and a single missed port is a vulnerability as it stands. Adding autonomous execution, which finds tasks continuously and solves them, would need a third copy.

nagent merges the two into one agent runtime that is a superset of both. It handles cloud and local LLMs from one command. Once it matches both in function, the two older runtimes can be archived. On top of that comes a fully autonomous mode. The fully autonomous mode is not an agent used as a tool. It is a digital worker that stays resident, finds its own work and carries it through by runbooks.

Its users are the operators of gem-agent and lagent: the maintainer, and a third party who uses gem-agent heavily.

### Measurements (2026-11-29, gem-agent 97eb24f, lagent 8c9ad65)

**Code overlap**: the non-test code under `internal/` was compared with comments and blank lines removed and the product names normalised.

| Group | Packages | What was measured |
|---|---|---|
| Identical | approve, bounded, ignore, inert, instructions, mcpfilter, pathid, policy, repl, statedir, termimg, trustpin, workdir | 13 packages, about 2,500 lines, not one line different |
| Nearly identical | sandbox, mcp, skills, session, risk, hooks, memory, diagram, banner | sandbox differs in 67 of 1,164 lines, mcp in 15 of 460 |
| Diverged | agent, llm, tools, config, tui, uitext, mention | agent differs in 1,311 of 2,256 lines, and llm is a different backend |
| gem-agent only | telemetry, docext, mediastore, riskbook | — |

**The cost of porting by hand**: 48 of lagent's 56 ADRs refer to a gem-agent ADR. At least 9 were opened as ports of a gem-agent ADR (lagent ADR-0024, 0025, 0026, 0029, 0030, 0038, 0048, 0054, 0055).

**The operator-facing surface**: the two are almost the same shape, and most of the difference sits in the backend configuration.

| Surface | Contents |
|---|---|
| Flags | 19 shared (including `--version`). gem-agent only: `--auto-read-only`, `--thinking`. Corrected from the coverage table on 2026-11-30 (first written as "16 shared, lagent only `--version`"; cobra gives both runtimes `--version`) |
| Subcommands | Shared: clean, sessions, trust, workdirs. lagent only: version |
| Configuration sections | 9 shared. gem-agent only: `[gcp]`, `[telemetry]`. lagent only: `[llm]` |
| Built-in tools | Mostly shared. gem-agent only: `datetime`, `read_document`, `summarize_file` and others |

**Differences in behaviour**: agentkit's design listed every difference in scope A (the safety layers and the rest), and an independent pass checked it. Behaviour differs in judging credential reads, judging the credential status of a write path, handling JSON from a hook that is not a verdict, handling hooks that inject context, and more. lagent is the stricter side in some of these. There are also tests with the same name and different bodies: 23 in scope A alone (the design builds the full list by script). These are the material for the Phase 1 settlement table (§3).

## 2. Functional Specification

### Commands / API Surface

**Interactive and one-shot use** (Phase 2):

- The union of gem-agent's and lagent's operator-facing surfaces, under the same names:
  - Flags (`-p`, `--auto`, `--allow`, `--read-only`, `--continue`, `--resume` and the rest)
  - Subcommands (clean, sessions, trust, workdirs; version exists only in lagent, and in gem-agent `gem-agent version` is sent to the model as the first message; corrected from the coverage table on 2026-11-30)
  - Slash commands (22 in the union, counting `/quit` and `/exit` as one; the "20" first written was one side's count; corrected from the coverage table on 2026-11-30)
  - The TUI, `!` for running a shell command directly, `@` for attachments
- The only addition is `nagent import`. It copies gem-agent's or lagent's configuration, memory, trust pins, approval policies and risk rules to nagent's locations, once. It never writes to the old directories. Old transcripts stay where they are and are not resumed by nagent.

**Fully autonomous mode (the digital worker)** (Phase 3):

- **Resident**: nagent runs as a resident process. Restarting it after a crash is left to launchd (a LaunchAgent). The operator reads its state and stops it with `nagent worker status|pause|resume|stop`. Stopping works from any state.
- **Scheduler and triggers**:
  - Time triggers: wake at set times or intervals.
  - State triggers: for example, run the "idle runbook" when the LLM goes idle, or start a task session when the ledger reaches a given state.
  - Discovery triggers: run the discovery runbook periodically.
  - Which trigger starts what is declared inside the runbook set.
- **The runbook set** (addendum A adds creating and managing it from the TUI): dedicated Markdown files in one directory, holding the discovery runbook, the idle runbook and one runbook per kind of task. Each runbook declares, at its head, its trigger, the tools it allows, its budget, its completion criteria and its stop conditions. The runtime enforces those declarations. The discovery sources are whatever the discovery runbook defines.
- **Sessions**: each task runs in a new session of its own, with no context carried over from the previous task. Discovery runs read-only.
- **Multi-view risk evaluation at intake**:
  - What a discovered task says is screened by several evaluators with different viewpoints before it enters the ledger.
  - The five default viewpoints are: detecting injection; whether the task fits the runbooks' scope; whether it takes information out or sends it outside; whether it has irreversible results; and whether the source and the requester can be trusted.
  - They combine as "one rejection rejects".
  - The main axis is the same model given different prompts and personas. Each evaluator may name its own backend profile, but by default they all use the same model. A different model is added only when measurement on attack examples shows several viewpoints failing together on the same example.
  - The evaluation prompt puts its defensive frame first and passes the text under review nonce-wrapped.
  - The operator may add viewpoints in the runbook set. Whether a default viewpoint can be removed is decided in the design.
- **Evaluation during execution**: each call during execution is evaluated by the approval ladder carried over from the existing runtimes (the rule tier and the model tier). A high-risk call is refused, in the shape of gem-agent ADR-0053, where no human present means deny.
- **Data and instructions kept apart**: even a task that passed screening reaches its task session only as data. Only runbooks are treated as instructions.
- **Cost and stopping**:
  - A daily budget is required. The worker does not start with a runbook set that has none.
  - When refusals or failures keep coming, the worker stops itself (a circuit breaker).
  - Stops and refusals are notified. A notification only informs; it controls nothing.

### Input / Output

- Interactive input and output stay as both runtimes have them today: the TUI, `-p` to standard output, piped input treated as data, JSONL transcripts and usage records.
- The transcript and usage-record formats build on gem-agent's current ones, so that tools that read them, such as gem-usage-lens and agent-report, can read nagent's with a small adjustment.
- The fully autonomous mode keeps a ledger (tasks, their states, attempts and reasons) and an intake-evaluation record (each evaluator's verdict and reason).

### Telemetry

- **Three destinations**: OTLP and Cloud Logging, both carried over from gem-agent, and a **local log**, newly added at the operator's request (2026-11-30).
- **The local log is not the transcript**: a transcript is the full record of a conversation, one per session. The local log is a machine-wide, time-ordered record of events, used to follow what happened when across sessions.
- **Metadata only**: all three destinations get events of the same shape. Prompts, model responses, file contents and thoughts are never written (the rule of gem-agent ADR-0035, carried over). The local log follows the same rule.
- **Where and how the local log is kept**:
  - JSONL under `~/.local/state/nagent/telemetry/`, mode 0600.
  - One file per day, with a size cap and a retention period.
  - On by default.
  - A failed write never stops the runtime. Dropped records are counted and shown, carrying over the rule that telemetry must never hurt the runtime.
- **More events**:
  - Phase 2: the events both runtimes have today, plus which backend and which model each use went to, which tier of the approval ladder decided, and what `nagent import` copied.
  - Phase 3:
    - A trigger fired (its kind and its runbook)
    - The result of a discovery (a count)
    - Intake evaluation (each evaluator's verdict code and name; the reason text stays in the evaluation record)
    - A change of state in the ledger
    - A task session's start, its end and the reason it ended
    - Budget spent and remaining
    - Circuit breaks and stops
    - Notifications sent
- The full list of events and their fields is decided in the Phase 1 detailed design.

### Configuration

- The machine configuration is `~/.config/nagent/config.toml`, the project configuration is `.nagent.toml`, the environment-variable prefix is `NAGENT_`, and state lives in `~/.local/state/nagent`.
- **Backend profiles**: defined as `[backend.<name>]`, of kind `vertex` or `openai` (OpenAI-compatible). The main model, risk evaluation, summarisation and the tool librarian each name the profile they use. One left unset follows gem-agent's assignment rule (risk evaluation and summarisation use the same as the main model, the tool librarian the same as risk evaluation; corrected in the 2026-11-30 design to match gem-agent's actual rule). nagent never switches silently to another backend. Which use runs on which backend is shown at startup and in `/settings`.
- The built-in web tools (`web_search`, `web_fetch`) are available only on a Vertex profile. On an OpenAI-compatible profile they are supplied through MCP (brave-search, web-fetch), as with lagent today.
- A project's AGENTS.md, CLAUDE.md, `.mcp.json` and skills are read in Claude Code's formats as they are.
- The location of the runbook set is given in the fully autonomous mode's startup configuration (addendum A: it defaults to `~/.config/nagent/runbooks`, and the configuration names it only to change it).
- The model a worker's child uses is decided by the runbook naming a named model set (addendum B).
- `[telemetry]` decides which destinations are enabled, along with the local log's size cap and retention period.

### External Dependencies

- Vertex AI (the genai SDK)
- GCS (relaying attachments; optional)
- Cloud Logging or OTLP (audit; optional)
- OpenAI-compatible servers (LM Studio, Ollama, mlx-serve)
- MCP servers (those the operator registers)
- Go dependencies carried over: nlink-jp/mcp, toml, nlk and mermaid-render, charmbracelet (the TUI), and OpenTelemetry. charmbracelet is community-made, but both runtimes already use it, so it is not a new dependency. It is pinned by the hashes in go.sum.

## 3. Design Decisions

- **Go**: so that both runtimes' code can be moved over and used.
- **One module in a new repository**: `nlink-jp/nagent`. Shared code lives under `internal/` and is not published as a library. A safety fix then reaches every use in one commit and one release. With a library whose users raise its version, a missed version bump remains a path for a fix not to arrive.
- **The contents are moved, not rewritten**: in Phase 2, gem-agent's and lagent's code is moved over and used, and no new features go in. Only the structure is rebuilt: product-specific values are renamed to `nagent`, and the backend is chosen by profile.
- **Differences settle on gem-agent** (the operator's decision, 2026-11-29):
  - Phase 1 lists every difference in a settlement table.
  - Where lagent is the stricter side, the table states that it loosens.
  - A feature that only one side has, and that does not change the other's results, goes in (the product is a superset).
- **Past decisions that change** (nagent's ADRs give the reasons; amending the older runtimes' records is each repository's own work):
  - gem-agent's "one binary, one backend". lagent ADR-0001 rejected adding an OpenAI-compatible backend to gem-agent for this reason.
  - lagent ADR-0001's "no shared library". Its revisit condition (lagent promoted, and the duplication's cost measurable) has been met.
  - "No built-in scheduler", decided in the gem-agent autonomy proposals (2026-10-30). A scheduler and triggers are essential to a digital worker (the operator's decision).
- **No "local-only guarantee" requirement**: what makes lagent "local" is only its LLM backend; it does not restrict network access (the operator's correction). What remains is never switching a use's backend silently, and showing which one each use runs on.
- **Where control lives**: in the fully autonomous mode, the control that matters most is the permission of the credentials handed to MCP. No "has the permission but may not use it" mechanism is built on the tool side. The runtime decides whether a call may run and whether it needs approval.
- **What it complements and replaces**: it replaces gem-agent and lagent. It uses nlink-jp's MCP servers as they are.
- **Out of scope**:
  - Linux and WSL (gem-agent ADR-0115: creating a file that does not exist yet cannot be refused by name)
  - GUI
  - RAG and vector memory, data analysis (carried over from gem-agent's out-of-scope list)
  - New features in Phase 2 (the exception is the telemetry local log and the added events; §4)
  - Resuming old transcripts

## 4. Development Plan

### Phase 1: Design

- Write the architecture, the detailed design and the development plan (English and Japanese).
- **The coverage table**: list both runtimes' operator-facing surfaces mechanically from the code. That covers flags, subcommands, slash commands, configuration keys, environment variables, tools, the hook contracts, and the fields of transcripts and usage records. Each row gets nagent's counterpart, or "dropped on purpose" with a reason and the operator's approval.
- **The settlement table**: every difference in behaviour, including what agentkit's verification found:
  - Handling JSON from a hook that is not a verdict (for some inputs gem-agent blocks and lagent lets the call through; gem-agent's behaviour is specified in gem-agent ADR-0044)
  - Handling hooks that inject context
  - The tests with the same name and different bodies (23 in scope A alone; the full list is built by script)
  - That a tool's "does it mutate" judgment is made per call
- For Phase 3, this design goes only as far as the boundaries and the types. Each step's detailed design is added at the start of that step and approved.
- An independent pass checks the design against this RFP, and the design is approved before scaffolding or any code.

### Phase 2: Core (reaching functional parity)

- Move both runtimes' code over. Build backend profiles, `nagent import` and the display of each use's backend.
- Add the telemetry local log and Phase 2's events. This is an exception to "no new features in Phase 2" (the operator's request): confirming parity by real use needs a record that spans sessions.
- Completion criteria:
  - Every row of the coverage table is filled.
  - Both runtimes' existing tests pass in nagent. The characterization tests (gem-agent's `cmd/characterize_test.go` and lagent's counterpart) pass on both a Vertex and an OpenAI-compatible profile.
  - The operator has used it in earnest and judges that it can take the old runtimes' place.
- At the end of this phase come the decisions on promotion to cli-series and on archiving the two older runtimes. Carrying out the archiving is their own work ("Dependencies" below).

### Phase 3: Features (the digital worker)

Four steps (five, with addendum A's step 2b). Each step begins by adding its detailed design and getting it approved, and each step's release is preceded by an independent pass.

1. **Resident process, scheduler and triggers**: the step begins by measuring on real hardware how launchd, sleep, TCC and the keychain behave (§7).
2. **The runbook set and the ledger**: fix the format of a runbook's head declarations, and have the runtime enforce them. Build the ledger and the mechanism that starts a new session for each task.
2b. **Creating and managing runbooks from the TUI** (addendum A): a runbook is drafted in conversation and written only on the operator's approval; the ledger and the worker are operated from the TUI.
3. **Multi-view intake evaluation**: build the per-viewpoint evaluators and how they combine. Build a test corpus of attack examples, and choose the evaluators' model by measurement. Small no-thinking models are not candidates (measured in gem-agent: one approved a write outside the project made through MCP).
4. **Budget, circuit breaker and notifications**

Each step adds its own telemetry events (§2 Telemetry) in the same step.

### Phase 4: Release

- Write the README (English and Japanese), AGENTS.md and CHANGELOG.
- Write the migration guide (`nagent import`, the configuration mapping, what happens to old transcripts).
- Plan the notice to the third-party user (the organization's breaking-change process: operator confirmation → compatibility plan → implementation).
- Sign and notarize; publish to the Homebrew tap, the umbrella, the org profile and the site catalogue; feed back to knowledge (part of the release checklist).

### Points of independent verification

- When the Phase 1 design is settled
- Before each release (once over the whole diff, once more over the diff of the fixes; ADR-029)
- When each Phase 3 step's added detailed design is settled

### Dependencies (other repositories' decisions, not phases of this plan)

Under ADR-025, nagent's work changes no other repository. The following go ahead as their owners' work, through an issue or the operator's decision.

- **gem-agent and lagent**: archiving, the migration notice, and amending their records (gem-agent's charter, lagent ADR-0001). Safety fixes during development continue as their own work; nagent keeps a list of which of their fixes it has taken in.
- **gem-usage-lens and agent-report**: reading nagent's transcripts and usage records.
- **`.github`**: whether the organization keeps its own record (an ADR).

## 5. Required API Scopes / Permissions

| Use | Permission | Required when |
|---|---|---|
| Gemini on Vertex AI | `roles/aiplatform.user` | a Vertex profile is used |
| Audit logs to Cloud Logging | `roles/logging.logWriter` | only when enabled |
| Relaying attachments through GCS | on the bucket: `roles/storage.objectCreator` and `roles/storage.objectViewer` (nagent uses `storage.objects.create` and `storage.objects.get`); on the project: `roles/serviceusage.serviceUsageConsumer`, since the storage calls name the configured project for quota. Vertex reads the object with its own service agent, which needs nothing more for a bucket in the same project (measured 2026-11-30; a bucket in another project was not measured) | only when `[backend.<name>].bucket` is set |
| OpenAI-compatible servers | none (the server's API key if it needs one) | a local profile is used |
| MCP servers | each server's own credentials, which nagent does not hold | — |

In the fully autonomous mode, the credentials handed to MCP carry no permission the runbooks do not need. The README shows how to set out the permissions each runbook needs.

## 6. Series Placement

Series: lab-series (promoted to cli-series after Phase 2 is complete and the runtime has been used in earnest)
Reason: until it reaches parity, it grows without the stability contract the runtimes it replaces carry. gem-agent and lagent both began in lab-series and were promoted to cli-series. Promotion brings the stability contract on the operator-facing surface.

## 7. External Platform Constraints

- **macOS (arm64) only**: the sandbox depends on `sandbox-exec` (Seatbelt). Apple marks it deprecated, and both runtimes have measured that it works on the current OS.
- **Vertex AI**:
  - The Gemini 3 and 4 families are served only from `global` and the `us` and `eu` multi-regions; a single region returns 404.
  - 429 (rate limiting) can be returned.
  - The safety filter can block legitimate security material.
  - Gemini 4 bills output over 32K even when it times out.
  - Some models rise in price from 2026-12. The fully autonomous mode keeps calling the LLM, which is why a budget is required.
  - Claude on Vertex had a quota of 0 as of 2026-10-03 and could not be used (the reason clagent was stopped). This is also why evaluators of different model families are not the main axis.
- **Local LLMs**: prompt processing is slow, and the effective context is shorter than advertised. A cache miss makes for a long silence.
- **Resident process (launchd)**:
  - A LaunchAgent runs only while the user is logged in, and stops when the Mac sleeps.
  - If a permission prompt for a protected folder (TCC) appears while nobody is there, no one can answer it and the worker stalls.
  - The keychain is usable only while the user is logged in.
  - These are measured on real hardware at the start of Phase 3 step 1, before the design (ADR-023).

---

## Addendum A: creating and managing runbooks from the TUI (2026-11-30, approved)

> Status: approved (2026-11-30). Decisions A-Q1 to A-Q5 were made by the user (each the recommended option)
> Trigger: the user's points after Phase 3 step 2 (v0.3.1), 2026-11-30

### A.1 Problem Statement

In step 2 the operator writes runbooks as Markdown files by hand, and the head declaration lists the tools allowed by name, such as `read_file` or `mcp__<server>__<function>`. This has two problems.

- **It is hard**: it cannot be written without the exact names of the tools and of the MCP functions, and one mistake makes the whole runbook set unusable.
- **The words do not fit the instruction**: it makes the operator write instructions to a digital worker like a program — "allow this tool" rather than "do this work".

The declaration is, at the same time, the only place that bounds what a child can do in an unattended run (nagent ADR-0003), and the runbook is the child's only instruction. So the answer is neither dropping the declaration nor letting a model write runbooks: **the operator asks for the work in conversation, the runtime checks the draft and shows it plainly, and only what the operator approves becomes a runbook**.

### A.2 Functional Specification

- **Create and change runbooks in conversation** (in an interactive TUI session):
  - The operator asks for the work in words (for example: "every morning, look at new GitHub issues and suggest labels").
  - The model puts forward a **draft** of the runbook, structured, through a dedicated tool. No tool that writes the runbook set is given to the model.
  - The runtime runs the draft through the same checks as step 2's loading of runbooks, and shows it plainly: when it runs, in which project, **what it can and cannot do** (in words for what it can do, not tool names), the per-run and daily limits, and the completion criteria. A fault is said, and the model is asked to fix it.
  - Changing an existing runbook shows the difference from the previous version.
  - **Only the operator's approval writes**: the approval is a question only the operator can answer — no auto-approval, standing allowlist or approval ladder (the rule tier or the model tier) passes it. On approval the runtime itself writes the runbook set and has the running worker read it again.
  - What the model read in the conversation (a web page, an issue, a file) can be material for a draft, but never stands in for the approval.
- **Words for what a runbook can do**: besides tool names, a runbook can declare from a list nagent defines of "what it can do", which the runtime turns into tool names. For example: "read inside the project", "change files inside the project", "run read-only commands in the project", "search the web". An MCP function's meaning is something the runtime cannot know (a server's description is not to be trusted), so MCP functions are chosen from the list of the connected servers' functions (the model suggests, and the operator confirms in the approval).
- **Management in the TUI**: listing runbooks, showing one, setting one aside (not used), resuming it and removing it; reviewing the ledger (approve, reject with a reason), cancelling and retrying; the worker's status, pause and resume — from a TUI screen (a list like `/settings`) and slash commands.
- **The default location**: the runbook set's location defaults to `~/.config/nagent/runbooks`; `[worker].runbooks` in the configuration is written only to change it. Step 2's checks on the location (not where a child can write; owner and mode) stay as they are.
- **Hand-written runbooks stay**: what the TUI writes is a file in step 2's format, treated the same as one written by hand (A-Q2). Since addendum B (B-Q4), a runbook written or edited by hand runs only once the operator has confirmed it as it is.
- **Records**: creating, changing, removing and approving a runbook go to telemetry (the runbook's name, its version's hash, the kind of operation — not its body). A set number of earlier versions are kept on the machine (A-Q5).

### A.3 Design Decisions

- **The model only drafts**: no tool that writes runbooks is given to the model, so a model steered by text the conversation read cannot plant a runbook with wide permissions in the unattended runs. The runbook set stays, as in step 2, where neither the model's file tools nor a child can write.
- **Only the operator approves**: the question that writes is treated as today's questions only the operator can answer. `-p` and the worker's children have neither the drafting tool nor the approval (interactive sessions only).
- **The worker does not change its own runbooks**: no path lets the worker or its children create or change runbooks (no self-modification).
- **Out of scope**: a GUI, management from another machine, a web interface.

### A.4 Development Plan

- Phase 3 gains "step 2b: creating and managing runbooks from the TUI", before step 3 (intake evaluation; A-Q3). Steps 3 and 4 keep their numbers (many documents refer to them).
- The step begins by adding its detailed design (§12), one independent pass and approval before implementation; two independent passes before the release.
- Completion criteria:
  - Tests show that a runbook made in conversation is written to the runbook set only on approval, and that no auto-approval, allowlist or the ladder passes the approval.
  - Tests show that turning "what it can do" into tool names gives the same result as step 2's checks of the declaration.
  - The ledger's review and runbook management work from the TUI.
  - Step 2's hand-written runbooks run unchanged.

### A.5 Decisions (the user's, 2026-11-30)

Each went to the recommended option. The options not chosen stay in each item.

- **Decision A-Q1 Whether the model helps draft**: it helps (recommended: the operator asks in words and only approves a checked draft), or only a form that asks questions, with no model (simpler with no model involved, but the operator has to put together what to ask for).
- **Decision A-Q2 Whether hand-written runbooks stay**: they stay (recommended: useful for version control and experienced operators, with one format), or the TUI only.
- **Decision A-Q3 When**: before step 3 (recommended: adding evaluators' viewpoints can use the same screen), or after step 4.
- **Decision A-Q4 Who defines the list of "what it can do"**: a fixed list nagent defines (recommended: clear meaning, checkable), or sets the operator can define.
- **Decision A-Q5 How many earlier versions to keep**: the last 10 (recommended), or none (left to operators who use git).
---

## Addendum B: the model a worker's child uses (2026-12-01)

> Status: approved (2026-12-01). Decisions B-Q1 to B-Q4 were made by the user (B-Q3 revised on scrutinizing the text; B-Q4 added after the first pre-release pass, B.5)
> Trigger: what the real-machine check before the step 2b release (v0.4.0) showed, and the user's point (2026-12-01)

### B.1 Problem Statement

Checked on the real machine (2026-12-01):

- The worker reads only the default configuration file (`~/.config/nagent/config.toml`), and its children run on that file's models. A runbook the operator made while talking under a local-model configuration (another file read with `--config`) ran unattended on the default configuration's model (a paid model, at a high thinking level).
- Neither the rendering before a save (design §12.5) nor the `/runbook` list says which model a runbook runs on.
- The two configuration files used in the check differed only in the model assignment and the local backend's definition (otherwise in the list of MCP servers to preload, which a child does not use). When configuration files are kept apart to switch models, what is usually needed is not switching a whole configuration but switching a set of models.

To the operator this goes against RFP §2 Configuration: "never switch to another backend silently; show which backend each use is on".

In an unattended run, the choice of model changes three things, so it is decided per runbook and bound to the approval:

- **Where data goes**: the runbook's body, an ingested task's text and the contents of files the child reads go to the cloud or to an OpenAI-compatible server.
- **Cost**: a paid model or a local one; the thinking level.
- **The quality of the judge during the run**: in an unattended run the only thing that weighs each call is the model tier of the approval ladder (the risk use). A local model has been measured approving an MCP write it should not have (architecture §4, item 1).

### B.2 Functional Specification

- **Named model sets**: the configuration can hold sets of models with names. A set's contents take the same shape as today's `[model.main|risk|summary|librarian]`, under the same rules of assignment to uses as design §2.2. Backends are defined, as now, by `[backend.<name>]`. The keys and their shape are left to the design (for example `backend` and `name` in `[models.local.main]`).
- **A runbook names its set**: a runbook's head declaration can carry a set's name. The key's name is left to the design (`name` inside `[model.main]` is a model's name, so the key must read as a set; this text writes `model = "<set name>"` for now).
  - Only a set name in the configuration the worker reads (the default configuration file), or the reserved name `default`, is accepted. `default` means the configuration's `[model.*]`, and no set in the configuration may be named `default`. An unknown name is a fault in the declaration: as in step 2, the whole runbook set is invalid, and the runbook and the item are named.
  - A runbook that does not write it is the same as one writing `default`, and runs on the configuration's `[model.*]`, as now. Step 2's hand-written runbooks need no change to their text (decision A-Q2), but run only once confirmed (B-Q4).
- **When the set is read**: the worker reads the configuration each time it loads the runbook set and checks the set names; a child reads the configuration when it starts and resolves the set it names. If the set is gone by then, the child records a failure and does not fall back to another set or to `default`.
  - Removing or renaming a set makes a runbook set with a runbook naming it invalid as a whole (step 2's rule). A reload keeps the earlier set running, but a restarted worker starts nothing. The manual says to check with `nagent worker runbooks` after changing the configuration.
- **Drafting in conversation** (addendum A):
  - The tool that gives the material for a draft returns the names and contents of the sets in the worker's configuration (per use: the backend's kind and destination, the model's name, the thinking level).
  - A draft always writes the set's name (`default` for the default set).
- **The rendering before a save** (added to design §12.5):
  - Which models it runs on: the set's name ("default" when none is written), and for each use the backend, the model and the thinking level.
  - **Where data goes**: the backend's kind and destination (for Vertex, the project and location, and for main the `bucket` attachments are uploaded to; for an OpenAI-compatible server, its base_url's scheme, host and port).
  - A runbook whose risk use lands on an OpenAI-compatible backend gets the measurement that a local model approved an MCP write it should not have (the same content as an interactive session's startup notice; design §2.2).
  - A runbook that declares a built-in web tool on a set that cannot provide it is told so (`search_web` works only when main is on Vertex, `fetch_web` only when summary is; §2 Configuration).
  - A discovery runbook's "where its findings go" (design §12.5, item 6) gains each target runbook's set and where its data goes: run on a local model, a discovery still sends what it ingests to the target runbook's set's destination.
- **Lists and checks**: the `/runbook` list, the `/worker` screen and `nagent worker runbooks` show the set's name. `nagent worker install` and `nagent worker runbooks` check set names against the configuration read as the worker reads it.
- **Telemetry**: `run.start` gains the set's name. The backend and model for each use are already written in the child session's `session.start`.
- **No silent switch**: when a set's backend cannot be reached, the run does not fall back to another set or the default one (as in design §2.2). It is recorded as the child's failure.

### B.3 Design Decisions

- **The runbook names the set** (decision B-Q1): the choice of model changes where data goes, the cost and the quality of the judge, so it is part of the runbook the operator approves by saving. The name is in the runbook file's bytes, so it is in the fingerprint (design §12.2a) with no more work, and renaming it sends approved waiting entries back to review. Choosing per runbook allows, for example, running only the discovery that reads other people's text on a local model.
- **The set decides the risk use too** (decision B-Q2): the same assignment rules as an interactive session. A risk use on a local model is reported, not stopped (architecture §4, item 1, as decided). Nobody sees a startup notice in an unattended run, so the place to report it is the rendering before a save.
- **A change of destination sends entries back to review; a model's name or thinking level does not** (decision B-Q3, revised on scrutiny): for the set a runbook names (`default` included), each use's backend kind and destination (for Vertex the project and location, and for main the `bucket` attachments are uploaded to; for an OpenAI-compatible server its base_url's scheme, host and port) go into the fingerprint (design §12.2a; the destination's granularity and `bucket` were decided by the user after the independent pass on design §14, 2026-12-01, design Q14-2 and Q14-5). Switching a set's backend from a local server to the cloud sends approved waiting entries, approved on the premise of running locally, back to review: as B.1 has it, where data goes is decided bound to the approval. A model's name and the thinking level stay out of the fingerprint: they change the cost and the judge's quality but not where data goes, and sending everything back on each change would weigh too much. A set's contents can be written only in the operator's configuration (the configuration directory is protected against the model's writes, design §12.7; a project's `.nagent.toml` cannot carry model settings), so this guards not against tampering but the destination the operator saw when approving. Renaming sends entries back, as above.
- **Out of scope**:
  - A flag to choose a set in an interactive session (today's `--config` is enough; the original matter does not need it).
  - Showing money (as in design §11.6, nagent keeps no price table).
  - The worker and its children reading different configuration files (an option not chosen under decision B-Q1 in B.5).

### B.4 Development Plan

- Kept apart from the step 2b release (v0.4.0) and brought in a later version, before step 3 (intake evaluation; confirmed by the user, 2026-12-01). Whether step 3 uses these sets for each evaluator's model (RFP §2) is decided in step 3's design.
- The detailed design is added first, with one independent pass and approval before implementation; two independent passes before the release.
- Completion criteria:
  - Tests show: a runbook's `model` decides the child's model for each use (with fake backends, main's and the risk use's calls go to the set's backends); an unknown name makes the runbook set invalid; a runbook without it, and one writing `default`, run on `[model.*]`; renaming, and changing a set's backend kind or destination, change the fingerprint and send entries back to review, and changing a model's name or thinking level does not; a set gone when the child starts fails it, with no fallback; the rendering shows the models, where data goes, the notice when the risk use is local, and the sets and destinations of a discovery's targets.
  - The real machine shows: a runbook naming a local-model set runs under the worker under launchd using only the local server (calling no paid model).
  - Step 2's hand-written runbooks and runbooks saved in step 2b load without a change to their text, and run once the operator has confirmed each (B-Q4).

### B.5 Decisions (the user's, 2026-12-01)

Each went to the recommended option. The options not chosen stay in each item.

- **Decision B-Q1 Where the model is decided**: a runbook's declaration names a set (recommended). Options not chosen:
  - A separate configuration file for children in `[worker]`: the children's whole configuration (the sandbox, the approval policy, hooks that run outside the sandbox) moves to another file, which, unless it joins the protected locations, adds one more entry of the kind in design §12.7. Two whole configurations to keep. No choice per runbook, and nothing bound to the approval.
  - A default set name in `[worker]`: no choice per runbook, and changing the configuration silently runs approved runbooks on another model (the same shape as today).
  - Deciding it in the runbook set (`set.toml`): no choice per runbook, and putting `set.toml` into each runbook's fingerprint needs a new mechanism.
- **Decision B-Q2 Whether a set changes the risk use too**: a set decides all four uses, and a local risk use is reported in the rendering before a save (recommended); or the risk use is held to `[model.risk]` in the worker's configuration (a runbook cannot lower the judge's quality, but even with main local, the calls' contents go to the default backend through the risk use).
- **Decision B-Q4 What binds a run no ledger approval stands behind** (decided after the first pre-release pass, 2026-12-01; design §14.13): a discovery's or idle runbook's run and a timed fire start only when the runbook's fingerprint is the one the operator last confirmed, by saving it or by confirming it as shown; otherwise the runbook is held. A runbook written or edited by hand, and every runbook after the upgrade, runs only once confirmed; approving a task needs its runbook confirmed; a child also compares the MCP definitions with those the worker loaded. This amends A-Q2 and B.4's "run unchanged". Options not chosen: a run after one bounce goes to the new destination unreviewed; counting `nagent worker reload` as a confirmation.
- **Decision B-Q3 Whether changing a set's contents sends entries back to review**: only the backend kind and destination go into the fingerprint, and only a change of destination sends entries back (B.3 above). It was first decided "not sent back"; scrutinizing the text showed it contradicted B.1 (where data goes is bound to the approval), and the user revised it (2026-12-01). Options not chosen: not sent back (switching a set's backend to the cloud sends tasks approved for a local run to the cloud unreviewed); not sent back but the worker reports the change of destination (not bound to the approval); all the resolved contents in the fingerprint (every change of a model's name or thinking level sends every approved waiting entry back to review).

## Addendum C: showing MCP servers of the same shape as one set of declarations (2026-12-04)

> Status: decisions C-Q1 to C-Q4 made by the user (2026-12-04; for C-Q1 the user added the suggestion feature; C.5)
> Origin: the field cost measurement (2026-12-04) and the user's observation (2026-12-04)

### C.1 Problem Statement

The field measurement (2026-12-04, from the transcripts of the last 31 days; the models are Neon and Hydrogen):

- There were 11,369 main calls, with about 459k input tokens per call on average. A session's first call already had about 124k input tokens at p10 and about 129k at p50: a fixed part that rides on every call before anything is done. It is about 27% of all input.
- The largest piece of the fixed part was MCP tool declarations. The same Slack proxy (slack-mcp-extender; one server serves one workspace) is shown from the start three times, once per workspace. One server's declarations are about 66KB (24 tools, about 16k tokens), sent three times on every call. Two of the copies (about 33k tokens, about a quarter of the fixed part) are identical.
- The same shape exists for Splunk (two servers, shown from the start) and Atlassian (two, shown on request). Their declaration sizes have not been measured.

The duplication comes from servers that each serve one destination. Changing the server to serve several destinations is not taken (C.3). nagent shows the tools of servers of the same shape to the model as one set of declarations, and routes each call to the real server.

### C.2 Functional Specification

- **Groups**: the operator writes, in the configuration, a group's name and the names of the servers it groups (C-Q1). The key names and shape are decided in the design (for example `slack = ["<server>", "<server>", …]` under `[mcp.groups]`). A group's name cannot be the same as any connected server's name.
- **Declarations**: a group's tools whose name, description and input schema are the same on every server become one declaration, `mcp__<group>__<tool>`. An argument that picks which server to call is added. It is required, and its allowed values are only the servers that show that tool to the model (an excluded, withheld or not-loaded server is not among them). The argument's name is decided in the design (it starts with `nagent_`, like `nagent_purpose`). A tool that already has an argument of that name is not grouped.
- **Suggesting groups** (C-Q1): nagent does not group on its own. When servers that are not grouped have tools of the same name with the same declarations, it reports that they can be grouped, with an example of the configuration to write. Where it reports this and how the report is turned off are decided in the design (an interactive session's startup and `/mcp` are in mind; the worker does not report it).
- **Mismatches**: a tool whose description or input schema differs between servers is not grouped; it is declared separately under today's names, and this is shown at startup and in `/mcp` (C-Q2).
- **Routing**: on a call, before anything else, the picking argument is resolved to the real tool name (`mcp__<server>__<tool>`) and removed. Everything after that runs on the real name: approval rules and `--allow`, the session's "always allow", the risk model's input, the riskbook, hooks, exclusion, telemetry, the result copies' file names, the fault ledger, the approval screen and the TUI display. So per-workspace rules (for example, one workspace is read-only) keep working as they do today.
- **Wrong picks**: when the argument is missing or not an allowed value, nothing is called, and the allowed values are returned to the model. A call is never routed silently to a default server.
- **Records**: the transcript keeps the call as the model made it (the group's name and the picking argument), and also the real name it was routed to. Resume and re-sending to the model use the form the model made.
- **Showing on request** (`advertise = "on-request"`): loading stays per server and per tool, counted by real names, as today. Loading a server adds it to the allowed values of the grouped declarations. The results of `find_tools` and `mcp_load` name what the model calls (the grouped name and the value to pick).
- **A worker's child** (C-Q3): a runbook's `tools` are written with real names, as today. The fingerprint and the MCP definition check (design §14.13.3) are unchanged. The child groups after narrowing to the declared tools.
- **Display**: `/mcp` shows the groups, with how many tools were grouped and how many were not. The startup display shows them too.

### C.3 Design Decisions

- **Grouping in nagent** (the user's decision, 2026-12-04). The option not taken is a proxy that serves several workspaces. It is not taken for four reasons.
  - One process would hold several workspaces' personal tokens.
  - Which workspace a call goes to would move from the tool name to an argument, so nagent's approval and exclusion rules, written by name, could no longer tell them apart. The limits would have to be rebuilt in the proxy.
  - It works only for Slack, not for Splunk or Atlassian.
  - It changes the proxy's principle of relaying the official Slack MCP as it is.
- **Routing at the entrance**: the resolution to the real name happens in one place only, the call's entrance. Approval, risk evaluation, rules and records see the real name through today's code, so grouping adds no new path through the decisions.
- **Risk assessment**: who: the model. What it holds: every server of the group (in the same session today, it already holds all of them). What it newly gains: nothing. The set of tools is unchanged; only the way of picking the server moves from the name to an argument. A write to the wrong workspace, for a tool that asks for approval, appears on the approval screen with the real server's name, as today.
- **Out of scope**:
  - How old tool results are kept (the build-up that is about 70% of input; considered separately; not needed for this matter).
  - Grouping servers whose contents differ. When only some tools are the same, only those are grouped (C.2 "Mismatches").
  - Adding a description per server of a group (the server names tell them apart; reconsider if they turn out not to be enough).
  - Writing approval rules, runbook `tools` or `--allow` with the group's name (they stay with real names, as today).

### C.4 Development Plan

- The detailed design is extended. After one independent verification and approval, it is implemented. Two independent verifications before release.
- **Measure before implementing** (C-Q4, ADR-023): measure whether the picking argument chooses the right workspace. Give the real model (Neon) requests with a built set of declarations, and compare whether the chosen server is right in today's form (a name per server) and the grouped form (a picking argument). These are small calls of declarations and a request only, so the estimated cost is a few dollars at most (the estimate is shown before running). If the grouped form is clearly worse, the design is revisited.
- **Done when**:
  - Confirmed by tests:
    - Tools of the same shape become one declaration, whose allowed values are only the servers that show it (excluded, withheld and not-loaded servers are not among them).
    - Mismatching tools are declared separately and reported.
    - A configuration whose group name equals a server name is refused.
    - The picking argument routes to the real server, and approval rules, "always allow", the risk model's input, hooks, telemetry, display and result copies run on the real name. Per-server rules (`always` only for one server's writes) are kept.
    - A missing or not-allowed value calls nothing and returns the allowed values.
    - Resuming from a transcript keeps the form re-sent to the model.
    - In a worker's child, grouping happens after narrowing to the runbook's `tools`, and the fingerprint does not change.
  - Confirmed on the real machine:
    - With the field configuration, the first call's input is smaller than before grouping (compare the first call's input at p10 before and after).
    - Through the grouped Slack tools, two or more workspaces are picked and read.

### C.5 Decisions (the user's, 2026-12-04)

- **Decision C-Q1 How groups are decided**: the operator names them in the configuration, and nagent finds servers that could be grouped and suggests them (added by the user; C.2 "Suggesting groups"). Naming lets the operator choose the group's name, and no unintended grouping happens. With the suggestion, the operator need not search for what can be grouped. Not taken: nagent groups servers whose declarations are exactly the same (no configuration is needed, but it needs a way to name the group, and the shape of the declarations changes without the operator knowing).
- **Decision C-Q2 When declarations mismatch**: declare only the mismatching tools separately and report it (the recommended option). It still saves the matching tools when a server of a different version is mixed in. Not taken: drop that whole group and report it; stop startup.
- **Decision C-Q3 Whether it applies to a worker's child**: apply it (the recommended option). In a child, neither the way `tools` are written nor the fingerprint changes, so applying it does not send runbooks back for checking. Not taken: only interactive sessions.
- **Decision C-Q4 Whether to measure the picking accuracy before implementing**: measure (the recommended option; a few dollars at most; the estimate is shown before running). Not taken: implement without measuring and check on the real machine.

## Discussion Log

1. **Origin (2026-11-29)**: the operator opened a study of a fully autonomous agent on Vertex AI Gemini (the Gemini 4 family), with six requirements: functions added over MCP; acting by a set of runbooks; finding tasks continuously; the runbooks including how tasks are found; a sandbox for code execution; and refusing high-risk calls on an independent risk-evaluation model's verdict. Measured against gem-agent, MCP, the sandbox, the independent risk evaluation and the refusal were already implemented.
2. **The shared-library proposal (agentkit)**: the operator proposed extracting the shared part as a shared module, including lagent. Measuring the code overlap supported the proposal. The agentkit RFP was written and approved. On rereading the rules before the design, I noticed that its plan listed other repositories' changes (drafting an organization ADR, the migrations, a check-org check) as its own phases. That violates ADR-025, so it was corrected.
3. **The v1.0.0 joint-development proposal**: the operator proposed developing gem-agent v1.0.0 and lagent v1.0.0 together and swapping them in after testing. I answered that building them in one repository was the strongest form of it.
4. **Defining a new product**: the operator pointed out that, if the two are merged and rebuilt, calling the result v1 means little. The proposal was to redefine it as a new product that is a superset of both, and to archive the two older runtimes once it matches them. This was adopted and agentkit was withdrawn. agentkit's measurements (code overlap, the settlement table, the list of product-specific values, the classification of archtest rules) and the 16 findings of its independent pass are carried into this RFP.
5. **Name and shape**: nagent, one command (the operator's decision).
6. **Withdrawing the "local-only guarantee"**: I put forward, as the most important requirement, a runtime-enforced guarantee that a local-only project never reaches the cloud. The operator pointed out that lagent is "local" only in its LLM backend, does not restrict the network, and supplies the web through MCP. I had invented the requirement, so it was withdrawn.
7. **Migration**: import only (the operator's decision). Resuming old transcripts is out of scope.
8. **Differences**: settle on gem-agent (the operator's decision). The recommendation had been to align safety judgments on the stricter side.
9. **Whether to include autonomous execution**: in Phase 3 of this RFP (the operator's decision). The recommendation had been a separate RFP.
10. **The digital worker**: I recommended a one-shot patrol started periodically by launchd. The operator asked instead for a resident process with a scheduler and trigger hooks, able to work in compound ways: when idle, read the idle runbook and act; when a given state arises, start a task session. The aim is not an agent as a tool but a fully autonomous digital worker.
11. **Discovery sources**: everything the discovery runbook defines (the operator's decision). Knowing the risk is high, the operator asked for several evaluators at intake, evaluating with multiple views.
12. **Evaluator diversity**: I recommended evaluators on different models. The operator proposed varying the prompts and personas given as evaluation criteria instead of the model. That was adopted for three reasons: splitting viewpoints reduces misses; an attacker must satisfy every viewpoint at once; and the models available are limited. The weaknesses one model shares are measured on attack examples, and a different model is added only where they coincide.
13. **Series**: begin in lab-series and be promoted to cli-series (the operator's decision).
14. **Telemetry**: while the RFP was being written out, the operator asked for richer telemetry: a local log besides OTLP and Cloud Logging, separate from the transcript. It went into §2 Telemetry. The metadata-only rule (gem-agent ADR-0035) applies to the local log too. It is treated as an exception to Phase 2's "no new features".
15. **Alternatives set aside**:
    - agentkit (a shared library and two repositories): a missed version bump remains a path. Redefining as a new product was chosen instead.
    - gem-agent v1.0.0 and lagent v1.0.0: the contents become something else, so carrying the old names means little.
    - Driving gem-agent's `-p --auto` from outside: residence and triggers are essential to a digital worker.
    - Enforcing local-only: as in §3.
    - A Linux version: declined in gem-agent ADR-0115; not to be proposed again.
16. **Creating and managing runbooks from the TUI (addendum A, 2026-11-30)**: after step 2 shipped, the user asked whether writing runbooks into the configuration spoils generality, and whether building, defining and managing tasks could be done from a TUI session: making configuration files by hand is hard, and instructing a digital worker in a programming-like way is not a good interface. I recommended keeping the declaration, since it is the only bound on an unattended run, but sparing the operator from writing it by hand, and having the model only draft while only the operator's approval writes. The user asked for this addendum to be written.
17. **The model a worker's child uses (addendum B, 2026-12-01)**: the real-machine check before the step 2b release showed that a runbook made while talking under a local-model configuration ran unattended on the default configuration's paid model. The user said the specification needs reconsidering. I recommended that a runbook's declaration name a named model set: the choice of model changes where data goes, the cost and the quality of the unattended run's judge, so it belongs in the runbook the operator approves by saving. The user decided to go with the recommended options (B-Q1 to B-Q3). Scrutinizing the text then showed B-Q3 (no return to review on a change of a set's contents) contradicted B.1, and the user revised it to put only the backend kind and destination into the fingerprint; also decided were the reserved name `default`, showing a discovery's targets' sets and destinations, when the set is read, leaving the key's name to the design, and bringing it in before step 3.
18. **Grouping MCP servers of the same shape (addendum C, 2026-12-04)**: costs ran high in the field, and the user measured the transcripts collected with agent-report. Every session's first call carried a fixed part of about 124k tokens, whose largest piece was the declarations of the same Slack proxy connected three times, once per workspace. The user pointed out that servers multiply because one MCP server serves one workspace, and asked whether that is one of the causes. I compared grouping in nagent and in the proxy, and recommended nagent: credentials stay separate per workspace, the approval and exclusion rules written by name keep working, and it works for Splunk and Atlassian too. The user decided to group in nagent. The open decisions went to the recommended options, and for C-Q1 the user added a feature: nagent finds servers that could be grouped and suggests them.
