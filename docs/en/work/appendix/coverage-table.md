# nagent coverage table (gem-agent ⇄ lagent)

> Translated from the Japanese original ([coverage-table.ja.md](../../../ja/work/appendix/coverage-table.ja.md)), which is the record and the file tools/work/coverage reads.

Measured at: gem-agent `97eb24f`, lagent `8c9ad65`. This lists, mechanically and from the code rather than the README, every surface the operator can see (nagent RFP §4 Phase 1, "coverage table").

- Class: **Both** = same name, same shape. **gem-agent only** / **lagent only**. **Different shape** = the same purpose with a different name or shape (the reason is given).
  A difference of `GEMAGENT_`/`LAGENT_` or `gem-agent`/`lagent` inside the name of an environment variable or a file is a difference of product name, so it was counted as "Both".
- "Handling in nagent (proposed)" is a proposal. Features not in the RFP were not added. What could not be settled is marked **Needs a decision**, with a one-line reason (listed at the end).
- Each source `file:line` is a path relative to the root of its repository.

## Counts

| Category | Rows | Both | gem-agent only | lagent only | Different shape | Needs a decision |
|---|---:|---:|---:|---:|---:|---:|
| 1. CLI flags | 21 | 19 | 2 | 0 | 0 | 2 |
| 2. Subcommands | 9 | 8 | 0 | 1 | 0 | 1 |
| 3. Slash commands and input notation | 32 | 23 | 7 | 2 | 0 | 1 |
| 4. Configuration keys | 74 | 52 | 13 | 4 | 5 | 8 |
| 5. Environment variables | 27 | 15 | 6 | 5 | 1 | 10 |
| 6. Built-in tools shown to the model | 25 | 17 | 8 | 0 | 0 | 1 |
| 7. The hook contract | 18 | 17 | 0 | 0 | 1 | 1 |
| 8. Transcript, usage records, telemetry | 93 | 43 | 39 | 3 | 8 | 2 |
| 9. Files and directories read and written | 25 | 22 | 2 | 1 | 0 | 6 |
| **Total** | **324** | **216** | **77** | **16** | **15** | **32** |

Test-only environment variables (a separate table in §5, not counted): 6 groups.

## How it was extracted (how to rebuild it)

```
bash run.sh /path/to/gem-agent /path/to/lagent   # writes raw/*.tsv and rewrites this table
```

- `extract/main.go`: the extractor, written with only the standard library's go/parser and go/ast. `go run . <repo> <mode>`. It does not read `_test.go`, `tools/`, `bench/`, `testdata/`, `docs/`, `scripts/` or `dist/` (they are not the operator's surface). Constants are resolved down to their names within the same repository.
- `generate.py`: matches up raw/*.tsv and decides the class (both / one side) mechanically. For the slash command, hook and file rows, the source was found by searching for the branch or definition line with a regular expression (the regular expressions are SLASH, HOOKS and FILES in generate.py). The only parts written by hand are the reasons for "Different shape" and the proposal column.
- **1. CLI flags**: extract `flags`: go/ast picks up the `String|Bool|StringSlice|StringArray…[Var][P]` calls on `*.Flags()/PersistentFlags()` and outputs the name, shorthand, type, default and the command variable it belongs to. The `--help` and `--version` that cobra adds automatically were added by hand, one row each, with the `rootCmd.Version =` line as the source.
- **2. Subcommands**: extract `commands`: go/ast picks up `Use`, `Short`, `Hidden` and `Args` of `&cobra.Command{…}` and `AddCommand(…)`. The `help` and `completion` that cobra adds automatically were added by hand, with the definition line of `rootCmd` as the source (neither repository sets `CompletionOptions` — `grep -n CompletionOptions cmd/*.go` is empty).
- **3. Slash commands and input notation**: extract `slash`: picks up every string literal in cmd/ and internal/tui/ of the form `/[a-z-]+…` (raw/*.slash.tsv), and makes one row for each entry of the completion list `slashCompletions` and each branch of `slashOutput`/`memorySlash`/`riskbookCmd`/the TUI's interception (`input == "/…"`). The source is the first line the regular expression below matches (SLASH in generate.py).
- **4. Configuration keys**: extract `toml`: go/ast collects every struct with `toml:"…"` tags and builds the key paths with the types no struct refers to as roots (config.toml = `Config`, project configuration = `ProjectConfig`, approval policy = `PolicyFile`). Defaults come from extract `defaults`: the values of the composite literal in `defaults()`, followed field → tag. A key not listed there defaults to the zero value (empty, false, 0). gem-agent's `internal/telemetry.Config` is a copy of `[telemetry]`, so it was left out. It was checked that every key appears in the example files (config.example.toml, *.example.project.toml) as an active line or a comment line.
- **5. Environment variables**: extract `env`: calls to `os.Getenv|LookupEnv|Setenv|Unsetenv` (arguments resolved down to constants). extract `envlit`: picks up every string literal in the shape of an environment variable (`[A-Z]+_[A-Z0-9_]+`) — the configuration override table (applyEnv), the tables passed to children (runtimeOwnEnv/childExportEnv) and the terminal detection (termimg's `env("…")`) are caught by this. `MAX_TOKENS` (a finish reason) is not an environment variable, so it was left out. Names without `_` (LANG, TERM, TMUX) and those the SDK reads (OTEL_EXPORTER_OTLP_HEADERS) were added with grep. The test-only ones were put in a separate table from `os.Getenv("…")` in `_test.go` and the `char*Env` constants.
- **6. Built-in tools shown to the model**: extract `tools`: go/ast picks up the `Tool{…}` composite literals that have `Parameters` (those passed to the production `registry.Register` and to the built-in list of `Registry`; _test.go is not read), and outputs `Name` (resolved down to constants), `Mutating`, `MutatesWith`, `WaitsOnOperator`, the keys and types of `properties`, and `required`. The parameter differences were compared mechanically.
- **7. The hook contract**: extract `json`: go/ast picks up the structs with `json:"…"` tags (`*Payload` and `verdict` in `internal/hooks`); the event names, the source/reason values, the exit codes, the default timeout, the context limit and the tool name aliases are the lines of the regular expression below (HOOKS in generate.py). `internal/hooks/hooks.go` was diffed between the two repositories, and the only differences were confirmed to be `Pre` and the JSON handling of `interpret` and `parseVerdict`.
- **8. Transcript, usage records, telemetry**: extract `records`: go/ast picks up the two-argument calls `X.Log(kind, data)`, `log(…)`, `logRecord(…)` and `record(…)`, and outputs the kind (resolved down to constants) and the keys of data (a map composite literal, a map variable built in the same function and its `m["k"] =`, or the type name for a struct). Struct fields come from extract `json`. The values of a usage record's source are the `Usage* =` constants of `internal/session`. Telemetry is extract `telemetry`: `emit("name", attribute.X("key", …))` and the `attribute.*`/`semconv.*` calls. `"ceiling_" + outcome` was expanded into two from `record("refused")` and `record("lifted")` in the same function.
- **9. Files and directories read and written**: extract `paths`: picks up the `filepath.Join(…)` calls that contain a string part (resolved down to constants) and the string literals that look like file names (raw/*.paths.tsv), and made rows by matching them with grep against the uses of `statedir.Root()` and `config.DefaultPath()` and the calls to `OpenFile|WriteFile|Create|MkdirAll`. `<A>` is gem-agent or lagent; `<esc>` is `statedir.EscapeProject(<project path>)`.

## 1. CLI flags

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| (root) `--config` | `--config (String, default "")` | cmd/root.go:95 | `--config (String, default "")` | cmd/root.go:94 | Both | Kept under the same name (default changed to `~/.config/nagent/config.toml`) |
| (root) `--model` | `--model (String, default "")` | cmd/root.go:96 | `--model (String, default "")` | cmd/root.go:95 | Both | **Needs a decision**: once models become profiles, the detailed design decides which use's which profile's model it overrides (the main model's use is the natural one). **Removed by addendum F**: the flag stays defined, and a start with it is refused with guidance (design §23.5) |
| (root) `--thinking` | `--thinking (String, default "")` | cmd/root.go:97 | — |  | gem-agent only | **Needs a decision**: gem-agent's level words (minimal…xhigh, default) and lagent's reasoning_effort are different vocabularies. Decide what it maps to on a kind=openai profile |
| (root) `--mcp` | `--mcp (String, default "")` | cmd/root.go:98 | `--mcp (String, default "")` | cmd/root.go:96 | Both | Kept under the same name |
| (root) `--no-sandbox` | `--no-sandbox (Bool, default false)` | cmd/root.go:99 | `--no-sandbox (Bool, default false)` | cmd/root.go:97 | Both | Kept under the same name |
| (root) `--prompt` | `--prompt / -p (String, default "")` | cmd/root.go:100 | `--prompt / -p (String, default "")` | cmd/root.go:98 | Both | Kept under the same name |
| (root) `--auto` | `--auto (Bool, default false)` | cmd/root.go:101 | `--auto (Bool, default false)` | cmd/root.go:99 | Both | Kept under the same name |
| (root) `--allow` | `--allow (StringSlice, default nil)` | cmd/root.go:102 | `--allow (StringSlice, default nil)` | cmd/root.go:100 | Both | Kept under the same name (difference in the description = lagent always asks about reading credentials too. The behavioural difference goes to the settlement table. Settling on gem-agent loosens it) |
| (root) `--writable` | `--writable (Bool, default false)` | cmd/root.go:103 | `--writable (Bool, default false)` | cmd/root.go:101 | Both | Kept under the same name |
| (root) `--read-only` | `--read-only (Bool, default false)` | cmd/root.go:104 | `--read-only (Bool, default false)` | cmd/root.go:102 | Both | Kept under the same name |
| (root) `--auto-read-only` | `--auto-read-only (Bool, default false)` | cmd/root.go:105 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| (root) `--add-dir` | `--add-dir (StringArray, default nil)` | cmd/root.go:106 | `--add-dir (StringArray, default nil)` | cmd/root.go:103 | Both | Kept under the same name |
| (root) `--read-dir` | `--read-dir (StringArray, default nil)` | cmd/root.go:107 | `--read-dir (StringArray, default nil)` | cmd/root.go:104 | Both | Kept under the same name |
| (root) `--continue` | `--continue / -c (Bool, default false)` | cmd/root.go:108 | `--continue / -c (Bool, default false)` | cmd/root.go:105 | Both | Kept under the same name (only nagent's transcripts are covered. Old transcripts are not resumed — RFP) |
| (root) `--resume` | `--resume (String, default "")` | cmd/root.go:109 | `--resume (String, default "")` | cmd/root.go:106 | Both | Kept under the same name (as above) |
| sessions `--all` | `--all (Bool, default false)` | cmd/sessions.go:33 | `--all (Bool, default false)` | cmd/sessions.go:33 | Both | Kept under the same name |
| trust `--accept` | `--accept (Bool, default false)` | cmd/trustcmd.go:31 | `--accept (Bool, default false)` | cmd/trustcmd.go:31 | Both | Kept under the same name |
| trust `--config` | `--config (String, default "")` | cmd/trustcmd.go:34 | `--config (String, default "")` | cmd/trustcmd.go:34 | Both | Kept under the same name (default changed to `~/.config/nagent/config.toml`) |
| workdirs clean `--yes` | `--yes (Bool, default false)` | cmd/workdirs.go:56 | `--yes (Bool, default false)` | cmd/workdirs.go:56 | Both | Kept under the same name |
| (root) `--help / -h (added by cobra)` | `--help / -h` | cmd/root.go:65 | `--help / -h` | cmd/root.go:64 | Both | Kept under the same name |
| (root) `--version / -v (added by cobra)` | `--version / -v` | cmd/root.go:65 | `--version / -v` | cmd/root.go:64 | Both | Kept under the same name |

- The descriptions of `--config` and `--resume` differ only in the default path and the command name (Both).

## 2. Subcommands

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| `__file-read` | __file-read — internal: run one file-tool read inside the sandbox (hidden) | cmd/filechild.go:121 | __file-read — internal: run one file-tool read inside the sandbox (hidden) | cmd/filechild.go:124 | Both | Kept under the same name (hidden, internal. The child process that reads files inside the sandbox) |
| `(root) [first message]` | gem-agent [first message] — Minimal, sandboxed CLI agent runtime backed by Vertex AI Gemini | cmd/root.go:71 | lagent [first message] — Sandboxed CLI agent runtime on a local LLM (OpenAI-compatible API) | cmd/root.go:70 | Both | Kept under the same name (`nagent [first message]`) |
| `sessions` | sessions — List resumable sessions for this project | cmd/sessions.go:19 | sessions — List resumable sessions for this project | cmd/sessions.go:19 | Both | Kept under the same name |
| `trust` | trust — Show this project's trust state and trusted files | cmd/trustcmd.go:19 | trust — Show this project's trust state and trusted files | cmd/trustcmd.go:19 | Both | Kept under the same name |
| `workdirs` | workdirs — List this project's session work directories | cmd/workdirs.go:28 | workdirs — List this project's session work directories | cmd/workdirs.go:28 | Both | Kept under the same name |
| `workdirs clean` | clean [session-id\|prefix]... — Delete session work directories (asks first) | cmd/workdirs.go:41 | clean [session-id\|prefix]... — Delete session work directories (asks first) | cmd/workdirs.go:41 | Both | Kept under the same name |
| `version` | — |  | version — Print the version | cmd/version.go:13 | lagent only | Kept under the same name (lagent only. In gem-agent, `gem-agent version` flows into the conversation as the first message — the root is `MaximumNArgs(1)`) |
| `help` | help (added by cobra) | cmd/root.go:71 | help (added by cobra) | cmd/root.go:70 | Both | Kept under the same name (cobra default) |
| `completion` | completion (added by cobra) | cmd/root.go:71 | completion (added by cobra) | cmd/root.go:70 | Both | **Needs a decision**: cobra adds it silently. If kept, make it explicit; if not needed, remove it with `CompletionOptions.DisableDefaultCmd` |

- The "clean" the RFP lists is not a standalone subcommand but `workdirs clean`. `nagent import` is new and in neither, so it is not counted as a row.

## 3. Slash commands and input notation

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| `/help` | yes | cmd/root.go:1059 | yes | cmd/root.go:1006 | Both | Kept under the same name |
| `/tools` | yes | cmd/root.go:1063 | yes | cmd/root.go:1012 | Both | Kept under the same name |
| `/auto [on\|off]` | yes | cmd/root.go:1095 | yes | cmd/root.go:1035 | Both | Kept under the same name |
| `/readonly [on\|off]` | yes | cmd/root.go:1117 | yes | cmd/root.go:1070 | Both | Kept under the same name |
| `/readonly auto [on\|off]` | yes | cmd/root.go:1144 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| `/add-dir <path>` | yes | cmd/root.go:1176 | yes | cmd/root.go:1057 | Both | Kept under the same name |
| `/read-dir <path>` | yes | cmd/root.go:1176 | yes | cmd/root.go:1057 | Both | Kept under the same name |
| `/dirs` | yes | cmd/root.go:1176 | yes | cmd/root.go:1057 | Both | Kept under the same name |
| `/thinking [level\|default]` | yes | cmd/root.go:1189 | — |  | gem-agent only | **Needs a decision**: the same as `--thinking` (the vocabulary on kind=openai) |
| `/usage` | yes | cmd/root.go:1196 | yes | cmd/root.go:1106 | Both | Kept under the same name |
| `/version` | yes | cmd/root.go:1198 | yes | cmd/root.go:1108 | Both | Kept under the same name |
| `/memory` | yes | cmd/root.go:1200 | yes | cmd/memory.go:129 | Both | Kept under the same name |
| `/remember [global] <name> <fact>` | — |  | yes | cmd/memory.go:131 | lagent only | Kept under the same name (lagent only. It does not change gem-agent's results, so it goes in) |
| `/forget [global] <name>` | — |  | yes | cmd/memory.go:131 | lagent only | Kept under the same name (lagent only. It does not change gem-agent's results, so it goes in) |
| `/skills` | yes | cmd/root.go:1202 | yes | cmd/root.go:1010 | Both | Kept under the same name |
| `/skills reload` | yes | cmd/root.go:1029 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| `/skill <name> [args]` | yes | cmd/skills.go:115 | yes | cmd/skills.go:136 | Both | Kept under the same name |
| `/clear` | yes | cmd/root.go:1204 | yes | cmd/root.go:1110 | Both | Kept under the same name |
| `/quit, /exit` | yes | cmd/root.go:1215 | yes | cmd/root.go:1121 | Both | Kept under the same name |
| `/mcp` | yes | cmd/root.go:1217 | yes | cmd/root.go:1123 | Both | Kept under the same name |
| `/mcp reload` | yes | cmd/root.go:1031 | yes | cmd/root.go:982 | Both | Kept under the same name |
| `/mcp load <server>` | yes | cmd/root.go:1022 | yes | cmd/root.go:972 | Both | Kept under the same name |
| `/show <path>` | yes | cmd/root.go:1044 | yes | cmd/root.go:991 | Both | Kept under the same name |
| `/settings` | yes | internal/tui/model.go:1862 | yes | internal/tui/model.go:1820 | Both | Kept under the same name (RFP: show here which use uses which backend) |
| `/compact` | yes | internal/tui/model.go:1911 | yes | internal/tui/model.go:1842 | Both | Kept under the same name |
| `/riskbook [show]` | yes | cmd/riskbook.go:164 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| `/riskbook reload` | yes | cmd/riskbook.go:166 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| `/riskbook clear` | yes | cmd/riskbook.go:175 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| `/riskbook learn` | yes | internal/tui/model.go:1924 | — |  | gem-agent only | Kept under the same name (the use and profile of the model that drafts what is learned is for the detailed design. Default: the main model) |
| `!<command>` (running a shell command directly) | yes | cmd/frontends.go:286 | yes | cmd/frontends.go:284 | Both | Kept under the same name |
| `@<path>` (attachment) | yes | internal/mention/mention.go:202 | yes | internal/mention/mention.go:206 | Both | Kept under the same name |
| Tab completion (command names, and skill names after /skill) | yes | cmd/root.go:877 | yes | cmd/root.go:833 | Both | Kept under the same name |

- The completion list has 21 strings in gem-agent (cmd/root.go:879) and 21 in lagent (cmd/root.go:835). Counting `/quit` and `/exit` as one, 20 each. The union is 23 (22), and the RFP's "20" matches the count of either one.
- The TUI intercepts `/auto`, `/clear`, `/settings`, `/compact` and `/riskbook learn` before `slashOutput` (so the footer is not left stale). lagent's `/skills reload` has no branch and is treated as the `/skills` list (it does not look at `sub`).

## 4. Configuration keys

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| config.toml: `gcp.project` | `gcp.project (string)` | internal/config/config.go:322 | — |  | gem-agent only | Moved to [backend.<name>] (kind=vertex) |
| config.toml: `gcp.location` | `gcp.location (string, default "global")` | internal/config/config.go:323 | — |  | gem-agent only | Moved to [backend.<name>] (kind=vertex, default "global") |
| config.toml: `gcp.bucket` | `gcp.bucket (string)` | internal/config/config.go:327 | — |  | gem-agent only | **Needs a decision**: the GCS relay for attachments. Make it an item of the Vertex profile, or keep it in a common table shared across uses |
| config.toml: `model.name` | `model.name (string)` | internal/config/config.go:334 | `llm.model (string)` | internal/config/config.go:316 | Different shape: the table and key names differ (lagent groups the endpoint and the model in [llm]) | Moved to [backend.<name>] (the profile's model name) |
| config.toml: `model.context_window` | `model.context_window (int)` | internal/config/config.go:337 | `model.context_window (int)` | internal/config/config.go:342 | Both | Moved to [backend.<name>] (lagent measures it automatically from the provider; required on openai) |
| config.toml: `model.summary` | `model.summary (string)` | internal/config/config.go:341 | — |  | gem-agent only | Moved to [backend.<name>] (becomes the choice of profile the "summary" use uses — RFP) |
| config.toml: `model.safety` | `model.safety (string, default "default")` | internal/config/config.go:348 | — |  | gem-agent only | On Vertex profiles only |
| config.toml: `model.thinking` | `model.thinking (string)` | internal/config/config.go:353 | `llm.reasoning_effort (string)` | internal/config/config.go:328 | Different shape: the vocabularies differ (gem-agent: minimal\|low\|medium\|high\|xhigh; lagent: the reasoning_effort passed to the server) | **Needs a decision**: it is certainly an item of the profile, but how to align each kind's vocabulary |
| config.toml: `model.risk` | `model.risk (string)` | internal/config/config.go:357 | `llm.risk_model (string)` | internal/config/config.go:331 | Different shape: the table and key names differ | Moved to [backend.<name>] (becomes the choice of profile the "risk assessment" use uses) |
| config.toml: `model.risk_thinking` | `model.risk_thinking (string)` | internal/config/config.go:363 | `llm.risk_reasoning_effort (string, default "none")` | internal/config/config.go:335 | Different shape: the name and the vocabulary differ. lagent defaults to "none" | **Needs a decision**: whether the thinking level sits on the use's side or the profile's side (the vocabularies differ too) |
| config.toml: `model.librarian` | `model.librarian (string)` | internal/config/config.go:367 | — |  | gem-agent only | Moved to [backend.<name>] (becomes the choice of profile the "tool librarian" use uses) |
| config.toml: `model.librarian_thinking` | `model.librarian_thinking (string)` | internal/config/config.go:370 | — |  | gem-agent only | **Needs a decision**: the same as model.risk_thinking |
| config.toml: `sandbox.enabled` | `sandbox.enabled (bool, default true)` | internal/config/config.go:429 | `sandbox.enabled (bool, default true)` | internal/config/config.go:347 | Both | Kept under the same name |
| config.toml: `sandbox.read_lane_deny_exec` | `sandbox.read_lane_deny_exec ([]string)` | internal/config/config.go:432 | `sandbox.read_lane_deny_exec ([]string)` | internal/config/config.go:350 | Both | Kept under the same name |
| config.toml: `sandbox.read_lane_prompts` | `sandbox.read_lane_prompts (bool)` | internal/config/config.go:436 | `sandbox.read_lane_prompts (bool)` | internal/config/config.go:354 | Both | Kept under the same name |
| config.toml: `sandbox.scratch_caches` | `sandbox.scratch_caches (map[string]string, default map[string]string{"GOCACHE": "go-build"})` | internal/config/config.go:447 | `sandbox.scratch_caches (map[string]string, default map[string]string{"GOCACHE": "go-build"})` | internal/config/config.go:366 | Both | Kept under the same name |
| config.toml: `agent.max_turns` | `agent.max_turns (int, default 50)` | internal/config/config.go:488 | `agent.max_turns (int, default 50)` | internal/config/config.go:407 | Both | Kept under the same name |
| config.toml: `agent.shell_timeout_sec` | `agent.shell_timeout_sec (int, default 120)` | internal/config/config.go:489 | `agent.shell_timeout_sec (int, default 120)` | internal/config/config.go:408 | Both | Kept under the same name |
| config.toml: `agent.auto_approve` | `agent.auto_approve (bool)` | internal/config/config.go:492 | `agent.auto_approve (bool)` | internal/config/config.go:411 | Both | Kept under the same name |
| config.toml: `agent.auto_compact` | `agent.auto_compact (bool, default true)` | internal/config/config.go:496 | `agent.auto_compact (bool, default true)` | internal/config/config.go:419 | Both | Kept under the same name |
| config.toml: `agent.compact_at_pct` | `agent.compact_at_pct (int, default 80)` | internal/config/config.go:499 | `agent.compact_at_pct (int, default 80)` | internal/config/config.go:422 | Both | Kept under the same name |
| config.toml: `agent.read_only` | `agent.read_only (bool)` | internal/config/config.go:503 | `agent.read_only (bool)` | internal/config/config.go:415 | Both | Kept under the same name |
| config.toml: `agent.read_only_auto` | `agent.read_only_auto (bool)` | internal/config/config.go:507 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| config.toml: `mcp.enabled` | `mcp.enabled (bool, default true)` | internal/config/config.go:285 | `mcp.enabled (bool, default true)` | internal/config/config.go:277 | Both | Kept under the same name |
| config.toml: `mcp.call_timeout_sec` | `mcp.call_timeout_sec (int, default 60)` | internal/config/config.go:286 | `mcp.call_timeout_sec (int, default 60)` | internal/config/config.go:278 | Both | Kept under the same name |
| config.toml: `mcp.startup_timeout_sec` | `mcp.startup_timeout_sec (int, default 30)` | internal/config/config.go:297 | `mcp.startup_timeout_sec (int, default 30)` | internal/config/config.go:289 | Both | Kept under the same name |
| config.toml: `mcp.exclude` | `mcp.exclude ([]string)` | internal/config/config.go:303 | `mcp.exclude ([]string)` | internal/config/config.go:295 | Both | Kept under the same name |
| config.toml: `mcp.advertise` | `mcp.advertise (string, default "all")` | internal/config/config.go:309 | `mcp.advertise (string, default "deferred")` | internal/config/config.go:300 | Different shape: the defaults differ ("all" / "deferred") | **Needs a decision**: the vocabulary and the default differ (gem-agent: all\|on-request, default all; lagent: deferred\|all, default deferred). Settling on gem-agent changes the default for lagent's operators. Should import map deferred→on-request? |
| config.toml: `mcp.preload` | `mcp.preload ([]string)` | internal/config/config.go:313 | `mcp.preload ([]string)` | internal/config/config.go:303 | Both | Kept under the same name |
| config.toml: `tui.theme` | `tui.theme (string, default "auto")` | internal/config/config.go:213 | `tui.theme (string, default "auto")` | internal/config/config.go:219 | Both | Kept under the same name |
| config.toml: `tui.language` | `tui.language (string, default "auto")` | internal/config/config.go:217 | `tui.language (string, default "auto")` | internal/config/config.go:223 | Both | Kept under the same name |
| config.toml: `tui.show_thoughts` | `tui.show_thoughts (bool, default true)` | internal/config/config.go:220 | `tui.show_thoughts (bool, default true)` | internal/config/config.go:227 | Both | Kept under the same name |
| config.toml: `tui.images` | `tui.images (string, default "auto")` | internal/config/config.go:228 | `tui.images (string, default "auto")` | internal/config/config.go:235 | Both | Kept under the same name |
| config.toml: `tui.notify` | `tui.notify (string, default "bell")` | internal/config/config.go:233 | `tui.notify (string, default "bell")` | internal/config/config.go:240 | Both | Kept under the same name |
| config.toml: `tui.diagram.font` | `tui.diagram.font (string)` | internal/config/config.go:247 | `tui.diagram.font (string)` | internal/config/config.go:254 | Both | Kept under the same name |
| config.toml: `tui.diagram.font_name` | `tui.diagram.font_name (string)` | internal/config/config.go:248 | `tui.diagram.font_name (string)` | internal/config/config.go:255 | Both | Kept under the same name |
| config.toml: `tui.diagram.bold_font` | `tui.diagram.bold_font (string)` | internal/config/config.go:251 | `tui.diagram.bold_font (string)` | internal/config/config.go:258 | Both | Kept under the same name |
| config.toml: `tui.diagram.bold_font_name` | `tui.diagram.bold_font_name (string)` | internal/config/config.go:252 | `tui.diagram.bold_font_name (string)` | internal/config/config.go:259 | Both | Kept under the same name |
| config.toml: `telemetry.enabled` | `telemetry.enabled (bool)` | internal/config/config.go:270 | — |  | gem-agent only | **Needs a decision**: the RFP's shape enables each destination (OTLP, Cloud Logging, the local log) separately. The shape changes from today's single enabled + backend |
| config.toml: `telemetry.backend` | `telemetry.backend (string, default "gcp")` | internal/config/config.go:273 | — |  | gem-agent only | **Needs a decision**: as above (gcp corresponds to the Cloud Logging destination) |
| config.toml: `telemetry.endpoint` | `telemetry.endpoint (string, default "localhost:4317")` | internal/config/config.go:274 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| config.toml: `telemetry.insecure` | `telemetry.insecure (bool)` | internal/config/config.go:275 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| config.toml: `telemetry.headers_file` | `telemetry.headers_file (string)` | internal/config/config.go:278 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| config.toml: `approval.tools` | `approval.tools (map[string]string)` | internal/config/config.go:69 | `approval.tools (map[string]string)` | internal/config/config.go:69 | Both | Kept under the same name |
| config.toml: `approval.trusted_projects` | `approval.trusted_projects ([]string)` | internal/config/config.go:75 | `approval.trusted_projects ([]string)` | internal/config/config.go:75 | Both | Kept under the same name |
| config.toml: `approval.pin_trusted_files` | `approval.pin_trusted_files (bool, default true)` | internal/config/config.go:81 | `approval.pin_trusted_files (bool, default true)` | internal/config/config.go:81 | Both | Kept under the same name |
| config.toml: `hooks.pre_tool_use[].matcher` | `hooks.pre_tool_use[].matcher (string)` | internal/config/config.go:528 | `hooks.pre_tool_use[].matcher (string)` | internal/config/config.go:575 | Both | Kept under the same name |
| config.toml: `hooks.pre_tool_use[].command` | `hooks.pre_tool_use[].command (string)` | internal/config/config.go:529 | `hooks.pre_tool_use[].command (string)` | internal/config/config.go:576 | Both | Kept under the same name |
| config.toml: `hooks.pre_tool_use[].timeout_sec` | `hooks.pre_tool_use[].timeout_sec (int)` | internal/config/config.go:530 | `hooks.pre_tool_use[].timeout_sec (int)` | internal/config/config.go:577 | Both | Kept under the same name |
| config.toml: `hooks.session_start[].matcher` | `hooks.session_start[].matcher (string)` | internal/config/config.go:528 | `hooks.session_start[].matcher (string)` | internal/config/config.go:575 | Both | Kept under the same name |
| config.toml: `hooks.session_start[].command` | `hooks.session_start[].command (string)` | internal/config/config.go:529 | `hooks.session_start[].command (string)` | internal/config/config.go:576 | Both | Kept under the same name |
| config.toml: `hooks.session_start[].timeout_sec` | `hooks.session_start[].timeout_sec (int)` | internal/config/config.go:530 | `hooks.session_start[].timeout_sec (int)` | internal/config/config.go:577 | Both | Kept under the same name |
| config.toml: `hooks.user_prompt_submit[].matcher` | `hooks.user_prompt_submit[].matcher (string)` | internal/config/config.go:528 | `hooks.user_prompt_submit[].matcher (string)` | internal/config/config.go:575 | Both | Kept under the same name (it is in the struct, but validation rejects it — writing a value stops startup) |
| config.toml: `hooks.user_prompt_submit[].command` | `hooks.user_prompt_submit[].command (string)` | internal/config/config.go:529 | `hooks.user_prompt_submit[].command (string)` | internal/config/config.go:576 | Both | Kept under the same name |
| config.toml: `hooks.user_prompt_submit[].timeout_sec` | `hooks.user_prompt_submit[].timeout_sec (int)` | internal/config/config.go:530 | `hooks.user_prompt_submit[].timeout_sec (int)` | internal/config/config.go:577 | Both | Kept under the same name |
| config.toml: `hooks.session_end[].matcher` | `hooks.session_end[].matcher (string)` | internal/config/config.go:528 | `hooks.session_end[].matcher (string)` | internal/config/config.go:575 | Both | Kept under the same name (as above) |
| config.toml: `hooks.session_end[].command` | `hooks.session_end[].command (string)` | internal/config/config.go:529 | `hooks.session_end[].command (string)` | internal/config/config.go:576 | Both | Kept under the same name |
| config.toml: `hooks.session_end[].timeout_sec` | `hooks.session_end[].timeout_sec (int)` | internal/config/config.go:530 | `hooks.session_end[].timeout_sec (int)` | internal/config/config.go:577 | Both | Kept under the same name |
| config.toml: `directories.write` | `directories.write ([]string)` | internal/config/config.go:192 | `directories.write ([]string)` | internal/config/config.go:187 | Both | Kept under the same name |
| config.toml: `directories.read` | `directories.read ([]string)` | internal/config/config.go:193 | `directories.read ([]string)` | internal/config/config.go:188 | Both | Kept under the same name |
| policy.toml: `tools` | `tools (map[string]string)` | internal/config/policyfile.go:45 | `tools (map[string]string)` | internal/config/policyfile.go:45 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `projects.<name>.trust` | `projects.<name>.trust (string)` | internal/config/policyfile.go:80 | `projects.<name>.trust (string)` | internal/config/policyfile.go:80 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `projects.<name>.tools` | `projects.<name>.tools (map[string]string)` | internal/config/policyfile.go:81 | `projects.<name>.tools (map[string]string)` | internal/config/policyfile.go:81 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `projects.<name>.pins` | `projects.<name>.pins (map[string]string)` | internal/config/policyfile.go:87 | `projects.<name>.pins (map[string]string)` | internal/config/policyfile.go:87 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `projects.<name>.pinned_at` | `projects.<name>.pinned_at (string)` | internal/config/policyfile.go:88 | `projects.<name>.pinned_at (string)` | internal/config/policyfile.go:88 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `projects.<name>.commands` | `projects.<name>.commands (map[string]string)` | internal/config/policyfile.go:93 | `projects.<name>.commands (map[string]string)` | internal/config/policyfile.go:93 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `mcp.decided` | `mcp.decided ([]string)` | internal/config/policyfile.go:65 | `mcp.decided ([]string)` | internal/config/policyfile.go:65 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| policy.toml: `mcp.exclude` | `mcp.exclude ([]string)` | internal/config/policyfile.go:66 | `mcp.exclude ([]string)` | internal/config/policyfile.go:66 | Both | Copied by import (to ~/.config/nagent/policy.toml. Approval policy, trust, pinning — RFP) |
| .gem-agent.toml / .lagent.toml: `approval.tools` | `approval.tools (map[string]string)` | internal/config/config.go:103 | `approval.tools (map[string]string)` | internal/config/config.go:109 | Both | Kept under the same name (in `.nagent.toml`. Files under the old names are not read — to be confirmed in §9) |
| .gem-agent.toml / .lagent.toml: `mcp.exclude` | `mcp.exclude ([]string)` | internal/config/config.go:98 | `mcp.exclude ([]string)` | internal/config/config.go:104 | Both | Kept under the same name (in `.nagent.toml`. Files under the old names are not read — to be confirmed in §9) |
| config.toml: `llm.provider` | — |  | `llm.provider (string, default "lmstudio")` | internal/config/config.go:312 | lagent only | Moved to [backend.<name>] (an item of kind=openai. It only chooses where to ask for the context length) |
| config.toml: `llm.base_url` | — |  | `llm.base_url (string, default "http://localhost:1234/v1")` | internal/config/config.go:313 | lagent only | Moved to [backend.<name>] (kind=openai) |
| config.toml: `llm.api_key` | — |  | `llm.api_key (string)` | internal/config/config.go:319 | lagent only | Moved to [backend.<name>] (kind=openai. The shape of keeping the secret in the configuration file carries over) |
| config.toml: `approval.model_tier` | — |  | `approval.model_tier (string, default "off")` | internal/config/config.go:87 | lagent only | **Needs a decision**: lagent's own switch for the model tier of auto-approval (off\|shell). The settlement table decides how it corresponds to gem-agent's model tier of auto-approval |


## 5. Environment variables

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| Project (Vertex) | `GEMAGENT_PROJECT` | internal/config/config.go:690 | — |  | gem-agent only | **Needs a decision**: there can be several Vertex profiles. Decide which profile NAGENT_PROJECT applies to. **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| Project (Google standard) | `GOOGLE_CLOUD_PROJECT` | internal/config/config.go:688 | — |  | gem-agent only | **Needs a decision**: as above (it is the standard name, so the name stays. Decide what it applies to). **Removed by addendum F**: not read. A start with it set is not stopped (design §23.5) |
| Location (Vertex) | `GEMAGENT_LOCATION` | internal/config/config.go:691 | — |  | gem-agent only | **Needs a decision**: the same as GEMAGENT_PROJECT. **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| Location (Google standard) | `GOOGLE_CLOUD_LOCATION` | internal/config/config.go:689 | — |  | gem-agent only | **Needs a decision**: as above. **Removed by addendum F**: not read. A start with it set is not stopped (design §23.5) |
| Model name | `GEMAGENT_MODEL` | internal/config/config.go:692 | `LAGENT_MODEL` | internal/config/config.go:546 | Different shape: the key it applies to differs (model.name / llm.model) | **Needs a decision**: renamed to NAGENT_MODEL. Which profile it applies to is the same decision as --model. **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| OpenAI-compatible provider | — |  | `LAGENT_PROVIDER` | internal/config/config.go:544 | lagent only | **Needs a decision**: decide the shape of overriding a per-profile value with one environment variable (renaming to NAGENT_ is certain). **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| OpenAI-compatible base_url | — |  | `LAGENT_BASE_URL` | internal/config/config.go:545 | lagent only | **Needs a decision**: as above. **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| OpenAI-compatible api_key | — |  | `LAGENT_API_KEY` | internal/config/config.go:547 | lagent only | **Needs a decision**: as above. **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| reasoning_effort | — |  | `LAGENT_REASONING_EFFORT` | internal/config/config.go:548 | lagent only | **Needs a decision**: as above (it also depends on the decision on --thinking's vocabulary). **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| State directory | `GEMAGENT_STATE_DIR` | internal/statedir/statedir.go:30 | `LAGENT_STATE_DIR` | internal/statedir/statedir.go:32 | Both | Renamed to NAGENT_ (NAGENT_STATE_DIR) |
| Handling of MCP servers' stderr | `GEMAGENT_MCP_STDERR` | internal/mcp/client.go:181 | `LAGENT_MCP_STDERR` | internal/mcp/client.go:212 | Both | Renamed to NAGENT_ |
| Where LLM requests and responses are recorded | — |  | `LAGENT_LLM_TRACE` | internal/llm/openai.go:116 | lagent only | **Needs a decision**: assuming it is renamed to NAGENT_LLM_TRACE, what it writes on kind=vertex (today only the OpenAI-compatible request JSON and the SSE). **Removed by addendum F**: not read. A start with it set stops, pointing at the key of the model settings file (design §23.5) |
| Passed to children: the session's work directory | `GEMAGENT_WORK_DIR` | cmd/root.go:1256 | `LAGENT_WORK_DIR` | cmd/root.go:1150 | Both | Renamed to NAGENT_ (for children, hooks and scripts that read it, this is a change of name) |
| Passed to children: session ID | `GEMAGENT_SESSION_ID` | internal/session/session.go:161 | `LAGENT_SESSION_ID` | internal/session/session.go:164 | Both | Renamed to NAGENT_ (as above) |
| Passed to children: the project directory | `GEMAGENT_PROJECT_DIR` | cmd/startup.go:397 | `LAGENT_PROJECT_DIR` | cmd/startup.go:389 | Both | Renamed to NAGENT_ (as above) |
| GCS billing project (set temporarily and restored) | `GOOGLE_CLOUD_QUOTA_PROJECT` | internal/mediastore/mediastore.go:56 | — |  | gem-agent only | On Vertex profiles only (follows the decision on gcp.bucket) |
| OTLP authentication headers (read by the SDK) | `OTEL_EXPORTER_OTLP_HEADERS` | internal/telemetry/telemetry.go:45 | — |  | gem-agent only | Kept under the same name (the fallback when there is no telemetry.headers_file) |
| East Asian Width | `RUNEWIDTH_EASTASIAN` | internal/tui/model.go:508 | `RUNEWIDTH_EASTASIAN` | internal/tui/model.go:488 | Both | Kept under the same name |
| Display language | `LC_ALL` | internal/uitext/uitext.go:48 | `LC_ALL` | internal/uitext/uitext.go:50 | Both | Kept under the same name |
| Display language | `LC_MESSAGES` | internal/uitext/uitext.go:48 | `LC_MESSAGES` | internal/uitext/uitext.go:50 | Both | Kept under the same name |
| Display language | `LANG` | internal/uitext/uitext.go:48 | `LANG` | internal/uitext/uitext.go:50 | Both | Kept under the same name |
| Terminal image detection | `TERM` | internal/termimg/detect.go:68 | `TERM` | internal/termimg/detect.go:68 | Both | Kept under the same name |
| Terminal image detection | `TERM_PROGRAM` | internal/termimg/detect.go:75 | `TERM_PROGRAM` | internal/termimg/detect.go:75 | Both | Kept under the same name |
| Terminal image detection | `TMUX` | internal/termimg/detect.go:68 | `TMUX` | internal/termimg/detect.go:68 | Both | Kept under the same name |
| Terminal image detection | `KITTY_WINDOW_ID` | internal/termimg/detect.go:71 | `KITTY_WINDOW_ID` | internal/termimg/detect.go:71 | Both | Kept under the same name |
| Terminal image detection | `GHOSTTY_RESOURCES_DIR` | internal/termimg/detect.go:71 | `GHOSTTY_RESOURCES_DIR` | internal/termimg/detect.go:71 | Both | Kept under the same name |
| `${VAR}` expansion in `.mcp.json`/mcp.json (any variable of the operator's) | `${VAR}` | internal/mcp/config.go:120 | `${VAR}` | internal/mcp/config.go:124 | Both | Kept under the same name (in Claude Code's shape as is — RFP) |

- Check for omissions: names the extraction hit that are not in the table = none.
- The names `sandbox.scratch_caches` refuses (PATH, HOME, TMPDIR, TMP, TEMP, SHELL, USER) are not variables that are read but a list of names children's environments may not be made to write, so they are not rows.

**Test-only (not the operator's surface; not counted)**

| Name | Repository | Source |
|---|---|---|
| GEMAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/EXIT/MODEL_FAILS | gem-agent | cmd/characterize_test.go:42 |
| LAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/MODEL_FAILS, CHARACTERIZE_LAGENT_EXIT | lagent | cmd/characterize_test.go:42 |
| GEM_TEST_PROJECT, GEM_TEST_MODEL, GEM_TEST_PDF, GEM_TEST_LEVELS, GEM_TEST_SWITCH, GEM_TEST_CORPUS_BYTES (tests that call the real Vertex) | gem-agent | various _test.go |
| RISKBENCH_REPS, RISKBENCH_CONFIGS, RISKBENCH_CALL_TIMEOUT, LIB_TASKS, MCP_DUMP, MCP_DUMP_OUT | gem-agent | various _test.go |
| LAGENT_LIVE_BASE_URL, LAGENT_LIVE_MODEL, LAGENT_LIVE_PROVIDER, LAGENT_LIVE_REPS, LAGENT_LIVE_RULEBOOK | lagent | various _test.go |
| GODEBUG (only read by tests) | gem-agent | _test.go |

## 6. Built-in tools shown to the model

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| `agentic_file_search` | mutating=false; args question:string; required question | cmd/agentsearch.go:114 | — |  | gem-agent only | Kept under the same name (a child loop that runs on the main model's profile) |
| `ask_user` | mutating=false (waits on the operator's input); args question:string,options:array; required question,options | cmd/ask.go:34 | mutating=false (waits on the operator's input); args question:string,options:array; required question,options | cmd/ask.go:34 | Both | Kept under the same name |
| `request_directory` | mutating=true; args path:string,access:string,reason:string; required path,access,reason | cmd/grant.go:447 | mutating=true; args path:string,access:string,reason:string; required path,access,reason | cmd/grant.go:442 | Both | Kept under the same name |
| `agent_info` | mutating=false; args (none); required (none) | cmd/info.go:176 | — |  | gem-agent only | Kept under the same name (gem-agent only. Whether the report adds the backend for each use is for the detailed design) |
| `find_tools` | mutating=false; args task:string; required task | cmd/librarian.go:152 | — |  | gem-agent only | Kept under the same name (runs on the profile of the "tool librarian" use. Registered only when mcp.advertise=on-request) |
| `mcp__<server>__<tool>` | mutating=true; args as in the server's inputSchema; required as the server specifies | cmd/mcp.go:80 | mutating=true; args as in the server's inputSchema; required as the server specifies | cmd/mcp.go:82 | Both | Kept under the same name (MCP servers' tools. The names are built the same way) |
| `mcp_load` | mutating=false; args server:string; required server | cmd/mcpadvertise.go:505 | mutating=false; args server:string; required server | cmd/mcpload.go:197 | Both | Kept under the same name (the condition for registering differs: gem-agent only when mcp.advertise=on-request, lagent always — follows the decision on mcp.advertise in §4) |
| `save_memory` | mutating=true; args scope:,name:string,content:string; required scope,name,content | cmd/memory.go:22 | mutating=true; args scope:,name:string,content:string; required scope,name,content | cmd/memory.go:49 | Both | Kept under the same name |
| `delete_memory` | mutating=true; args scope:,name:string; required scope,name | cmd/memory.go:58 | mutating=true; args scope:,name:string; required scope,name | cmd/memory.go:89 | Both | Kept under the same name |
| `load_skill` | mutating=false; args name:string,file:string; required name | cmd/skills.go:69 | mutating=false; args name:string,file:string; required name | cmd/skills.go:89 | Both | Kept under the same name |
| `summarize_file` | mutating=false; args path:string,focus:string; required path | cmd/summarize.go:28 | — |  | gem-agent only | Kept under the same name (runs on the profile of the "summary" use — RFP) |
| `web_search` | mutating=true; args query:string; required query | cmd/web.go:44 | — |  | gem-agent only | On Vertex profiles only (on OpenAI-compatible ones, the brave-search MCP fills the gap — RFP) |
| `web_fetch` | mutating=true; args url:string,focus:string; required url | cmd/web.go:94 | — |  | gem-agent only | On Vertex profiles only (as above, the web-fetch MCP) |
| `datetime` | mutating=false; args op:string,date:string,base:string,a:string,b:string,time:string,years:integer,months:integer,days:integer,hours:integer,minutes:integer,tz:string,to:string,from:string; required (none) | internal/tools/datetime.go:20 | — |  | gem-agent only | Kept under the same name (gem-agent only. Local computation only) |
| `read_document` | mutating=false; args path:string; required path | internal/tools/doc.go:74 | — |  | gem-agent only | **Needs a decision**: a PDF is attached to the conversation as is and the model reads it (a Vertex feature). What to do with a PDF on kind=openai (Office files are extracted locally, so they are no problem) |
| `edit_file` | mutating=true; args path:string,old_string:string,new_string:string,replace_all:boolean,edits:array; required path | internal/tools/edit.go:39 | mutating=true; args path:string,old_string:string,new_string:string,replace_all:boolean,edits:array; required path | internal/tools/edit.go:39 | Both | Kept under the same name |
| `file_info` | mutating=false; args path:string,paths:array; required (none) | internal/tools/fileinfo.go:37 | mutating=false; args path:string,paths:array; required (none) | internal/tools/fileinfo.go:37 | Both | Kept under the same name |
| `list_tree` | mutating=false; args path:string,depth:integer,dirs_only:boolean,include_ignored:boolean; required (none) | internal/tools/nav.go:98 | mutating=false; args path:string,depth:integer,dirs_only:boolean,include_ignored:boolean; required (none) | internal/tools/nav.go:98 | Both | Kept under the same name |
| `search_files` | mutating=false; args pattern:string,path:string,literal:boolean,include:string,mode:string,include_ignored:boolean; required pattern | internal/tools/nav.go:301 | mutating=false; args pattern:string,path:string,literal:boolean,include:string,mode:string,include_ignored:boolean; required pattern | internal/tools/nav.go:299 | Both | Kept under the same name |
| `view_image` | mutating=false; args path:string; required path | internal/tools/tools.go:1097 | mutating=false; args path:string; required path | internal/tools/tools.go:1115 | Both | Kept under the same name |
| `show_image` | mutating=false; args path:string; required path | internal/tools/tools.go:1157 | mutating=false; args path:string; required path | internal/tools/tools.go:1173 | Both | Kept under the same name |
| `list_files` | mutating=false; args path:string; required (none) | internal/tools/tools.go:1467 | mutating=false; args path:string; required (none) | internal/tools/tools.go:1498 | Both | Kept under the same name |
| `read_file` | mutating=false; args path:string,start_line:integer,end_line:integer,offset:integer,length:integer; required path | internal/tools/tools.go:1529 | mutating=false; args path:string,start_line:integer,end_line:integer,offset:integer,length:integer; required path | internal/tools/tools.go:1568 | Both | Kept under the same name |
| `write_file` | mutating=true; args path:string,content:string,from:string,allow_shrink:boolean; required path | internal/tools/tools.go:1644 | mutating=true; args path:string,content:string,from:string,allow_shrink:boolean; required path | internal/tools/tools.go:1690 | Both | Kept under the same name |
| `shell_exec` | mutating=true, per call; args command:string,access:string; required command | internal/tools/tools.go:1884 | mutating=true, per call; args command:string,access:string; required command | internal/tools/tools.go:1930 | Both | Kept under the same name |

- The type of `scope` is empty because it is an enum (the `memory.ScopeGlobal`/`ScopeProject` constants) with no type word. A tool whose `mutating=` is blank is false (the zero value).
- `shell_exec` has `MutatesWith` on both sides and decides per call whether it mutates (whether it is on the read lane) — an item of the RFP's settlement table. gem-agent's `web_search`/`web_fetch` are `Mutating: true` (sending outside, so they ask for approval).

## 7. The hook contract

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| Event PreToolUse (input JSON: hook_event_name, session_id, transcript_path, tool_name, tool_input, cwd) | yes | internal/hooks/hooks.go:287 | yes | internal/hooks/hooks.go:284 | Both | Kept under the same name (in Claude Code's shape as is) |
| Event SessionStart (input JSON: hook_event_name, session_id, transcript_path, cwd, source) | yes | internal/hooks/hooks.go:322 | yes | internal/hooks/hooks.go:343 | Both | Kept under the same name (in Claude Code's shape as is) |
| Event UserPromptSubmit (input JSON: hook_event_name, session_id, transcript_path, cwd, prompt) | yes | internal/hooks/hooks.go:348 | yes | internal/hooks/hooks.go:369 | Both | Kept under the same name (in Claude Code's shape as is) |
| Event SessionEnd (input JSON: hook_event_name, session_id, transcript_path, cwd, reason) | yes | internal/hooks/hooks.go:372 | yes | internal/hooks/hooks.go:393 | Both | Kept under the same name (in Claude Code's shape as is) |
| SessionStart's source: startup \| resume \| clear (matcher is matched against source) | yes | cmd/startup.go:1201 | yes | cmd/startup.go:931 | Both | Kept under the same name (in Claude Code's shape as is) |
| SessionEnd's reason: clear \| exit | yes | internal/hooks/hooks.go:369 | yes | internal/hooks/hooks.go:390 | Both | Kept under the same name (in Claude Code's shape as is) |
| Output: `decision: "block"` + `reason` | yes | internal/hooks/hooks.go:432 | yes | internal/hooks/hooks.go:506 | Both | Kept under the same name (in Claude Code's shape as is) |
| Output: `hookSpecificOutput.permissionDecision: "deny"` + `permissionDecisionReason` | yes | internal/hooks/hooks.go:429 | yes | internal/hooks/hooks.go:503 | Both | Kept under the same name (in Claude Code's shape as is) |
| Output: `hookSpecificOutput.additionalContext` (added to the context on SessionStart and UserPromptSubmit) | yes | internal/hooks/hooks.go:410 | yes | internal/hooks/hooks.go:437 | Both | Kept under the same name (in Claude Code's shape as is) |
| Exit code 2: stop (stderr is the reason). SessionStart cannot be stopped and only gives a notice | yes | internal/hooks/hooks.go:265 | yes | internal/hooks/hooks.go:270 | Both | Kept under the same name (in Claude Code's shape as is) |
| Exit code 0, no output: let it through | yes | internal/hooks/hooks.go:281 | yes | internal/hooks/hooks.go:278 | Both | Kept under the same name (in Claude Code's shape as is) |
| Exit code 0, a plain string: context for a context hook; for PreToolUse, a notice and let through | yes | internal/hooks/hooks.go:405 | yes | internal/hooks/hooks.go:426 | Both | Kept under the same name (in Claude Code's shape as is) |
| Exit code 0, JSON that is not a verdict (neither a contract key nor a value) | yes | internal/hooks/hooks.go:300 | yes | internal/hooks/hooks.go:469 | Different shape: gem-agent reads it as a verdict (does not stop) and lets it through silently. lagent gives a notice as `stray` and lets it through (it also checks the value vocabulary approve\|block, allow\|deny) | **Needs a decision**: decided in the settlement table (the RFP default settles on gem-agent. gem-agent's behaviour is ADR-0044's specification and looser than lagent's — write in the table that it loosens) |
| Any other exit code, failure to start: a notice and let through (fail open) | yes | internal/hooks/hooks.go:297 | yes | internal/hooks/hooks.go:294 | Both | Kept under the same name (in Claude Code's shape as is) |
| Timeout: default 10 seconds; let through when exceeded | yes | internal/hooks/hooks.go:36 | yes | internal/hooks/hooks.go:38 | Both | Kept under the same name (in Claude Code's shape as is) |
| Limit of 8000 characters on injected context (the excess is cut and marked) | yes | internal/hooks/hooks.go:41 | yes | internal/hooks/hooks.go:43 | Both | Kept under the same name (in Claude Code's shape as is) |
| Tool name aliases: shell_exec→Bash, write_file→Write, edit_file→Edit, read_file→Read (matcher matches either name) | yes | internal/hooks/hooks.go:79 | yes | internal/hooks/hooks.go:81 | Both | Kept under the same name (in Claude Code's shape as is) |
| Hooks are machine configuration only (not in the project configuration) | yes | internal/config/config.go:31 | yes | internal/config/config.go:31 | Both | Kept under the same name (in Claude Code's shape as is) |


## 8. Transcript, usage records, telemetry

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| Record kind=`persistent_changes` | added,changed,cut,reason,removed,root | cmd/addedwatch.go:126 | added,changed,cut,reason,removed,root | cmd/addedwatch.go:127 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`agentic_search_usage` | model,question,rounds | cmd/agentsearch.go:193 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`library_log` | line | cmd/frontends.go:236 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`added_directories` | absorbed,granted | cmd/grant.go:321 | absorbed,granted | cmd/grant.go:325 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`librarian` | flagged,loaded,model,note,unknown | cmd/librarian.go:191 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`mcp_reload` | server,servers,tools | cmd/live.go:227 | server,servers,tools | cmd/live.go:256 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`skills_reload` | count | cmd/live.go:329 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`mcp_advertise` | servers,tools | cmd/mcpadvertise.go:261 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`model_retry` | attempt,cause,delay_ms,max,model,source,status | cmd/retrylog.go:47 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`riskbook_update` | action,decisions,in_force,runes,sessions | cmd/riskbook.go:115 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`resumed` | version | cmd/sessions.go:168 | version | cmd/sessions.go:169 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`session` | location,model,project,schema,version | cmd/sessions.go:175 | model,project,schema,version | cmd/sessions.go:176 | Different shape: the fields differ: only gem-agent has location | **Needs a decision**: whether to add each use's backend (profile name, kind) to the header. location only on kind=vertex |
| Record kind=`summary_usage` | model,path | cmd/summarize.go:81 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`usage` | cached,model,output,prompt,source,thoughts,tool_prompt,total | cmd/usage.go:75 | cached,model,output,prompt,source,thoughts,tool_prompt,total | cmd/usage.go:27 | Both | **Needs a decision**: whether to add which profile (name, kind) besides model. This sets how much the readers (gem-usage-lens, agent-report) have to be reworked |
| Record kind=`web_search` | query,sources | cmd/web.go:72 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`web_fetch` | model,status,url | cmd/web.go:128 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`clear` | messages | internal/agent/agent.go:456 | messages | internal/agent/agent.go:471 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`mode_start` | auto_approve,read_only,read_only_auto | internal/agent/agent.go:705 | auto_approve,read_only | internal/agent/agent.go:650 | Different shape: the fields differ: only gem-agent has read_only_auto | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`mode_change` | by,setting,to | internal/agent/agent.go:723 | by,setting,to | internal/agent/agent.go:667 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`connection_lost` | error,round | internal/agent/agent.go:934 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`assistant_empty` | block_reason,finish_reason,output_tokens,prompt_tokens,round,thought_tokens | internal/agent/agent.go:973 | finish_reason,output_tokens,prompt_tokens,retried,round,thought_tokens | internal/agent/agent.go:927 | Different shape: the fields differ: only gem-agent has block_reason / only lagent has retried | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`message` | attachments,content,denial,role,runtime_note,saved,text_part_sig,thought_part_sigs,tool_call_id,tool_calls,tool_name | internal/agent/agent.go:1196 | attachments,content,denial,role,runtime_note,saved,tool_call_id,tool_calls,tool_name | internal/agent/agent.go:1123 | Different shape: the fields differ: only gem-agent has text_part_sig,thought_part_sigs | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`tool_excluded` | name | internal/agent/agent.go:1423 | name | internal/agent/agent.go:1307 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`tool_not_advertised` | name | internal/agent/agent.go:1432 | name | internal/agent/agent.go:1315 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`hook_denied` | name,reason | internal/agent/agent.go:1444 | name,reason | internal/agent/agent.go:1326 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`ceiling_refused` | auto,ceiling,lane,name,reason | internal/agent/agent.go:1486 | ceiling,lane,name,reason | internal/agent/agent.go:1367 | Different shape: the fields differ: only gem-agent has auto | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`ceiling_lifted` | auto,ceiling,lane,name,reason | internal/agent/agent.go:1486 | ceiling,lane,name,reason | internal/agent/agent.go:1367 | Different shape: the fields differ: only gem-agent has auto | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`auto_decision` | approved,confidence,evaluator_model,key,lane,min_confidence,model,name,reason,tier | internal/agent/agent.go:1614 | approved,confidence,evaluator_model,key,lane,min_confidence,model,name,reason,tier | internal/agent/agent.go:1481 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`gate_decision` | credential_read,decision,deny_reason,detail,key,lane,must_prompt,name,no_standing,source | internal/agent/agent.go:1700 | credential_read,decision,deny_reason,detail,key,lane,must_prompt,name,no_standing,source | internal/agent/agent.go:1556 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`tool_late_return` | bytes,duration_ms,mutating,name,outcome | internal/agent/agent.go:1860 | bytes,duration_ms,mutating,name,outcome | internal/agent/agent.go:1712 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`notice` | message | internal/agent/agent.go:2080 | message | internal/agent/agent.go:1923 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`ceiling_auto` | quote | internal/agent/autoceiling.go:58 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Record kind=`compaction` | message,replaced | internal/agent/compact.go:92 | before,message,replaced | internal/agent/compact.go:159 | Different shape: the fields differ: only lagent has before | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`mcp_fault` | count,error,kind,round,sent,server,tool | internal/agent/remotefault.go:52 | count,error,kind,round,sent,server,tool | internal/agent/remotefault.go:52 | Both | Kept under the same name (gem-agent's shape as the base — RFP) |
| Record kind=`round_intervention` | cap,confidence,decision,detail,limit,progressing,reason,review_err,round,source,trigger | internal/agent/roundlimit.go:189 | cap,decision,detail,limit,round,source,trigger | internal/agent/roundlimit.go:94 | Different shape: the fields differ: only gem-agent has confidence,progressing,reason,review_err | Kept under the same name (the union of the fields. gem-agent's shape as the base — RFP) |
| Record kind=`tool_skipped` | — |  | detail,name,purpose | internal/agent/agent.go:1020 | lagent only | Kept under the same name (lagent only. It does not change gem-agent's results, so it goes in) |
| Record kind=`window_full` | — |  | round | internal/agent/agent.go:1075 | lagent only | Kept under the same name (lagent only. It does not change gem-agent's results, so it goes in) |
| Record envelope `ts` | yes | internal/session/session.go:106 | yes | internal/session/session.go:105 | Both | Kept under the same name |
| Record envelope `kind` | yes | internal/session/session.go:107 | yes | internal/session/session.go:106 | Both | Kept under the same name |
| Record envelope `data` | yes | internal/session/session.go:108 | yes | internal/session/session.go:107 | Both | Kept under the same name |
| message field `role` | yes | internal/llm/types.go:58 | yes | internal/llm/types.go:58 | Both | Kept under the same name |
| message field `content` | yes | internal/llm/types.go:59 | yes | internal/llm/types.go:59 | Both | Kept under the same name |
| message field `attachments` | yes | internal/llm/types.go:61 | yes | internal/llm/types.go:61 | Both | Kept under the same name |
| message field `tool_calls` | yes | internal/llm/types.go:64 | yes | internal/llm/types.go:64 | Both | Kept under the same name |
| message field `thought_part_sigs` | yes | internal/llm/types.go:67 | — |  | gem-agent only | On Vertex profiles only (the round trip of Gemini's thought signatures) |
| message field `text_part_sig` | yes | internal/llm/types.go:69 | — |  | gem-agent only | On Vertex profiles only (the round trip of Gemini's thought signatures) |
| message field `tool_name` | yes | internal/llm/types.go:72 | yes | internal/llm/types.go:67 | Both | Kept under the same name |
| message field `tool_call_id` | yes | internal/llm/types.go:73 | yes | internal/llm/types.go:68 | Both | Kept under the same name |
| message field `denial` | yes | internal/llm/types.go:81 | yes | internal/llm/types.go:74 | Both | Kept under the same name |
| message field `runtime_note` | yes | internal/llm/types.go:89 | yes | internal/llm/types.go:80 | Both | Kept under the same name |
| message field `saved` | yes | internal/llm/types.go:97 | yes | internal/llm/types.go:88 | Both | Kept under the same name |
| tool_calls[] field `id` | yes | internal/llm/types.go:26 | yes | internal/llm/types.go:31 | Both | Kept under the same name |
| tool_calls[] field `name` | yes | internal/llm/types.go:27 | yes | internal/llm/types.go:32 | Both | Kept under the same name |
| tool_calls[] field `args` | yes | internal/llm/types.go:28 | yes | internal/llm/types.go:33 | Both | Kept under the same name |
| tool_calls[] field `thought_signature` | yes | internal/llm/types.go:33 | — |  | gem-agent only | On Vertex profiles only (the round trip of Gemini's thought signatures) |
| tool_calls[] field `args_error` | — |  | yes | internal/llm/types.go:39 | lagent only | Kept under the same name (lagent only. It does not change gem-agent's results, so it goes in) |
| attachments[] field `ref` | yes | internal/llm/types.go:40 | yes | internal/llm/types.go:46 | Both | Kept under the same name |
| attachments[] field `kind` | yes | internal/llm/types.go:41 | yes | internal/llm/types.go:47 | Both | Kept under the same name |
| attachments[] field `content` | yes | internal/llm/types.go:42 | yes | internal/llm/types.go:48 | Both | Kept under the same name |
| attachments[] field `data` | yes | internal/llm/types.go:47 | yes | internal/llm/types.go:52 | Both | Kept under the same name |
| attachments[] field `mime` | yes | internal/llm/types.go:48 | yes | internal/llm/types.go:53 | Both | Kept under the same name |
| attachments[] field `uri` | yes | internal/llm/types.go:53 | — |  | gem-agent only | On Vertex profiles only (the URI of an attachment uploaded to GCS) |
| saved[] field `path` | yes | internal/llm/types.go:102 | yes | internal/llm/types.go:93 | Both | Kept under the same name |
| saved[] field `bytes` | yes | internal/llm/types.go:103 | yes | internal/llm/types.go:94 | Both | Kept under the same name |
| saved[] field `sha256` | yes | internal/llm/types.go:104 | yes | internal/llm/types.go:95 | Both | Kept under the same name |
| saved[] field `error` | yes | internal/llm/types.go:106 | yes | internal/llm/types.go:97 | Both | Kept under the same name |
| Usage record source=`main` | yes | internal/session/session.go:60 | yes | internal/session/session.go:61 | Both | Kept under the same name |
| Usage record source=`risk` | yes | internal/session/session.go:61 | yes | internal/session/session.go:62 | Both | Kept under the same name |
| Usage record source=`progress_review` | yes | internal/session/session.go:62 | yes | internal/session/session.go:63 | Both | Kept under the same name |
| Usage record source=`compact` | yes | internal/session/session.go:63 | yes | internal/session/session.go:64 | Both | Kept under the same name |
| Usage record source=`summarize_file` | yes | internal/session/session.go:64 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Usage record source=`web_search` | yes | internal/session/session.go:65 | — |  | gem-agent only | On Vertex profiles only |
| Usage record source=`web_fetch` | yes | internal/session/session.go:66 | — |  | gem-agent only | On Vertex profiles only |
| Usage record source=`agentic_file_search` | yes | internal/session/session.go:67 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Usage record source=`riskbook_learn` | yes | internal/session/session.go:68 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Usage record source=`librarian` | yes | internal/session/session.go:70 | — |  | gem-agent only | Kept under the same name (gem-agent only. Taken in as a superset) |
| Telemetry event=`session.start` | model:String,sandbox:Bool,auto_approve:Bool,mcp_servers:Int | internal/telemetry/telemetry.go:285 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`session.end` | (no attributes) | internal/telemetry/telemetry.go:292 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`turn.end` | rounds:Int,duration_ms:Int64,outcome:String | internal/telemetry/telemetry.go:295 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`tool.call` | tool:String,mutating:Bool,detail:String,purpose:String,duration_ms:Int64,outcome:String,lane:String | internal/telemetry/telemetry.go:324 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`tool.late_return` | tool:String,mutating:Bool,duration_ms:Int64,outcome:String,origin_session_id:String | internal/telemetry/telemetry.go:337 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`approval.decision` | tool:String,decision:String,source:String,must_prompt:Bool,reason:String,lane:String | internal/telemetry/telemetry.go:359 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`mode.change` | setting:String,to:String,by:String | internal/telemetry/telemetry.go:370 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`model.usage` | prompt_tokens:Int,output_tokens:Int,thought_tokens:Int,cached_tokens:Int,tool_prompt_tokens:Int,total_tokens:Int | internal/telemetry/telemetry.go:384 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`integration.reload` | kind:String,servers:Int,tools:Int | internal/telemetry/telemetry.go:397 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`compaction` | messages_summarised:Int,messages_kept:Int | internal/telemetry/telemetry.go:404 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry event=`media.upload` | bytes:Int64,uri:String | internal/telemetry/telemetry.go:410 | — |  | gem-agent only | Kept under the same name (the same shape at all three destinations. lagent has no telemetry, so it is new for lagent's operators — RFP) |
| Telemetry common attribute `ServiceName` | semconv.ServiceName | internal/telemetry/telemetry.go:207 | — |  | gem-agent only | Renamed to nagent (service.name) |
| Telemetry common attribute `ServiceVersion` | semconv.ServiceVersion | internal/telemetry/telemetry.go:208 | — |  | gem-agent only | Kept under the same name |
| Telemetry common attribute `session.id` | attribute.String | internal/telemetry/telemetry.go:209 | — |  | gem-agent only | Kept under the same name |
| Telemetry common attribute `project.dir` | attribute.String | internal/telemetry/telemetry.go:210 | — |  | gem-agent only | Kept under the same name |
| Telemetry common attribute `agent` | attribute.String | internal/telemetry/telemetry.go:276 | — |  | gem-agent only | Kept under the same name (marks a child loop) |
| Cloud Logging logName `gem-agent` | yes | internal/telemetry/gcp.go:25 | — |  | gem-agent only | Renamed to nagent (Logs Explorer queries change) |

- The transcript format number `SchemaVersion = 2` is the same on both sides (gem-agent internal/session/session.go:40, lagent internal/session/session.go:41).

## 9. Files and directories read and written

| Item | gem-agent | Source | lagent | Source | Class | Handling in nagent (proposed) |
|---|---|---|---|---|---|---|
| `~/.config/<A>/config.toml` — machine configuration | yes | internal/config/config.go:539 | yes | internal/config/config.go:431 | Both | Copied by import (to ~/.config/nagent/config.toml. The table shape changes — §4) |
| `~/.config/<A>/policy.toml` — approval policy, project trust, pinning (pins), command verdicts, MCP exclusions (written by the runtime) | yes | internal/config/policyfile.go:166 | yes | internal/config/policyfile.go:166 | Both | Copied by import (RFP: trust pinning, approval policy) |
| `~/.config/<A>/mcp.json` — the machine's list of MCP servers (Claude Code's shape) | yes | internal/mcp/config.go:39 | yes | internal/mcp/config.go:43 | Both | Copied by import (as configuration) |
| `~/.config/<A>/risk-rules.md` — the base layer of the risk rules (the operator writes it by hand; the runtime only reads it) | yes | internal/riskbook/store.go:18 | yes | internal/config/rulebook.go:17 | Both | Copied by import (RFP: risk rules) |
| `~/.config/<A>/AGENTS.md, AGENT.md, CLAUDE.md, GEMINI.md` — machine instructions (apply to every project) | yes | internal/instructions/instructions.go:112 | yes | internal/instructions/instructions.go:114 | Both | **Needs a decision**: not named among the RFP's import targets (configuration, memory, trust pinning, approval policy, risk rules). Copy it as configuration? |
| `~/.config/<A>/skills/<name>/SKILL.md` — machine skills | yes | cmd/skills.go:24 | yes | cmd/skills.go:24 | Both | **Needs a decision**: as above (if copied, copy the whole directory. Not a link — ADR-0076) |
| `~/.local/state/<A>/` — the state root (can be changed with <A>_STATE_DIR) | yes | internal/statedir/statedir.go:37 | yes | internal/statedir/statedir.go:39 | Both | To nagent's location (~/.local/state/nagent) |
| `<state>/memory/global/<name>.md` — machine-wide memory | yes | internal/memory/memory.go:73 | yes | internal/memory/memory.go:82 | Both | Copied by import (RFP: memory) |
| `<state>/memory/projects/<esc>/<name>.md` — project memory | yes | internal/memory/memory.go:75 | yes | internal/memory/memory.go:84 | Both | Copied by import (as above) |
| `<state>/sessions/projects/<esc>/<id>.jsonl` — transcript (usage records are here too) | yes | internal/session/session.go:187 | yes | internal/session/session.go:190 | Both | Left in the old location (not imported. nagent does not resume them — RFP) |
| `<state>/<esc>/.project` — the marker of a project directory (which path it belongs to) | yes | internal/statedir/statedir.go:48 | yes | internal/statedir/statedir.go:50 | Both | Created anew in nagent's location |
| `<state>/<esc>/work/<session-id>/ (and scratch/)` — the session's work directory (listed and deleted by workdirs) | yes | internal/workdir/workdir.go:115 | yes | internal/workdir/workdir.go:117 | Both | Not copied (it belongs to the session). `workdirs` looks only at nagent's location |
| `<state>/<esc>/approved-cache/<session-id>/` — the toolchain cache of approved lanes | yes | internal/workdir/workdir.go:120 | yes | internal/workdir/workdir.go:122 | Both | Not copied |
| `<state>/<esc>/persistent.json` — a copy of the previous session's persistent files (change detection) | yes | cmd/pins.go:385 | yes | cmd/pins.go:385 | Both | **Needs a decision**: the trust pinning itself (pins) is in policy.toml. Decide after checking whether not copying this makes a "changed" notice appear on the first run |
| `<state>/<esc>/added-persistent.json` — a copy of the persistent files on the --add-dir side | yes | cmd/addedwatch.go:70 | yes | cmd/addedwatch.go:72 | Both | **Needs a decision**: the same as persistent.json |
| `<state>/risk-rules/projects/<esc>/rules.md` — the project's risk rules (written by /riskbook learn) | yes | internal/riskbook/store.go:39 | — |  | gem-agent only | Copied by import (RFP: risk rules) |
| `<project>/.gem-agent.toml, .lagent.toml` — the project configuration (read only when trusted) | yes | internal/config/config.go:107 | yes | internal/config/config.go:113 | Both | **Needs a decision**: nagent reads `.nagent.toml` (RFP). If the old names are not read, the project's approval overrides silently disappear. import does not write into the project, so decide how the operator is made to notice |
| `<project> (and its ancestors up to home)/AGENTS.md, AGENT.md, CLAUDE.md, GEMINI.md` — project instructions | yes | internal/instructions/instructions.go:25 | yes | internal/instructions/instructions.go:27 | Both | Kept under the same name (in Claude Code's shape as is — RFP) |
| `<project>/.mcp.json` — the project's MCP servers | yes | cmd/mcp.go:409 | yes | cmd/mcp.go:475 | Both | Kept under the same name (as above) |
| `<project>/.claude/skills/<name>/SKILL.md` — project skills | yes | cmd/trust.go:88 | yes | cmd/trust.go:88 | Both | Kept under the same name (as above) |
| `<project>/.gitignore etc.` — ignore rules (the [ignored] of list_tree and search_files) | yes | internal/ignore/ignore.go:83 | yes | internal/ignore/ignore.go:85 | Both | Kept under the same name |
| `'.<A>-lane-probe-*' in <project>, /private/tmp, ~` — temporary files created and removed by the lane measurement at startup | yes | internal/sandbox/lane.go:767 | yes | internal/sandbox/lane.go:763 | Both | Renamed to nagent (`.nagent-lane-probe-*`) |
| `$TMPDIR/<A>-clipboard-*.png` — temporary file of a pasted image | yes | cmd/clipboard.go:19 | yes | cmd/clipboard.go:19 | Both | Renamed to nagent |
| `the file [telemetry].headers_file points to (0600 JSON)` — OTLP authentication headers | yes | internal/config/config.go:278 | — |  | gem-agent only | Kept under the same name |
| `<LAGENT_LLM_TRACE>/<stamp>-request.json, -response.sse` — record of LLM requests and responses | — |  | yes | internal/llm/openai.go:130 | lagent only | **Needs a decision**: the same as LAGENT_LLM_TRACE in §5 |

- The `~/.local/state/nagent/telemetry/` the RFP adds (0600 JSONL, one per day) is in neither, so it is not counted as a row.
- Attachments uploaded to GCS (gcp.bucket) are writes outside the machine. gem-agent only (`internal/mediastore`).

## List of items needing a decision

1. [1. CLI flags] (root) `--model` — once models become profiles, the detailed design decides which use's which profile's model it overrides (the main model's use is the natural one)
2. [1. CLI flags] (root) `--thinking` — gem-agent's level words (minimal…xhigh, default) and lagent's reasoning_effort are different vocabularies. Decide what it maps to on a kind=openai profile
3. [2. Subcommands] `completion` — cobra adds it silently. If kept, make it explicit; if not needed, remove it with `CompletionOptions.DisableDefaultCmd`
4. [3. Slash commands and input notation] `/thinking [level\|default]` — the same as `--thinking` (the vocabulary on kind=openai)
5. [4. Configuration keys] config.toml: `gcp.bucket` — the GCS relay for attachments. Make it an item of the Vertex profile, or keep it in a common table shared across uses
6. [4. Configuration keys] config.toml: `model.thinking` — it is certainly an item of the profile, but how to align each kind's vocabulary
7. [4. Configuration keys] config.toml: `model.risk_thinking` — whether the thinking level sits on the use's side or the profile's side (the vocabularies differ too)
8. [4. Configuration keys] config.toml: `model.librarian_thinking` — the same as model.risk_thinking
9. [4. Configuration keys] config.toml: `mcp.advertise` — the vocabulary and the default differ (gem-agent: all\|on-request, default all; lagent: deferred\|all, default deferred). Settling on gem-agent changes the default for lagent's operators. Should import map deferred→on-request?
10. [4. Configuration keys] config.toml: `telemetry.enabled` — the RFP's shape enables each destination (OTLP, Cloud Logging, the local log) separately. The shape changes from today's single enabled + backend
11. [4. Configuration keys] config.toml: `telemetry.backend` — as above (gcp corresponds to the Cloud Logging destination)
12. [4. Configuration keys] config.toml: `approval.model_tier` — lagent's own switch for the model tier of auto-approval (off\|shell). The settlement table decides how it corresponds to gem-agent's model tier of auto-approval
13. [5. Environment variables] Project (Vertex) — there can be several Vertex profiles. Decide which profile NAGENT_PROJECT applies to
14. [5. Environment variables] Project (Google standard) — as above (it is the standard name, so the name stays. Decide what it applies to)
15. [5. Environment variables] Location (Vertex) — the same as GEMAGENT_PROJECT
16. [5. Environment variables] Location (Google standard) — as above
17. [5. Environment variables] Model name — renamed to NAGENT_MODEL. Which profile it applies to is the same decision as --model
18. [5. Environment variables] OpenAI-compatible provider — decide the shape of overriding a per-profile value with one environment variable (renaming to NAGENT_ is certain)
19. [5. Environment variables] OpenAI-compatible base_url — as above
20. [5. Environment variables] OpenAI-compatible api_key — as above
21. [5. Environment variables] reasoning_effort — as above (it also depends on the decision on --thinking's vocabulary)
22. [5. Environment variables] Where LLM requests and responses are recorded — assuming it is renamed to NAGENT_LLM_TRACE, what it writes on kind=vertex (today only the OpenAI-compatible request JSON and the SSE)
23. [6. Built-in tools shown to the model] `read_document` — a PDF is attached to the conversation as is and the model reads it (a Vertex feature). What to do with a PDF on kind=openai (Office files are extracted locally, so they are no problem)
24. [7. The hook contract] Exit code 0, JSON that is not a verdict (neither a contract key nor a value) — decided in the settlement table (the RFP default settles on gem-agent. gem-agent's behaviour is ADR-0044's specification and looser than lagent's — write in the table that it loosens)
25. [8. Transcript, usage records, telemetry] Record kind=`session` — whether to add each use's backend (profile name, kind) to the header. location only on kind=vertex
26. [8. Transcript, usage records, telemetry] Record kind=`usage` — whether to add which profile (name, kind) besides model. This sets how much the readers (gem-usage-lens, agent-report) have to be reworked
27. [9. Files and directories read and written] `~/.config/<A>/AGENTS.md, AGENT.md, CLAUDE.md, GEMINI.md` — machine instructions (apply to every project) — not named among the RFP's import targets (configuration, memory, trust pinning, approval policy, risk rules). Copy it as configuration?
28. [9. Files and directories read and written] `~/.config/<A>/skills/<name>/SKILL.md` — machine skills — as above (if copied, copy the whole directory. Not a link — ADR-0076)
29. [9. Files and directories read and written] `<state>/<esc>/persistent.json` — a copy of the previous session's persistent files (change detection) — the trust pinning itself (pins) is in policy.toml. Decide after checking whether not copying this makes a "changed" notice appear on the first run
30. [9. Files and directories read and written] `<state>/<esc>/added-persistent.json` — a copy of the persistent files on the --add-dir side — the same as persistent.json
31. [9. Files and directories read and written] `<project>/.gem-agent.toml, .lagent.toml` — the project configuration (read only when trusted) — nagent reads `.nagent.toml` (RFP). If the old names are not read, the project's approval overrides silently disappear. import does not write into the project, so decide how the operator is made to notice
32. [9. Files and directories read and written] `<LAGENT_LLM_TRACE>/<stamp>-request.json, -response.sse` — record of LLM requests and responses — the same as LAGENT_LLM_TRACE in §5

## Observations

- Of the RFP §2 "subcommands (clean, sessions, trust, workdirs, version)", `version` exists only in lagent. In gem-agent, `gem-agent version` does not become a subcommand; it is sent to the model as the first message "version" (the `--version` flag exists on both sides).
- The RFP's "slash commands (20)" is one side's count. The union is 22 (counting `/quit` and `/exit` as one), and on top of that there are the sub-forms `/mcp reload`, `/mcp load`, `/skills reload`, `/readonly auto` and `/riskbook show|reload|clear|learn`.
- lagent has no datetime, read_document, summarize_file, web_search, web_fetch, agentic_file_search, find_tools or agent_info. Conversely, there is no tool only lagent has. The operator-facing surfaces only lagent has are `/remember`, `/forget`, `version`, `approval.model_tier`, `LAGENT_LLM_TRACE` and the [llm] table (the backend settings).
- lagent has no telemetry at all (OTLP, Cloud Logging). The local log that nagent enables by default for telemetry (RFP) is a new write for lagent's operators.
- `mcp.advertise` has the same name but a different vocabulary and default (all|on-request / deferred|all). Reading lagent's configuration as is, `deferred` is rejected by validation.
- For the PreToolUse hook, lagent gives a notice for JSON that is not a verdict and gem-agent lets it through silently. This matched the item in the RFP's settlement table (gem-agent's is ADR-0044's specification).
- `hooks.user_prompt_submit[].matcher` and `hooks.session_end[].matcher` are in the struct, but both sides reject them in validation (writing one stops startup). Looking only at the list of keys, they appear to exist.
- The three environment variables passed to children (*_WORK_DIR, *_SESSION_ID, *_PROJECT_DIR) are a contract that hooks and scripts read. Renaming them to NAGENT_ requires the operator's scripts to be rewritten.
