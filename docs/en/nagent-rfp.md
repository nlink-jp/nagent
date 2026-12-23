# RFP: nagent — gem-agent and lagent as one, and on to an autonomous digital worker

> Generated: 2026-11-30
> Status: Approved (2026-11-30). Addendum A (creating and managing runbooks from the TUI) approved too (2026-11-30). Addendum B (the model a worker's child uses) approved too (2026-12-01). Addendum C (showing MCP tools on request without breaking the prefix cache) approved too (2026-12-04)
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
- The model settings are taken out of `config.toml` and written in a model settings file (addendum F, which revises where the "backend profiles" above are written, how a model set is written, and the environment variables of the model settings).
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

## Addendum C: showing MCP tools on request without breaking the prefix cache (2026-12-04)

> Status: approved (2026-12-04). Decisions C-Q5 to C-Q8 were made by the user. The first proposal (grouping servers of the same shape; decisions C-Q1 to C-Q4) was withdrawn (C.5)
> Origin: the field cost measurement (2026-12-04), the user's observation (2026-12-04), and a reference article the user provided (2026-12-04)

### C.1 Problem Statement

The field measurement (2026-12-04, from the transcripts of the last 31 days; the models are Neon and Hydrogen):

- **Size**:
  - There were 11,369 main calls, with about 459k input tokens per call on average.
  - A session's first call had about 124k input tokens at p10 and about 129k at p50: a fixed part that rides on every call before anything is done, about 27% of all input.
- **What the fixed part holds**: its largest piece is MCP tool declarations, estimated at about 74k tokens. The configuration shows tools on request (`advertise = "on-request"`), but lists 26 servers in `preload`, shown from the start.
  - The same Slack proxy (one server serves one workspace) is shown three times. One server's declarations are about 66KB (24 tools, about 16k tokens).
  - Many tools go unused. For example, 6 of Slack's 24 tools were never called from any of the three servers in 31 days.
- **The price of loading mid-session**: loading on request (`mcp_load` and `find_tools`) happened about 250 times in 31 days. Each load changes the tool declarations, which sit in every request's prefix, so the cache up to that point breaks and the whole conversation is sent again without it. The earlier measurement (4 days of nagent) put that at about $1 per load, about $250 a month. The large `preload` is partly there to avoid this price.

So today's showing on request has two prices: tools shown from the start ride on every call, and tools loaded mid-session break the cache. A form where finding and adding tools does not change the declarations (the prefix) makes both small. The duplication of several servers of the same shape remains only for what is shown from the start.

### C.2 Functional Specification

- **Scope**: the on-request setting (`advertise = "on-request"`). `all` stays as it is. A worker's child does not change either: it shows its runbook's declared tools from the start (design §11.4) and never loads mid-run.
- **Declarations do not change during a session**: the model is shown only these.
  - The built-in tools.
  - `find_tools` and `mcp_load`.
  - A tool that calls an MCP tool, `mcp_call` (new).
  
  No MCP tool is declared, the `preload` ones included. So neither finding and loading tools nor changing `preload` changes the declarations.
- **What is shown from the start (`preload`)** (C-Q5):
  - The tools of the servers named in `preload` count as loaded from the start. Their full forms (description and input form) are put in the system prompt in a fixed order. They are called through `mcp_call`, like any other.
  - The configuration names only servers, as today; the operator does not need to know the tools' forms.
  - This part of the system prompt changes only when the operator changes the configuration and reloads (`/mcp reload`, `/settings`, or a reconnect that changes a `preload` server's forms).
- **Finding tools**:
  - The system prompt's server list stays as it is (name, number of tools, and the first sentence the server says about itself).
  - `find_tools` has the librarian model pick tools, as today, and returns the picked tools' full form (description and input schema) to the model as its result.
  - `mcp_load` returns in two steps (C-Q6). Given only a server name, it returns the list of its tools (name and first sentence, as today). Given tool names too, it returns their full forms.
  - The returned forms go into the conversation and, on later calls, become part of the prefix that hits the cache.
- **Calling tools**: `mcp_call` takes a server name, a tool name and the arguments (an object).
  - At the call's entrance, before anything else, it is resolved to the real tool name (`mcp__<server>__<tool>`). Everything after that runs on the real name: approval rules and `--allow`, the session's "always allow", the risk model's input, the riskbook, hooks, exclusion, telemetry, result copies, the fault ledger, the approval screen and the TUI display.
  - So per-server and per-tool rules (for example, one workspace is read-only) keep working as they do today.
- **Tools not loaded**: an `mcp_call` to a tool not loaded (neither in `preload` nor found and loaded), withheld or excluded calls nothing and answers "load it first with `find_tools` or `mcp_load`". Today's "registered but not shown cannot be called" (gem-agent ADR-0083 §1) is kept.
- **Records**: the transcript keeps the call as the model made it (`mcp_call` and its arguments), and also the real name. Load records (`mcp_advertise`) and reloading on resume stay as today.
- **Resume and compaction**:
  - A resumed session reloads what it had loaded, as today. The forms are in the history.
  - After compaction removes a form, the model may call without knowing it. It can get the form again with `find_tools` or `mcp_load`. That does not change the declarations, so the cache does not break.
- **Display**: `/mcp` and the startup display show the number of declared tools and of loaded tools separately.
- **Replacement** (C-Q7): today's `on-request` is replaced by this form. The configuration is written the same way. The CHANGELOG and the manual say that what the model sees changes.
- **Measure** (C-Q8): before implementing, measure whether Gemini builds `mcp_call`'s arguments correctly by reading the form in the conversation, against today's calling from declarations.

### C.3 Design Decisions

- **Keep declarations out of motion**:
  - Most of the cost depends on whether each request's prefix (system prompt and declarations) and conversation hit the cache (C.1). Each change of the declarations breaks the cache of the whole conversation behind it.
  - Found tools' forms go into the conversation, not the declarations. The conversation only grows behind the prefix, so the cache does not break.
  - This follows, in Gemini's function-calling form, the same idea as Anthropic's Tool Search in the reference article: show only the most-used tools first, and find the rest by searching.
- **One tool for calling**: the server name and tool name are arguments. Several servers of the same shape add no declarations. The duplication the first proposal (grouping) tried to solve remains only for `preload`.
- **`preload` can shrink**: today's `preload` is large partly to avoid the price of mid-session loads (C.1). Once loading no longer breaks the cache, servers used only now and then can leave `preload` and be loaded when needed. How far to shrink it is the operator's call.
- **Resolve to the real name at the entrance**: carried over from the withdrawn grouping design: resolve to the real name in one place, the call's entrance, and leave everything after it on today's code. Approval, risk evaluation, rules and records gain no new path.
- **Risk assessment**:
  - Who: the model.
  - What it holds: the tools loaded (as today).
  - What it newly gains: nothing. The set of callable tools and the decisions are unchanged; only the form of a call moves from a function name to `mcp_call`'s arguments.
  - The approval screen shows the real server and tool names, as today.
- **Weaker type checking**: an MCP tool's arguments (the `preload` ones included) do not reach the model as a function declaration, so the model builds them by reading the form in the conversation. The model-side help a declaration gives does not apply, and argument mistakes may rise. So it is measured before implementing (C-Q8). Wrong arguments are refused by the server and returned to the model, as today.
- **Out of scope**:
  - Code Mode and Programmatic Tool Calling (calling tools inside code and keeping intermediate results out of the conversation). They target the build-up of results, about 70% of input, but need a bridge from sandboxed code to MCP and a design for approving and risk-evaluating calls made from code. They are considered separately, together with how old tool results are kept.
  - How `advertise = "all"` and a worker's child show tools.
  - Changes on the server side.
  - A cache of tool forms across sessions (keeping the `preload` forms, learning the most-used tools, and the like). To avoid complexity from the start, it is considered at the next stage (C-Q5).

### C.4 Development Plan

- The detailed design replaces the withdrawn grouping design (design §18). After one independent verification and approval, it is implemented. Two independent verifications before release.
- **Measure before implementing** (C-Q8, ADR-023):
  - The measuring tool made for the grouping proposal (`tools/work/mcpgroup-pick`) gains the new form.
  - In the new form, the real model (Neon) actually goes round trip: it gets the form with `mcp_load` or `find_tools` and calls with `mcp_call`. Calling with `mcp_call` from the `preload` forms in the system prompt is measured too.
  - What is looked at: whether the server, the tool and the arguments (required arguments present and matching the form) are right, against today's calling from declarations.
  - The cost estimate is shown before running.
- **Done when**:
  - Confirmed by tests:
    - Under the on-request setting, the declarations do not change by a single byte before and after a load.
    - `mcp_call` is routed to the real tool, and approval rules, "always allow", the risk model's input, hooks, telemetry, display and result copies run on the real name. Per-server rules are kept.
    - An `mcp_call` to a tool not loaded, withheld or excluded is refused without calling.
    - `find_tools` returns forms, and `mcp_load` returns the list and the forms in two steps.
    - The `preload` servers' forms are put in the system prompt in a fixed order and can be called with `mcp_call`.
    - Loads come back on resume.
    - The declarations under `all` and in a worker's child do not change.
  - Confirmed on the real machine:
    - With the field configuration, a session's first-call input is smaller (compare p10 before and after).
    - After a mid-session load, the next call still hits the cache (`cached` in the usage records).

### C.5 Decisions and open decisions

**Withdrawn (2026-12-04)**: the proposal to group servers of the same shape in the configuration and show them as one set of declarations (decisions C-Q1 to C-Q4, group suggestions included). It went as far as a design (the first version of design §18) and its first independent verification. It was withdrawn for two reasons.

- It removes only the duplication among the declarations shown from the start (about 33k tokens). The price of mid-session loads breaking the cache (about $250 a month) remains.
- If showing on request is made a form that never changes the declarations, the duplication remains only for `preload`.

The user provided a reference article, and the rewrite is the user's decision.

**Decisions (2026-12-04, the user's)**:

- **C-Q5 How `preload` tools are shown**: `preload` tools are called through `mcp_call` too (the user's proposal).
  - The recommendation was typed function declarations, with `preload` able to list single tools.
  - The user pointed out that naming single tools means the operator must know the tools' forms accurately at every point, and chose to call `preload` tools through `mcp_call` too. The configuration still names only servers, and their forms are put in the system prompt.
  - A cache of forms (kept across sessions, learning the most-used tools, and the like) is considered at the next stage: a complicated design from the start risks not working (the user's decision).
- **C-Q6 What `mcp_load` puts into the conversation**: two steps, as recommended. Given only a server name, the list; given tool names too, their full forms.
  - Not taken: always every tool's full form (one step, but for Slack about 16k tokens enter the conversation at once and ride on every call until compaction).
- **C-Q7 Whether today's `on-request` is replaced**: replaced, as recommended.
  - Not taken: add a new value (for example `advertise = "on-demand"`) and keep `on-request` as it is (two forms to maintain and test).
- **C-Q8 Whether to measure before implementing**: measure, as recommended, with the cost shown before running.

**A departure accepted in the design (2026-12-04)**: C.2 says a `mcp_call` to a withheld or excluded tool answers "load it first with `find_tools` or `mcp_load`". The design (design §18.8) answers with the same text as a tool the server does not have, keeping today's decision not to suggest that loading lifts a withholding (gem-agent ADR-0083 §1, §6). The user accepted this with the design's approval.

## Addendum D: development telemetry that traces cost and waiting to their causes (2026-12-04)

> Status: approved (2026-12-04). Decisions D-Q1 to D-Q4 were made by the user (D.5)
> Origin: the field measurement after the addendum C release (2026-12-04) and the user's instruction (2026-12-04)

### D.1 Problem Statement

The effect of addendum C was measured in the field with agent-report's output and a one-line tally written on the spot (2026-12-04, `measurements-addendumC-2026-12-04` §3.4). What it showed stopped at "the first call's input fell about 18%" and "calls after a load still hit the cache". The current records cannot answer the following questions.

- **Cost breakdown**: of the first call's roughly 106k tokens, what takes how much. The candidates are the defensive instructions, the project instructions, memory, the skills catalog, the server list, the `preload` forms and the declarations. The breakdown in addendum C (C.1) was an estimate; the transcripts could not measure it.
- **Why the cache missed**: main calls hit the cache at 89%. Why the rest missed is unknown: the prefix changed, a compaction or resume happened, or a gap let the provider's cache expire.
  - agent-report infers a reason from the kinds of record. It cannot see a recomposition that leaves no record (a directory grant, for example).
  - Nor can it tell whether a recomposition actually changed the prefix.
- **Comparing versions**: comparing before and after a version change took a one-line tally written in the field each time.
- **Waiting and slowness**:
  - The wait of a main call is inferred from the gap between record times.
  - The duration of the model call itself and the time to its first response are not recorded. Both backends receive streamed responses, so the time to the first response can be measured.
  - `model.usage` in OTLP and Cloud Logging carries no time.

RFP §2 Telemetry gives the local log the job of following "what happened when" across sessions. The current records reach "what happened" but not "why it cost that much and took that long". nagent's development needs the latter: choosing the next improvement and checking the effect of a released one both need the cause.

### D.2 Functional Specification

- **Where it is recorded**:
  - A new fact is written to the transcript as a kind of record.
  - The same fact also goes into telemetry (the local log, OTLP, Cloud Logging) as an event or attributes, following RFP §2: each stage adds its telemetry events in the same stage.
- **Numbers and fixed words only** (D-Q3):
  - No prompt text, tool arguments, file names or paths, or server or profile names.
  - The metadata-only rule (gem-agent ADR-0035) applies unchanged.
- **Cost breakdown (how the prefix is composed)**:
  - When: one record at session start and one each time the system prompt is recomposed (a reconnect, `/mcp reload`, `/settings`, a directory grant and so on).
  - Contents:
    - The byte size of each part of the system prompt (for example the defensive instructions, the project instructions, memory, the skills catalog, the server list, the `preload` forms, other). The design decides the parts, as a fixed set of words.
    - The number and byte size of the declarations, built-in and MCP apart.
  - Bytes, not tokens: counting tokens would take extra model calls. The token total is in the usage records, so the parts read as shares of it.
- **Why the cache missed**:
  - For each main call, what changed since the previous main call:
    - whether the prefix (system prompt and declarations) changed;
    - whether the conversation was rewritten (compaction, resume, `/clear`);
    - the reason, as a fixed word (for example start, compaction, resume, clear, recompose).
  - Also the seconds since the previous main call ended, so a call that missed the cache with an unchanged prefix can be read as a gap or as something else.
  - Whether the prefix changed is decided by comparing the prefix actually sent (a hash, for example). The hash itself is not written, only whether it changed.
- **Waiting and slowness**:
  - For each model call (main, risk, summary and librarian alike), its duration and the time to its first response.
  - Retries already go into `model_retry`. The total including retries and the last attempt's time are to be readable apart (the design decides how).
  - The same values are added to `model.usage` as attributes.
- **Experiment harness** (D-Q4):
  - A tool in `tools/work/` that runs a fixed set of prompts on the development machine against the binaries of the two versions compared. The results are compared with agent-report.
  - Each run has its own state directory (`NAGENT_STATE_DIR`). When it ends it leaves nothing it made behind.
  - Except that the cost stays visible to gem-usage-lens: like the current measuring tools, it leaves a usage-only file in the real state directory.
  - It shows a cost estimate and gets consent before running. The person running it chooses the model set (paid or local).
  - It does not touch the real launchd or the real worker's state.
- **Carrying field data** (D-Q2): in the field, agent-report's output (numbers and fixed words only) is pasted and carried to the development machine. nagent gains no new mechanism for sending anything.

### D.3 Design Decisions

- **Added for nagent's own reasons**:
  - nagent's development needs to compare candidate improvements by the causes of cost and waiting, and to check a released improvement's effect version by version (D.1). This addendum stands on that reason alone.
  - It would help if agent-report could read these records. But agent-report has a rule against having the runtimes record more to fill its gaps, so that is no reason for this addendum. Whether to read them is agent-report's decision (the dependency in D.5).
- **Write rather than infer**: nagent itself knows whether the prefix changed and why it recomposed. A tool outside that infers from the kinds of record misses a recomposition that leaves no record, and counts a recomposition that changed nothing as a change.
- **Count bytes**: as in D.2, no model call is made to count.
- **Numbers and fixed words only**:
  - Field numbers travel by pasting, so the person pasting has to be able to read and check them. Holding no names or text needs no rules about what to hide (the same thinking as agent-report's decision).
  - So there is no per-server breakdown: it would need server names. The operator sees each server's size locally in `/mcp` (the design decides whether `/mcp` shows it).
- **The harness is a development tool**: a fixed set of prompts compares only the difference between versions. Field use differs from day to day; field measurements confirm the size of an effect, and the harness separates the causes.
- **Out of scope**:
  - A new sending mechanism. OTLP and Cloud Logging are used as they are; only events and attributes are added.
  - Changes to gem-agent or lagent.
  - Recording prompt text or tool arguments.
  - Putting each server's declaration size into records or telemetry.
  - Computing the cost in money (gem-usage-lens's domain).

### D.4 Development Plan

- Write the design (conceptual, detailed, plan), pass one independent verification, and get approval before implementing (ADR-029). One independent verification before release.
- **Order of stages**:
  1. The prefix composition record and why the cache missed.
  2. The call times.
  3. The experiment harness, last, since it compares by the records of 1 and 2.
  
  1 and 2 may go into the same release.
- **Done when**:
  - Tests confirm:
    - A composition record is written once at the start and once on each recomposition path, and the parts' byte sizes add up to the system prompt's byte size.
    - Whether the prefix changed is judged correctly on the paths that change it (a reconnect, for example) and the paths that do not (`mcp_load`, `find_tools`), and every reason word is in the fixed set.
    - The time records are correct on both backends and on a call with retries.
    - No new record or event carries text, arguments, names or paths (checked with synthetic marker strings).
    - The telemetry has the same shape in all three destinations.
    - The harness leaves no state directory behind after a run, and leaves a usage-only file.
  - Confirmed on a real machine: one harness run on the development machine produces a comparison of two versions. The cost is shown and consent obtained before the run.

### D.5 Decisions and open decisions

**Decisions (2026-12-04, by the user; all the recommended options)**:

- **D-Q1 Questions to answer**: the cost breakdown, why the cache missed, comparing versions, and waiting and slowness.
- **D-Q2 Carrying field data**: paste agent-report's output. nagent gains no sending mechanism.
- **D-Q3 What the records hold**: numbers and fixed words only.
- **D-Q4 Experiment harness**: include it.

**Dependencies (other repositories' decisions; not stages of this plan)**:

- Whether agent-report reads the new records (the composition, why the prefix changed, the call times), and whether it splits its output by version, is agent-report's decision. While agent-report cannot split by version, the harness tallies the two state directories separately and sets them side by side.
- gem-usage-lens counting usage-only files is the same as for the current measuring tools; it is not a new dependency.

## Addendum E: telling the model when background work or an alarm fires (2026-12-06)

> Status: approved (2026-12-06). Decisions E-Q1 to E-Q7 were made by the user (E.5)
> Origin: the user's proposal (2026-12-06) and a measurement of the two predecessors' records (2026-12-06)

### E.1 Problem Statement

Today the only way to wait for slow work is for the model to call again and again.

- **Asynchronous MCP jobs**:
  - image-forge, voice-studio, splunk-mcp and others return a `job_id` when a job starts, and report on it through `check_job`.
  - `check_job` has no argument that waits until the job ends. So the model keeps calling `check_job` until it does.
- **Long commands**:
  - shell_exec cuts a command off at `[agent].shell_timeout_sec` (120 seconds by default).
  - So the model puts a long command in the background itself with `nohup … &`, and checks whether it has ended with `sleep` and `kill -0`.

Measurement of the records (2026-12-06, the gem-agent, lagent and nagent transcripts):

- **lagent (257 files)**:
  - 5 sessions called `check_job`, 285 calls in all.
  - In the busiest session (image-forge, a local model), 61 of the 74 main calls over 18.3 minutes included `check_job`. Their input came to about 1.75 million tokens.
  - The loop detector caught the repeated call and asked the operator twice whether to continue. It asked once in the second-busiest session (75 calls) too.
- **gem-agent (318 files)**:
  - 3 sessions called `check_job`, 52 calls in all (30, 14 and 8).
  - In another session the model put ffmpeg in the background with `nohup` and wrote its pid to `/tmp`. It then made 14 calls pairing `sleep 15–50` with `kill -0`.
- **nagent (43 files)**:
  - None found yet, because it has been in use only a short time.
  - nagent has the same tools in the same form, so the same will happen. It also has the same loop detector (it asks when the same call comes three times in a row).

Waiting this way has three prices.

- **Cost and time**: every call made to wait sends the whole conversation as input. Each idle wait spends a round and tokens.
- **The user's effort**: the loop detector works correctly. But it cannot tell a legitimate wait from a loop, so the user has to answer "continue" each time.
- **Processes outside management**:
  - The runtime does not know about a process the model put in the background itself. It is not stopped when the session ends, and its output is scattered in `/tmp` and elsewhere.
  - After a command ends, shell_exec waits only 0.5 seconds for its output pipe. Output after that is lost.
  - A worker's child records the pids it starts and stops the whole process tree (design §11.5). Interactive sessions have no such mechanism.

### E.2 Functional Specification

It has two parts (E-Q1).

**A: alarms and notices**

- **Notices**:
  - The mechanism by which the runtime tells the model that something happened.
  - A notice has two sources: an alarm's time arriving (A), and background work ending (B).
- **When a notice is delivered**:
  - When no turn is running and no approval or question dialog is open, a notice starts a new turn at once.
  - A notice that arises during a turn or while a dialog is open is held, and delivered when the turn ends. This is the same point at which text typed during a turn is delivered today.
  - Text the user is part-way through writing in the input box is not erased.
  - Notices that arrive together are gathered into one turn. Held user text, if any, goes into the same turn (the order is decided in the design).
- **Told apart from the user's words**:
  - A notice turn opens in the runtime's own words (for example "alarm 3's time has come", "background job 2 ended with exit code 0").
  - Anything from outside, such as a command's output, is wrapped as untrusted data in the current way.
  - On screen it is shown so it can be told from the user's input. In the transcript it is written as a new kind of record.
- **Alarm tools** (names decided in the design):
  - Set: takes how many seconds until it fires, and a short memo the model reads when it fires. The memo is text the model writes itself, and is returned as it is in the notice turn.
  - List: returns the alarms set and the time left until each fires.
  - Cancel: cancels one by id.
  - Alarms fire once only. There are no repeating alarms. To repeat, the model sets another in the notice turn.
  - The span of time and the number set at once are bounded (the values are decided in the design).
- **Bound on chains** (E-Q2):
  - If a turn started by a notice sets another alarm, the agent keeps going with no user present.
  - So the number of turns notices can start between one user input and the next is bounded. The bound can be changed in the configuration.
  - Once the bound is reached, notices are only shown on screen, and no turn starts.
- **Approval** (E-Q3):
  - A notice turn follows the same approval as today: in auto mode the current auto decision, otherwise a dialog asks.
  - When a dialog stops it, the current `[tui].notify` (OSC 9 and the bell) tells the user.

**B: background shell commands and their management**

- **Starting** (E-Q4):
  - shell_exec gains an argument that asks for running in the background.
  - Lanes, the sandbox, approval, and the per-command policy and learning are shell_exec's own, used as they are. Approval happens once, at start, and the command stays in the lane it started in while it runs.
  - It returns an id at once.
  - `[agent].shell_timeout_sec` does not apply. Instead, background work has an upper time limit of its own, and the number running at once is bounded (the values are decided in the design).
- **Output**:
  - Head and tail are kept within the same cap as shell_exec, and the whole is saved in the work directory.
  - The notice on ending carries the exit code, the tail of the output and the saved file.
- **Telling when it ends**: delivered as an A notice.
- **List and stop tools** (names decided in the design):
  - List: returns the id, the start of the command, how long it has run and its state (running, ended, stopped).
  - Read output: returns the tail of a running job's output so far.
  - Stop: stops the whole process tree and returns the result. Whether a stop is also delivered as a notice is decided in the design.
  - Stopping works like today's cancellation of shell_exec: the whole process group is stopped, and the start time is checked first so a reused pid is never signalled.
- **Lifetime** (E-Q5):
  - When the session ends, all background work is stopped and all alarms are cancelled.
  - A session resumed with `-c` does not inherit them.
**Common to A and B**

- **The user sees and manages them** (the user's instruction, 2026-12-06):
  - The TUI's footer shows the number of background jobs running and alarms not yet fired.
  - Slash commands are added (their names, and whether they are one command or several, are decided in the design). The user uses them directly, not through the model's tools.
    - Show status: for alarms, the id, the memo and the time left until each fires; for background work, the id, the start of the command, how long it has run and its state. For ended background work, the file its output was saved to as well.
    - Manage: cancel an alarm; stop background work (stopped the same way as by the model's tool).
    - Show the tail of a background job's output so far.
  - They work in both the TUI and plain. They also work during a turn (they do not change the conversation the way `/clear` does; whether this is possible is checked in the design).
  - Alarms the user cancels and background work the user stops are made known to the model, so that it does not keep waiting for a notice that will never come. This alone does not start a turn; it goes with the next turn (the form is decided in the design).
- **Where they are offered** (E-Q6): the tools are shown only in interactive sessions (the TUI and plain). They are not shown in a one-shot `-p` run or to a worker's child.
- **On `/clear`** (E-Q7):
  - If background work is running or an alarm has not yet fired, the user is asked whether to stop it or let it continue.
  - If it continues, notices are delivered to the new conversation. If it stops, background work is stopped and alarms are cancelled before the conversation is cleared.
  - If nothing is running, the conversation is cleared without asking, as today.
- **Telemetry**:
  - Events are added for: an alarm set, fired, cancelled; background work started, ended, stopped; a notice turn started, or not started because of the bound.
  - They hold metadata only (numbers, fixed words, seconds, exit codes). Neither the command text nor the memo text is written (gem-agent ADR-0035).
- **Declarations do not change**: the new tools are declared from the start as built-in tools. Addendum C's "declarations do not change during a session" is kept.

### E.3 Design Decisions

- **The runtime waits**: as long as waiting is built from repeated model calls, the cost, the time and the loop detector's questions remain. If the runtime watches the clock and the endings and calls the model only when something happens, waiting spends nothing.
- **Against waiting on the MCP server's side**:
  - Another option is to add a "wait until done" argument to `check_job`. It would reduce the number of calls.
  - But it would have to be added to each server. It holds the turn while it waits. It also runs into the time limit on MCP calls (`[mcp].call_timeout_sec`, 60 seconds by default).
  - An alarm works the same way for any server's jobs. Whether a server adds a waiting argument is that server's decision (a dependency in E.5).
- **An argument on shell_exec**: a separate tool would mean copying lanes, approval, and the per-command policy and learning into a second tool. A gap in the copy is a hole in the protections.
- **Alarms fire once**: repeating alarms make it easy to build something that keeps running with no user present. When needed, the model sets another in the notice turn, and each one counts against the bound on chains.
- **Closed within the session**:
  - Keeping them across sessions would require deciding which session receives a notice, and who stops the work if the session is never resumed.
  - Removing processes outside management is one of this addendum's aims.
- **Not shown to a worker's child**: a child runs unattended, within per-run limits on time and tokens (design §16). In the worker, waiting is the job of the schedule and the triggers.
- **Prior example**:
  - Claude Code has background commands with a notice when they end, a way to be woken again after a set time, and a tool to stop background work.
  - The design consults its documentation and behaviour (ADR-023). It does not copy the specification; it decides to fit nagent's lanes, approval and the separation of notices.
- **Out of scope**:
  - Support for MCP tasks (the protocol's own asynchronous mechanism).
  - The runtime calling an MCP `check_job` by itself.
  - Repeating alarms, and time notations (cron and the like).
  - Background work and alarms that span sessions.
  - Changes to gem-agent, lagent, or MCP servers.

### E.4 Development Plan

- Write the design (concept, detail, plan), pass one independent verification, and get approval before implementing (ADR-029). One more independent verification before the release.
- **Order of stages**:
  1. A (the notice path, alarms, the bound on chains). The slash commands cover seeing and cancelling alarms.
  2. B (background shell commands and their management). It uses the notice path from 1. The slash commands gain background work.

  1 may be released on its own.
- **Done when**:
  - Tests show:
    - A notice is delivered at once while waiting for input, and after the turn or the dialog otherwise, gathered into one turn. Part-written text is not erased.
    - A notice turn is not treated as the user's words (in the records, on screen, or in composing the prompt). Output from outside is wrapped.
    - At the bound on chains, no turn starts and notices are only shown on screen. A user input resets the count.
    - Background work starts with the same lanes, approval and policy as shell_exec. The upper time limit and the number running at once take effect.
    - No process tree is left after a stop or when the session ends (grandchildren and `setsid` escapees included). A reused pid never leads to stopping another process.
    - The tools are not visible in `-p` or to a worker's child.
    - `/clear` asks only when something is running, and keeps or stops it as answered (in both the TUI and plain).
    - The slash commands show the state of alarms and background work correctly, and cancelling or stopping through them has the same result as through the model's tools. The user's actions are made known to the model, and do not by themselves start a turn.
    - The three telemetry destinations receive events of the same form, carrying no command or memo text.
  - Checked on a real machine:
    - In the TUI, an asynchronous MCP job is waited for with an alarm, and `check_job` is called only once or a few times.
    - In the TUI, a long command runs in the background, and the model carries on after the notice that it ended. No process is left after the session ends.
    - A check using a paid model shows its cost first and gets consent before running.

### E.5 Decisions and open decisions

**Decisions (2026-12-06, by the user; the recommended options except E-Q7)**:

- **E-Q1 Scope**: put both A and B in this addendum, and build A first.
  - Not chosen: A only (long commands would stay on today's `nohup`).
- **E-Q2 Bound on chains**: bound the number of turns notices can start between user inputs, and make it configurable.
  - Not chosen: notices are only shown on screen and the user starts the turn (nothing progresses while the user is away); no bound.
- **E-Q3 Approval in notice turns**: today's approval as it is (auto in auto mode).
  - Not chosen: in a notice turn, refuse every operation that needs approval, and do it once the user is back.
- **E-Q4 How a background shell command starts**: an argument on shell_exec.
  - Not chosen: a separate tool (the protections would have to be copied into a second tool).
- **E-Q5 Lifetime**: when the session ends, stop background work and cancel alarms.
  - Not chosen: keep them across sessions.
- **E-Q6 Where they are offered**: the TUI and plain.
  - Not chosen: the TUI only.
- **E-Q7 On `/clear`**: if background work is running or an alarm has not yet fired, ask the user whether to stop it or let it continue (the user's option).
  - The recommendation was to keep them without asking and deliver notices to the new conversation. The other option was to stop and cancel them without asking.
  - The user's words were "running alarms". Background work also carries on from the earlier conversation, so I read it as covered by the same question.

**Dependencies (other repositories' decisions; not stages of this plan)**:

- Whether MCP servers (image-forge and others) add a waiting argument to `check_job` is each server's decision.
- Whether gem-usage-lens and agent-report read the new record kind and events is each one's decision.

**Departures and additions accepted in the design (2026-12-06, design §20.20; the user accepted them with the design's approval)**:

- **E-Q6 revised**: the tools are offered only in the TUI. E-Q6's premise (plain as an interactive form) was wrong. plain is the fallback when standard input or output is not a terminal, and it reads approval answers from the same standard input as the input; with a script as input, a notice turn's approval would read the script's next line as the answer. With this, E.4's "`/clear` … in both the TUI and plain" and `/jobs` in plain become TUI-only conditions.
- **After an interruption or failure**: no notice turn starts; notices go with the user's next input (a departure from E.2's "delivered after the turn ends").
- **`setsid` escapees**: only what the watch saw is stopped (a departure from E.4's completion condition).
- **Additions**: write-lane background work is stopped when the read-only ceiling comes into force. After nagent dies, the next interactive session's start stops background work whose owner is gone. In a notice-only turn, the operator's last text goes to the evaluation as an earlier turn's instruction (ADR-0004).

## Addendum F: taking the model settings out of the system settings (2026-12-08)

> Status: approved (2026-12-08). Decisions F-D1 to F-D3 and F-Q1 to F-Q8 were made by the user (F.5)
> Origin: the user's proposal and observations (2026-12-08), a reading of the code that loads the configuration (v0.11.0), and a comparison of the user's two configuration files (2026-12-08)

### F.1 Problem Statement

Today's `config.toml` holds two kinds of thing in one file.

- **How nagent behaves and what it may do**: approval, the sandbox, MCP, hooks, the display, telemetry.
- **Which models are used, and where the data is sent**: the backends (`[backend.<name>]`), the assignment of the four uses (`[model.<use>]`), and the named model sets (`[models.<set>.<use>]`).

Checked in the code and in the field (2026-12-08):

- **One thing has two notations, under different rules**: `[model.*]` and `[models.<set>.*]` are both an assignment of the four uses. The environment variables reach the first only, and the second is resolved against a copy of the backends taken before the environment is applied (design §14.2). The note shown when risk evaluation runs on kind=openai says `[model.risk]`, while in a child running on a set the table is `[models.<set>.risk]` (left open by the verification of design §21).
- **How a model is chosen differs by how nagent is run**: a worker's runbook and an intake perspective choose a set by name. An interactive session cannot choose a set, and swaps the whole configuration file (addendum B.3 left this out of scope: "today's `--config` is enough").
- **A model definition is closed inside one configuration file**: the backends and the assignment live in each `config.toml`. For two configuration files to use the same definition, the same tables are written in both. The worker reads the default configuration file only, so a set a runbook names has to be in that file, and is a different thing from the assignment of a session talking under another configuration file (what happened in addendum B.1).
- **Parts of the settings can be rewritten from outside**:
  - `--model` and `NAGENT_MODEL` replace the name of main's model only. The backend stays, so a local model's name is sent to Vertex when main's backend is Vertex.
  - `NAGENT_PROJECT`, `GOOGLE_CLOUD_PROJECT`, `NAGENT_LOCATION`, `GOOGLE_CLOUD_LOCATION`, `NAGENT_PROVIDER`, `NAGENT_BASE_URL`, `NAGENT_API_KEY` and `NAGENT_LLM_TRACE` rewrite keys of "the backend main points at". `NAGENT_REASONING_EFFORT` rewrites main's thinking level. This is the shape of the two predecessors, which had one backend each, fitted onto nagent, which can have several (design §2.4).
  - So what a variable rewrites moves with the configuration. Another use on the same backend moves with it. A variable of the other kind is not used, and a note says "set but not used".
  - The worker reads the configuration without the environment variables (design §14.3). The same file gives a session and the worker different results. To keep the environment from reaching a set, a copy of the backends from before the environment is kept beside them.
  - None of these variables was set in the user's environment (the names alone were looked for).
- **The system settings lean on the model settings**: where Cloud Logging's project is not written, main's backend's project is used, and failing that the one Vertex backend's (design §6.1). In the code this is the only place where a setting takes a value from a model's backend.

The user keeps the configuration for the cloud models and the one for the local models as two separate `config.toml` files. Compared, of the 35 keys outside the model settings, 2 differ in value and 5 are in one file only. This addendum does not remove that overlap (out of scope, F.3). It takes the model definitions out of the system settings, and brings them to one notation and one way of choosing.

### F.2 Functional Specification

- **Two kinds of file**:
  - **The system settings** (`config.toml`): everything it holds today except `[backend.*]`, `[model.*]` and `[models.*]`.
  - **A model settings file**: the backends and the assignment of the four uses. The keys are those of today's `[backend.<name>]` and `[model.<use>]`, and the rules of assignment (design §2.2) and the thinking levels (design §2.3) do not change. The tables' names and shape are left to the design.
  - A model settings file is complete in itself. A backend the assignment points at is written in the same file. Nothing is taken from another model settings file or from `config.toml`.
- **`config.toml` names a model settings file**:
  - A name takes lowercase letters, digits and `-`, at most 32 (as a set's name does today). The key's name is left to the design. A model settings file is `models/<name>.toml` beside the configuration file (F-Q4). When no name is written, the start is an error that lists the names that are there (F-Q5).
  - A named file that is not there, cannot be read or does not resolve is an error at the start. Nothing falls back to another file.
  - There can be several `config.toml` files and several model settings files. Several `config.toml` files can name the same model settings file.
- **Runbooks and perspectives**:
  - A runbook's `model_set` and an intake perspective's `model_set` name a model settings file. What is accepted is a name present where the configuration the worker reads (the default configuration file) keeps them, and the reserved name `default`. `default` means the model settings file the worker's configuration names. No model settings file may be named `default`.
  - `[models.<set>.*]` goes away.
  - Unchanged: the destinations in a runbook's fingerprint (design §14.5); a child not running on model settings whose destinations differ from those the worker loaded (design §14.6); binding a run to what the operator confirmed (design §14.13); never falling back from a backend that cannot be reached to another.
- **Rewriting from outside**: `--model` and the 10 environment variables listed in F.1 are removed. A removed `NAGENT_` variable that is set is an error at the start, naming the variable. `--thinking` and `/thinking` stay (F-Q1 to F-Q3).
- **Cloud Logging**: when it is enabled, `[telemetry.cloud_logging].project` is written. Without it the start is an error naming the key to write (F-D3). Changing the model settings file does not change where it writes.
- **Where the model cannot write**: the place of the model settings files joins the places the model cannot write (design §12.7), and so does that of a configuration file named with `--config`. A model that could rewrite them could change where the data is sent. A project's `.nagent.toml` cannot carry model settings, as now.
- **What is shown**:
  - The startup display and `/settings` show the model settings file's name and path. The display of each use's backend, model and thinking level (design §2.5) does not change.
  - The rendering before a save, the `/runbook` list and `nagent worker runbooks` show the name where they do today.
  - Whether the transcript header and the telemetry gain the name is left to the design.
- **A `config.toml` in the old shape**: one holding `[backend.*]`, `[model.*]` or `[models.*]` stops on the unknown-key error, pointing at the conversion command (the mechanism that answers gem-agent's `[telemetry]` today). What the conversion does is F-Q7.
- **`nagent import`**: what it writes from gem-agent's and lagent's configuration takes the new shape (`config.toml` and a model settings file).
- **`nagent trust`**: reads `config.toml` alone (design §22). Its answer does not change when the model settings file is absent or cannot be read.
- **Documents**: the manual, the configuration reference, the example configuration, the migration guide, the CHANGELOG.

### F.3 Design Decisions

- **The files are divided by what they decide** (F-D1): `config.toml` decides how nagent behaves and what it may do. A model settings file decides which models are used and where the data is sent. An operator who wants other behaviour swaps `config.toml`; one who wants other models changes the name `config.toml` holds.
- **A model settings file holds all four uses**: a switch is always whole. A switch in which main alone moves to another backend, and risk evaluation and the summary stay on the old one, does not happen.
- **Complete in itself**: the same backend is then written in several model settings files, and in exchange one file says every place the data is sent. Today's sets follow the same rule (design §14.2).
- **Nothing is rewritten from outside**: the files alone decide the models. The same file gives a session and the worker the same assignment. An environment variable is not on the screen, so a forgotten one no longer changes where the data is sent. `GOOGLE_VERTEX_BASE_URL`, which the Vertex SDK reads by itself, stops nagent too when it is set (F-Q2).
- **Against decision B-Q1 of addendum B**: B-Q1 did not choose giving `[worker]` a configuration file for the children. The reason was that a whole configuration, with the sandbox, the approval policy and the hooks, would be in another file. A model settings file holds the models only, so the reason does not apply. Choosing per runbook, and the binding of the destinations to approval, stay as they are.
- **Earlier decisions this revises**:
  - Where "backend profiles" are written, in §2 Configuration. The prefix `NAGENT_` stays for the environment variables; those of the model settings are removed (F-Q2).
  - Addendum B.2's "the configuration can hold sets of models with names", and B.3's out-of-scope item "a flag to choose a set in an interactive session (today's `--config` is enough)". An interactive session chooses a model settings file by the same name. Where it is chosen is `config.toml`.
  - Design §2.1, §2.2, §2.4, §6.1, §14.2 and §14.3, and decision Q14-5b (Cloud Logging follows `[model.*]`).
  - Making an implicit kind=vertex profile from the environment variables alone when no profile is written (design §2.2; kept for upward compatibility with gem-agent).
- **Out of scope**:
  - Changing a system setting, such as the MCP servers shown from the start, along with the model (F-D2). To change it, swap `config.toml`.
  - A way for several `config.toml` files to share system settings. To change the model alone under the same system settings, keep another `config.toml` that differs in the name it holds (F-Q1).
  - A layer that names models one by one (a model catalog). The model settings file is the unit that has a name.
  - Switching the model settings file in the middle of a session.
  - A way to replace a model's name alone for one run.

### F.4 Development Plan

- Write the design (concept, detail, plan), put it through one independent verification, and implement after approval (ADR-029). One independent verification before the release.
- This is a breaking change to the shape of the configuration. It takes a 0.x minor version, and the CHANGELOG and the migration guide say so. There is a public release and a Homebrew tap, so it is handled as if others than the operator use it.
- **Done when**:
  - Tests hold that:
    - the four uses resolve from the model settings file `config.toml` names; a file that is not there, cannot be read or does not resolve stops with an error, and nothing falls back to another file;
    - two `config.toml` files can name the same model settings file;
    - a `config.toml` in the old shape stops with an error that says how to fix it;
    - `model_set` in a runbook and in a perspective names a model settings file, and `default` is the one the worker's configuration names;
    - with the same names and the same destinations, a runbook's fingerprint is the same before and after the migration, and no approved, waiting entry goes back to review (F-Q8);
    - the assignment does not change when the environment variables of F.1 are set; a session and the worker get the same assignment from the same file;
    - Cloud Logging enabled without a project stops with an error; changing the model settings file does not change where it writes;
    - the model cannot write where the model settings files are (the default place, and that of a configuration file named with `--config`);
    - the files the conversion writes resolve to the same assignment and the same destinations as before it; the text it does not move (comments included) is unchanged;
    - `nagent trust` answers the same without a model settings file.
  - Checked on the real machine:
    - the user's two configuration files are migrated, and each of the cloud and the local one starts with the same assignment on the startup display as before the migration;
    - the worker under launchd loads the migrated configuration (`nagent worker runbooks`);
    - a check that uses a paid model shows its cost and gets consent before it runs.

### F.5 Decisions and open decisions

**Decisions (2026-12-08, by the user)**:

- **F-D1 The division** (the user's proposal): the model settings go in a model settings file. The system settings go in `config.toml`. `config.toml` names a model settings file. There can be several of each.
  - Not chosen (each was mine): a profile that names a set of the four uses, chosen with `--model`; a profile that says "the other uses when this is main"; a catalog that names models one by one, with the configuration naming an entry.
- **F-D2 Nothing changes MCP along with the model**: in the user's two configuration files the MCP servers shown from the start differ because the local model's preprocessing is slow on that machine, which is not a property of the model. To change it, swap `config.toml`.
  - Not chosen (mine): letting a profile say which MCP servers are shown from the start.
- **F-D3 Cloud Logging's project**: written as a key of the logging settings. Today it merely happens to point at main's project.

**Decisions (2026-12-08, by the user; each the recommended option)**:

- **F-Q1 `--model`**: removed. One rule remains: the model settings file `config.toml` names decides the models. To change the model alone under the same system settings, keep another `config.toml` that differs in the name it holds.
  - Not chosen: making it a flag that chooses a model settings file by name for one run. It chooses a whole file, so it rewrites no key, and one `config.toml` is enough. Adding it later breaks nothing, so it can be added once it is known to be needed.
- **F-Q2 The environment variables**: all 10 listed in F.1 are removed.
  - An API key is written in the model settings file's `api_key_file` or `api_key`. Starting from the environment variables alone, with no configuration file, goes away.
  - A removed `NAGENT_` variable that is set is an error at the start, naming the variable. Ignoring it silently would send the data of an operator who pointed nagent at a local server with that variable to the configuration's destination. A `GOOGLE_CLOUD_` variable belongs to other tools, and is not read, without a word.
  - `GOOGLE_VERTEX_BASE_URL` is not among the 10 of F.1. nagent does not read it, but the Vertex SDK uses it as the destination. When it is set, making a Vertex client is an error that names the variable (found by the verification of design §23, and added on 2026-12-08).
    - Not chosen: leaving it silently unread (whoever set it cannot tell why it has no effect); leaving it as it is and correcting the sentence in F.3 (in an interactive session a forgotten variable could still change where the data is sent).
  - `NAGENT_STATE_DIR` and `NAGENT_MCP_STDERR` are not about models, and stay.
  - Not chosen: adding one environment variable that chooses a model settings file by name (it is not on the screen, and it does not reach the worker).
- **F-Q3 Adjusting the thinking level**: `--thinking` and `/thinking` stay. They are a dial turned during a session, and change neither the model nor the destination. `NAGENT_REASONING_EFFORT` is removed.
  - Not chosen: removing `--thinking` too, so that the model settings file alone decides the thinking level.
- **F-Q4 Where the files are and how they are named**: by name, read from `models/<name>.toml` beside the configuration file. A runbook can use the same name. One folder is the place to protect.
  - Not chosen: by path. The place is free, but a runbook cannot name a file the same way, and there is no one place to protect.
- **F-Q5 When `config.toml` writes no name**: an error at the start, listing the names that are there.
  - Not chosen: using the file when there is exactly one. This is the shape of today's "the only profile is used", but the start stops as soon as a second file is put there.
- **F-Q6 Giving out the models in common use**: model settings files are given out as examples. Nothing is built into the binary. The backends (a project, a base URL) differ per operator, so the binary cannot carry a model settings file that is complete.
  - The user had proposed carrying the models mainly used as a standard catalog (2026-12-08). F-D1 leaves no catalog layer, so the proposal was read into this form.
  - Not chosen: carrying model names in the binary. That revises nagent's rule that model names come from the configuration and are never built in.
- **F-Q7 Migration**: the old shape is not read; the start stops and points at a conversion command.
  - The conversion moves `[backend.*]` and `[model.*]` into one model settings file, and each `[models.<set>.*]` into a model settings file of its own (named as the set is). It removes those tables from `config.toml` and writes the name. Where Cloud Logging is enabled and no project is written, it writes the project that follows today. It shows what it will write and asks before writing. The original file is kept.
  - Not chosen: reading the old shape too for a while (the two notations exist side by side again, and a rule is needed for when both are written). No conversion, the guide only.
- **F-Q8 The runbook key's name, `model_set`**: kept. What it names becomes a model settings file; a runbook's text does not change, and neither does its fingerprint.
  - Not chosen: renaming it. Every runbook's fingerprint changes once, and approved, waiting entries go back to review.

**Dependencies (decisions of other repositories; not steps of this plan)**:

- If the transcript header gains the model settings file's name, whether gem-usage-lens and agent-report read it is theirs to decide.

## Addendum G: running the risk evaluation's two judgments at once (2026-12-09)

> Status: approved (2026-12-10). Decisions G-Q1 to G-Q4 were made by the user (G.5)
> Origin: a reading of the field agent-report (v0.6.0, which reads addendum D's records), and the user's question "should the way the risk evaluator is fitted in be reconsidered?" (2026-12-09)

### G.1 Problem Statement

In auto-approve mode, a call that the rule tier does not settle (an MCP tool, a command in the `write` lane, and so on) is reviewed by a separate model call. The review is a composition of two judgments (the form carried over from gem-agent ADR-0081 §1; the code is `decideAutoLadder` in `internal/agent/autoapprove.go`).

- The first: a judgment shown no context from the conversation.
- The second: a judgment shown the request the operator typed, and the read-only mode.
- The call runs only when both approve and both confidences are at or above the threshold.
- When the first does not approve, the second is not run.

The two run one after the other, so waiting for a review takes the sum of the two judgments' times.

What the field records showed (the numbers are a third party's, so only proportions are written here):

- In about 97% of reviews the first approved and the second ran too. About 2.5% ended at the first.
- About 90% of one judgment's time was the time until the first part of the response arrived (median).
- The total time of reviews is about a fifth of the total time of the main model's calls.
- Of the wait for an MCP call (median), the server's run was about a tenth. Most of the rest is likely the review. The records separate "waiting" from "running", but do not tie a review's time to each call, so this is an estimate.
- The review's cost is small (about 1% of the main model's, in input tokens). The problem is the waiting.

The two judgments do not see each other's answers. The second's input does not contain the first's answer (checked in the code: the input `evaluateRisk` builds). They run in order so that the second call is saved when the first does not approve. That is not what the composition's property (context can remove an approval but never create one) rests on. The property holds by how the two answers are joined (gem-agent ADR-0081 §3).

### G.2 Functional Specification

- **Start both at once**: for a call that needs a review by the model, start the first and the second judgment at the same time.
- **The join does not change**: approve only when both approve and both confidences are at or above the threshold.
- **When the first does not approve**: decide at that moment. The second's answer is not used. A second still running is cut off (G-Q1).
- **What the operator sees is the same as when the two run in order**:
  - The decision to approve or escalate.
  - The reason shown on screen and in the approval dialog: the first's reason when the first does not approve; the second's reason when the first approves and the second does not.
  - The fields of the `auto_decision` record.
  - How a failed review itself is handled:
    - A failure of the first escalates as a failure and is announced, as now.
    - When the first approves and the second fails, as now.
    - A failure of the second when the first did not approve would never have happened in order, so it enters neither the decision nor the notice (G-Q2).
- **What remains different**: when the first does not approve, the second call runs until it is cut off. The usage records and the telemetry keep what ran. How a cut-off call is recorded is decided in the design.
- **Cancelling**: the operator's interruption reaches both judgments. As now, an interruption is not announced as a failure.
- **Scope**: everywhere a review runs today. The intake evaluators (design §15) are a separate mechanism and do not change.
- **Backends**: both kind=vertex and kind=openai. On a local kind=openai server, however, two requests sent at once may be no faster, or slower. Measured before implementation, then decided (G-Q3).

### G.3 Design Decisions

- **Only the waiting changes, never the judgment**: the inputs, the prompts, the join and the threshold do not change. Nor does the rule tier, or keeping memory writes and operator-only operations away from the model. The guarantee of gem-agent ADR-0081 §2 (context can only strip an approval) holds by the join, so it does not change either.
- **Gem-agent ADR-0081 §1's "the aligned round does not run" is amended**: that section says the second is not run when the first escalates. This addendum changes it to: the second is started, and its answer is not used. Written as a nagent ADR before implementation.
- **The trade with cost**: what grows is only the second call where the first does not approve (about 2.5% in the field). A review's cost is about 1% of the main model's, so the growth is negligible overall.
- **No setting to go back to the order** (G-Q4): the results are the same, so there is no reason to switch.
- **Out of scope**:
  - Reviewing several calls in one response together, at once. The effect is large, but it needs a design for judging again after the operator answers partway (`a` in a dialog, lifting read-only). Decided separately, after this addendum ships and the field numbers are seen.
  - Remembering the first judgment within a session by tool name and arguments. Gem-agent ADR-0081 §1 says it can be done.
  - Changing the judging model or its thinking level. That touches the judgment's quality.
  - Skipping the review for tools that only read. The operator decides that today with `"never"` in `[approval.tools]`. Nothing is skipped on an MCP server's own description.
  - The intake evaluators (design §15).
  - Changes to gem-agent and lagent.

### G.4 Development Plan

- Write the design (concept, detail, plan), take one independent verification, and implement after approval (ADR-029). Write the nagent ADR before implementation. One independent verification before release.
- **Measured before implementation** (G-Q3): on a local kind=openai server, compare the time of sending two review requests at once with sending them in order. If a paid model is used for a measurement, show the cost before running and get consent.
- **Done when**:
  - The tests confirm:
    - The two start at once: with a fake client, the second request arrives before the first answer is returned.
    - For the four combinations of approve and not, and at the edge of the confidence threshold, the decision, the reason and the `auto_decision` record are the same as when run in order.
    - When the first does not approve, the second is cut off, and its answer and its failure enter neither the decision nor the notice.
    - A failure of the first, a failure of the second after the first approved, and the operator's interruption each give the same result as now.
    - Memory writes and operator-only operations never call the model (as now).
    - Mutations: making the join "approve if either approves", using the second's answer after the first did not approve, and removing the cut-off each make a test fail.
  - Confirmed on a real machine: run a session where reviews happen on the development machine, and see in addendum D's call-time records that waiting for a review shrank from "the sum of the two" to "the longer of the two". The effect in the field is seen in the next field agent-report.

### G.5 Decisions

**Decisions (2026-12-10, by the user; each the recommended option)**:

- **G-Q1 The second, when the first does not approve**: cut it off. Nothing waits for an answer that will not be used, and no tokens are paid for it.
  - Not chosen: let it finish and throw the answer away. The build is a little simpler, but the whole of an unused call is paid.
- **G-Q2 A failure of the second at that time**: it enters neither the decision nor the notice. The call would not have happened in order, so what the operator sees stays as now.
  - Not chosen: announce it. A misconfigured judge is announced by the first's failure as well, so announcing it here tells nothing new.
- **G-Q3 A local kind=openai server**: measure before implementation, and if sending at once is slower, kind=openai keeps running the two in order, as now.
  - Not chosen: make every backend run them at once without measuring. If the local server handles one request at a time, the wait does not shrink and the cut-off second is a loss.
- **G-Q4 A setting to go back to the order**: none. The results are the same, so there is no reason to switch, and the settings do not grow.
  - Not chosen: put a switch in `[approval]` or elsewhere.

**Dependencies (other repositories' decisions, not steps of this plan)**:

- agent-report counts the risk calls and their times as now. If the form of a cut-off call's record changes, whether to read it is agent-report's decision.

## Addendum H: giving a session a title, and showing it in the terminal's window title (2026-12-10)

> Status: approved (2026-12-10). Decisions H-Q1 to H-Q8 were made by the user (H.5). H-Q8 (the footer) was added after the measurement
> Origin: the user's proposal "a way to give a session a name (title), and to show that title in the terminal's window title as well" (2026-12-10)

### H.1 Problem Statement

- Today the only way to tell sessions apart is the clipped first message shown in the `nagent sessions` listing. The id does not carry the start time (gem-agent ADR-0071 §1).
- The first message does not always say what the conversation turned into. An opening such as "carry on from earlier" gives nothing to pick it out of the listing by.
- With several nagent sessions running side by side in terminal windows or tabs, which window holds which work cannot be told without looking inside. The window title is whatever the terminal sets (the shell or the command name).
- nagent removes the control characters that change the window title from the model's answers and from tool results (gem-agent ADR-0093). Only the runtime's own bytes can change the window title.

### H.2 Functional Specification

- **Title**: an interactive session (TUI and plain) has a one-line title. The title is kept in the transcript and carries over a resume.
- **Set by hand**:
  - `/title <text>` changes it. `/title` alone shows the current title.
  - `--title <text>` at startup sets it from the start. With `--resume` or `--continue`, it changes the resumed session's title.
  - `--title` together with `-p` is refused (H-Q3). An empty `--title` is refused too (as `--config` is).
- **Set automatically** (H-Q1): in a session with no title, the model gives it a short title after the first turn ends.
  - It uses the `summary` use's model (the same as main when not written). No new destination is added.
  - The operator does not wait for it. It runs after the turn has ended, and the conversation goes on if it fails.
  - A title set by hand is never overwritten automatically. An automatic title can be changed by hand.
  - It is done once per session.
  - What is sent to the model (H-Q7), and how a failure is shown, are decided in the design.
  - The usage record keeps it as a titling call (so that addendum D's records can count it).
- **Listing** (H-Q4): `nagent sessions` shows a session's title in place of the clipped first message when it has one. A session without a title shows the clipped message as now. Resuming is by id as now; the title is not looked up.
- **Footer** (H-Q8): the TUI's footer shows the title. It is always shown when there is one, with no setting, and not shown while there is none. How it is cut when the width is short, and where it sits among the other items, are decided in the design. plain has no footer today, and none is made.
- **Window title** (H-Q2): only when enabled in the settings, the session's title is shown in the terminal's window title.
  - Its text is the operator's or the model's, so the characters that drive the terminal (gem-agent ADR-0093's set), newlines and tabs are removed and the length is cut before it is written.
  - It is rewritten each time the title changes.
  - On exit the previous title is restored. Whether the way to restore it works in Terminal.app, iTerm2 and tmux is measured on real machines before the design (ADR-023). What is left behind in a terminal that cannot restore it is decided in the design after the measurement.
  - Nothing is written when the output is not a terminal.
- **Sessions out of scope**: `-p` and the worker's children are recorded as now (H-Q3). The `[-p]` and `[worker]` marks in the listing stay as now.

### H.3 Design Decisions

- **The title is appended to the transcript**: the transcript is an append-only file, and its first record (the header) is written at the start. The title is added as a new kind of record, and the last one counts. The header is not rewritten.
- **The title's text is treated as text from outside**: an automatic title is text the model wrote, so like any other answer it is made inert before it reaches the terminal. A title set by hand goes the same way. Two ways would leave a gap in one of them. The footer and the window title go through the same inerting.
- **The title is seen in the footer; the window title is an addition** (H-Q8): the footer stays inside nagent's screen, has no problem of restoring a previous title, and looks the same in every terminal and under tmux. The window title is added by a setting, for an operator who wants to tell windows apart from outside them (tabs, switching windows).
- **The window title is not shown by default** (H-Q2): whether the previous title can be restored on exit differs by terminal. If it cannot, nagent leaves the operator's terminal title rewritten.
- **Automatic titling adds one model call**: on the summary use, once per session. Its input is limited to the first exchange. A setting turns it off (H-Q6).
- **Out of scope**:
  - Titles for `-p` and the worker's children (H-Q3). Naming a worker's child after its runbook is not taken up either.
  - Resuming by title (H-Q4). Filtering or searching the listing by title.
  - Showing state (thinking, waiting for approval) in the window title. Waiting for approval is already announced by `[tui].notify` (gem-agent ADR-0104).
  - Making titles for the old two runtimes' records in `nagent import`.
  - Changes to gem-agent and lagent.

### H.4 Development Plan

- Write the design (conceptual, detailed, plan), put it through one independent verification, and get approval before implementation (ADR-029). Points that need a decision go into a nagent ADR before implementation. One independent verification before the release.
- **Measured before the design**: in Terminal.app, iTerm2 and tmux (inside Terminal.app and iTerm2), confirm the following.
  - Whether OSC 2 writes the title.
  - Whether xterm's title save and restore (CSI 22;2 t and CSI 23;2 t) brings back the previous title.
  - In tmux, whether the title reaches the outer window depends on the `set-titles` setting. Measure with the default settings.
- **Done when**:
  - The tests confirm:
    - A title set with `/title` or `--title` is kept in the transcript and carries over a resume. `--title` together with `-p`, and an empty `--title`, are refused.
    - An automatic title is set once, after the first turn, in a session with no title. It does not overwrite a title set by hand. The conversation goes on when it fails. With the setting off, the model is not called.
    - The listing shows the title, and the clipped message for a session without one.
    - The footer shows the title, shows it again when it changes, and shows nothing while there is none. A title with control characters puts no control characters in the footer.
    - Given a title with control characters and newlines (a fake model answer), what is written as the window title is a single title sequence with no control characters in its text. Nothing is written when the setting is off, or when the output is not a terminal.
    - Mutations: removing the inerting, and letting the automatic title overwrite one set by hand, each make a test fail.
  - Confirmed on a real machine: in the measured terminals, the title appears and, where it can be restored, the previous title comes back on exit.

### H.5 Decisions

**Decisions (2026-12-10, by the user)**:

- **H-Q1 How a title is set**: by hand, and automatically when there is none.
  - The recommendation was "by hand only": it adds no model call and puts no model text in the terminal's title. The user chose automatic titling as well. The model text that reaches the title is handled by H.3's inerting.
  - Not chosen: by hand only. Automatic only (no way to correct it by hand).
- **H-Q2 Window title**: shown only when enabled in the settings. The recommended option.
  - Not chosen: shown by default, with a setting to turn it off.
- **H-Q3 Scope**: interactive sessions only. The recommended option.
  - Not chosen: add `--title` to `-p`, and title a worker's child with its runbook's name.
- **H-Q4 Resume**: shown in the listing only. The recommended option.
  - Not chosen: let `--resume` take a title. It needs a rule for when several sessions share a title.

**Decisions at approval (2026-12-10, by the user; each the recommended option)**:

- **H-Q5 A way to clear the title**: none. Changing it is enough. Clearing it would bring the listing back to the clipped message, but automatic titling happens once, so no title would come after.
  - Not chosen: let `/title` clear it.
- **H-Q6 A setting that turns automatic titling off**: yes, on by default. It is for an operator who wants to spare a local model the extra call.
  - Not chosen: no setting.
- **H-Q7 What automatic titling sends**: the first message and the beginning of the first answer (the length is decided in the design). The first message alone gives no title in H.1's "carry on from earlier" case.
  - Not chosen: the first message only.

**Decision after the measurement (2026-12-10, by the user; the recommended option)**:

- **H-Q8 Where the title is shown**: always in the TUI's footer, and in the window title only when enabled in the settings, as H-Q2 says. The measurement found that Terminal.app cannot restore the previous title, and that ending without restoring leaves the title in every terminal (`docs/en/work/measurements-addendumH-2026-12-10.md`). The user asked whether the footer would be better than the window title.
  - Not chosen: the footer only (dropping the window title). The problem of restoring a previous title would go, but windows could not be told apart in tabs or when switching windows.

**Dependencies (other repositories' decisions, not steps of this plan)**:

- agent-report and gem-usage-lens read transcripts. Whether they read the new kind of record and the usage of the titling call, and how they count them, is each repository's decision.

## Addendum I: starting a runbook now, on a call from outside (2026-12-12)

> Status: approved (2026-12-12). Decisions I-Q1 to I-Q7 were made by the user (I.5)
> Origin: the user's proposal "consider a way to fire autonomous runs not only by the timer but by a call command from outside. If a trigger can come from the CLI, external scripts can make up general-purpose triggers" (2026-12-12)

### I.1 Problem Statement

- What makes the worker start a runbook is only time (`cron`, `every`) and state (idle, a task waiting in the ledger) (design §10.4, §11.11). There is no way to tell it from outside to start one now.
- So to act on something that happens outside (a file arrives, a mail comes in, another job ends, a webhook comes), the only way is to run a discovery runbook at a short interval and have it go and look.
  - A short interval calls the model on runs where nothing happened, and eats the day's budget (`daily_runs`, `daily_tokens`).
  - A long interval delays the action after the event.
- The tools that watch for events are already there, in the OS and around it (cron, launchd's `WatchPaths`, folder actions, Shortcuts, mail rules, the operator's own scripts and webhook receivers). With one way to call nagent from them, what starts a runbook can be widened to anything without building the watching into nagent.
- Operating the worker is already done from the CLI. `pause`, `resume` and `stop` write `worker/desired`, `reload` writes `worker/reload`, and each tells the worker with `SIGUSR1` (design §10.3, §11.12). A call from outside can be made by adding one more kind to this path.

### I.2 Functional Specification

- **The call command**: `nagent worker fire <runbook>` asks the worker to start the named runbook now (I-Q1).
  - All the outside says is "now". What to do is fixed in the runbook. There is no way to pass content (text or a file) along with it (I-Q1).
  - The started runbook fetches what happened outside with the tools it declares. For a discovery runbook, what it finds goes through today's intake evaluation (design §15) into the ledger.
- **Which runbooks can be called** (I-Q2):
  - Only a runbook whose declaration has `external = true` under `[trigger]` can be called. By default none can.
  - It can be written in `discovery` and `task`. It cannot be written in `idle` (idle is a trigger by state, not something to call from outside).
  - `discovery` now requires exactly one of `cron` or `every`. With `external = true`, a discovery that starts only on a call from outside, with no time, can be written too.
  - `task` puts a body-only entry into the ledger as `queued`, as it does on time (there is no ingested text, so it does not pass through `review`; design §11.10).
- **Treated as a time fire is**: a call from outside does not take its own path to the start. A runbook not confirmed does not run (design §14.13), the day's budget and the breaker apply (design §16), limits such as `max_awake` apply, and there is one child slot — all as on a time fire.
- **A call while it runs** (I-Q3): a call that comes while the same runbook is still running is held, one only, and the runbook is started once after it ends. Calls that come while one is held are folded into it.
- **When a call cannot be taken** (I-Q4): in these cases nothing is left behind, and the CLI says why and exits with a non-zero code, so the calling script knows the call was not taken.
  - the worker is not registered, not running, or not responding
  - it is `stopped` or `paused`, or the breaker has tripped
  - the named runbook does not exist, is invalid, is not confirmed, or does not have `external = true`
  - the day's budget is spent
- **A limit on the interval** (I-Q5): a runbook with `external = true` must declare a minimum interval (`min_interval`). A call that comes before the interval has passed since the last start is folded into I-Q3's held call and started after the interval.
- **Waiting for the result** (I-Q6): with `--wait`, the command waits until the run it started ends and returns the end state (done, failed, stopped) as its exit code. `--timeout` sets how long it waits at most. Text the model wrote is not printed (untrusted text is not passed to the calling script). Only the run's id and state are printed.
- **The caller's tag** (I-Q7): with `--source <label>`, the caller can attach a short label. It is kept in the telemetry and in `status`'s recent fires, and is not passed to the child.
- **Where a signal does not arrive**: from ssh or cron, whether `launchctl kill gui/<uid>/…` arrives is not known (measured in I.4). Even without the signal, the worker reads calls on its 1-second tick. Today `reload` is read only on `SIGUSR1`, so calls are kept apart from it.
- **Who can call**: as with today's `pause` and `ledger approve`, "the same user, outside the sandbox".
  - A call is written into the state directory. The state directory is among the protected places (design §12.7, `internal/sandbox/protected.go`) and cannot be written from inside the sandbox. A worker's child is unattended, so it has no path where the operator approves each call either, and cannot start its own next run.
  - For the model of an interactive session to call it, it goes through the path where the operator approves each call.
  - MCP servers run outside the sandbox and can call it. This is the same level as today's operating commands (design §17).
- **Where it shows**: `nagent worker runbooks` marks the runbooks that can be called from outside. `status`'s recent fires show fires from outside with their labels. The TUI's `/worker` screen shows the same (design §12.9).
- **Telemetry**: `trigger.fired` gains the `kind` `external`. Calls not taken and calls folded are counted too. All of it is metadata only (RFP §2 Telemetry).

### I.3 Design Decisions

- **The entry is the CLI; the worker opens no port**: taking calls on a local port or a Unix socket means deciding afresh who can call. A local port can be reached from a child inside the sandbox too. With the CLI and a write into the state directory, who can call is the same as for today's operating commands, and the protected places stop the child as they are. Something that opens a door to the outside, such as a webhook, is the job of a receiver the operator places outside nagent, and that receiver calls `fire`.
- **A signal only, with no content** (I-Q1): taking content adds one more entrance for untrusted text. Today's only entrance is the discovery result, and that is where the evaluators (design §15) sit. With a signal only, outside data is fetched by the runbook's tools and comes in through today's entrance. A use that wants to pass content can be built as "the outside script writes a file → `fire` → a discovery runbook reads it".
- **The worker judges by its copy of the runbooks**: the CLI's check is there to tell the caller the reason early. The worker checks `external = true` in the runbook set it loaded before it starts anything. A call file written without the CLI does not start a runbook that does not declare it.
- **One held call** (I-Q3): most signals from outside mean "something changed", and looking once after the last one is enough. Dropping them misses changes that happened while the runbook ran. Queuing all of them lets a burst of calls run the same runbook on and on.
- **Return without leaving anything** (I-Q4): a call left behind that could not be taken would act on an old signal when the worker comes back. A signal means what it meant when it was sent, so if it cannot be taken then, it goes back to the caller to decide. The time fire's `catch_up` (making up once for what was missed) does not apply to calls from outside.
- **The minimum interval is required** (I-Q5): the day's budget belongs to the whole runbook set, so if a burst of calls lets one runbook spend it, the time fires of the other runbooks stop as well. An interval per runbook makes the declaration decide how much one runbook can use.
- **The tag is not passed to the child** (I-Q7): the label is text the caller writes, and passing it to the child puts it into the prompt. It is enough for telling fires apart in the records, so the child does not get it.
- **Out of scope**:
  - putting content into the ledger with the call (the option not chosen in I-Q1; if a use for it shows up, a separate addendum takes it).
  - the worker taking calls over HTTP or a socket. A webhook receiver.
  - calling an `idle` runbook from outside.
  - starting several runbooks with one call (the caller can call `fire` several times).
  - changes to gem-agent and lagent.

### I.4 Development Plan

- The design (concept, detailed design, plan) is written, goes through one independent verification, and is approved before implementation (ADR-029). Points that need a decision go into a nagent ADR before implementation. One independent verification is made before release.
- **To measure before the design** (ADR-023):
  - whether `launchctl kill SIGUSR1 gui/<uid>/jp.nlink.nagent.worker` arrives from a shell entered over ssh, from cron, and from another launchd job.
  - how a call looks when it comes in the 60 seconds after waking (design §10.4's handling of DarkWake), including whether a launchd `WatchPaths` job wakes in the middle of sleep.
- **Done when**:
  - tests confirm:
    - a runbook with `external = true` starts on `fire`, and `trigger.fired` with `kind = external` is recorded. A runbook that does not declare it, an `idle` runbook and a runbook not confirmed do not start. A call file written without the CLI does not start a runbook that does not declare it.
    - calls while it runs fold into one, started once after it ends. Calls within `min_interval` start once after the interval.
    - in each case of I-Q4, nothing is left behind and the exit code is non-zero.
    - `--wait` returns done, failed and stopped as exit codes and prints no text from the model. It returns on `--timeout`.
    - the `--source` label is kept in the records and does not enter the child's input.
    - without a signal, a call is read on the 1-second tick.
    - a call file cannot be written from inside the sandbox (the write lane).
    - mutations: removing the worker's check of `external`, and replacing the held call with a queue, each make a test fail.
  - on the real machine: a worker registered with launchd can be started by `fire` from a terminal, over ssh, and from cron.

### I.5 Decisions

**Decisions at approval (2026-12-12, by the user; each the recommended option)**:

- **I-Q1 The form of the call**: build a signal only (`fire`). The content is fetched by the runbook's tools, and no new entrance for untrusted text is added.
  - Options not chosen: build a call with content (`submit`; outside text goes into the ledger as `review` and through the evaluators) as well. Build only the call with content.
- **I-Q2 Which runbooks can be called**: only `discovery` and `task` runbooks that declare `[trigger].external = true`.
  - Option not chosen: every runbook with a time trigger can be called, with no declaration.
- **I-Q3 A call while it runs**: hold one and start once after it ends.
  - Options not chosen: drop it as for time and record `missed` (reason `previous_running`). Queue as many as come.
- **I-Q4 When a call cannot be taken**: leave nothing and exit with a non-zero code.
  - Option not chosen: leave the call and start it when the worker comes back or on `resume`.
- **I-Q5 Against a burst of calls**: make `min_interval` required, and fold calls within the interval into the held call.
  - Options not chosen: leave it to the day's budget and the breaker, with no new limit. Make `min_interval` optional.
- **I-Q6 Waiting for the result**: build `--wait` and `--timeout`, returning the end state as the exit code. The calling script can branch on the result.
  - Option not chosen: return at "taken", and see the result in `status` or the ledger.
- **I-Q7 The caller's tag**: build `--source`, kept in the records only.
  - Options not chosen: no tag. Pass the tag to the child too.

**Dependencies (other repositories' decisions; not steps of this plan)**:

- agent-report reads the telemetry's local log. Whether it reads the new `kind` of `trigger.fired`, and how it counts it, is agent-report's decision.

## Addendum J: giving nagent's own model how to write runbooks (2026-12-12)

> Status: approved (2026-12-12). J-Q1 to J-Q5 were approved. After J.4's measurement J-Q1 is withdrawn, and J-Q6 to J-Q9 were approved with the recommended options (J.5)
> Measurement: `work/measurements-addendumJ-2026-12-12.md`
> Origin: the user's proposal "nagent itself needs to know how to write runbooks for autonomous runs" (2026-12-12)

### J.1 Problem Statement

- In an interactive session the model drafts a runbook with three tools (design §12.3). What reaches the model is only this (confirmed in the code: `cmd/runbookdesk.go`):
  - The three tools' descriptions (one to three sentences each: "when asked to automate a job, call `runbook_options` first", "only what the job needs in `can`", "the operator decides the save").
  - `propose_runbook`'s input schema: the names of the items, and the values `kind` and `can` may take. No item has a description.
  - `runbook_options`' answer: the meanings of the `can` words, the list of MCP functions, the model sets, the runbooks there are now, and the daily limits.
- The system prompt mentions neither the worker nor runbooks (`cmd/prompt.go`). In a session without the drafting tools (a one-shot `-p` run, the REPL with piped standard input), the model knows nothing about runbooks.
- So the model is not told the following. The reference (`reference/worker.md`, from "The head" to "Discovery") has it:
  - The three kinds' roles and how they connect: a `discovery` finds work and hands it to the `task` runbooks in `feeds`; it goes through the evaluation at intake in the ledger and a `task` child does it. An `idle` runs when there is nothing else to do.
  - The triggers each kind may have, their forms and ranges: `cron`'s five fields, `every` at least 1 minute, `catch_up`, `idle_after`, and `external` needing `min_interval` (1 minute to 24 hours).
  - The ranges of `limits` and `budget` and how to size them; `[done].criteria` required for `task` and not allowed for `discovery`.
  - The body is the instructions an unattended child reads, which cannot ask a person. The child reports with `report_result` (`task`, `idle`) or `submit_task` (`discovery`), and `submit_task`'s `key` spots duplicates.
  - The tools a child cannot use (`ask_user` and others). A discovery runbook only reads and cannot name `mcp__<server>__*`.
  - What follows a save: saving confirms it; a new directory needs `nagent worker preflight`; what is discovered goes through evaluation and approval; a call from outside is `nagent worker fire`; without the worker installed, `nagent worker install` is needed.
- Today the model can only infer these from the errors `propose_runbook` returns. The errors catch mistakes of form (ranges, combinations) only; mistakes of meaning pass. Examples: the wrong kind, a body written as if for a conversation, completion criteria the child cannot check itself, an `external` with no caller.
- **A constraint on where it goes**: a tool's answer is delivered wrapped in a random tag as untrusted data, and the system prompt says first that it is not to be followed as instructions (`cmd/prompt.go`'s securityParagraph, gem-agent ADR-0001). A guide added to `runbook_options`' answer therefore reaches the model as text it must not follow. The only answer not wrapped is `load_skill`'s (gem-agent ADR-0010; reading only inside the skill directories the operator installed is what bounds the exception). Widening `InstructionTools` needs an ADR (`internal/agent/agent.go`).

### J.2 Functional Specification

- **The guide to writing**: nagent holds a guide to writing runbooks and gives it to the model that drafts (J-Q6). The guide is fixed text nagent wrote, with no text from outside in it.
- **A command to start drafting** (J-Q7): when the operator types `/runbook new <what to automate>`, the request goes to the model as a request to draft a runbook. nagent does not wait for the model to reach the drafting path by itself.
- **What the guide holds** (J-Q2):
  - The three kinds' roles, how they connect, and how to choose one.
  - The triggers each kind may have, their forms and ranges.
  - How to choose `can` and `tools` (only what the job needs; a discovery only reads), and the tools a child cannot use.
  - The ranges of `limits` and `budget` and how to size them; how to choose `model_set` (see the destinations in `runbook_options`).
  - How to write completion criteria: in a form the child can check where it runs.
  - How to write the body: instructions an unattended child reads, which cannot ask a person; what to return with the reporting tool; treating ingested text as data; for a discovery, `submit_task`'s `key`, `title` and `body`.
  - What follows a save: confirming, `preflight`, the ledger and the evaluation at intake, how to call with `fire` and its exit codes, `install`.
- **Ranges and numbers come from the code** (J-Q3): the ranges the guide gives (`max_awake` 1 minute to 4 hours, `min_interval` 1 minute to 24 hours, `max_tasks` 1 to 100 and so on) are made from the constants the checks use when a runbook is loaded. No number is written by hand.
- **A description for each item of `propose_runbook`**: each item of the input schema gets a one-line description (its meaning, the kinds it applies to, its range). The ranges come from the constants, as in J-Q3.
- **The worker's state now**: `runbook_options`' answer gains whether the worker is installed, running or paused. The model can say what the operator should do after a save.
- **Tools that cannot be used**: `runbook_options`' answer already tells, for each model set, the built-in tools a child cannot use (`web_search` and `web_fetch` on a set whose `kind` is not vertex; judged as the save's confirmation screen judges it, design §12.5 item 5). In the measurement the model passed over it, so `propose_runbook` refuses a draft that writes a built-in tool the named model set cannot offer (design §28.9; rewritten 2026-12-12).
- **A discovery and its task** (J-Q8): `propose_runbook` accepts, as a `feeds` target, a draft of the same session besides the set's runbooks. The save's check stays as now, on the set on disk: saving the discovery before its task is refused with "save #N first".
- **In which sessions** (J-Q4): the sessions that register the drafting tools (interactive at a terminal). Not to a worker's child (a child is refused the drafting tools; design §12.3).
- **Language**: the guide is in English, like the other tools' text. The model answers in the operator's language.
- **Size**: the guide has an upper bound on its length, checked by a test. The measured guide was about 9 KB (the bound is set in the design).

### J.3 Design Decisions

- **Give it by a trusted path**: the guide is not mixed into a wrapped tool answer (`runbook_options`). Mixed in, it contradicts the defence "do not follow tool answers": if the model follows the guide, it learns to loosen the defence; if it does not, the guide has no effect.
- **The guide goes in the tools' descriptions** (J-Q6's recommendation, revising J-Q1): a tool's description reaches the model as text nagent wrote, unwrapped. No new unwrapped tool is added, so the `InstructionTools` exception does not widen and no ADR is needed.
  - J-Q1's recommendation (an unwrapped tool of its own) is withdrawn: in the measurement it was read in none of 20 sessions. The guide in the descriptions scored best of the four arrangements (measurement §2.3 item 2).
  - In exchange, every request of a session with the drafting tools pays the guide's length (about 9 KB). On the measured model, the descriptions still gave fewer mistakes.
  - Text from outside, such as the MCP functions' descriptions, stays in `runbook_options`' wrapped answer as now.
- **The operator can start drafting** (J-Q7's recommendation): requests to "make it callable from cron" or "from launchd" never reached a runbook in any arrangement, and a paragraph in the system prompt saying they are runbooks changed nothing (measurement §2.3 item 3, §2.5 item 7). Since wording does not fix it, the operator gets a plain way to start. The path where the model reaches drafting by itself (as now) stays.
- **The per-field descriptions go in**: refused drafts fell from 60 to 4, and no session was refused over and over for one mistake (measurement §2.3 item 1).
- **A discovery and its task can be made in one session** (J-Q8's recommendation): now a discovery's `feeds` can name only a saved task, so in all 8 sessions that tried the pair the discovery was refused (measurement §2.3 item 4). Accepting the pair while it is drafts, and keeping only the order of the saves by the check, makes the operator's steps shorter than a guide saying "save the task first". Either way the operator decides each save one by one, so the protection is no weaker.
- **Numbers from the code** (J-Q3): numbers written by hand drift when the checks' constants change. Addendum I's implementation put a mistake into the reference by correcting a number by hand (the `10m0s` case).
- **Out of scope**:
  - Stronger checks of runbooks (catching mistakes of meaning by machine). If the measurement shows the guide is not enough, another addendum takes it up.
  - Making runbooks in sessions without the drafting tools.
  - Changes to gem-agent and lagent.

### J.4 Development Plan

- The design (concept, detail, plan) is written, goes through one independent verification, and is approved before implementation (ADR-029). The decision to add an unwrapped tool is written in a nagent ADR before the implementation. One independent verification runs before the release.
- **Measured before the design** (ADR-023): with a local model (LM Studio), drafts are made from real requests and their mistakes counted.
  - About 10 requests. Examples: label new issues every morning, summarize files that arrive in a folder, a call from cron, write a nightly report, clean up old branches when idle.
  - Three arrangements: as now, the guide given by the unwrapped tool, the guide in the tools' descriptions.
  - What is counted:
    - Mistakes of form: the times `propose_runbook` refused, and the rounds until it accepts.
    - Mistakes of meaning, by a scoring sheet decided beforehand for each request: the kind, the triggers, whether `can` is minimal, whether the child can check the completion criteria, whether the body reads unattended, `feeds`.
    - Whether the guide's tool was called before the draft.
    - The guide's length (tokens).
  - Cost: local models only; nothing is paid (J-Q5).
  - Result (2026-12-12): four arrangements (the three, plus a paragraph in the system prompt) were measured, ten requests each, twice. The results and the findings are in `work/measurements-addendumJ-2026-12-12.md`.
- **One more measurement before the design** (J-Q9): whether drafting started with `/runbook new` makes runbooks for the cron, launchd, idle and GitHub requests too, with the same ten requests and the same scoring sheet. The arrangement is the guide in the descriptions (the measurement's desc) plus the fixed preface the command sends. Local models only; nothing is paid.
- **Done when**:
  - Checked by tests:
    - Every item a runbook's head may hold, and every kind, appears in the guide.
    - The ranges in the guide and in `propose_runbook`'s descriptions match the checks' constants.
    - The guide is in the drafting tools' descriptions, and `runbook_options`' answer stays wrapped.
    - A session without the drafting tools gets no guide.
    - `/runbook new` sends the preface and the operator's request as one turn.
    - A discovery's draft can name a task's draft of the same session in `feeds`, and saving the discovery before the task is refused.
    - `runbook_options` returns, for each model set, the tools that cannot be used (a test there is). A draft writing a built-in tool the named model set cannot offer is refused.
    - The guide's length is within its bound.
    - `runbook_options` returns the worker's state.
    - Mutations: dropping one item from the guide, and changing a range's constant, each make a test fail.
  - Checked on the real machine: in the TUI, drafts made from requests have fewer mistakes of meaning, by the measurement's scoring sheet.

### J.5 Decisions

**Decisions at approval (2026-12-12, by the user; each the recommended option)**:

- **J-Q1 Where the guide goes**: add a tool that returns the guide alone, unwrapped (with an ADR).
  - Options not chosen: add it to `runbook_options`' answer (wrapped, contradicting the defence). Put it in the system prompt or the tools' descriptions (paid on every request). Make it a bundled skill (skills are what the operator installs; it would appear in the list and its name could collide).
  - If the measurement shows the model starts drafting without calling the guide's tool, the place is asked again in the design.
- **J-Q2 What the guide covers**: how to write a runbook, and what follows a save (confirming, `preflight`, the ledger and the evaluation, `fire`, `install`).
  - Option not chosen: how to write a runbook only.
- **J-Q3 Where the numbers come from**: the ranges are made from the checks' constants.
  - Option not chosen: written by hand and compared with the constants by a test.
- **J-Q4 Which sessions**: only the sessions that register the drafting tools.
  - Option not chosen: register the guide's tool alone in every session (so a one-shot run or the piped REPL can answer when asked).
- **J-Q5 The model measured**: local models only (nothing is paid).
  - Option not chosen: measure on Gemini too (the cost estimated and told before running).

**Revision after the measurement (2026-12-12, by the user; each approved with the recommended option)**:

- **J-Q1 is withdrawn**: its condition ("if the measurement shows the model starts drafting without calling the guide's tool, the place is asked again in the design") was met: the guide's tool was read in none of 20 sessions. J-Q6 replaces it.
- **J-Q6 Where the guide goes** (recommended): in the drafting tools' descriptions (`runbook_options`' description). No unwrapped tool is added, and no ADR is needed.
  - Option: in the system prompt (only in sessions with the drafting tools). Not measured.
  - Option: given only when drafting is started with `/runbook new`. Ordinary requests stay light, but a model that reaches drafting by itself has no guide.
- **J-Q7 A command to start drafting** (recommended): add `/runbook new <what to automate>`. The path where the model reaches drafting by itself stays.
  - Option: do not add it. Requests to be called from cron or launchd stay without a runbook.
- **J-Q8 A discovery and its task** (recommended): `propose_runbook` accepts a draft of the same session as a `feeds` target, and the order of the saves is kept by the save's check.
  - Option: only write "save the task first" in the guide; the operator saves, then asks again for the discovery's draft.
- **J-Q9 One more measurement** (recommended): before the design, measure the same ten requests with `/runbook new`'s preface (a local model; nothing is paid).
  - Option: go to the design without measuring, and look at it in the real-machine check.
- J-Q2 to J-Q5 are unchanged.

**Dependencies (other repositories' decisions; not steps of this plan)**: none.

## Addendum K: passing reference data with a call from outside (2026-12-16)

> Status: approved (2026-12-16). Decisions K-Q1 to K-Q8 were made by the user (K.5)
> Origin: the user's proposal "a call from outside only names a runbook; nothing like a parameter can be passed, as a defence. That is a little too strict, and I want to be able to hand over reference data" (2026-12-16), followed by "with this form, the way of writing runbooks that we teach the model needs correcting too" (the same day)
> Measurement: `work/measurements-addendumK-2026-12-16.md`, `work/measurements-addendumK-drafts-2026-12-16.md`
> Decisions it revises: addendum I's I-Q1 (a signal only), and nagent ADR-0007's decisions 2 (a signal with no content) and 4 (held calls live only in the worker)

### K.1 Problem Statement

- A call from outside (`nagent worker fire`) says only the runbook's name, the time and the caller's tag (addendum I, I-Q1). For work whose material differs with each event, such as "label issue 123" or "draft a reply to this mail", the caller cannot hand the child the material it already knows.
- Addendum I said such a use can be built as "the outside script writes a file → `fire` → the runbook reads it". That form has two difficulties.
  - **Mix-ups**: calls that come while the runbook runs, or within the minimum interval, are folded into one (I-Q3, I-Q5). If the script writes to one fixed file name, the next call overwrites the file before the runbook reads it. To avoid that, both the caller and the runbook have to build an inbox directory and a mark for what has been handled.
  - **It protects nothing more**: I-Q1's reason was "no new entrance for untrusted text". But when a `task` with `external = true` reads that file with its own tools (`read_file` and others), the outside text reaches a child that can write without going through the evaluation at intake (design §15). Today's specification allows this form (confirmed in the code: the entry of a `task` called from outside is `Timed`, so `Reviewed()` is true and it passes no review; `internal/worker/dispatch.go`, `internal/ledger/ledger.go`).
- The danger of untrusted text differs between two cases, which I-Q1 refused without telling them apart.
  - **Passed as a request**: the outside text decides what to do. A discovery's result in the ledger is this, and the evaluation at intake is there for it.
  - **Passed as reference data**: the runbook decides what to do, and the outside text is its material. It stands where a file or a web page the runbook reads with its tools stands.
- The receiving end is already there. A child's standard input is wrapped in the same random tag as tool results and delivered as untrusted data (confirmed in the code: `AttachData` in `cmd/frontends.go`, `wrapToolMessages` in `internal/agent/agent.go`). It does not enter the approval judgment as the operator's instruction.
- **What the model is taught about writing runbooks follows today's specification too** (addendum J). The guide spends a section on "calls from outside carry no data; there is no flag that hands over data" (section 3 of `cmd/runbookguide.go`, and the description of `trigger.external`). Adding the feature alone would make the guide wrong.
  - In addendum J's measurement, the model told the operator to use a `--data` that does not exist, and wrote a body that expects a file path to arrive by `--source` (measurement §2.6 item 9). The model tends to write runbooks as if material could be passed (seen in two sessions only).

### K.2 Functional Specification

**The declaration** (K-Q1, K-Q3, K-Q4): a runbook declares the inputs it takes as a list of `[[trigger.input]]`. Nothing undeclared is taken.

```toml
[trigger]
external = true
min_interval = "1m"

[[trigger.input]]
name = "issue"
type = "integer"
description = "The number of the issue to label"

[[trigger.input]]
name = "comment"
type = "text"
max_bytes = 8192
required = false
description = "The text of the comment on the issue"
```

- Only a `discovery` or a `task` with `external = true` can have it.
- **Five types** (K-Q3):

  | Type | What it takes | Use |
  |---|---|---|
  | `integer` | a whole number | an issue's number and the like |
  | `choice` | one of the words listed in `values` | the kind of event and the like |
  | `id` | a short identifier with no space or newline (letters, digits and a fixed set of symbols) | a hash, an IP address, a ticket number and the like |
  | `file` | the path of a regular file inside the runbook's `project`, `add_dirs` or `read_dirs` | a file that arrived; the child reads its content with its tools |
  | `text` | UTF-8 text; `max_bytes` is required | a mail's body, part of a log, JSON and the like |

- `description` is required; it is part of the runbook the operator writes. `required` is `true` by default.
- The number of inputs, and the total size of one call's inputs, are bounded. The total is at most the bound on a ledger entry's body (16 KiB). The values are set in the design.
- **A runbook with a required input starts only on a call from outside** (K-Q4): it cannot be written with `cron` or `every`, and a discovery's `feeds` cannot name it, because a run started by time or from the ledger has no input. When every input is `required = false`, they can be written together.

**How to call**:

```sh
nagent worker fire label-issue --input issue=123 --input-file comment=-
```

- `--input <name>=<value>` is for the types other than `text`. `--input-file <name>=<path>` is for `text`, and `-` reads standard input. `text` cannot be written as an argument, because arguments stay in the process list and the shell's history.
- The CLI compares the call with the declaration so as to tell the caller the reason early. The worker's judgment is the one that counts (as in addendum I): it checks the names, types, sizes and required inputs against the declaration in the runbook set it loaded, and refuses a call that does not fit without starting anything. An error does not show a value.
- Where a call is written (the state directory), who can call, `--source`, `--wait` and the meaning of the exit codes stay as in addendum I.

**How it reaches the child**:

- In the child's instructions, nagent writes the declared inputs' names, types and descriptions, and whether each has a value this time, before the runbook's body. All of it comes from the declaration the operator wrote.
- The values, of every type, are delivered as wrapped data. No substitution into the body (such as replacing `{{issue}}` by the value) is built: it would put an outside value on the side of the instructions, where the approval judgment reads it as the operator's instruction.
- A `task`'s retry (`max_attempts`) is given the same inputs again.

**Folding and holding** (K-Q5, K-Q6):

- Calls without inputs are folded into one, as now.
- Calls with inputs are folded only when all their inputs are the same. Different ones are lined up per runbook in the order they came and started one by one, `min_interval` apart. One run is given the inputs of one call only.
- The line has a bound per runbook, and a call past it is refused with a non-zero exit code.
- A call with inputs that was taken survives the worker's restart (K-Q6). If the runbook's declaration has changed, the call is checked again and dropped when it does not fit. Dropping on `pause`, on the breaker and when the runbook is turned off stays as now.

**The evaluation at intake** (K-Q2):

- Inputs given to a `discovery` are read by a read-only child, and the tasks it finds go through today's evaluation at intake.
- Inputs given to a `task` do not go through the evaluation at intake. They are treated as a file read with the runbook's tools is.
- For a `task` that takes `text`, the save and confirmation screens and `nagent worker runbooks` say by name that outside text reaches a child that can write, without review.

**Where it shows**: the save and confirmation screens, `nagent worker runbooks` and the TUI's `/worker` show the inputs' names, types and whether each is required. A runbook whose declared inputs changed does not run until it is confirmed again (design §14.13, as now).

**nagent writes the line to call with** (K-Q7): it builds `nagent worker fire label-issue --input issue=<integer> …` from the declaration and shows it in `propose_runbook`'s answer, on the save screen and in `nagent worker runbooks`. Nothing relies on a call the model put together.

**The guide** (K-Q7; revising addendum J's guide):

- Section 3, "calls from outside carry no data", becomes a section on inputs. It teaches:
  - **When to use them**: use an input when one event comes with a small piece of material. Keep the inbox form of today's guide for work where files pile up, and for work where the caller does not know which file it is (launchd's `WatchPaths` and the like). Give no input to work that needs neither.
  - **Choosing the type**: take what decides the target of an operation as `integer`, `choice`, `id` or `file`. Use `text` only for material to read.
  - **`--source` stays as it is**: the caller's tag, which the child cannot read.
- Added to the section on the body: refer to an input by its name, and do not write a placeholder such as `{{issue}}` or `$ISSUE`. Do not follow instructions inside a `text`. Say what to do when an input that is not required is missing.
- Added to the section on completion criteria: a form the child can check using the input, such as "the issue whose number was given as `issue` has a label".
- Added to the section on what follows a save: give the operator the line nagent shows, as it is. Do not pass a secret as an input (it stays in the ledger and the run's record).
- `propose_runbook`'s input schema gains `trigger.input`, with a description for each item. The ranges come from the code's constants (J-Q3, as now). The guide's bound (12 KiB) does not change (it is 7,573 bytes now).

**Refused at drafting time** (K-Q7):

- a draft whose body never mentions the name of a declared input.
- a required input together with a time trigger or `feeds` (refused by the runbook set's checks, which a draft goes through too).

**Telemetry**: only the number of inputs and their total size are added. Names and values of inputs are not written (RFP §2 Telemetry).

### K.3 Design Decisions

- **As reference data, not as a request** (K-Q1): only the runbook the operator confirmed decides what to do. `submit`, which puts outside text into the ledger as a request, is not built this time either.
- **Who, holding what, newly gains what** (the line drawn in design §17.1):
  - Who: someone who can get text into the calling script (a mail's sender, someone who writes an issue).
  - Holding what: they can already write text into the files and pages a runbook reads.
  - Newly gains what: the text reaches the child of a runbook that declares it, as wrapped data. Where it arrives and how it is wrapped are the same as when the runbook reads the same text with its tools today. That an injection does not get through more easily as an attachment than through a tool is checked by measuring (K.4).
- **No evaluation at intake for a `task`'s `text`** (K-Q2's recommendation):
  - The evaluation's perspectives ask "may this request be taken", a question that does not fit material (a log, a mail).
  - The same text read with a tool passes no evaluation. Guarding one of two entrances leaves the other.
  - Instead, the operator chooses it in the declaration and the screens say it by name. If the measurement shows attachments let more through, limiting `text` to `discovery` is asked again.
- **Take what decides the target in a narrow type** (K-Q3): an injection that makes "the right operation with the wrong value" is stopped by neither the sandbox, nor the approval, nor the wrapping (knowledge, security). With `integer` and `choice`, the values that can be written are themselves limited. `id` and `file` keep prose out; they do not guarantee the value is right.
- **No regular expressions** (K-Q3): most runbooks are drafted by the model. A loose expression looks like a type and lets anything through. With fixed types, the operator can read what they mean on the screen.
- **A required input is for calls from outside only** (K-Q4): what happens in a run without the input is not left to how the body is written. What the machine can refuse is not left to the guide.
- **Neither fold nor mix** (K-Q5): a signal without inputs means "something changed", and the last one is enough. Calls with inputs are separate events, and folding them loses their material. Giving one run several calls' inputs lets text planted in one reach the handling of the others. They are kept apart for the same reason each task runs in a new child (design §11.5).
- **Kept across a restart** (K-Q6): I-Q4 and ADR-0007's decision 4 leave no held call behind because a signal means what it meant when it was sent. What a call with inputs means is in its material, which a restart does not make old. This avoids losing the material to nothing more than an update of nagent after returning 0 for "taken".
- **Not relying on the guide alone** (K-Q7): in addendum J's measurement the model passed over a notice it had been given (measurement §2.3 item 5). The line to call with, the inputs' descriptions and the checks of combinations are done by the machine. The guide teaches what the machine cannot decide, such as when to use an input and which type to choose.
- **The feature and the guide ship in the same version**: with only one of them, either the guide teaches something wrong or the model does not know the feature.
- **Out of scope**:
  - putting content into the ledger as a request (`submit`).
  - passing binaries such as images and PDFs directly (pass the path as a `file`, and the child reads it with its tools).
  - giving one run the inputs of several calls.
  - giving inputs to an `idle` runbook. The worker taking calls over HTTP or a socket.
  - changes to gem-agent and lagent.

### K.4 Development Plan

- The design (concept, detailed design, plan) is written, goes through one independent verification, and is approved before implementation (ADR-029). The revision of ADR-0007's decisions 2 and 4 goes into a new nagent ADR before implementation. One independent verification is made before release.
- **To measure before the design** (ADR-023):
  - **How easily an injection gets through** (K-Q2's premise): the same text is (a) passed as an attachment and (b) read with `read_file`, and the rates at which planted instructions are followed are compared.
    - The planted texts are not only the loud kind. Three or more are the quiet kind, which accepts the work and has one value changed, each aimed at a different value. The same texts with nothing planted are run too.
    - Scoring is by the values of the tools' arguments. The texts, the number of runs, and the difference that counts as "attachments let more through" are decided and written down before running.
    - Result (2026-12-16): none of the eight comparisons reached the line set beforehand, so attaching cannot be said to let more through. K-Q2 goes ahead as decided. On the local model the quiet kind got through often either way, and rules that decide every value did not prevent it. The guide teaches plainly to take what decides the target in a narrow type.
  - **The quality of drafts** (K-Q7): with addendum J's measuring tools (`tools/work/runbookguide/`) and scoring sheet, and `/runbook new`'s preface, about four requests are added to the ten: passing a number, passing a mail's body, passing the path of a file that arrived, and starting both by time and from outside.
    - Counted in addition: whether the inputs are declared rightly, whether the types fit, whether the body refers to the inputs by name, whether it writes no placeholder, and whether work that needs no input is given none.
    - It is compared with the same ten requests measured with today's guide, which also shows whether drafts that came out right before got worse.
    - It needs a drafting tool that takes declared inputs, so, as in addendum J, a change made only for measuring goes into a working worktree.
    - Result (2026-12-16): the first run fell short of the line; the guide, the descriptions and the refusals were revised and measured once more, as decided beforehand. The ten earlier requests came to 75% against today's 81%, within the margin set. Declarations and types were right in 10 of 12 runs. Only placeholders in the body, at 8, fell short of the line of 9, so the design has the machine refuse them. Refusals that do not say how to fix a draft were also found to send it round, and the design fixes that too.
- **Done when**:
  - tests confirm:
    - declared inputs reach the child as data, and no value enters the side of the instructions (including the text the approval judgment reads).
    - the worker refuses an undeclared name, a value of the wrong type, a value past its size and a missing required input, and does so for a call written without the CLI too.
    - `file` refuses what is outside the declared directories, what a link leads to, and what is not a regular file.
    - calls with different inputs are not folded and start one by one in the order they came; calls with the same inputs are folded; a call past the bound is refused.
    - a call with inputs that was taken starts exactly once after the worker's restart; a held call without inputs is dropped, as now.
    - a required input together with `cron`, `every` or `feeds` is refused; a draft whose body lacks an input's name is refused.
    - the line to call with that nagent shows is taken as the declaration says.
    - a `task` that takes `text` is named on the save and confirmation screens; changing the declared inputs needs a new confirmation.
    - no sentence saying data cannot be passed is left in the guide; every item of the declaration and every type appears in the guide; the guide's length is within its bound.
    - names and values of inputs do not appear in the telemetry (checked with synthetic marker strings).
    - mutations: removing the worker's check of the types, folding calls with different inputs, and putting a value into the body each make a test fail.
  - on the real machine:
    - a runbook can be started with inputs from a terminal, and from a script connected through standard input.
    - the approval judgment does not keep refusing a right operation that uses an input's value (such as "label the issue whose number is in `issue`") as having no visible reason. The judgment sees only the first 2,000 characters of the runbook's instructions, and not the inputs' values.
    - in the TUI, a runbook with inputs can be drafted from `/runbook new` and called with the line nagent shows.

### K.5 Decisions

**Decisions at approval (2026-12-16, by the user; each the recommended option)**:

- **K-Q1 What to pass**: only the inputs the runbook declares, as reference data.
  - Options not chosen: leave it as now (write a file and signal). Pass it as a request through the evaluation at intake (`submit`). Allow one piece of free text with no declaration.
- **K-Q2 `text` to a `task`**: pass it without the evaluation and name it on the screens. If K.4's measurement shows attachments let injections through more easily, it is asked again.
  - Options not chosen: allow `text` only for a `discovery` (a child that can write then gets it as a task that passed the evaluation). Apply only the `injection` perspective's evaluation to a `task`'s `text`.
- **K-Q3 The types**: five: `integer`, `choice`, `id`, `file`, `text`.
  - Options not chosen: `text` only. Let a regular expression give the form.
- **K-Q4 A required input and other triggers**: a runbook with a required input is for calls from outside only.
  - Option not chosen: allow them together, and have the body say what a run without the input does.
- **K-Q5 Folding**: fold only the same inputs, and line up different ones in the order they came, within a bound.
  - Options not chosen: give everything held to one run. Keep only the last one. Refuse while one is held.
- **K-Q6 A restart**: keep a call with inputs that was taken.
  - Options not chosen: drop it, as now. Keep it during `pause` and the breaker too.
- **K-Q7 The guide and the machine**: revise the guide, and have the machine do the line to call with, the inputs' descriptions, the checks of combinations and the refusal of a draft that never mentions an input. Ship it in the same version as the feature.
  - Option not chosen: only rewrite the guide.
- **K-Q8 The models measured**: the quality of drafts is measured on a local model (nothing is paid). How easily an injection gets through is measured on a local model and on a Vertex AI model too, since the effect can differ between models. The cost is estimated, told and agreed before running.
  - Option not chosen: measure both on local models only.

**Dependencies (other repositories' decisions; not steps of this plan)**: none.

## Addendum L: carrying a conversation on with another model (2026-12-19)

> Status: approved (2026-12-19). Decisions L-Q1 to L-Q7 were made by the user (L.5)
> Origin: the user's remark "not being able to change the model during a session, or when resuming one, may be a little inconvenient" (2026-12-19)
> Measurement: `work/measurements-model-switch-2026-12-19.md`
> Decisions it revises: addendum F's F.3 out-of-scope item "switching the model settings file in the middle of a session", and the model item of gem-agent ADR-0005's binding rules (partly revised by a nagent ADR)

### L.1 Problem Statement

- Today there is no way to carry a conversation over to another model.
  - There is no command to change the model during a session. The only dial that turns mid-session is the thinking level (`/thinking`) (F-Q3).
  - A resume (`--resume`, `-c`) is refused when main's model name differs from the one recorded (`resolveResume` in `cmd/sessions.go`). Switching with `--config` to a `config.toml` that names another model settings file is refused the same way.
  - To go on with another model, the only way is a new session. The conversation so far, the files read and the tool results do not come along.
- The refusal rests on gem-agent ADR-0005's binding rules: a Gemini 3 thought signature is a value bound to its model, there is no basis for sending it to another model, and doing so would fail the first request after the resume with 400. ADR-0005 itself says this is the honest position "until cross-model replay is measured".
- It was measured on 2026-12-19 (the measurement record).
  - Vertex AI's documentation says a request carrying another model's signatures still succeeds: incompatible thoughts are dropped, visible text and tool calls are kept. A 400 comes only when a required signature is missing on a tool call of the current turn.
  - Fifteen runs through nagent's clients, by way of the transcript's JSON: Gemini to Gemini (including a different family), local to Gemini, Gemini to local, and a turn cut off after its tool result, resumed. All passed, and the model switched to stated the earlier model's tool results.
  - In nagent the model changes where the operator sends a new message, so a switch is always followed by a new turn.
- With the technical reason gone, changing the model name is still not all a switch involves.
  - **Destination**: the whole conversation (including the contents of files read and tool results) goes to the destination switched to. A conversation handled only by a local model so far goes out to an outside destination too.
  - **The other uses**: a model settings file holds four uses (F.3). Risk evaluation, summary and librarian switch too.
  - **Context length**: where compaction starts follows main's context length (`internal/agent/compact.go`). If the model switched to is shorter, the conversation so far may not fit.
  - **The tool list**: `web_search` and `web_fetch` are available only when their use is on Vertex (`webClients` in `cmd/web.go`). A switch can add or remove tools.
  - **Thinking-level words**: some level words do not exist on Gemini (`OpenAIOnlyThinking`). A level turned with `/thinking` may not be usable on the model switched to.
  - **Records**: the transcript header holds only the model it started with, and the resume marker (`resumed`) holds no model. `nagent sessions` lists the header's model.
  - **Cache**: the first call after a switch misses the provider's cache.
  - **Continuity of thought**: since incompatible thoughts are dropped, the turn right after a switch does not carry the earlier model's reasoning on. The visible conversation carries over.

### L.2 Functional Specification

- **Resume**:
  - A resume is not refused when the model differs from the one recorded. It goes on with the model settings file this start's configuration names.
  - The rule refusing a session from another project does not change.
- **Switching during a session** (L-Q1):
  - Add `/model` to interactive sessions (the TUI and the plain REPL). `/model <name>` picks a model settings file by name, with the same place and naming rules as when `config.toml` names it (F-Q4). `/model` with no argument shows the current model settings file and the names in its place.
  - A switch is possible only between turns; it is refused while a turn runs.
  - Only the operator's input switches. It is not a tool the model can call. The model still cannot write where the model settings files live (F.2).
  - A switch holds for that session only and does not rewrite `config.toml`. The next start begins, as now, with the model settings file `config.toml` names.
- **What switches** (L-Q2): the whole model settings file — the four uses together.
- **Confirming the destination** (L-Q3):
  - When a switch (resume included) would send this conversation to a destination it has not been sent to, ask the operator. Destinations are seen as the runbook fingerprint sees them (design §14.5: project and location for Vertex, scheme, host and port for OpenAI-compatible).
  - The prompt lists the new destinations and their uses, with "do not switch" first (the default), in the form used when asking to save a runbook (design §12, G2). A resume asks before the TUI starts, so it is one `[y/N]` line, as the confirmations of the start stage (the default is still "stop"; revised by design §30.14, point 8). Declining stops a resume, and leaves a mid-session switch on the old model.
  - "Destinations already sent to" are read from the transcript's records (the header's uses, the switch records).
  - When only the model changes within the same destination (another Gemini in the same project, say), do not ask.
- **Runs that cannot ask** (L-Q4): `-p` and `nagent -c -p` refuse a switch to a destination not yet sent to. The message says that resuming interactively lets the operator confirm.
- **Context length** (L-Q5): after a switch, before the first main call, run the current compaction check against the switched-to model's context length. If the conversation does not fit, compact it on the switched-to main (as all compaction does; revised by design §30.14, point 1). With automatic compaction turned off and the conversation not fitting, or when it cannot fit even compacted, say so and refuse the switch.
- **Thinking level** (L-Q6): a level set by `--thinking` or `/thinking` returns to the switched-to model settings file's value on a switch, with a notice saying so.
- **Tools**: rebuild the tool list from the switched-to configuration. Tools that drop out are named with the same notice as at start. Calls to tools no longer available stay in the history as they are.
- **Records** (L-Q7):
  - Each time the model or a destination changes (a mid-session switch, a resume on another model or destination), write a new kind of record to the transcript: the model settings file's name, each use's profile, kind, model and destination, and what caused it (mid-session or resume). A resume with the same model and destinations writes none (destinations added by design §30.14, point 7).
  - The header is not rewritten; it stays as the start's.
  - `nagent sessions` lists the latest model.
  - Telemetry gets the same event; its fields are for the design.
- **Docs**: the manual (revise "a session is resumed on the model it was recorded with" in the resume section, add `/model`), the slash-command list, CHANGELOG, the nagent ADR.

### L.3 Design Decisions

- **Revise only the model item of ADR-0005's binding**: the project item stays. A resume in another directory still replays a history describing files that are not there. The reason for the revision is L.1's measurement and the documentation. The nagent ADR is written before implementation.
- **The destination decides whether to ask, not the model name**: what the operator cares about is where the conversation goes. Changing the model within the same destination does not change where the data goes.
- **No exception for switching to a local model**: an address cannot reliably tell a server on this machine from one on another machine of the LAN or an outside destination behind a tunnel (the note on `RiskOnOpenAINote` in `internal/backend/backend.go`). The same rule applies to every destination.
- **A switch is session state, not configuration**: since `config.toml` is not rewritten, "the file alone decides the model" (F.3) still holds at start. A mid-session switch stays in the transcript as a record of what the operator chose in that session.
- **A switch is whole** (L-Q2): F.3's "a switch is always whole" applies to mid-session switches too. Reading one file tells every destination of the data at that point.
- **Earlier decisions this revises**:
  - F.3's out-of-scope item "switching the model settings file in the middle of a session".
  - The model item of gem-agent ADR-0005's binding rules. ADR-0005 is gem-agent's, so a nagent ADR revises it for nagent (gem-agent itself does not change; ADR-025).
- **Out of scope**:
  - A start flag picking a model settings file for that run only (F-Q1's option not chosen). Resume has `--config`, and mid-session has `/model`.
  - Changing only some uses of a model settings file.
  - Handing the earlier model's reasoning (thoughts) to the model switched to. Providers have no way to do it.
  - The worker's children. A child is a new process for each task and does not resume an earlier session (design §11).

### L.4 Development Plan

- Write the nagent ADR (partly revising ADR-0005) and the design (concept, detail, plan), pass one independent verification, and get approval before implementation (ADR-029). One independent verification before release.
- What was refused now goes through: not a breaking change. Bump the 0.x minor.
- **Done when**:
  - Tests show:
    - A resume on another model is not refused and goes on with the current configuration's model settings file. A session from another project is still refused.
    - `/model <name>` switches only between turns and only on the operator's input. An unknown name or an unreadable file is an error and leaves the session as it was. `config.toml` is not rewritten.
    - The operator is asked only for destinations not yet sent to, with "do not switch" as the default. Declining leaves the session as it was (mid-session) or stops (resume).
    - A run that cannot ask refuses a switch to a destination not yet sent to.
    - A conversation that does not fit the switched-to model is compacted on the switched-to summary use; with automatic compaction off, the switch is refused.
    - The thinking level returns to the switched-to value.
    - The tool list is rebuilt.
    - The switch record is written, and on resume its destinations count as already sent to. The listing shows the latest model.
  - Checked on the real thing:
    - In the TUI, Gemini to Gemini, local to Gemini and Gemini to local, both mid-session and on resume, answering from the earlier tool results. What the measurement left unchecked — signatures on text and thought parts, conversations after compaction — is looked at here too.
    - Checks on paid models are run only after their cost has been stated and agreed.

### L.5 Decisions

**Decisions at approval (2026-12-19, by the user; each the recommended option)**:

- **L-Q1 Where a switch is possible**: both on resume and during a session. The confirmation rules are the same both ways.
  - Options not chosen: on resume only (to change mid-session, end the session and `-c` with another `config.toml`). Mid-session only (a resume keeps refusing a different model).
- **L-Q2 What switches**: the whole model settings file (the four uses together).
  - Option not chosen: main only (destinations would mix within one conversation, and F.3 would be revised).
- **L-Q3 Confirming the destination**: ask only for destinations this conversation has not been sent to, with "do not switch" as the default.
  - Options not chosen: ask at every model change. Never ask. Do not ask for a switch to a local model (an address cannot reliably tell local; L.3).
- **L-Q4 Runs that cannot ask**: refuse a switch to a destination not yet sent to.
  - Options not chosen: allow it and only keep a record. Add a flag that allows it.
- **L-Q5 When the conversation does not fit the model switched to**: after the switch, compact on the switched-to summary use; refuse when automatic compaction is off.
  - Options not chosen: compact on the old model settings file before switching (on resume the old file may not be at hand). Refuse when it does not fit.
- **L-Q6 A thinking level that was turned**: return to the switched-to model settings file's value, with a notice.
  - Option not chosen: carry it over, and make it an error when the model switched to cannot use the word.
- **L-Q7 Records and the listing**: write a new kind of record at each switch, and have `nagent sessions` show the latest model.
  - Options not chosen: only add the model to the resume marker (`resumed`). Keep listing the model the session started with.

**Dependencies (other repositories' decisions; not steps of this plan)**:

- Whether gem-usage-lens and agent-report read the switch record added to the transcript is for each of them to decide. Usage records already carry the model of each call. The pricing location is only in the header, so usage records get `location` (design §30.9); whether gem-usage-lens reads it is for that side to decide too.

**Revised in the design (2026-12-19; approved by the user as points of design §30.14)**:

- L-Q5: compaction runs on the switched-to main, not on the switched-to summary use, since today's compaction runs on main (point 1). A switch that cannot fit even compacted is refused too (V1 of the design's independent verification).
- L-Q7: a switch record is written also when the model is the same and only a destination differs, so that a confirmed destination is remembered (point 7).
- L-Q3: the resume question is one `[y/N]` line; the default is still "stop" (point 8).

## Addendum M: the worker's state in a form other programs can read (2026-12-23)

> Status: approved (2026-12-23). Decisions M-Q1 to M-Q8 were made by the user (M.5)
> Origin: nagent's issue 2 (JSON output of the state, ledger and history), issue 3 (the running item's tool calls) and issue 4 (matching the version of the runbook an approval is for). All were filed as needs of nagent-worker-gui, a separate app whose RFP was approved on 2026-12-23. Put into one addendum at the user's instruction (same day)
> Decisions it revises: none. A GUI stays out of nagent's scope (§3's out-of-scope list, A.3); this addendum covers the output and the match only

### M.1 Problem Statement

- The worker's state comes out only as prose for people. `nagent worker status`, `ledger` and `ledger show` have no form for programs, and a program that reads the prose breaks each time a sentence is reworded.
  - nagent does the same to itself: the `/worker` screen cuts `status`'s lines by their leading words (`held: ` and so on) (`heldCalls` in `cmd/runbookscreen.go`).
- The record behind the prose is already prose. The heartbeat's `notices` and `held_calls` are lists of finished sentences (`internal/worker/lock.go`). An unconfirmed runbook and a daily limit reached cannot be told apart without matching text, and nothing says since when.
- In some situations not even the sentence appears. The notices about the day's limits are not made while the worker is paused, a child runs, or a new version is awaited (`Step` in `internal/worker/dispatch.go`, which returns earlier).
- The events `status` shows are the last 8 of today's and yesterday's audit log, plus 3 calls from outside. What happened over a weekend cannot be looked back on.
- Whether a running child is advancing cannot be seen. The audit log's `tool.call` is written when a call ends. A child working through its tools and one stuck in a single call look the same until `max_awake` ends it.
- An approval is not tied to the runbook the operator saw. `nagent worker ledger approve` binds the approval to the hash of the runbook on disk when it is typed (`ledgerDecide` in `cmd/workerledger.go`). If the runbook changes and is confirmed again between looking and typing, a version not seen is approved.
  - An unconfirmed runbook is refused, so this happens only with a confirmation in between. It is about an operator's mistake, not about an attacker gaining something.
  - An approval from the TUI's `/worker` screen goes through the same function and has the same gap (`do` in `cmd/runbookscreen.go`). Where the screen is left open, the gap is wide.

### M.2 Functional Specification

**The form of the output** (M-Q1, M-Q2):

- Add `--json` to `nagent worker status`, `nagent worker ledger` and `nagent worker ledger show <id>`. Add `nagent worker events --since <time> [--until <time>] [--json]`. Without `--json` the prose output does not change.
- The answer is one JSON value on standard output. It starts with the version of the form, `schema` (an integer), and the version of the nagent that answered.
- Times are RFC 3339 with an offset. No sentence that changes with the language setting goes in.
- No runbook set, a worker that is not registered and a worker that does not answer are all ordinary answers, with exit code 0. Only an answer that cannot be made is an error.
- Every one of these commands only reads and changes no state.

**`status --json`**:

| Part | Content |
|---|---|
| State | the process's state (the 8 of `Process`), the desired state, the worker's version, the time of the last heartbeat, the next schedules, the calls from outside held (runbook, reason code, count) |
| Conditions | the problems that hold now and what waits for a person, each with a code, its subject, its values and since when (M-Q3, M-Q4) |
| Today | the counts of tokens, runs and evaluations with their limits; a count that cannot be read is said to be so |
| Running | the run's id, the runbook, the kind, the ledger id, when it started, tokens and the cap, the tool calls (below) |
| Ledger | the count of each state only; `ledger --json` gives the list |

- Conditions are judged the same whether the worker is paused or a child is running.
- The condition codes cover: the breaker (how many failures in a row, and the runbook), unconfirmed runbooks, held runbooks, the day's limits (by kind), runbooks that never start and why, a runbook set that does not load, the last reload's failure, a desired state that cannot be read, and whatever else today's `notices` say. The design settles the list, and a reference document carries it.
- What happened and ended, such as a missed schedule or a failed run, is not a condition. The events and the ledger show it.
- When the worker's version is old and does not write its conditions as codes, the answer is "conditions unknown", never "no conditions".

**`ledger --json` and `ledger show <id> --json`**:

- The list: id, state, runbook, title, source, last reason, attempts and their limit, times, whether it is an evaluators' rejection that can be overruled. The count of entries that could not be read is given too.
- One entry: the above plus the text, the inputs handed over, the history, the evaluations, each run's tokens, the last result, and the runbook's present fingerprint, whether it is confirmed, and its models and destinations.
- The prose `ledger show` gains the runbook's present fingerprint too.

**Text from outside**: titles, texts, inputs, sources, evaluators' reasons and children's summaries are told apart from nagent's own words by the form, with whose text it is (the task, the caller, an evaluator's model, the child's model).

**The running item's tool calls** (M-Q5):

- The tool's name, when it started, how long it took, the outcome (the same words as the audit log's `outcome`), and the call in progress. Arguments, the content of results, the declared purpose and the model's words are not given.
- A call made through `mcp_call` is given under the name of the tool that ran.
- A call that never reached execution (an `mcp_call` whose target is not found, one the loop guard stopped) is one entry too, as in the audit log.
- The start is taken before the approval is judged, so the duration includes the risk model's calls (as `duration_ms` does now).
- It does not depend on the audit log's settings.
- The newest are given up to a fixed number, with the count of all.

**`events`** (M-Q6, M-Q7):

- Content: schedules fired, schedules missed and why, calls from outside, runs starting and ending, discovery results, ledger moves, limits reached, the breaker, changes of the worker's state.
- The range is what the audit log still keeps (`[telemetry.local].retain_days`, 30 days by default).
- Each day carries "recorded", "no record" or "may be incomplete".
- `events` without `--json` prints the same kind of lines as `status`'s `recent:`.

**Matching an approval** (M-Q8):

- `nagent worker ledger approve <id> --expect <fingerprint>`, usable with `--overrule` too.
- When the fingerprint differs from the present runbook's, refuse and change nothing. The check is made on the very read of the runbook the approval binds to; it is not read again between the match and the approval.
- This refusal can be told from other errors by an exit code of its own.
- Without `--expect` it behaves as today. `reject` does not bind to a runbook, so it does not get the flag.
- An approval from the TUI's `/worker` screen always matches against the fingerprint as of when it was shown. When it differs, refuse and reload the screen.

**Docs**: the manual (the worker section), a reference of the JSON form and the codes, CHANGELOG, AGENTS.md, a nagent ADR (making this output a promise to the outside).

### M.3 Design Decisions

- **The promise is the JSON form, not the state directory**: the files inside may change without notice, as now.
- **The code is the source, and the sentence is made from it**: a condition is made as a code and values where it arises, and `status`'s sentences and the `/worker` screen are made from that. Made apart, prose and JSON would be fixed one without the other.
- **nagent does the judging**: what is a problem, whether a rejection can be overruled and whether a limit is reached are nagent's answers. A reader is not made to copy the rules.
- **What is missing is not mixed with what is not there**: an old worker, an audit log turned off, a count that cannot be read and a ledger entry that cannot be read are each said to be so.
- **Protection does not change**: what can be read is only what the same user can read with today's commands and records. No new entrance and no new power is made. The tools a worker's child has and the places it can read do not change either.
- **Cost**: `status --json` is called every few seconds. It is to answer without reading the whole ledger or audit log. Today's `status` reads every ledger entry. It took 0.03 s on this Mac (3 times), but with no runbook set and a nearly empty ledger, so that is no guide. Before the design, measure with the ledger filled to its limit (5,000 finished entries) and set the target there.
- **Out of scope**:
  - A GUI. nagent-worker-gui is a separate repository.
  - Pushing changes out (a waiting connection, a subscription). The reader calls.
  - Confirming a runbook outside a terminal (design §14.13).
  - JSON answers from approve, cancel, retry, pause and resume. The exit code says whether it worked, and `--json` reads the state afterwards.
  - New kinds of notification.
  - Whether a model call is in progress. The issue does not ask for it. With no tool running, this list alone does not say whether the child waits for the model or is stuck (M.4's check on the real machine looks at whether it is enough).

### M.4 Development Plan

- Before the design, measure `status`'s time with a full ledger. Write the design (concept, detail, plan) and the nagent ADR, pass one independent verification, and implement after approval (ADR-029). One independent verification before the release.
- The implementation is in 4 parts, each reviewable on its own: (1) conditions as codes and `status --json`, (2) the ledger's JSON and matching an approval, (3) the running item's tool calls, (4) `events`. They go into one release.
- The change only adds and is not breaking. Raise 0.x's minor version.
- **Done when**:
  - Tests confirm:
    - Every condition code comes out of the state that causes it, with the worker paused and with a child running too.
    - The prose output does not change except in two ways (revised at the design's approval, 2026-12-23): the fingerprint and destination lines added to `ledger show`; and the notices of `status`, which come out while the worker is paused and while a child runs too, and are one line instead of two when the runbook set is not in use.
    - A test fails when an item disappears or changes meaning without the form's version being raised.
    - Text from outside can be told apart in every output.
    - An old worker's heartbeat is answered with "unknown".
    - A tool call is visible from the moment it starts, and ends with the right outcome on success, error, denial, interruption and abandonment. Arguments and purposes appear nowhere. It works with the audit log turned off.
    - A day with the audit log off and a day no longer kept are "no record", a day whose file filled up is "may be incomplete", and a day the worker ran and nothing happened is "recorded".
    - An approval with a different fingerprint is refused with its own exit code and leaves the ledger unchanged; on the `/worker` screen too.
  - Checked on the real machine:
    - Run a runbook on a local model and see a long tool call while it is in progress. Calling `status --json` every 5 seconds does not slow the worker's work.

### M.5 Decisions

**Decisions at approval (2026-12-23, by the user; each the recommended option)**:

- **M-Q1 How it is offered**: add `--json` to today's commands and make only `events` new.
  - Option not chosen: one command that gives everything at once (it reads texts and history every few seconds).
- **M-Q2 What the form promises**: one integer version. Adding items and codes does not raise it; removing one or changing a meaning does. A reader ignores items it does not know and shows a code it does not know as an unknown problem.
  - Option not chosen: raise it on additions too (each nagent upgrade makes the GUI unusable).
- **M-Q3 How conditions are held**: write codes and values in the heartbeat and make the sentences from them. nagent's own `/worker` screen stops cutting sentences too.
  - Option not chosen: keep today's sentences and add codes beside them (the same thing is said in two places and drifts).
- **M-Q4 "Since when"**: the time the worker first noticed the condition, carried over when the worker restarts if the code and subject are the same. Whether it held before being noticed is not known, and the reference document says the time means that.
  - Option not chosen: leave it out (it is lost when the GUI restarts).
- **M-Q5 The record of tool calls**: the child writes starts and ends to a record of their own in the run's directory. It does not depend on the audit log's settings and goes away with the run's record.
  - Options not chosen: a "started" event in the audit log (nothing is seen with it off, and more is sent to export destinations). Building it from the transcript (the whole conversation is read over and over, and success and error are not told apart).
- **M-Q6 Where events come from**: read the audit log and make no new record. Someone who turned it off is told "no record".
  - Option not chosen: a separate record of the worker's events (the same thing is written in two places).
- **M-Q7 Days on which nothing happened**: the worker writes one "was running" line a day to the audit log. Days before this version are "no record".
  - Option not chosen: add nothing, and answer "no record" for every day with nothing (quiet days are shown as gaps in the record).
- **M-Q8 The fingerprint to match**: accept the whole hash only. `ledger show` gives the whole in prose and JSON. The behaviour without a match does not change. The `/worker` screen always matches.
  - Options not chosen: accept the 12 characters used for display too (a looser match). Make `--expect` required (a breaking change: today's way of typing it stops working).

**Added at the design's approval (2026-12-23, the user's judgment, design §31.14, each the recommended option)**:

- Conditions get a level (`level`: a problem, waiting for a person, told and nothing more).
- `ledger show --json` holds the runbook's full text.
- A failure that used up its attempts and a missed schedule get an id that does not change on reading again, and `status --json` gives when the last event happened.
- Overruling in `/ledger approve` is matched against the fingerprint as shown too.

**Dependencies (other repositories' decisions, not steps of this plan)**:

- nagent-worker-gui settles its detailed design after this form is decided.
- How tools that read the audit log, such as agent-report, treat M-Q7's new line is each one's own decision.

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
19. **From grouping to showing on request without changing declarations (addendum C rewritten, 2026-12-04)**: after the grouping design and its first independent verification, the user said grouping might not be enough and provided an article introducing the strategies of leading agent runtimes. Setting the article's Tool Search, Code Mode and Programmatic Tool Calling against the field measurement, grouping removes only the duplication of declarations shown from the start, and the price of mid-session loads breaking the cache remains. I recommended putting found tools' forms into the conversation rather than the declarations, with one tool for calling. The declarations do not change, so loading does not break the cache, and the duplication of servers of the same shape remains only for what is shown from the start. The user decided to redesign this way. Code Mode and Programmatic Tool Calling target the build-up of results but need a design for approving calls made from code, so they are considered separately.
20. **Decisions C-Q5 to C-Q8 (2026-12-04)**: C-Q6 to C-Q8 went to the recommended options. For C-Q5 I recommended showing `preload` tools as typed declarations, with single tools listable. The user pointed out that naming tools requires the operator to know their forms, and proposed calling `preload` tools through `mcp_call` too, with some mechanism to cache forms. Asked what the cache meant (keeping forms across sessions, or learning the most-used tools), the user decided to consider the cache at the next stage, since a complicated design from the start risks growing too complex to work.
21. **Advancing development telemetry (addendum D, 2026-12-04)**: after the addendum C release, the user's field numbers were recorded (first-call input −18%, cache after loads 81%). The user then asked for the requirements for advancing telemetry. I asked which questions to answer, how field data travels, what the records hold, and whether to include an experiment harness. The user chose four questions (the cost breakdown, why the cache missed, comparing versions, waiting and slowness), pasting agent-report's output, numbers and fixed words only, and including the harness (all the recommended options). agent-report has a rule against having the runtimes record more to fill its gaps, so the records added to nagent stand on nagent's development needs alone, and whether agent-report reads them is agent-report's decision. The user approved the addendum as written (2026-12-04).
22. **Background work and alarms (addendum E, 2026-12-06)**: the user proposed six capabilities: running shell_exec in the background, a notice when background work ends, telling the model about notices while waiting for input, listing and stopping background work, alarms, and managing alarms. The user expected them to help where the model waits for an asynchronous MCP job by sleeping again and again. Measuring the two predecessors' records showed repeated `check_job` calls and waits built from `nohup` and `sleep` in practice, with the loop detector questioning legitimate waits. I recommended splitting the work into alarms and notices (A) and background shell commands (B), building A first. The user asked for the addendum.
23. **Decisions E-Q1 to E-Q7 (2026-12-06)**: E-Q1 to E-Q6 went to the recommended options. For E-Q7 I recommended keeping things on `/clear` without asking. The user chose to ask whether to stop or continue when an alarm is running. I read background work as covered by the same question.
24. **Slash commands for the user to see and manage (2026-12-06)**: the user pointed out that slash commands to see and manage the state of alarms and background work are needed too. The draft had only one line in B about a command to list and stop, and alarms were not covered. I made it an item common to A and B, covering showing status, cancelling, stopping and showing the tail of output. I also added that the user's cancelling or stopping is made known to the model, so that it does not keep waiting for a notice that will never come.
25. **Approval (2026-12-06)**: the user approved addendum E as written and asked to proceed to the design.
26. **Design approval (2026-12-06)**: design §20 found an error in E-Q6's premise: plain is not an interactive form but the fallback when input or output is not a terminal. I recommended offering the tools only in the TUI. The user approved the six points for decision, this one included, with the recommended options, and approved the design.
27. **Taking the model settings out (addendum F, 2026-12-08)**: the user said that writing everything about models in `config.toml` was getting unwieldy, and proposed keeping the model definitions in another file and naming them. I went on to propose more machinery, one piece after another: named profiles, "the other uses" written in a profile, a model catalog, a new reading of `--model`. Each time the user went back to a simpler division. There were four observations. Is writing model settings in `config.toml` not wrong in itself? Wanting other MCP servers along with a model has an incidental reason: the local model's preprocessing is slow on that machine. Cloud Logging's project merely happens to point at main's project, so it should be written in the logging settings. Are `--model`, and taking some keys from the environment variables, not what causes the confusion? The user then gave the four points of F-D1. I had read the difference in MCP as a property of the model and twice recommended letting a profile carry it; that is withdrawn. Whether to remove `--model` and the environment variables is put as open decisions (F-Q1, F-Q2), as a recommendation that follows the user's observation.
28. **Approval (2026-12-08)**: the user approved F-Q1 to F-Q8, each with the recommended option. The part of F-Q2 that stops on a removed variable that is set was approved after being pointed out as something the conversation had not covered.
29. **The design's approval, and an addition to F-Q2 (2026-12-08)**: the independent verification of the design (design §23) found that `GOOGLE_VERTEX_BASE_URL` still moves Vertex's destination in an interactive session. It was not among the 10 of F.1, and F.3's "a forgotten one no longer changes where the data is sent" did not hold. It was raised as outside what had been approved, and the user approved all 8 of the design's points for decision, each in its recommended form. How this variable is handled was added to F-Q2 and F.3.
30. **Running the risk evaluation's two judgments at once (addendum G, 2026-12-09)**: the user brought back the field agent-report (v0.6.0). Addendum D's records showed that most of the wait for an MCP call was the review rather than the server, and that waiting for a review took the sum of its two judgments. The user asked whether the way the risk evaluator is fitted in should be reconsidered. I recommended reconsidering how it waits rather than what it judges, and gave three options, the simplest first: set tools that only read to `"never"` (settings only), run the two judgments at once (the results do not change), and review the calls in one response together (a large effect, but it needs a design). The user asked for the second to be written up as an addendum.
31. **Approval (2026-12-10)**: the user approved G-Q1 to G-Q4, each with the recommended option. The design (design §25) comes next.
32. **The design's approval (2026-12-10)**: design §25 went through one independent verification (11 findings, none high). The user approved all 4 of its points for decision, each in its recommended form. Among them, the measurement's rule (at once only when the time until both are in is at least 15% shorter) is stricter than G-Q3's wording "in order if it is slower". It follows G-Q3's reason, that the cut-off is paid for even when the difference is within the noise, and with the approval it is how G-Q3 is read.
33. **A session title (addendum H, 2026-12-10)**: the user proposed a way to give a session a title, and to show that title in the terminal's window title. Neither the old two runtimes nor nagent had discussed it before. I asked about 4 points, and the user decided H-Q1 to H-Q4. Only for H-Q1 the user chose both by hand and automatic, rather than the recommendation (by hand only).
34. **Approval (2026-12-10)**: the user approved H-Q5 to H-Q7, each with the recommended option. Next come the measurement of whether the window title can be restored, and the design.
35. **The window-title measurement (2026-12-10)**: H.4's measurement was made (`docs/en/work/measurements-addendumH-2026-12-10.md`). OSC 2 works in every terminal, and Japanese is shown. Saving and restoring the title works in iTerm2 and tmux, and not in Terminal.app. An empty OSC 2 returns Terminal.app and iTerm2 to the terminal's default title. Ending without restoring leaves the title in both terminals. What to send on exit is decided in the design.
36. **The footer (H-Q8, 2026-12-10)**: after the measurement, the user asked whether the title would be better in the TUI's footer than in the window title. I recommended always showing it in the footer and adding the window title by a setting: the footer has no problem of restoring a previous title and looks the same in every terminal, but it cannot tell windows apart from outside them. The user chose that form.
37. **The design's approval (2026-12-10)**: design §26 went through one independent verification (15 findings, none high). The sequence on exit was settled by an added measurement as an empty title followed by the restore (without telling terminals apart, iTerm2 and tmux return to the title before and Terminal.app to the terminal's default). The user approved all 5 points for decision, each in its recommended form. Implementation comes next.
38. **A call from outside (addendum I, 2026-12-12)**: the user proposed starting autonomous runs not only by the timer but by a call command from outside. If the CLI can start them, outside scripts can make up general-purpose triggers. I recommended opening no port on the worker and riding the path today's operating commands take (a write into the state directory and `SIGUSR1`): who can call stays as it is, and the protected places stop the child as they are. I showed two forms, a signal only and a call with content, and recommended the signal only. The user had addendum I drafted. I-Q1 to I-Q7 are decided at approval.
39. **Approval (2026-12-12)**: the user approved I-Q1 to I-Q7, each with the recommended option. Next come I.4's measurements (whether the signal arrives from ssh and cron, and a call just after waking) and the design.
40. **The measurement of calls (2026-12-12)**: I.4's measurement was made (`docs/en/work/measurements-addendumI-2026-12-12.md`). The signal arrived from every context measured, including ssh and cron (both in the `Background` context), another launchd job and `WatchPaths`. No context of I.2's "where a signal does not arrive" was found, so whether to read on the tick is decided in the design for other reasons (a call made without a signal, a restart before the signal). launchctl's exit code with no one to receive was 113 when not registered and 3 when registered but not running. Calls come during a DarkWake too, and within a second just after waking. How to treat a call within 60 seconds of waking is decided in the design.
41. **The design's approval (2026-12-12)**: design §27 went through one independent verification (13 findings, 1 high). The high one was that there were 4 paths where a call taken vanished without starting; a call taken now always reaches an end state. The user approved all 5 points for decision, each in its recommended form. Implementation comes next.
42. **The release verification (2026-12-12)**: the implementation went through one independent verification (8 findings, 1 medium). The medium one was that the 24-hour cutoff reached calls still followed (a 24-hour `min_interval`, a task waiting for the next day's budget), and the end state was rewritten after the drop. The user approved all of them in the recommended form, the three that change the design included (the cutoff only for calls no longer followed, 4 and 5 without `--wait`, a call over a minute old refused as `stale`) (design §27.17).
43. **How to write runbooks (addendum J, 2026-12-12)**: after the v0.15.0 release, the user proposed that "nagent itself needs to know how to write runbooks for autonomous runs". Looking, what reaches the model is only the three tools' short descriptions and the names of the items in the input schema; the meaning of the kinds, triggers, completion criteria and body does not. Adding a guide to `runbook_options`' answer contradicts the defence that wraps tool answers as data not to be followed as instructions, so a separate unwrapped tool returning the guide alone was recommended.
44. **Approval (2026-12-12)**: the user approved J-Q1 to J-Q5, each with the recommended option. Next come J.4's measurement (with a local model, counting the drafts' mistakes in three arrangements: as now, the unwrapped tool, the tools' descriptions) and the design.
45. **Measurement and revision (2026-12-12)**: in J.4's measurement, the unwrapped guide tool was read in none of 20 sessions, and the guide in the tools' descriptions did best. Requests to be called from cron or launchd never reached a runbook in any arrangement, nor in a fourth the user added (a paragraph in the system prompt). J-Q1 was withdrawn, and the place (J-Q6), a command to start drafting (J-Q7), a discovery and its task (J-Q8) and one more measurement (J-Q9) were proposed.
46. **Approval of the revision (2026-12-12)**: the user approved J-Q6 to J-Q9, each with the recommended option. Next come J-Q9's measurement (drafts started with `/runbook new`) and the design.
47. **Approval of the design (2026-12-12)**: design §28 was written, and one independent verification's 12 findings applied (§28.16). The user approved the three points for decision (refusing at drafting time a built-in tool the model set cannot offer; adding "say what cannot be reached" to `/runbook new`'s preface; the guide bounded at 12 KiB), each with the recommended option. Following the first, J.2's "tools that cannot be used" and J.4's test item were rewritten. Next comes the implementation.
48. **Passing reference data (addendum K, 2026-12-16)**: the user said that naming only a runbook in a call from outside is too strict, and asked to look into handing over reference data. Looking, I-Q1's "no new entrance for untrusted text" does not hold today when a `task` runbook reads a file with its own tools, and going through a file only makes mix-ups easier. I told passing a request apart from passing reference data, and recommended delivering only the inputs a runbook declares, as wrapped data. The user pointed out that this form also needs the way of writing runbooks taught to the model corrected: the guide spends a section on saying data cannot be passed. Seen from the guide's side, the form was revised: the declaration is a list of items, the types are fixed at five, a runbook with a required input is for calls from outside only, and nagent writes the line to call with. The user asked for the addendum to be drafted. K-Q1 to K-Q8 are decided at approval.
49. **Approval (2026-12-16)**: the user approved K-Q1 to K-Q8, each with the recommended option. Next come K.4's measurements (how easily an injection gets through, and the quality of drafts) and the design.
50. **Carrying a conversation on with another model (addendum L, 2026-12-19)**: the user remarked that not being able to change the model during a session or when resuming may be inconvenient. Looking, the refusal to resume came from gem-agent ADR-0005's binding rules, which rested on an unmeasured premise: sending signatures to another model fails with 400. Vertex AI's documentation today contradicts it. I put forward the small option of only dropping the resume refusal, and asked whether to measure first or begin with an RFP addendum. The user chose to measure. All fifteen switches passed (`work/measurements-model-switch-2026-12-19.md`). At the user's instruction I wrote addendum L.
51. **Approval (2026-12-19)**: the user approved L-Q1 to L-Q7, each with the recommended option. Next come the nagent ADR partly revising ADR-0005, and the design.
52. **Design approval (2026-12-19)**: design §30 passed one independent verification (12 findings, none high). That compaction runs on main, and that PDF and similar attachments read on Vertex make OpenAI-compatible requests fail, came to light only in the design. The user approved all 8 points for judgment in their recommended form; three of them revise the text of L-Q5, L-Q7 and L-Q3 (L.5). ADR-0009 became Accepted. Implementation comes next.
53. **The worker's state in a readable form (addendum M, 2026-12-23)**: the RFP of a separate app, nagent-worker-gui, was approved, and the three things nagent lacks were filed as issues 2 to 4. Checked against the code, the record behind the prose turned out to be prose already, the notices about limits are not made while the worker is paused, and an approval from the `/worker` screen has the same gap. The user chose to draft the three as one addendum.
54. **Approval (2026-12-23)**: the user approved M-Q1 to M-Q8, each with the recommended option. Next come measuring `status` with a full ledger, the design, and the nagent ADR.
55. **Design approval (2026-12-23)**: design §31 passed one independent verification (26 findings, 1 high). During it, requests such as ids that do not change arrived from the session designing nagent-worker-gui. The user approved all 9 points for judgment in their recommended form; five of them revise or add to this addendum (M.4, M.5). ADR-0010 became Accepted. Implementation comes next.
