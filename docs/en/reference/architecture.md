# Architecture

Current behaviour of nagent, written to be readable cold. Why a given
decision was made lives in the [ADRs](../INDEX.md#architecture-decision-records); this document
describes what the code does today.

## Shape

One binary, one process, one conversation. `main.go` hands off to
`cmd.Execute`, which builds the parts below and wires them together:

```
cmd/            flags, config load, project resolution, wiring, REPL/TUI
  |-- internal/config      strict-decode TOML + flag precedence: config.toml, then the model settings file it names
  |-- internal/backend     backend profiles and the four uses they are assigned to (pure)
  |-- internal/llm         Backend interface + Vertex AI Gemini + the OpenAI-compatible client (stream observer)
  |-- internal/tools       the eleven file/shell/calendar built-ins + Register
  |-- internal/agent       the turn loop, approval dispatch, compaction
  |-- internal/tui         Bubble Tea inline UI (or internal/repl, non-TTY)
  `-- internal/termimg     inline images in a declared box (gem-agent ADR-0089)
```

The tools package holds the eleven built-ins that need only the project
directory; `cmd/` registers the rest through the same `Register` —
model-backed and wiring-dependent tools (`summarize_file`, `web_search`
/`web_fetch`, `ask_user`, `agent_info`, `agentic_file_search`,
`save_memory`/`delete_memory`, `load_skill`) plus every MCP tool.

### Supporting packages

The packages not in the figure above, grouped by role.

Approval and limits on execution:

| Package | Role | Basis |
|---|---|---|
| `internal/sandbox` | Seatbelt profile generation | |
| `internal/approve` | the plain-REPL gate | |
| `internal/risk` | the auto-approve rule tier | |
| `internal/policy` | the per-tool approval policy (the per-command vocabulary is below the table) | |
| `internal/riskbook` | the layered risk rulebook and its learning tool | gem-agent ADR-0050 |
| `internal/hooks` | operator hooks on Claude Code's measured contracts | gem-agent ADR-0044/0069/0071 |
| `internal/trustpin` | content pins of the agent-facing files and the persistent-file snapshot | gem-agent ADR-0074 |

- **The per-command vocabulary in `internal/policy`**: that of gem-agent
  ADR-0045 is parsed for file compatibility but not applied since gem-agent
  ADR-0049.

Files, paths, and text from outside:

| Package | Role | Basis |
|---|---|---|
| `internal/pathid` | every path comparison (equality, containment, relative path), Unicode-normalised | gem-agent ADR-0101 |
| `internal/ignore` | ignore-aware enumeration: builtin dir list + gitignore matcher | gem-agent ADR-0052 |
| `internal/bounded` | the capped read/list/capture primitives every other package uses | gem-agent ADR-0073 §4 |
| `internal/inert` | makes outside text inert for a terminal (below the table) | gem-agent ADR-0093 |

- **What `internal/inert` holds**: the one predicate that makes outside text
  inert (control characters removed, nothing else), and the one hold on a
  renderer's output (SGR kept).
- **Where `internal/inert` is imported**: only by the TUI's ingress file and
  the plain entrances' stream setup.

What goes into the conversation, and what the conversation can use:

| Package | Role | Basis |
|---|---|---|
| `internal/mention` | `@`-references | |
| `internal/instructions` | `AGENTS.md` discovery | |
| `internal/memory` | agent memory | |
| `internal/skills` | skill discovery and loading | |
| `internal/mcp` | stdio JSON-RPC client | |
| `internal/mcpfilter` | the one predicate behind `[mcp] exclude`: is this server, or this function of it, part of the session | gem-agent ADR-0077 |
| `internal/docext` | Office text extraction | |
| `internal/mediastore` | GCS media uploads | |
| `internal/background` | the alarms the model sets and the notices they deliver (below the table) | design §20, nagent ADR-0004 |

- **How `internal/background` runs**: times are wall-clock times. There is a
  tick only while an alarm is set, and each tick delivers one batch. The TUI
  decides when a notice starts a turn.

Records and state:

| Package | Role | Basis |
|---|---|---|
| `internal/session` | transcript: logger + resume loader | |
| `internal/statedir` | per-project state layout | |
| `internal/workdir` | the per-session work directory under the state root | gem-agent ADR-0058 |
| `internal/telemetry` | audit-event export | |

Display:

| Package | Role | Basis |
|---|---|---|
| `internal/banner` | the lines printed before the operator has typed anything, and the rule that decides which ones | gem-agent ADR-0078 |
| `internal/uitext` | ja/en UI string catalogs | |
| `internal/diagram` | terminal mermaid rendering (below the table) | gem-agent ADR-0042/0063 |

- **How `internal/diagram` draws**: it is a view-layer rewrite hooked into the
  TUI's Markdown renderer. A mermaid fence that draws faithfully becomes box
  art in place; one that does not stays source with a one-line reader-facing
  note.
- **`internal/diagram` and the model**: the model is told nothing about
  diagrams, and the transcript keeps its source verbatim.

Autonomous runs (the worker):

| Package | Role | Basis |
|---|---|---|
| `internal/worker` | Phase 3's resident supervisor: the schedule it keeps itself, the desired state, the controls and the launchd registration | design §10, nagent ADR-0002 |
| `internal/workerview` | the versioned JSON answers of `nagent worker … --json`, made from what has been read, with a sample that holds their shape | design §31, nagent ADR-0010 |
| `internal/runbook` | the runbook set: each runbook's TOML head checked, the whole set refused on any fault | design §11 |
| `internal/proctree` | the process table: what a child started, stopped only after its start time is checked | design §11.5 |
| `internal/ledger` | the ledger: one directory per task, every transition checked under a lock | design §11.9–§11.10 |
| `internal/intake` | the many-eyed evaluation at intake: the perspectives, an evaluator's prompt and the strict reading of its answer | design §15 |

Moving and importing configuration:

| Package | Role | Basis |
|---|---|---|
| `internal/migrate` | `nagent migrate`: an old-shape `config.toml`'s model tables moved to model settings files as the text the operator wrote, the cut held to the file before anything is written | design §23.10 |
| `internal/importer` | `nagent import`: gem-agent's and lagent's configuration converted into `config.toml` and a model settings file, and their files copied, never replacing nagent's | design §4, §23.9 |

Tests:

| Package | Role | Basis |
|---|---|---|
| `internal/configtest` | test support: one string written as `config.toml` and the model settings files in `models/` beside it | design §23.2 |
| `internal/archtest` | AST tests that pin the structural rules (below the table) | gem-agent ADR-0072/0073/0074 |

The rules `internal/archtest` pins:

- path packages open through `os.Root`
- reads are bounded
- the rule tier is consulted in one function
- every loader of project content takes the grant (the permission to load)

### The agent core

**The agent core knows nothing about the UI.** What it receives includes these:

- an `Approver` interface
- a set of callbacks:
  - `OnToolCall` / `OnToolDone` / `OnUsage` / `OnNotice` / `OnAutoDecision` / `OnAttach` / `OnRoundLimit`
  - `OnDenied` — every call a hook, the read-only ceiling or the gate denied.
    A worker's child counts them for the breaker (nagent design §16.3)
  - `OnReadOnly` — the read-only ceiling coming into force. It stops the
    `write` lane's background jobs (nagent design §20.8.1)
  - `Calls` — told of every call as it begins and ends, for a worker's child
    (nagent design §31.8)
  - `BeforeOperatorWrite`, `OnOperatorWrite` — the pair around a write the
    operator approved as operator-only (gem-agent ADR-0074)
  - `Declare`, `Callable`, `Route`, `AfterTool` — used under
    `advertise = "on-request"`, nil under "all" (gem-agent ADR-0083 and nagent
    design §18)
    - `Declare`: which registered tools are declared — the built-ins only,
      fixed for the session
    - `Callable`: which tools a call may reach, and the refusal text for the rest
    - `Route`: the resolution of `mcp_call` to the real tool before anything
      shows, judges, runs or records the call
    - `AfterTool`: the loop-side hook that applies a load a tool staged
- three injected capabilities: `PreToolHook` (the operator's pre-tool hooks,
  gem-agent ADR-0044), and `ClipboardImage` and `MediaUpload` (the clipboard
  and GCS media paths, gem-agent ADR-0027/0028)
- a telemetry sink, whose nil value disables auditing

The TUI implements the callbacks by sending Bubble Tea messages, and the plain
REPL by writing to stderr. That is what lets the same loop run under a pty, a
pipe, and `-p`.

### Assembling a session

`cmd` assembles a session in phases (gem-agent ADR-0124, `cmd/startup.go`).
Each phase takes what the earlier ones returned.

1. Resolve the run
2. Admit the project (trust, pins, approval policy)
3. Open the transcript
4. Make the work directory
5. Build the lanes and the registry
6. Load the project's instructions, skills, MCP servers and memory
7. Build the model tier
8. Choose the front end
9. Register the remaining tools and assemble the agent

After that:

- **What changes mid-session**: what `/clear` and the reloads change lives on
  one `liveSession` (`cmd/live.go`), whose methods run between turns only.
- **Where output goes**: where the callbacks' output goes (the TUI program or
  stderr) is decided in one place, `surface`.
- **Teardown**: the session's teardown is one stack, run last-first when the
  session ends.
- **Starting a turn**: the three front ends (`-p`, the TUI, the plain REPL)
  start every turn through `liveSession.turn`.

## The project directory

The current working directory at startup is the project, resolved through
`sandbox.ResolveWriteDir` so it is a real path with symlinks already
followed. Everything else derives from it: which files tools may touch,
where the sandbox permits writes, which `.mcp.json` is read, which
instruction files are collected, and which sessions `--continue` will
consider.

**Two independent boundaries** enforce it, and they fail differently on
purpose:

- **Go-level path confinement** (`internal/tools`) — keeps the path-taking
  built-ins inside the project.
- **Process-level containment** (`internal/sandbox`) — wraps `shell_exec`,
  which takes a command and not a path, in `sandbox-exec`.

### Go-level path confinement

Every path-taking built-in routes through `resolvePath`, which checks in this
order:

1. Convert to an absolute path under the project, and clean it
2. Check containment
3. Resolve symlinks, and check containment *again*

The check in step 3 is what stops a symlink inside the project pointing out of
it.

- **A path that does not exist yet**: symlinks are resolved on the deepest
  existing ancestor before the remaining tail is re-attached.
- **Tree walks**: the navigation tools' tree walks additionally refuse to
  follow symlinks. A walk that follows links can leave the project through a
  link the per-path checks never see.
- **An absolute path through a link outside the roots**: an absolute path
  argument typed through a link outside every root (`~/Dropbox` →
  `~/Library/CloudStorage/Dropbox`) is handled before `resolvePath`, where the
  tool call comes in. Its parent is resolved once, and the argument is replaced
  by the real path when that lies in a root (`sandbox.IntoRoot`, gem-agent
  ADR-0108). The rewritten call is the one shown, judged, run and audited (the
  model's own message keeps what it sent), so no link is consulted between the
  verdict and the run.

### Process-level containment

`shell_exec` takes no path — it takes a command — so it is wrapped in
`sandbox-exec` with a generated SBPL profile. `cmd.Dir` is the project.

Since gem-agent ADR-0073 the profile is the lane the model declares.

| Lane | Profile |
|---|---|
| `read` | denies every write outside scratch, the network, preference writes, foreign signals and the IPC-capable programs; runs unasked |
| `write` | allows writes to the project and work directory but denies the persistent files |
| `operator` | the gem-agent ADR-0001 profile |

- **Split with the rule tier**: the rule tier no longer reads shell text beyond
  a Block floor — the kernel decides.
- **Verification at startup**: both the `read` and the `write` lane are
  verified with real probes and control runs at startup. A machine where the
  `write` lane's denials cannot be confirmed runs unconfined (every shell
  command asks) and says so.
- **`--no-sandbox`**: removes this layer (and the `read` lane) and says so in
  the banner.

### Added directories

Added directories (gem-agent ADR-0099) extend both boundaries without a second
mechanism. Nothing in an added directory is loaded.

- **Judged at startup**: `sandbox.RefuseRoot` judges each one.
- **Go level**: the registry opens it as one more `os.Root` with its level.
  `rootForWrite` refuses a write whose innermost root is `read`.
- **Process level**: the profiles list a write root beside the project. In the
  `read` lane they re-allow reading every added root before the credential
  block.
- **What takes the same list**: the file-read child, the verdict
  (`risk.Classify`), the auto-approve reviewer's payload, `@` mentions and the
  system prompt all take the same list (`Registry.AddedDirs`).

## One turn

```mermaid
flowchart TD
    input["input"] --> refs["@-references expanded"]
    refs --> hist["history append + transcript record"]
    hist --> round["round: compaction check, request, stream"]
    round --> text["text to the UI, and to scrollback at flush"]
    round --> calls["tool calls"]
    calls --> ladder["auto-approve ladder, when on"]
    ladder --> gate["human gate, when not approved"]
    gate --> exec["execute, result into history"]
    exec -->|tool calls present| round
    text -->|text only| done["done"]
```

Per-round details that matter:

- **Thought signatures** are captured from every response Part and
  replayed on the next request, in the order thoughts → text → function
  calls. Gemini 3 rejects a function-call part sent without its
  signature, so this is a hard requirement rather than an optimisation.
- **Function responses are coalesced**: when one assistant turn issued
  several calls, all their responses travel in a single user Content.
- **Untrusted content is wrapped at send time**, not at store time. Tool
  results and `@`-attachments are stored raw and enclosed in the
  **session-scoped** nonce tag (nlk/guard) on each request; the system
  prompt carries the matching `{{DATA_TAG}}`.
  - **Why one tag per session**: it keeps the request prefix byte-identical so
    implicit caching fires (gem-agent ADR-0018). Reuse is sound because Wrap
    refuses content containing the tag name.
  - **Side-calls** (risk eval, compaction, summaries): these keep fresh
    per-call tags.
  - **Fields outside the tag**: two tool-message fields, `denial` (gem-agent
    ADR-0060) and `runtime_note` (gem-agent ADR-0075), ride outside the tag by
    provenance. They are set only where `Agent.Run` builds the tool message;
    `internal/archtest` pins that.
- **Text from outside the runtime is made inert where it enters the
  display**, not where it is shown (gem-agent ADR-0093). The transcript and
  what the model receives stay verbatim.
  - **TUI messages**: every string a message carries is rewritten at the top of
    `Update` by reflection — control characters removed, sequence bodies kept
    as text.
  - **Callbacks that hand text back**: every one is wrapped in `New`.
  - **The Markdown renderer**: it decodes character references (`&#27;`) into
    real controls, so its output is held, where the renderer is built, to the
    SGR it writes itself.
  - **The plain REPL and `-p`**: they wrap their streams when, and only when,
    the stream is a terminal.
- **A response with neither text nor tool calls is never stored.** An
  empty part in the history makes every later request fail with 400. A
  content-filter block retries once, then reports the reason.
- **Round budget**: `[agent].max_turns` is an intervention checkpoint
  (gem-agent ADR-0040), not a guillotine — a loop detector escalates three
  identical consecutive calls immediately; the limit runs a progress
  review and asks (or, in auto mode with a confident "progressing",
  continues with a notice); extensions stop at the hard cap of
  3× max_turns. The file-search child keeps its plain hard bound.
- **The stream reports itself** (gem-agent ADR-0033): the backend feeds an
  observer with chunk liveness, backoff retries, and thought summaries;
  the TUI renders them as the heartbeat, the retry line, and the
  thought stream. Display-only — none of it enters the history, and of
  the three only a retry is also written down: each one leaves a
  `model_retry` record in the transcript, from every model call
  (gem-agent ADR-0116).
- **One tool runs a nested turn loop**: `agentic_file_search`
  (gem-agent ADR-0037) builds a fresh child agent per call — own history and
  nonce tag, a read-only tool subset, a deny-all approver, no
  transcript — and its report re-enters this loop as an ordinary
  nonce-wrapped tool result. Its audit events carry an `agent` label.

Images (gem-agent ADR-0012) enter as attachments, by these routes:

- `@` for the operator: project paths, plus absolute and `~` paths for the
  attachment extensions (images, documents, audio and video), because `@` is
  parsed from typed input alone. `@clipboard` is read via osascript
- the `view_image` tool for the model, confined to the project. A Gemini
  function response cannot carry pixels, so the agent follows the tool result
  with a user-role message bearing the image part

Bytes are MIME-sniffed, capped, stored in the transcript, and shown to the
compaction summariser only as placeholders.

## Approval

### Calls that pass the gate

Mutating tools pass the gate. They are:

- `write_file` / `edit_file`
- `shell_exec` in its write and operator lanes. A verified read-lane command is
  non-mutating and passes no gate
- `save_memory` / `delete_memory`
- `web_search` / `web_fetch`. The query and the URL are egress
- every MCP tool

There are three answers: `y` allows once, `a` allows that tool for the session,
`n`/Esc denies. A denial is returned to the model as a result, never as
silence. Answers are also selectable with ←→/Tab + Enter, because a Japanese
IME swallows letter keys.

The `ask_user` dialog (gem-agent ADR-0036) shares this grammar but is not an
approval: the tool is read-only and never gated.

### Per-tool overrides

The operator can override this per tool (gem-agent ADR-0008). `[approval.tools]`
in the global config, and `<project>/.nagent.toml` for the project, map a tool
name (or a `mcp__server__*` prefix) to one of:

- **`always`** — gate in every mode, ladder skipped.
- **`never`** — no gate in any mode. It does not lift the rule tier's Block
  floor, so a `shell_exec` command matching a blocked pattern still asks.

The project scope may tighten anywhere and may loosen only in a directory
listed in `[approval].trusted_projects`; ignored entries are named at startup.

### The verdict and the rule tier

Every call is judged in one place, `Agent.decide` (gem-agent ADR-0072 §1). It
resolves the tool, whether the call mutates, and the verdict (the rule tier's
tier, the operator-only floor, the lane), and every gate reads that result. An
architecture test keeps the rule tier out of every other function.

The rule tier judges file tools by exact target on the real path. Two kinds of
call are operator-only:

- **A write into the files later sessions trust**: the instruction files,
  `.mcp.json`, `.nagent.toml`, the sibling runtime's `.lagent.toml`, and `.git`.
  Neither an allowlist nor the model tier ever lifts it.
- **A read tool on a credential path**: `.env`, keys — the sandbox's one
  credential list. It is operator-only the same way, and the walks withhold
  such entries with a count (gem-agent ADR-0085).

For shell commands the rule tier judges a Block floor alone (`sudo`, `rm -rf`,
`curl | sh` and kin); for everything else the lane decides (gem-agent ADR-0073).

| Command | Treatment |
|---|---|
| verified read lane | not mutating, passes no gate |
| write lane | Review tier |
| operator lane, and any command without a sandbox | operator-only |

### Auto-approve

Auto-approve is opt-in; `shift+tab` toggles it, mid-run included. With it on, a
mutating call is treated as follows. The sandbox applies in all modes.

- **Classified blocked or operator-only**: always asks. The blocked tier is a
  floor the model cannot lift.
- **Uncertain**: goes to a model evaluation that must both approve **and** be
  confident.
- **Memory writes**: the exception. They are Review-tier but skip the
  evaluation entirely and always ask, because the evaluator is the party that
  proposed the write (gem-agent ADR-0020 §6).
- **Any failure path**: asks.

The model evaluation also sees the following, as wrapped evidence:

- **The operator's typed request**: on every evaluation (gem-agent ADR-0038,
  the round cutoff removed by gem-agent ADR-0054). Misalignment escalates.
- **An MCP tool's own description**: MCP calls additionally carry the
  description the server publishes (gem-agent ADR-0046). It is a claim, never a
  fact; a self-arguing description escalates.

### Changes from the settings screen

`/settings` shows every setting with its provenance and edits what can take
effect now: the approval policy, auto-approve, auto-compaction, and the MCP
servers and tools that are on. Rows that cannot take effect until restart (the
theme among them) are shown read-only rather than offered as edits that would
do nothing.

Persisted policy goes to `~/.config/nagent/policy.toml`, a machine-owned file
that wins collisions with the hand-written `config.toml` (gem-agent ADR-0009).
`config.toml` is never rewritten, so its comments survive.

## Context

The status line shows occupancy against the model's input window — from
`[model.main].context_window` if set, else model metadata, else the 1M family
estimate marked `~` (Vertex does not report `inputTokenLimit`). The same
value drives auto-compaction, which is why it is resolved in every mode
including `-p`.

At `[agent].compact_at_pct` of the window, between rounds, the older part
of the conversation is replaced by a summary and the recent part kept
verbatim. The cut never lands on a tool result, so no function response
is orphaned. The summariser gets no tools and reads the transcript as
nonce-wrapped data; the summary comes back as an attachment, quoted as
data. Any failure leaves history untouched.

## Persistence

### Session records and resuming

A session is one JSONL file under
`~/.local/state/nagent/sessions/projects/<escaped path>/`. **It is both the
diagnostic log and the resume source.**

- **Layout**: per project, the memory convention (gem-agent ADR-0022). Legacy
  flat files under `sessions/` are read in place, never moved.
- **The file**: mode `0600`, named by timestamp.
- **Moving the state root**: `NAGENT_STATE_DIR` relocates the whole state root
  for test/drill isolation.
- **How much is recorded**: records that carry conversation state are complete
  (tool-call arguments, attachments, thought signatures). Diagnostic records
  stay summarised and are skipped on load.
- **Compactions**: they are recorded and replayed, so a compacted session
  resumes compacted.

`--continue` picks the most recent session **of this project that has a
conversation in it**; `--resume <id>` names one.

- **A session of a different project directory**: refused, rather than warned
  about.
- **A session recorded on another model settings file**: can be resumed. A
  destination the conversation has not been sent to is confirmed first, and
  refused where nobody can be asked (nagent ADR-0009).
- **Ids**: validated as ids and never interpreted as paths.

### How memory is stored

Memory (gem-agent ADR-0020) lives beside the sessions, one markdown file per
fact. It is in `~/.local/state/nagent/memory/global/` and
`memory/projects/<escaped path>/` (a `.project` marker guards the lossy
escaping).

- **Reading**: everything is injected into the system prompt at session start
  under a budget, framed as agent-recorded background knowledge.
- **Writing**: `save_memory`/`delete_memory` are approval-gated and classified
  Review, never Safe. Memory is a persistence vector for injected instructions,
  so the write is where the human reviews.

### Trust records and persistent-file changes

Beside the sessions, two more things persist per project.

- **`policy.toml`** (machine-owned): the trust decision of gem-agent ADR-0023
  carries the content pins of gem-agent ADR-0074 — the SHA-256 of every
  agent-facing file the project provides, and `pinned_at` marking the set as
  recorded. The loaders read only what the pins allow (`cmd/pins.go`'s grant).
- **`persistent.json`** (in the project's state directory): the digests of the
  persistent files under the project as the last session left them. The next
  start notes what changed since, and each session reports what it added or
  changed at `/clear` and exit (`persistent_changes`).

### Telemetry

Telemetry (gem-agent ADR-0035, design §6) writes audit events to a local log
under the state root (on by default) and, when enabled, out to Cloud Logging
and an OTLP collector, the one outbound channel.

- **What is recorded**: sessions, tool calls with outcomes, approval decisions
  and token usage, metadata only. Events from the file-search child agent carry
  an `agent` label.
- **Where it is set**: only the operator's global config can enable it or aim
  it; a project file structurally cannot.
- **On failure**: export failures warn once and never block the session.
- **At exit**: shutdown flushes with a 3s cap.

## Configuration and drop-in behaviour

`~/.config/nagent/config.toml`, and the model settings file it names with
`set` in `[model]`, `models/<name>.toml`. Both are decoded strictly (unknown
keys are errors), and the precedence is flags > file > defaults. The models,
and where they are reached, are decided by the model settings file alone;
nothing is read from the environment (design §23). Model names are always
configured, never compiled in.

Nothing per-project is required.

### Instruction files and the grant

`AGENTS.md` / `AGENT.md` / `CLAUDE.md` / `GEMINI.md` are collected from
`~/.config/nagent/`, then ancestor directories outermost-first, then the
project. The walk stops at `$HOME`, because an instruction file is obeyed as
instructions.

The project's own files load under the grant, which is decided before anything
of the project is read.

- **Conditions**: the directory must be trusted (gem-agent ADR-0023) and each
  file's content must match its pin (gem-agent ADR-0074). A changed file is
  asked about at an interactive start and left out otherwise.
- **What else the same grant decides**: whether `.mcp.json` and the project
  skills may be read, and whether `.nagent.toml` may loosen the approval
  policy.

### MCP servers

MCP servers come from `~/.config/nagent/mcp.json` and `<project>/.mcp.json` in
Claude Code format; the project wins a name collision. `--mcp on|off` overrides
`[mcp].enabled` per run.

A timed-out call kills the server child and the next call respawns it. MCP's
`notifications/cancelled` may be ignored by the receiver, so nagent does not
send it — the kill is what reliably unblocks the reader.

### Reloading mid-session

`/mcp reload` and `/skills reload` (gem-agent ADR-0039) re-run the startup paths
mid-session.

- **Trust**: the startup trust decision is used, with the pins re-checked. A
  file that changed since is left out and named.
- **What follows, and the record**: tool declarations and the system prompt's
  skill section follow, and the reload is audited.

### Skills

Skills (gem-agent ADR-0010/0011) follow the same arrangement as MCP, and are
read in Claude Code's format from two places:

- **`~/.config/nagent/skills`**: nagent's own. A skill installed for Claude Code
  is copied in, not linked (gem-agent ADR-0076).
- **`<project>/.claude/skills`**: shared.

The system prompt holds one description line each. Bodies are loaded on demand
via the read-only `load_skill` tool or injected directly by `/skill <name>`.
Either opens with Claude Code's line `Base directory for this skill: <dir>`, so
the skill's own scripts can be run (gem-agent ADR-0070).

`load_skill` results are the one tool output *not* nonce-wrapped: skill bodies
are operator-installed instructions. The exemption is bounded by reads confined
to discovered skill directories.

## Failure behaviour, in one place

| Situation | What happens |
|---|---|
| Content filter blocks a response | announced, retried once, then reported by name |
| Model returns nothing | reported with the finish/block reason, never stored |
| Summarisation fails | history untouched, turn continues; twice disables auto-compaction |
| Tool denied or errors | result string to the model, so it can react |
| MCP call times out | server killed, respawned lazily on the next call |
| 429 / 5xx before any chunk | exponential backoff retry; never after output has been consumed |
| Session log unwritable | warning, session continues (a broken log must not stop the agent) |
| Resume target unreadable | fatal — the operator asked for that history |
| Telemetry export fails | one warning, then silent degradation — never blocks the session |
| Connection dies mid-turn (kind=vertex) | the HTTP/2 health check closes it, and the turn ends with "the connection to Vertex AI was lost — send a message to continue from here" (details below the table) |
| A tool ignores cancellation | the file walks stop on their own, and the agent stops waiting for any other call; the turn ends either way (details below the table) |
| The file-search child agent fails | error result to the model; the spend is tallied anyway |
| Round limit reached | progress review + dialog (auto mode may continue itself); extensions up to 3× max_turns; the stop message teaches "continue", never /clear (gem-agent ADR-0040) |
| SIGINT | cancels the turn, not the process (escalation: see "A tool ignores cancellation" below) |

**Connection dies mid-turn** (gem-agent ADR-0100):

- **The health check**: a ping after 31s without a frame, and 15s to answer.
- **When there is no warning**: a silent but live stream is never warned about.
  Long contexts and big file writes are measured minutes of silence.
- **kind=openai**: the status line warns after 90 s of silence.

**A tool ignores cancellation** (gem-agent ADR-0065):

- **The file walks**: stop on their own within one syscall and return a labelled
  partial result.
- **Any other call**: abandoned by the agent's floor 1 s after the cancel
  (`outcome = abandoned`). A late return is recorded, and a mutating one
  announced next turn.
- **If even that is not enough**: the second Ctrl+C warns, the third quits the
  process — in the TUI, the plain REPL and `-p` alike. The transcript is written
  per event, so everything up to the wedged call is on disk.
