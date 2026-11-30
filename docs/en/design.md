# Detailed design: nagent

> Date: 2026-11-30
> Status: Approved (2026-11-30)
> Parents: [architecture.md](architecture.md), [nagent-rfp.md](nagent-rfp.md)
> Measured at: gem-agent 97eb24f (v0.110.1), lagent 8c9ad65
> Scope: all of Phase 2. For Phase 3, only boundaries and types (§9); each step's detail is added at the start of that step

## 1. Common conventions

- **How code moves**: gem-agent 97eb24f's `cmd/` and `internal/` are the starting point. From lagent come the features only it has and the OpenAI-compatible implementation in `internal/llm`. Each package's doc comment names the repository and commit it came from.
- **ADR references in comments**: a reference such as "ADR-0073" gets the repository's name: "gem-agent ADR-0073", "lagent ADR-0032". nagent's own decisions are nagent ADRs in `docs/{en,ja}/adr/`. The first, nagent ADR-0001, is "gem-agent and lagent are the starting points, their sources pinned by commit", in the same shape as lagent ADR-0001.
- **Product-specific values**: `gem-agent`, `GEMAGENT_`, `.gem-agent.toml`, `~/.config/gem-agent` and `~/.local/state/gem-agent` become `nagent`, `NAGENT_`, `.nagent.toml`, `~/.config/nagent` and `~/.local/state/nagent`. Every one is listed in §5 and §9 of the coverage table (appendix).
- **Tests**: §7.

## 2. Configuration and backends

### 2.1 Configuration shape

```toml
[backend.gemini]            # the operator names it
kind     = "vertex"
project  = "my-project"
location = "global"         # the Gemini 3 and 4 families: global, us, eu only
safety   = "default"
bucket   = ""               # GCS relay for attachments (kind=vertex only)

[backend.local]
kind     = "openai"
provider = "lmstudio"       # lmstudio | ollama | mlxserve | openai
base_url = "http://localhost:1234/v1"
api_key  = ""
trace    = ""               # where to record requests and responses (kind=openai only; lagent's LAGENT_LLM_TRACE)

[model.main]
backend        = "gemini"
name           = "gemini-3.8-flash"
thinking       = "high"
context_window = 0          # 0 means detect

[model.risk]                # nothing written: the same as main; anything written: a slot of its own (§2.2)
name     = "gemini-3.7-flash"
thinking = "low"

[model.summary]
[model.librarian]
```

- The items of `[backend.*]` are fixed per kind. An item that does not fit the kind (`bucket` on kind=openai, for example) is a startup error. An unknown item is an error too, as in both runtimes today (unknown-key detection).
- The uses in `[model.<use>]` are limited to four: `main`, `risk`, `summary` and `librarian`.

### 2.2 Assigning uses

gem-agent's current assignment (`cmd/startup.go:716-755`, gem-agent ADR-0082 and 0083) is carried over as it is.

| Use | Nothing written | Any of `name`, `thinking`, `backend` written |
|---|---|---|
| risk | the same as main (main's backend, name and thinking) | a slot of its own. Of the unwritten items, backend and name take main's values, and thinking takes the model's default (nothing sent; a use does not inherit main's thinking) |
| summary | the same as main | as above |
| librarian | the same as risk (risk's own slot if it has one, otherwise main) | as above |

`context_window` is 0 (detect) for any use that does not set it.

**The `backend` axis is new in nagent** (gem-agent has none), so two more rules are fixed:

- When a use's `backend` names a profile of a different kind from main's backend, `name` must be written; otherwise it is a startup error. This keeps a Gemini model name from being sent to an OpenAI-compatible server (finding N7).
- Writing `backend` alone also makes the use a slot of its own, with the model's default thinking, the same rule as writing `[model].risk` in gem-agent. `/settings` shows "own slot (thinking: model default)".

The rule is shown in two places:

- `/settings`: a use without a slot of its own shows "same as main" or "same as risk", in the shape of gem-agent's "follows model.thinking".
- import: gem-agent's `[model].risk`, `risk_thinking`, `summary`, `librarian` and `librarian_thinking` are copied as written, and items that were not written stay unwritten, so the assignment after import is the same as in gem-agent.

Other rules:

- If main has no `backend`, the only profile is used when there is exactly one. With two or more, it is a startup error that asks for `[model.main].backend`.
- With no profile at all and a project in the environment (`NAGENT_PROJECT` or `GOOGLE_CLOUD_PROJECT`), an implicit kind=vertex profile named `default` is made (location `global`, safety `default`). gem-agent started from environment variables alone, without a configuration file, and nagent keeps that working as a superset (added 2026-11-30, when step 3 was done).
- A use whose backend names a profile that does not exist is a startup error. When it cannot be reached, evaluation fails closed: risk evaluation approves nothing and asks the human (denies under `-p`). It never falls back to another profile.
- **When risk evaluation is assigned to a kind=openai profile**, the startup display adds one line. It stops nothing (architecture §4 item 1). It says three things:
  - The fact.
  - That local models have been measured approving MCP writes they should not have.
  - What to do next: `[model.risk].backend` and `name` can point it at a Vertex model; if `thinking = "none"` is written, it must be changed at the same time, since Vertex does not take it (§2.3).

### 2.3 Thinking levels

The values the configuration file's `thinking` takes are gem-agent's configuration vocabulary (`minimal`, `low`, `medium`, `high`, `xhigh`; unwritten means the model's default) plus `none` for kind=openai. Adding `none` widens the vocabulary, and is needed to carry lagent's `reasoning_effort = "none"` (its risk-evaluation default) across. `default`, as in gem-agent today, is accepted only by the flag (`--thinking`) and the slash command (`/thinking`), where it means "back to the configured value" (gem-agent `internal/config/config.go:408, 417, 639`).

| Value | kind=vertex | kind=openai |
|---|---|---|
| unwritten | nothing sent | nothing sent |
| `none` | startup error, naming the key and the value to change it to | `reasoning_effort: "none"` |
| `minimal`, `low`, `medium`, `high`, `xhigh` | as in gem-agent (a value the model rejects gives, as in gem-agent, a 400 on the first turn with a hint) | the same value as `reasoning_effort` (LM Studio validates it and maps it to the model; mlx-serve validates nothing) |

`--thinking` and `/thinking` move main's level (gem-agent ADR-0098, the live dial).

### 2.4 Flags and environment variables

| Input | What it sets |
|---|---|
| `--model` | `[model.main].name` |
| `--thinking` | `[model.main].thinking` |
| `NAGENT_MODEL` | `[model.main].name` |
| `NAGENT_PROJECT`, `GOOGLE_CLOUD_PROJECT`, `NAGENT_LOCATION`, `GOOGLE_CLOUD_LOCATION` | `project` and `location` of main's backend. If main's backend is not kind=vertex they are not used, and the startup display says they were not used |
| `NAGENT_PROVIDER`, `NAGENT_BASE_URL`, `NAGENT_API_KEY`, `NAGENT_REASONING_EFFORT` | the matching items of main's backend; if it is not kind=openai, they are likewise not used and the display says so |
| `NAGENT_LLM_TRACE` | `trace` of main's backend (kind=openai only) |
| `NAGENT_STATE_DIR` | the state directory (today's `GEMAGENT_STATE_DIR`, `LAGENT_STATE_DIR`) |
| `NAGENT_MCP_STDERR` | the switch that shows MCP servers' standard error (today's `*_MCP_STDERR`) |

Precedence is as in both runtimes today: flag > environment variable > configuration > default. `/settings` shows where each value came from (gem-agent ADR-0009).

The environment variables exported to child processes (`NAGENT_WORK_DIR`, `NAGENT_SESSION_ID`, `NAGENT_PROJECT_DIR`) change name. Operators' hooks and scripts need rewriting, so the migration guide lists them.

The rule that partitions the namespace into variables the runtime reads for itself and variables it exports to children (gem-agent ADR-0087), and its check (archtest), carry over under `NAGENT_`.

The variables the older runtimes read for themselves (`GEMAGENT_*`, `LAGENT_*`) are not removed from child processes. To nagent they are another product's namespace. Only one's own namespace may be removed, and the operator's environment is left alone (gem-agent ADR-0087, `internal/sandbox/lane.go:931-939`). Removing them would keep `GEMAGENT_PROJECT` and `GEMAGENT_STATE_DIR` from reaching a gem-agent or gem-usage-lens run under nagent.

Even so, if `LAGENT_API_KEY` is left in the environment for the old lagent while nagent is in use, the key reaches child processes (finding F8). Two things deal with that:

- The migration guide lists the variables to `unset` once the older runtimes are no longer used.
- `nagent import gem-agent|lagent` lists, by name only (never the value), any of the old runtime's own variables that are set in the environment at that moment. It only reports, and changes nothing.

The list is gem-agent 97eb24f's `runtimeOwnEnv` (`GEMAGENT_STATE_DIR`, `PROJECT`, `LOCATION`, `MODEL`, `MCP_STDERR`) and lagent 8c9ad65's counterpart (`LAGENT_STATE_DIR`, `PROVIDER`, `BASE_URL`, `MODEL`, `API_KEY`, `REASONING_EFFORT`, `LLM_TRACE`, `MCP_STDERR`).

### 2.5 Showing the assignment

- **Startup display**: one line per use, in the form `main: gemini (vertex) gemini-3.8-flash high`. Uses that are the same as main share one line.
- **`/settings`**: per use, backend, name and thinking, each with where its value came from.
- **Transcript header** and **usage records**: each use's profile name and kind are added (§6.3).

## 3. internal/llm

### 3.1 Merging the types

`types.go` is almost the same in both. To gem-agent's, these are added:

| Type.field | From | Handling |
|---|---|---|
| `ToolCall.ArgsError` (`args_error,omitempty`) | lagent | added; §3.2 |
| `Response.Truncated()` | lagent | added (`FinishReason == "length"`) |

What only gem-agent has (thought signatures, `BlockReason`, `Attachment.URI`, `RetryEvent`, `WithSource` with `SourceWebSearch` and `SourceWebFetch`) is kept as it is. The kind=openai backend returns signatures empty and accepts the `WithSource` context. The retry-recording hook (`SetRetryRecorder`) is implemented in the same shape for kind=openai, because gem-agent's archtest (TestEveryModelCallNamesItsSource) requires every model call to name its source.

### 3.2 ArgsError

- A call for which the backend set `ArgsError` reaches neither the approval ladder nor the tool.
- The model gets the reason, "the arguments are not a JSON object", as the tool result, and the transcript records it.
- A test pins it: for a call with ArgsError, the tool does not run, no approval is asked, and the reason comes back.

### 3.3 The kind=openai implementation

lagent's `internal/llm/openai.go` moves over, including its retries, SSE assembly, assembly of argument deltas, and the partial turn on `length`. `checkRiskModel`, which stops startup when mlx-serve does not list the model, moves from lagent's `cmd/risktier.go:23` (called at `cmd/startup.go:632`) and applies when the risk-evaluation use is kind=openai with provider=mlxserve.

**Built-in web tools**: `web_search` uses main's backend and `web_fetch` uses summary's backend (gem-agent `cmd/startup.go:741`). Each is registered only when that use's backend is kind=vertex. When one is not registered, the startup display says so and that MCP (brave-search, web-fetch) can supply it — unless that server is connected this session, which leaves the operator nothing to do: then nothing is printed. The note is in the operator's language, like the rest of the startup display (2026-11-30, operator's decision). The OpenAI-compatible transport does not yet name a dead connection (gem-agent ADR-0100), so on kind=openai lagent's stall warning stays (settlement row B-tui-02; a product difference).

**The identity sentence of the system prompt**: the prompt is gem-agent's (J-cmd-1 and J-cmd-2 in §5.5), except the one sentence that tells the model what it runs on, which follows main's kind. kind=vertex keeps gem-agent's sentence (Gemini on Vertex AI); kind=openai says a language model on an OpenAI-compatible server. A local model is not told it is Gemini; this is the rule that a difference coming from the backend is a property of the kind (§5.1). Added in step 4; the pre-release verification found it missing from the design, and the operator chose to add it here (2026-11-30).

## 4. nagent import, and the notice for old projects

### 4.1 What is copied

`nagent import gem-agent|lagent [--dry-run]`

| What | Old location (gem-agent's; for lagent, substitute the name) | nagent's location |
|---|---|---|
| Configuration | `~/.config/gem-agent/config.toml` | `~/.config/nagent/config.toml` (through the conversion in §4.2) |
| MCP configuration | `~/.config/gem-agent/mcp.json` | `~/.config/nagent/mcp.json` |
| Machine-wide instruction files | `~/.config/gem-agent/{AGENTS,AGENT,CLAUDE,GEMINI}.md` | the same names under `~/.config/nagent/` |
| Machine-wide skills | `~/.config/gem-agent/skills/` | `~/.config/nagent/skills/` (copied as a directory, not linked; gem-agent ADR-0076) |
| Risk rules (base layer) | gem-agent: riskbook's base layer; lagent: `~/.config/lagent/risk-rules.md` | nagent riskbook's base layer (lagent's rules are copied as hand-written base-layer rules) |
| Risk rules (project layer) | gem-agent: `<state>/risk-rules/projects/<esc>/rules.md` (`internal/riskbook/store.go:39-50`) | `~/.local/state/nagent/risk-rules/projects/<esc>/rules.md` |
| Approval policy and trust pins | `~/.config/gem-agent/policy.toml` (beside the configuration file; `internal/config/policyfile.go:166`) | `~/.config/nagent/policy.toml` |
| Memory | the memory in the state directory | the same place |
| Persistent-file snapshots | `<state>/<esc>/persistent.json`, `added-persistent.json` | the same place. Without them, the first run reports "changed" |

Not copied: transcripts, work directories (workdirs), usage records, caches.

### 4.2 Converting the configuration

- gem-agent's `[gcp]` and `[model]` go to `[backend.gemini]` (kind=vertex) and `[model.main]`, `[model.risk]`, `[model.summary]`, `[model.librarian]`. A use's thinking level such as `risk_thinking` goes to that use's `thinking`.
- lagent's `[llm]` and `[model]` go to `[backend.local]` (kind=openai) and `[model.main]`, `[model.risk]`.
  - Defaults lagent applies today that differ from nagent's are written as explicit values. For example, `risk_reasoning_effort` (lagent's default `none`; nagent's default sends nothing) is written as `[model.risk].thinking = "none"`, so a lagent operator's risk evaluation stays as fast as it was.
  - The values written are listed.
- `mcp.advertise`: lagent's `deferred` becomes `on-request` in nagent's (gem-agent's) vocabulary. The default is gem-agent's `all`, so a lagent operator who never wrote a value moves to `all`; the list says so.
- `telemetry`: gem-agent's `[telemetry]` picks one outward destination with `backend` (`gcp`, `otlp-grpc`, `otlp-http`). It is copied to the per-destination tables (§6.1): `backend = "gcp"` goes to `[telemetry.cloud_logging]`, `otlp-*` to `[telemetry.otlp]` (`protocol`, `endpoint`, `insecure`, `headers_file`), with `enabled` copied.
- lagent's `approval.model_tier`: nagent has no matching key (gem-agent is canonical). It is not copied, and the list says "this setting is gone; with `--auto`, the model judges every Review call".
- A key that cannot be converted is not copied, and is listed with the reason.

### 4.3 Rules

- The old directories are only read, never written.
- A file that already exists on nagent's side is not overwritten. That item is not copied and is listed. To replace it, the operator removes nagent's file first.
- `--dry-run` writes nothing and lists what would be copied and what would not.
- Both gem-agent and lagent can be imported. A second import does not copy an item that already exists, by the no-overwrite rule. The profiles get different names (`gemini` and `local`), so both remain.
- The list goes to standard output. The exit code is 0 even when something could not be copied, and non-zero only when a write fails.

### 4.4 Importing a project, and the notice

- At startup, if the project directory has `.gem-agent.toml` or `.lagent.toml` and no `.nagent.toml`, one line says so.
  - It carries the fact (there is an old configuration, and nagent does not read it) and the command to run next (`nagent import --project`).
  - It is shown once per session for a given project.
- `nagent import --project [gem-agent|lagent] [--dry-run]` copies the current project's old configuration to `.nagent.toml`. The option the operator chose, "notice it when found", included "show the import step that creates `.nagent.toml`, and the operator decides whether to create it"; this command is that step.
  - It never writes the old file, and does nothing if `.nagent.toml` already exists.
  - The new `.nagent.toml` falls under trust pinning (pinned by content; gem-agent ADR-0074), so the next startup asks the operator whether to trust it.

## 5. The settlement table

### 5.1 The rules applied, and the counts

| Rule | Decided by |
|---|---|
| A "conflict" — the same input giving a different result — settles on gem-agent, including lagent's local-LLM-driven differences | the operator (2026-11-29, 2026-11-30) |
| A feature only one side has that does not change the other's results ("addition") goes in | RFP §3 |
| A difference that comes from a backend's capabilities (web grounding, GCS, the PDF part, request tracing, naming a dead connection) becomes a per-kind property | RFP §3 (product difference) |
| lagent's measured improvements to the text the model sees go into every backend | the operator (2026-11-30) |
| A defect found is built on the correct side | organization policy (known defects are not left in place) |

| Settlement table | Rows | Conflict | Addition | Product difference | Name only |
|---|---|---|---|---|---|
| Scope A (safety layers and the rest; agentkit's table S1–S11 and the two verification findings F4, F9) | 14 | 5 (S1, S2, S9, F4, F9's reason text) | 4 (S4, S7, S8, S10) | 3 (S3, S5, S6) | 2 (S11, F9's profile order) |
| agent, session, llm (appendix) | 61 | 11 | 20 | 27 | 3 |
| tools, mention, config, screen, cmd (appendix) | 84 | 20 | 38 | 17 | 9 |

The appendix tables' "proposed settlement" and "needs a decision" entries are decided by the rules above, as §5.2–§5.5 set out. The appendix tables are kept unedited as working material.

### 5.2 What changes for a lagent operator (goes into the migration guide)

**Where the judgment loosens**:

| Settlement | Change | Source |
|---|---|---|
| What the model judges under auto-approval | With `--auto`, the model judges every Review call (lagent: shell writes only, and none by default) | B-agent-03, B-cmd-08, B-config-05 |
| MCP in a read-only session | Left to the model's judgment | B-agent-04 |
| The round limit | A progress judgment can keep an unattended run going (lagent stops). lagent's "recent calls" display stays | B-agent-10, B-cmd-10 |
| Risk rules | Project-layer rules the operator approved can tilt judgments toward approval (gem-agent's riskbook) | B-cmd-09, B-config-10 |
| Allotting one round's results | The window-measured budget that cuts results goes away. With a small-window local model, one round's large results can make later turns fail (the case lagent ADR-0034 records) | B-tools-04 |
| Credential judgment of a write path | The whole path is judged instead of its words, so a write to a file whose name contains a word such as `.ssh` is no longer stopped (gem-agent fixed this as a false positive) | scope A S2 |
| JSON from a PreToolUse hook that is not a verdict | Read as a verdict even with no verdict field; a malformed one is not reported (gem-agent ADR-0044's specification) | scope A S9, finding F3 |
| JSON from a context-injecting hook that is not a verdict | `additionalContext` is injected (lagent reports it and injects nothing) | finding F4 |

**Other changes** (the main ones; the appendix tables have them all):

| Change | Source |
|---|---|
| The system prompt and the placement of session facts take gem-agent's shape. The byte-stable prompt lagent kept for its prefix cache (measured: one changed line took 2 s to 118 s) and memory placed in a facts message (measured: compliance 0/18 → 5/6) go away | J-cmd-1, J-cmd-2 |
| The default for showing MCP tools becomes `all`. Loading on demand becomes gem-agent's `on-request`, which registers the librarian's `find_tools` together with `mcp_load` (gem-agent `cmd/mcpadvertise.go:77, 504`). lagent's always-registered `mcp_load` implementation goes away | J-cmd-3, decision 5 |
| summarize_file and agentic_file_search are registered by default on kind=openai too | J-cmd-6 |
| The thinking vocabulary becomes gem-agent's (`none` only on kind=openai; §2.3) | J-cmd-4 |
| The `version` subcommand goes away (use `--version`) | coverage table §2 |
| The telemetry local log is written by default (lagent had no telemetry) | RFP §2 |
| `/remember` and `/forget` stay (an addition only lagent had) | coverage table §3 |

### 5.3 What changes for a gem-agent operator

| Change | Source |
|---|---|
| When a path outside the roots is refused, the model is pointed to request_directory | B-agent-17 (the operator's decision) |
| The model is also told about a reference that could not be attached | B-agent-18 (the operator's decision) |
| An absolute image path without `@` (an image dropped on the terminal) is attached, and `\ ` is read as an escaped space | B-mention-03, 04 (the operator's decision) |
| The note that credential files were not read survives the output cap | B-tools-06 (defect fix) |
| Auto-compaction switched off by failures comes back on `/clear` and in a new session (one the operator switched off on the panel stays off) | B-agent-33 (defect fix; revised 2026-11-30) |
| Names, locations and environment variables become `nagent`, copied by `nagent import` | §1, §4 |
| The per-use assignment display and the telemetry local log are added | §2.5, §6 |

### 5.4 Defect fixes (the older runtimes get the issue drafts in §8)

| Defect | Side to fix | Shape in nagent |
|---|---|---|
| ArgsError is not read, and the tool runs with empty arguments | lagent | §3.2 |
| The credential note disappears at the output cap | gem-agent (lagent fixed it in e6e8f47) | lagent's fix moves over (truncate the body only and append the notes after it) |
| Auto-compaction switched off by failures does not come back | gem-agent | Both upstreams' fix (gem-agent 7ba4630, 42271c6, 83ff79d, d1333ef, and lagent's four equivalents). The switch-off is marked only when the failures make it; `/clear` and a new session turn it back on only when marked, and clear the failure count and the one-time notice. An operator's switch on the panel clears the mark and is kept, and switching it back on starts the failure count over. An operator who switches it while the failing call is out has the last word |

The third row was revised on 2026-11-30, before step 6 (the operator's decision). As approved it read "lagent's handling (on `/clear` and in a new session, restore the configured value and clear the failure count)". The same day both upstreams fixed, as a defect, `/clear` turning back on an auto-compaction the operator had switched off, and converged on the form above. Following the approved form would have brought into nagent alone a behaviour the upstreams fixed.

### 5.5 How each open question is decided (every "needs a decision" entry in the appendix tables)

| Open question | Decision |
|---|---|
| Coverage 1, 2, 4, 6–8 (`--model`, thinking levels) | §2.2–§2.4 |
| Coverage 3 (`completion` subcommand) | as in gem-agent (cobra's default stays) |
| Coverage 5 (`gcp.bucket`) | an item of a kind=vertex profile (§2.1) |
| Coverage 9 (`mcp.advertise`) | gem-agent's vocabulary and default; import converts (§4.2) |
| Coverage 10, 11 (telemetry shape) | per-destination tables (§6.1); gem-agent's `[telemetry]` is converted by import (§4.2) |
| Coverage 12 (`approval.model_tier`) | no such key (§4.2) |
| Coverage 13–22 (environment variables) | §2.4 |
| Coverage 23, J-tools-2 (read_document on kind=openai) | Office extraction works on every kind. A PDF is handled only on a kind that reads it natively (vertex); kind=openai refuses with a reason. Extracting PDF text locally would be a new feature, so it is not added |
| Coverage 24, findings F3, F4 (hooks) | gem-agent (the loosening is listed in §5.2) |
| Coverage 25, 26 (record fields) | §6.3 |
| Coverage 27–30 (what import covers) | §4.1 |
| Coverage 31 (old project configuration) | §4.4 (the operator's decision) |
| Coverage 32 (request tracing) | `trace` on kind=openai (§2.1) |
| Decisions 1, 2, J-cmd-5 (model tier, progress judgment) | gem-agent (the operator's decision) |
| Decision 3 (text the model sees) | every backend (the operator's decision) |
| Decisions 4, 6, J-tools-3 (defects) | §5.4 |
| Decision 5, J-cmd-3 (loading MCP tools on demand) | gem-agent's librarian only |
| J-cmd-1, J-cmd-2 (prompts) | gem-agent's |
| J-cmd-4 (thinking control) | §2.3 |
| J-cmd-6 (registering the delegation tools) | gem-agent (registered on every kind) |
| J-cmd-7, J-tools-1 (allotting one round) | gem-agent (not added). The route text (B-tools-05) goes in as an improvement to text the model sees (the operator's third decision) |
| J-mention-1 (images without `@`) | added (the operator's decision) |
| J-tui-1 (stall warning) | removed on kind=vertex as in gem-agent; kept on kind=openai (§3.3) |
| Scope A S1–S11 and finding F9 | the settlements in agentkit's design that take gem-agent as canonical. S6 (assembling the prompt) uses gem-agent's wording |

## 6. Telemetry

### 6.1 Configuration

As RFP §2 Telemetry says, each of the three destinations is enabled on its own, and all of them get events of the same shape.

```toml
[telemetry.local]           # new
enabled        = true       # on by default
max_file_bytes = 16777216   # cap on one day's file (16 MiB)
retain_days    = 30

[telemetry.otlp]            # gem-agent's backend = "otlp-grpc" | "otlp-http"
enabled      = false
protocol     = "grpc"       # grpc | http
endpoint     = "localhost:4317"
insecure     = false
headers_file = ""

[telemetry.cloud_logging]   # gem-agent's backend = "gcp"
enabled = false
project = ""
```

- Both outward destinations (OTLP and Cloud Logging) may be enabled at once. gem-agent today allows only one, so this is an addition; telemetry falls within the Phase 2 exception RFP §4 allows.
- If Cloud Logging's `project` is not written, it is looked for in this order: main's backend's `project` if that backend is kind=vertex; otherwise the `project` of the only kind=vertex profile, if there is exactly one. If neither applies, it is a startup error that asks for `[telemetry.cloud_logging].project` (gem-agent today uses `[gcp].project`; `internal/config/config.go:271-278`).
- Setting up the destinations does not delay startup, as in gem-agent today.

### 6.2 The local log

- **Location**: `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`. The directory is mode 0700 and the files 0600.
- **One line**: the same fields as the log record sent to OTLP, as JSON: `time`, `event`, `session_id`, `attributes` (gem-agent's telemetry attributes) and `resource` (version and profiles).
- **Writing**:
  - One line is appended per event, written by a single writer goroutine through a channel. When the channel is full, the event is dropped without waiting, and counted.
  - Once a day's file reaches `max_file_bytes`, nothing more is written that day, and the rest is counted.
  - At startup, files older than `retain_days` are deleted, and only files matching its own naming pattern.
- **Dropped records**: shown in `/usage` and in the session-end event.
- **What it may contain**: gem-agent's current rule (ADR-0035) carries over unchanged, with the same attributes for every destination.
  - Never written: prompts, model responses, file contents, thoughts.
  - Written clipped: `tool.call`'s `detail` (the argument summary; for a shell call, the command line; 300 characters) and `purpose` (the declared purpose; 300 characters), and `approval.decision`'s `reason` (200 characters). This is the specification gem-agent ADR-0035 §3 set because "an audit trail without the command is not an audit trail" (`internal/telemetry/telemetry.go:302-359`).
  - The local log therefore keeps clipped shell command lines and declared purposes. That is why it is mode 0600 with a retention period, and the README says so.

### 6.3 Events and fields added (Phase 2)

- `session.start` gains each use's `backend` (profile name), `backend_kind`, `model` and `thinking`.
- `model.usage` gains `purpose` (main, risk, summary, librarian), `backend` and `backend_kind`.
- `approval.decision`'s `source` attribute stays as it is; every path already fills it. The values that reach telemetry are hook, ceiling, operator, auto_rule, auto_model and gate; a call passed by the allowlist appears as `gate`, and `allowlist` is written only in the transcript record (gem-agent `internal/agent/agent.go:1443`, `1657-1664`).
- `import.done`: counts of what was copied and what was not (no contents).
- `telemetry.dropped`: the count of dropped records (once, at session end).
- The transcript header (kind=`session`) and usage records (kind=`usage`) likewise gain each use's `backend` and `backend_kind`. These are added fields for gem-usage-lens and agent-report to read; existing fields do not change.

## 7. Test design

1. **Moving both runtimes' tests**:
   - Tests that only one side has are moved from both sides. A test that asserts a behaviour contradicting a gem-agent settlement is not moved; it is listed as a "test not moved" together with its settlement row.
   - For tests with the same name and different bodies, gem-agent's body is taken. What only lagent's body checked is kept as a separately named test unless it contradicts a settlement.
   - The list of such tests is built by script, not copied as counts (product names normalised, comments removed, bodies compared), over every package, not just scope A, agent, session and llm (finding F6).
2. **Characterization test**: gem-agent's `cmd/characterize_test.go` (it re-runs the test binary as a child and drives the whole startup with a scripted model) runs in two profile shapes, kind=vertex and kind=openai. The scripted model imitates the wire shape of both kinds.
3. **The test that pins the coverage table**: the coverage table's extraction (go/ast) runs against nagent's code and fails on any row that does not match the table's "handling in nagent". The table is kept in `testdata/` as the test's material.
4. **Tests that pin settlements**: one per row of §5.2–§5.4.
5. **Backend tests**:
   - The assignment in §2.2 (unwritten items, one profile or two or more, a profile that does not exist, an unreachable profile).
   - The thinking levels in §2.3, per kind.
   - What each environment variable in §2.4 sets, and the "not used" display.
6. **Import tests**:
   - Each item in §4.1.
   - No overwriting; `--dry-run` writes nothing; nothing is written to the old directories (checked with a temporary directory whose writes are forbidden).
   - The conversions in §4.2 (lagent's defaults made explicit, `deferred` → `on-request`, the `model_tier` notice).
   - Importing both.
7. **Telemetry tests**:
   - The local log's permissions, daily split, cap and retention.
   - Dropped records are counted.
   - No content leaks in (a marker string in the scripted model's reply never appears in the log).
8. **archtest**: gem-agent's 12 files move over, and two rules only lagent has are added:
   - TestUnwrappedToolResultsAreOnlyTheSkillTool: tool results, except the skill tool's, are nonce-wrapped.
   - TestADRCitationsResolve (lagent `internal/archtest/adr_test.go:23`): another repository's ADR is referred to with the repository's name, enforcing the reference rule in §1.
   - The environment-namespace check runs on `NAGENT_`.
9. **Sandbox tests on the real kernel**: tests that actually run `sandbox-exec` move over in their current shape, checking both success outside and failure inside.

## 8. Issue drafts for the older runtimes

By the operator's decision, the older runtimes' defects get issues only, filed after the operator has checked the wording. The drafts are in [issues/](work/issues/README.md) (written in English, since the repositories are public and third parties read them).

1. **lagent**: "ArgsError is set by the OpenAI client but never read, so a tool runs with nil arguments"
   - Evidence: the promise in the comment at `internal/llm/types.go:34-39`, and that it is set only at `internal/llm/openai.go:636`.
   - Proposal: read it in the executor and return the reason without running the tool.
2. **gem-agent**: "search_files / list_tree lose the credential-skip footer when the output cap is hit"
   - Evidence: lagent e6e8f47 (2026-09-13) fixed the same problem; it is the confusion gem-agent ADR-0085 §2 set out to prevent.
   - Proposal: port lagent's fix.
3. **gem-agent**: "Auto-compaction switched off after repeated failures stays off after /clear and in new sessions"
   - Evidence: `internal/agent/compact.go:256`; the contradiction with the Restart comment (the failure count and the one-time notice belong to the session that ends); lagent's handling at `internal/agent/agent.go:466`.
   - Asks for confirmation of ADR-0006's intent.

## 9. Phase 3 boundaries and types

Each step's detailed design is added at the start of that step (RFP §4). Only the boundaries that later steps must not need to rebuild are decided here.

- **Processes**: `nagent worker` is the supervisor, and discovery and tasks are started as child processes (architecture §3.8). A child is started along today's `-p` path:
  - The tools a runbook allows enter the same policy layer as `--allow`.
  - `--auto` runs the approval ladder.
  - Discovery runs with `--read-only`.
  - A task's ingested text is passed on standard input as data (gem-agent ADR-0055).
- **One ledger entry**: id, runbook name, discovery source, time ingested, state (waiting, under review, rejected, running, done, failed, stopped), attempt count, reference to the evaluation record, and the last reason. The ledger and the evaluation records live in the state directory, apart from transcripts.
- **A runbook's head declarations** (only the items are fixed here; the format is fixed in Phase 3 step 2): kind (discovery, idle, task), trigger, allowed tools, budget, completion criteria, stop conditions.
- **The evaluator interface**: input is the ingested text (nonce-wrapped) and the runbooks' scope; output is a verdict (approve or reject), a reason and the viewpoint's name. They combine as "one rejection rejects", and an evaluator that does not answer also counts as a rejection.
- **Telemetry**: the Phase 3 events in RFP §2 Telemetry are added step by step.
