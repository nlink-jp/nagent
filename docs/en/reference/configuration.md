# Configuration

Install, the config file, precedence, and the provider-side behaviours
(content filters, endpoints) worth knowing about.

## Install

```sh
brew install nlink-jp/tap/nagent
```

or download a signed, notarized archive from the
[releases page](https://github.com/nlink-jp/nagent/releases)
(macOS arm64). To build from source: `make build` (outputs
`dist/nagent`).

Requirements: macOS (Apple Silicon), and for each kind of profile you use:
`vertex` — a Google Cloud project with Vertex AI enabled, and Application
Default Credentials (`gcloud auth application-default login`) with
`roles/aiplatform.user`; `openai` — a server that speaks the OpenAI-compatible
chat API (LM Studio, mlx-serve, Ollama), with the model loaded.

## The config file

The configuration is in two files. `~/.config/nagent/config.toml` holds the
system settings and names a model settings file with `set` in `[model]`. The
file it names, `~/.config/nagent/models/<name>.toml`, holds where to connect
(`[backend.<name>]`) and the model of each use (`[model.<use>]`) (design
§23.2).

Start from the templates in the repository:

```sh
mkdir -p ~/.config/nagent/models
cp config.example.toml         ~/.config/nagent/config.toml
cp examples/models/gemini.toml ~/.config/nagent/models/gemini.toml   # or examples/models/local.toml
cp mcp.example.json            ~/.config/nagent/mcp.json             # optional, MCP servers
```

`~/.config/nagent/models/gemini.toml` (a model settings file):

```toml
[backend.gemini]          # a profile; the name is yours (manual 15.2)
kind     = "vertex"        # vertex | openai
project  = "your-project-id"
location = "global"        # default; Gemini 3 and 4: "global", "us", or "eu" only
# safety = "default"       # default | relaxed | off (see Content filters)
# bucket = "your-bucket"   # optional; routes audio/video through GCS (manual 5.4)

# [backend.local]           # an OpenAI-compatible server (see OpenAI-compatible profiles)
# kind     = "openai"
# provider = "lmstudio"     # default; lmstudio | mlxserve | ollama | openai
# base_url = "http://localhost:1234/v1"   # default
# api_key  = ""             # local servers need none; a secret goes in a file named with api_key_file
# trace    = ""             # a directory for every request and raw reply, 0600
# api_key_file = "~/.config/nagent/keys/local"  # a file holding the key; yours, 0600. Not together with api_key

[model.main]
name = "<gemini model id>"
# backend = "gemini"       # optional with one profile; required with more
# context_window = 1048576  # optional; exact window for the footer and compaction
# thinking = "high"         # optional; thinking level: minimal|low|medium|high|xhigh
#                           # (none and max too on an openai profile; unset = model default; supported
#                           #  levels are model-dependent — e.g. Gemini 4 Hydrogen takes xhigh;
#                           #  /thinking changes it for the session — manual 15.3)

# [model.risk], [model.summary], [model.librarian] take the same keys (backend, name,
# thinking). Nothing written = the same as main (the librarian: the same as risk); anything
# written = a slot of its own, whose unwritten backend and name are main's and whose unwritten
# thinking is the model's default (manual 15.3).
# [model.risk]              # the model tier — auto mode's risk evaluation, the progress
# name = "<judge model>"    # review, the read-only watcher (manual 7.3). A cheaper
# thinking = "low"          # judge is not a safer one (manual 15.3)
# [model.summary]           # summarize_file / web_fetch digests and
# name = "<light model>"    # the /riskbook learn draft
# thinking = "low"
# [model.librarian]         # the find_tools librarian under [mcp].advertise = "on-request"
# name = "<judge model>"    # (manual 12.5)
# thinking = "minimal"
# The rest runs on main, at main's level (/thinking included): agentic_file_search's
# sub-agent, web_search and compaction have no table of their own.
```

- A model settings file takes the tables `[backend.<name>]` and
  `[model.<use>]` only. A name takes lowercase letters, digits and `-`, at
  most 32 (`1.5` is written `1-5`); `default` is reserved (a runbook's `model_set = "default"` means
  the file `set` names).
- The files read are the one `set` names, and those a worker's runbook names
  with `model_set`. No other file is read until something names it (design
  §23.3).
- To change models, change `set`, or use `--config` with a config file that
  names another model settings file. The model settings file is read from
  `models/` beside that config file.
- `models/` is protected from the model's writes, like the configuration
  directory (design §23.7).

`~/.config/nagent/config.toml`:

```toml
[model]
set = "gemini"             # required; names models/gemini.toml beside this file

[sandbox]
enabled = true             # default; off = no read lane, every shell_exec asks (manual 7.6)
# read_lane_deny_exec = ["docker"]   # programs the read lane may not launch, added to the built-in list
# read_lane_prompts = false  # true keeps the approval prompt for read-lane commands (the cage still applies)
# [sandbox.scratch_caches]   # toolchain caches pointed at session directories (manual 8.7); default GOCACHE = "go-build"
# PIP_CACHE_DIR = "pip"      # variable = one directory name; "" removes a row; loader variables are refused

[directories]              # directories outside the project to work in (manual 9); global file only
# write = ["~/notes"]        # written like the project by the file tools and the write/operator lanes
# read = ["/Volumes/Archive/reference"]   # read like the project, written by nothing

[agent]
max_turns = 50             # default; an intervention checkpoint, extensions up to 3× (manual 6.8)
shell_timeout_sec = 120    # default
auto_approve = false       # default; start sessions in auto-approve mode
auto_compact = true        # default; summarise older history near the window
compact_at_pct = 80        # default; share of the window that triggers it
read_only = false          # default; cap the session at the read lane
read_only_auto = false     # default; let the runtime raise the ceiling from what you type

[mcp]
enabled = true             # default; false disables ALL MCP servers
call_timeout_sec = 60      # default
startup_timeout_sec = 30   # default; how long a server may take to say hello
#                          # (spawn + opening it + the first tools/list). Separate from the
#                          # call budget — a server slow to greet is slow because of something
#                          # off this machine. Shortening it does not pay: a server cut off
#                          # here has to be reconnected later, which costs more than waiting.
#                          # Servers start in parallel, so this bounds the slowest, not the sum
# exclude = ["chrome-pilot", "obsidian/patch_vault_file"]   # see below
# advertise = "all"        # default; "on-request" declares no MCP tool: the model reads a
#                          # tool's form as text and calls it through mcp_call, once it is
#                          # loaded — by the model (find_tools asks the librarian, mcp_load
#                          # names a server) or by you (preload, --allow mcp__<server>__*,
#                          # /mcp load) (manual 12.5). An opt-in: unset, every tool is
#                          # declared as before
# preload = ["tor-exit-lookup", "asn-lookup"]   # servers whose forms are shown from the start under on-request

[tui]
theme = "auto"             # auto | dark | light | plain
language = "auto"          # auto | ja | en (manual 4.10, interface.md)
show_thoughts = true       # live thought summaries in the TUI (manual 4.4)
images = "auto"            # inline images: auto | off | iterm | kitty (manual 5.2)
notify = "bell"            # a dialog waiting 6 s without a key: bell | osc9 | off (manual 4.6)
window_title = false       # the session's title in the window title too, given back at the end (manual 8.9)

[tui.diagram]              # the font mermaid pictures are drawn in (manual 4.5); read at start,
                           # only where images draw. A setting that does not load is one
                           # banner warning and the default font, never a refusal to start
# font = "/path/Font.ttc"      # body text; default: Hiragino Sans W3
# font_name = "Font-Regular"   # face in the file, by full or PostScript name
# bold_font = "/path/Font.ttc" # entity names, frame titles; default: the body face
# bold_font_name = "Font-Bold"

[background]               # alarms and background jobs (manual 19, design §20); the TUI only
notice_turns = 200         # turns notices may start between two of your messages; 0 never starts one
max_alarms = 32            # alarms set at once; at least 1
max_jobs = 4               # background jobs at once; 0 offers none (shell_exec has no background argument)
job_timeout_sec = 3600     # a job's time limit, counted while the Mac is awake

[session]                  # sessions (manual 8.9, design §26)
auto_title = true          # title an untitled session from its first exchange, one call on the summary use

[telemetry.local]          # audit log on this machine (manual 16) — see below
enabled = true
max_file_bytes = 16777216  # one day's file
retain_days = 30
[telemetry.otlp]           # an OpenTelemetry collector
enabled = false
protocol = "grpc"          # grpc | http
endpoint = "localhost:4317"
insecure = false
# headers_file = "~/.config/nagent/auth.json"  # auth headers, mode 0600
[telemetry.cloud_logging]  # Cloud Logging through the Vertex ADC
enabled = false
# project = "..."          # required when enabled; it does not follow from the model settings

[worker]                   # the resident worker (manual 15.13 and chapter 18, worker.md); read from this file alone
# runbooks = "~/worker/runbooks"   # the runbook set; absolute or ~/ (a relative path is refused); default ~/.config/nagent/runbooks
[worker.env]               # overrides, name by name, what `nagent worker install` reads from the login shell
# PATH = "/opt/homebrew/bin:/usr/bin:/bin"   # only PATH, LANG, LC_ALL, GOOGLE_APPLICATION_CREDENTIALS, CLOUDSDK_CONFIG, NO_PROXY; never a secret

[approval]
# trusted_projects = ["/path/to/repo"]  # full project trust — see the warning below
pin_trusted_files = true   # default; false = a trusted directory stays trusted whatever its files contain (manual 11.3)
[approval.tools]
# "mcp__tor-exit-lookup__*" = "never"   # per-tool policy — see approval.md
```

Precedence: flags > config file > defaults. The models, and where they are
reached, are decided by the model settings file alone: no flag (`--thinking`
apart) and no environment variable changes them. Unknown keys in either file
are rejected (strict decode), and invalid values fail at startup with the key
named — a typo must not surface as a confusing runtime failure far from its
cause.

With no `config.toml` at the default location, the start stops, saying that
the file is not there and where to write `set` in `[model]`: nothing names a
model settings file (design §22, §23.3).

**Nothing is read from the environment** (design §23.5). Up to v0.11 the
following variables were read as well. Now, while any of them is set, every
command stops at its entry (`--help`, `--version`, `nagent help` and shell
completion apart), naming the
variables that are set and the key that takes each one's place — never a
value.

| Removed variable | The key to write instead (model settings file) |
|---|---|
| `NAGENT_MODEL` | `[model.main].name` |
| `NAGENT_PROJECT` | `[backend.<name>].project` |
| `NAGENT_LOCATION` | `[backend.<name>].location` |
| `NAGENT_PROVIDER` | `[backend.<name>].provider` |
| `NAGENT_BASE_URL` | `[backend.<name>].base_url` |
| `NAGENT_API_KEY` | `[backend.<name>].api_key_file` (naming a file of mode 0600 that holds the key) |
| `NAGENT_LLM_TRACE` | `[backend.<name>].trace` |
| `NAGENT_REASONING_EFFORT` | `[model.main].thinking` |

- `GOOGLE_CLOUD_PROJECT` and `GOOGLE_CLOUD_LOCATION` are not read either.
  Other tools use them, so a start with them set is not stopped.
- With `GOOGLE_VERTEX_BASE_URL` set, making a Vertex client stops: the SDK
  takes its destination from that variable.
- The `--model` flag is gone too. It stays defined, and a start with it stops
  and points at the model settings file.

`/settings` shows every setting with the layer its value came from,
live. Machine-persisted decisions (policy edits, project trust) live in
`~/.config/nagent/policy.toml`, which nagent owns; your
hand-written `config.toml` is never rewritten.

`~/.config/nagent/risk-rules.md` is the hand-written base layer of
the risk rulebook (gem-agent ADR-0050): free-prose guidance the auto-mode risk
reviewer reads on every call it judges. nagent never writes this
file. See [approval](approval.md) for what the rulebook can and
cannot do — it biases judgment and never skips a gate.

`trusted_projects` grants **full project trust**, not just approval
relaxation. Listing a directory there does four things at once: its
`.nagent.toml` may remove approvals, its `.mcp.json` servers are
spawned, its `.claude/skills` are discovered, and its instruction files
are read. Add a repository only when you would also answer yes to the
startup trust prompt for it — relaxing one approval is not what you get.

### `[hooks]` — operator pre-tool hooks

Each `[[hooks.pre_tool_use]]` entry (gem-agent ADR-0044) runs a command of yours
before every model tool call its matcher covers. One block per hook;
matching hooks run in order, first denial wins.

```toml
[[hooks.pre_tool_use]]
matcher     = "shell_exec"
command     = "python3 /Users/you/hooks/guard.py --strict"
timeout_sec = 10
```

**`matcher`** — what the hook *matches*: the tool name of each call,
nothing else. There are three forms only, and no globs or regular
expressions beyond these:

- **An exact name**: `shell_exec`
- **A `|`-alternation**: `shell_exec|write_file`
- **Every tool**: `"*"` — MCP tools included, whose names look like
  `mcp__server__tool`

Claude Code's names also match their nagent equivalents (`Bash` ↔
`shell_exec`, `Write` ↔ `write_file`, `Edit` ↔ `edit_file`, `Read` ↔
`read_file`), so a hooks block copied from Claude Code settings works
unchanged.

**`command`** — what the hook *runs*: a shell command line, not a
pattern. It executes via `/bin/sh -c` in the project directory with
nagent's environment, so arguments, flags, `~`, `$VAR` and pipes
all work; name the script by absolute path (the org's own path rule).
The command receives the call as one JSON object on stdin:

```json
{"hook_event_name": "PreToolUse",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "tool_name": "shell_exec",
 "tool_input": {"command": "sed -i '' 's/a/b/' notes.txt"},
 "cwd": "/path/to/project"}
```

`tool_input` carries the tool's arguments exactly as the model sent
them — for `shell_exec` the command string is `tool_input.command`.

**The verdict** — a hook denies in either of two ways:

- print `{"hookSpecificOutput": {"permissionDecision": "deny",
  "permissionDecisionReason": "why"}}` on stdout and exit 0 — the form
  the org's Claude Code guard emits, so such a script registers here
  unchanged; or
- exit with code 2, the reason on stderr.

Everything else is a pass — a hook can refuse a call but never approve
one.

- **Exit 0 with no output** sends the call on to the normal approval
  ladder silently.
- **Exit 0 with output that is not a JSON verdict** sends it on too, and
  the session says so (`hook "…" printed output that is not a verdict —
  the call proceeds`). A guard that prints a debug line before its
  verdict, or whose verdict comes out malformed, would otherwise be a
  guard that had silently stopped guarding.
- **A crash or a timeout** (`timeout_sec`, default 10) proceeds with a
  warning as well.

A complete minimal hook:

```sh
#!/bin/sh
# refuse any shell command that pipes a download into a shell
payload=$(cat)
case "$payload" in
  *curl*"| sh"*|*curl*"|sh"*)
    echo "piping a download into a shell is banned here" >&2
    exit 2 ;;
esac
exit 0
```

registered as `matcher = "shell_exec"`,
`command = "/Users/you/hooks/no-curl-sh.sh"`.

A deny is final — the approval ladder, auto-approve, and the session
allowlist never see the call — and the reason is returned to the model,
which corrects and retries. Global config only: a project-level hook
would let a cloned repository run arbitrary commands. Behaviour and
placement in the gate order are described in
[approval](approval.md).

#### Context hooks: `[[hooks.session_start]]` and `[[hooks.user_prompt_submit]]`

Two more events (gem-agent ADR-0069) share the mechanism and Claude Code's
measured contract, but inject **context** rather than guarding a call:

```toml
[[hooks.session_start]]
command     = "/Users/you/hooks/session-context.sh"
timeout_sec = 10

[[hooks.session_start]]
matcher     = "resume"          # optional: startup | resume | clear, "a|b", "*"
command     = "/Users/you/hooks/on-resume.sh"

[[hooks.user_prompt_submit]]
command     = "/Users/you/hooks/turn-context.sh"
```

The two events differ in when they run and in `matcher`:

| Hook | Runs | `matcher` |
|---|---|---|
| `session_start` | Once when the session starts: `source` is `startup`, or `resume` under `--continue`/`--resume`. Again on `/clear`, with `source` `clear` | Optional; selects the source |
| `user_prompt_submit` | Before every turn that reaches the model: a typed message, the argv first message, a `/skill`-expanded turn, the `-p` prompt. Not for slash commands or the `!` escape | Not taken |

Every hook command runs through `sh -c` with the project directory as its
working directory. Name the script by an absolute path, as the examples
do: a relative one would resolve inside the project, which is untrusted
content.

Each receives one JSON object on stdin:

```json
{"hook_event_name": "SessionStart",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "cwd": "/path/to/project",
 "source": "startup"}
```

```json
{"hook_event_name": "UserPromptSubmit",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "cwd": "/path/to/project",
 "prompt": "what you typed"}
```

With the session log disabled, `session_id` and `transcript_path` are
sent empty.

**Injecting context** — print it, in either of two forms:

- plain text on stdout with exit 0
- a JSON object carrying `hookSpecificOutput.additionalContext`. A JSON
  object without that field injects nothing: it is a verdict, not text

The text reaches the model on the **next turn as data**: beside what you
typed, nonce-wrapped and announced as "Attached hook (session_start),
quoted as data".

- **Where it never goes**: the system prompt, and your typed input. The
  auto-mode risk reviewer trusts that input precisely because only you
  write it.
- **The cap**: output is capped at 8000 runes per hook, with a visible cut.
- **What is shown**: every injection prints one line (`session_start hook
  (startup) attached N bytes of context as data for the next turn`).

This is stricter than Claude Code, whose hooks place their stdout in the
model's context unlabelled. A hooks block copied from Claude Code still
works; its output simply arrives labelled.

**The end of a session** — a `session_end` hook (`[[hooks.session_end]]`,
no matcher) runs at two moments:

- when the session ends, with `reason` `exit`
- when `/clear` closes the old session, with `reason` `clear`; the new
  session's `session_start` follows with `source` `clear` (gem-agent
  ADR-0071 §2 and §4)

It receives `hook_event_name`, `session_id`, `transcript_path`, `cwd` and
`reason`. It cannot block and its output is ignored; a failure is a
warning.

**Refusing a prompt** — a `user_prompt_submit` hook may block the turn
the same two ways a pre-tool hook denies a call: exit 2 with the
reason on stderr, or the JSON block forms. The prompt is erased —
nothing enters the history or the transcript — and the reason is
shown.

- **A `session_start` hook** cannot block; a block from it is reported as
  a failed hook and injects nothing.
- **A crash, a timeout, or unparseable output** proceeds with a warning,
  as with pre-tool hooks, and injects nothing.
- **Where it can be written**: global config only, for the same reason.

#### Environment variables

Three variables are exported *to* everything a session spawns (shell
commands, MCP servers, hooks) (gem-agent ADR-0058, gem-agent ADR-0071 §3).
They are the same three facts a Claude Code child sees:

| Variable | Value |
|---|---|
| `NAGENT_SESSION_ID` | the session id |
| `NAGENT_PROJECT_DIR` | the project directory |
| `NAGENT_WORK_DIR` | the session's work directory |

- **In `mcp.json`**: `${NAGENT_SESSION_ID}` in an args entry expands to the
  session id, which is how a server that keeps per-session state is told
  its session.
- **On `/clear`**: the session id and the work directory are re-exported for
  the new session, and the MCP servers are reconnected. A server started
  with the old id in its arguments or environment is restarted with the new
  one (gem-agent ADR-0071 addendum).

nagent reads these variables directly, outside the config file:

- **`NAGENT_STATE_DIR`** relocates the whole state root (sessions, memory,
  work directories, the audit log, the worker's state) for test/drill
  isolation. The worker under launchd does not see it.
- **`NAGENT_MCP_STDERR=1`** (for debugging) forwards MCP servers' stderr to
  the terminal.
- **`RUNEWIDTH_EASTASIAN`** (for debugging) overrides the pinned width model
  used to measure box art under a CJK locale.


### `[mcp].exclude` — what this session does not have

An entry is a **server**, or **one function of one server**:

```toml
[mcp]
exclude = [
  "chrome-pilot",                 # a whole server
  "obsidian/patch_vault_file",    # one function of a server
  "obsidian/search_and_replace",
]
```

Everything not named is declared, so an empty list is the behaviour you
have today and `.mcp.json` keeps the meaning it has.

- **A server named here is never started**: no process, no credentials
  touched, nothing of it in the tool declarations. It still appears in
  `/mcp` — the entry comes from `.mcp.json`, not from the server — so
  you can put it back without it ever having run.
- **A function named here is not declared.** The server keeps running
  for its other functions; turning off the last one leaves it running
  and declaring nothing. Stopping a process is the server-level entry's
  job, not something arithmetic arrives at behind you.
- **Names are exact. There are no patterns** — naming a server already
  means all of it, and a pattern inside a server (`search_*`) would
  quietly cover `search_and_replace`.
- **A name that matches nothing is reported at startup**, so a server or
  function renamed upstream does not leave a line that does nothing.
- **Built-in tools cannot be excluded.** Removing a reviewable built-in
  pushes the same work into `shell_exec` and shell redirection, which is
  less reviewable, not more contained.

`/settings` edits the same thing without a text editor. The MCP section
lists every configured server (Enter opens one to its functions, ←→
turns a row on or off) with the file that decided each row.

A change is written to `policy.toml` and applied by reconnecting **that one
server**. No other server is touched.

- **Toggling a function** re-lists a running server's tools without
  restarting it. A server that is not running (it failed at startup) is
  started.
- **Turning a server off** stops its process; **turning one on** starts it.
- **The panel writes the server's whole state**, so toggling one function
  never drops the exclusions your own config made for the same server.

Three files may carry the key, and **per server, the nearest one decides
whole**: if `policy.toml` (written by the settings panel) says anything
about a server, `config.toml`'s word about that server is not consulted.
A project's `.nagent.toml` may only **add** — it can never bring back
something the other two removed, which is why it needs no trust
condition. A malformed entry refuses to start: an exclusion that does not
do what it says is worse than none.

What it is worth, exactly: **this runtime will not emit a call to a name
you excluded.** It promises nothing beyond that:

- **It does not confine the server.** The capability is still there, your
  credentials still reach it, and a function that reads may write as a side
  effect.
- **It does not follow a rename.** A function excluded as `patch_vault_file`
  that comes back as `write_note` is declared again.

MCP publishes no capability a client could filter on, so the function name
is the only place the intent can be said (gem-agent ADR-0077).

## CLI flags

| Flag | Does |
|---|---|
| `-p "<prompt>"` | one-shot mode: single turn, stdout, mutating tools denied (unless `--auto` — gem-agent ADR-0053); piped stdin is attached as nonce-wrapped data, never as prompt text (gem-agent ADR-0055); it is read to EOF, and a pipe still open after 2 s is announced on stderr (gem-agent ADR-0067) |
| `--auto` | start in auto-approve mode (gem-agent ADR-0004); the only way to arm it in one-shot `-p`, where `[agent].auto_approve` is ignored (gem-agent ADR-0053) |
| `--writable` | no lane ceiling — the default, stated. This is how a run steps out of a configured `read_only = true` or `read_only_auto = true`, per invocation and visibly (gem-agent ADR-0080) |
| `--read-only` | cap the session at the `read` lane: nothing outside the session scratch may change. With `--no-sandbox` the refusal still reaches the file tools and any write- or operator-declaring `shell_exec`, but a read-lane declaration is bounded by nothing, and the startup line says so |
| `--auto-read-only` | let the runtime tighten the ceiling from what you type. It arms the watcher only: the starting ceiling stays whatever `read_only` and the other two flags make it, so `--writable --auto-read-only` is the invocation that starts off *and* watches. Interactive only — in `-p` the ceiling is answered on the command line, never inferred from the prompt |
| `--allow <names>` | per-run approval grants: tool names or `mcp__server__*` prefixes that never ask this run (repeatable or comma-separated; the Block floor still applies — gem-agent ADR-0053) |
| `-c` / `--continue` | resume this project's most recent session |
| `--resume <id>` | resume a specific session |
| `--title <text>` | the session's title (design §26.4): sets it at the start, or with `-c`/`--resume` changes the resumed session's; at most 80 characters after tidying, refused past that or when it tidies to nothing, before anything starts; refused with `-p` |
| `--thinking <level>` | override `[model.main].thinking` for this run: `minimal`\|`low`\|`medium`\|`high`\|`xhigh` (and `none` or `max` on a kind=openai main), or `default` to clear a configured level (model-dependent — gem-agent ADR-0025, gem-agent ADR-0118) |
| `--config <path>` | use another config file. The model settings file is read from `models/` beside it. A named file that does not exist stops the start, and so does an empty path (`--config ""`) |
| `--mcp <on\|off>` | override `[mcp].enabled` for this run — `off` skips every MCP server spawn, which is what a `-p` pipeline usually wants (gem-agent ADR-0039) |
| `--no-sandbox` | disable the Seatbelt wrapper (debugging only) — every `shell_exec` then needs your approval and no policy or auto mode lifts that (gem-agent ADR-0073 §5) |
| `--add-dir <path>` | add a directory outside the project as a `write` root (repeatable; joins `[directories].write`): the file tools and the write and operator lanes write it like the project, with its persistent names (`AGENTS.md`, `.mcp.json`, `.git/hooks`, …) protected the same way. Nothing in it is loaded — not its instruction files, MCP servers or skills (gem-agent ADR-0099) |
| `--read-dir <path>` | add a directory as a `read` root (repeatable; joins `[directories].read`): the file tools and the read lane read it, even on an external volume or under `~/Library`; no lane writes it, the operator lane included. The paths both flags refuse are [below](#directories-that-cannot-be-added) |
| `sessions` | list resumable sessions, with each one's title in place of its first request when it has one |
| `workdirs` | list this project's session work directories; `workdirs clean [session-id]...` deletes them after asking (gem-agent ADR-0058, see [sessions](sessions.md)) |
| `worker` | the resident worker (Phase 3; design §10). Its subcommands are [below](#the-worker-subcommands); see [Autonomous runs](worker.md) |
| `trust` | show this project's trust state and trusted files; `--accept` records the current content as trusted, `--config <path>` reads another config file (gem-agent ADR-0074). How it reads the config file is [below](#trust-and-the-config-file) |
| `import gem-agent\|lagent` | copy the older runtime's configuration and state into nagent's; `--dry-run` lists and writes nothing; `--project` copies this project's `.gem-agent.toml` or `.lagent.toml` to `.nagent.toml` (see [below](#importing-from-gem-agent-or-lagent)) |
| `migrate` | move the model settings of a `config.toml` written for v0.11 or earlier into model settings files beside it; `--dry-run` shows and writes nothing, `--config <path>` names another file, `--set <name>` names the model settings file, `--yes` writes without asking (see [below](#moving-a-configtoml-from-v011-or-earlier)) |

A flag that takes a string and is given an empty one ends any command with an
error before it starts its work (`-p "$UNSET"`, `--resume ""`, `--add-dir ""`,
`--allow ""` and so on; design §24). The text has the form
`<flag> was given an empty <what>: <what to do>`.

- **Why**: read as "the flag is not there", `-p ""` would start
  interactively, piped input would be read as lines the operator typed, and
  `[agent].auto_approve` would apply.
- **The exception**: `--model` alone answers "removed" whatever its value.
- **Unchanged**: a positional argument (`nagent ""`) and a value of blanks
  only are as before.

### Directories that cannot be added

`--add-dir` and `--read-dir` refuse these paths, and the start stops with the
reason:

- `/`, your home, or a path that holds the project
- a path that lies in or holds `~/.config/nagent`, the state directory or a
  credential location
- a path that lies in or holds a shared temporary directory or `/dev`
- `/Volumes` or `/Network` themselves (a directory inside them is fine;
  gem-agent ADR-0114)

`--add-dir` refuses these as well:

- a path under `~/Library`, other than a synced folder (a provider's account
  folder in `~/Library/CloudStorage` or below it, or iCloud Drive)
- a path that holds the config file in use
- a path that lies in or holds one of nagent's protected places: the runbook
  sets, the files beside `--config`, and the targets of the links directly
  inside the configuration or state directory ([approval](approval.md))

Of the paths written in `[directories]`, these are skipped with a note
instead of stopping the start (gem-agent ADR-0114):

- one that holds the project
- one already covered by the project, the work directory or another added
  directory
- one that is not there now
- a write root that lies in or holds a protected place

The same path given twice is one root.

### The `worker` subcommands

| Subcommand | Does |
|---|---|
| `worker install` | registers it with launchd and starts it |
| `worker status`, `worker pause`, `worker resume`, `worker stop` | control it from any state |
| `worker uninstall` | removes it |
| `worker preflight` | lists its directories, so that macOS's access dialogs come up while you are there |
| `worker runbooks` | checks the runbook set `[worker].runbooks` names; `worker runbooks confirm <name>` confirms one |
| `worker reload` | has the worker read the runbook set again |
| `worker ledger` | lists the ledger; `show`, `approve` (`--overrule` overturns the evaluators' rejection), `reject` (`--reason`), `cancel` and `retry` act on one entry (design §11) |
| `worker run` | is what launchd starts |
| `worker exec` | is what the worker starts for each child (the `-p` session narrowed to a runbook, ADR-0003) |

### `trust` and the config file

`trust` reads the config file for `trusted_projects` and `pin_trusted_files`
alone.

- **What is an error**: a file that cannot be read or decoded. So are a file
  named with `--config` that does not exist, and an empty path.
- **What is not checked**: whether the other things a start needs are there,
  or its other values valid.
- **With `pin_trusted_files = false`**: it shows `trusted files: not compared`
  in place of the record.

## Moving a config.toml from v0.11 or earlier

Up to v0.11 the `[backend.<name>]`, `[model.<use>]` and
`[models.<set>.<use>]` tables were written in `config.toml`. They are now in
model settings files, `models/<name>.toml` beside it, and `config.toml` names
one with `set` in its `[model]` table. A `config.toml` that still holds them
stops at the start, naming this command.

```bash
nagent migrate --dry-run
```

shows what would be written and writes nothing. Without `--dry-run` it shows
the same list, asks, and writes:

| File | What it holds |
|---|---|
| `models/<name>.toml` | The `[backend.*]` and `[model.*]` tables, as you wrote them, comments included. `<name>` is the name of the profile main runs on, or what `--set` gives |
| `models/<set>.toml` | One for each named set: the set's tables as `[model.<use>]`, with the profiles they run on. A runbook's `model_set` names it as before |
| `config.toml.before-migrate` | The file as it was |
| `config.toml` | The same file without those tables, with `[model]` and `set` in their place. Every other line stays as it is |

Before anything is written the new files are checked: they load, and each
use resolves to the same profile, model, thinking level and context window
as the old file gave it — for each set too. So confirmed runbook entries keep
their fingerprints. If the check does not hold, or the file writes its model
settings in a way that cannot be moved as text (a bare `[backend]` or
`[model]` table, dotted keys, an inline table), nothing is written and the
message says so: move them by hand.

- A file that is already there is never replaced. One with exactly the text
  to be written is kept and the run goes on; any other stops it. `config.toml`
  is replaced last, so a run that stopped part way is finished by running it
  again.
- When `config.toml` is a link, the link stays and what it leads to is
  replaced. `models/` and the copy are beside the link.
- With `[telemetry.cloud_logging]` enabled and no `project` in it, the
  project nagent took from the profiles is written there: nagent no longer
  takes it from them.
- A file whose model settings do not resolve as written — it leaned on the
  environment for a profile's `project` or main's model name — is not moved:
  write the key in `config.toml` and run it again.
- It moves one file: the default one, or the one `--config` names. Run it
  once for each `config.toml` you keep.
- Without a terminal it writes only with `--yes`.

With a worker installed, follow it with `nagent worker reload` and
`nagent worker status`: a worker started on an old-shape file uses no
runbook set and starts nothing until then.

## Importing from gem-agent or lagent

`nagent import gem-agent` and `nagent import lagent` copy what the older
runtime built up into nagent's places (design §4). The list goes to
standard output; `--dry-run` prints it and writes nothing.

| What | From (gem-agent; lagent likewise) | To |
|---|---|---|
| configuration | `~/.config/gem-agent/config.toml` | `~/.config/nagent/models/gemini.toml` (`models/local.toml` from lagent) and `~/.config/nagent/config.toml`, converted (below) |
| MCP servers | `~/.config/gem-agent/mcp.json` | `~/.config/nagent/mcp.json` |
| instruction files | `~/.config/gem-agent/{AGENTS,AGENT,CLAUDE,GEMINI}.md` | `~/.config/nagent/` |
| skills | `~/.config/gem-agent/skills/<name>/` | `~/.config/nagent/skills/<name>/`, copied, not linked (gem-agent ADR-0076); a skill reached through a link is copied from where it points, a link inside a skill is not followed |
| risk rules | `~/.config/gem-agent/risk-rules.md`; gem-agent's per-project layer under its state root | the same places under nagent's |
| approval policy and trust | `~/.config/gem-agent/policy.toml` | `~/.config/nagent/policy.toml`; the trust pin on `.gem-agent.toml` (or `.lagent.toml`) is left out, since nagent reads `.nagent.toml` |
| memories | `<state>/memory/global/*.md` and `<state>/memory/projects/<project>/*.md` | the same places under nagent's state root; a project's directory is matched to its project by its `.project` file, and one without it is listed as not copied; a file over 64 KiB, or one nagent has by the same name, is listed as not copied |
| persistent-file snapshots | `<state>/<project>/persistent.json`, `added-persistent.json` | nagent's state root, so the first start does not report every persistent file as new |

Not imported: transcripts, work directories, usage records and caches. The
older state root is `~/.local/state/gem-agent` (or `lagent`), or where
`GEMAGENT_STATE_DIR` (`LAGENT_STATE_DIR`) moves it.

**The rules.** The older directories are only read. A file nagent already
has is never replaced; that item is listed as not copied, and to import it
you remove nagent's file first. A skill or a memory nagent has by the same
name is left alone. The exit status is 0 even when items are not copied, and
non-zero only when a write fails.

**The conversion.** The older runtime's one config file becomes two files,
both mode 0600. The older file's comments are not carried.

- **`config.toml`**: the sections the runtimes share with nagent
  (`[sandbox]`, `[agent]`, `[mcp]`, `[tui]`, `[telemetry]`, `[approval]`,
  `[hooks]`, `[directories]`) carry over as written, and `set` in `[model]`
  is added.
- **The model settings file**: the profiles and uses go in
  `models/gemini.toml` (from gem-agent) or `models/local.toml` (from lagent)
  (design §23.9).

The two files are checked as a pair with nagent's own loader before they are
written. In these cases a value or a file is left unwritten:

- **A value taken from the environment**: what the older runtime took from its
  environment rather than its file — gem-agent's project from
  `GEMAGENT_PROJECT` or `GOOGLE_CLOUD_PROJECT`, either runtime's model from
  `GEMAGENT_MODEL` or `LAGENT_MODEL` — is left unwritten, and the list says
  which key of which file to write. nagent reads no model setting from the
  environment, so it does not start until the key is written.
- **The Cloud Logging project**: `[telemetry.cloud_logging].project` is
  treated the same way when gem-agent's `[gcp]` has no `project` and its
  telemetry has `backend = "gcp"`.
- **Anything else that would keep the files from loading**: both are left
  unwritten, with the reason.

The list prints every moved value; an `api_key` is named, never printed.

**gem-agent's keys.** They move as follows. What was not written stays
unwritten, so each use resolves as it did.

| gem-agent | nagent |
|---|---|
| `[gcp]`, `[model].safety` | `[backend.gemini]` (`kind = "vertex"`) |
| `[model].name`, `thinking`, `context_window` | `[model.main]` |
| `risk`, `summary`, `librarian` and their `_thinking` keys | `[model.risk]`, `[model.summary]`, `[model.librarian]` |

**lagent's keys.** They move as follows:

| lagent | nagent |
|---|---|
| `[llm].provider`, `base_url`, `api_key` | `[backend.local]` (`kind = "openai"`) |
| `model`, `reasoning_effort` | `[model.main].name`, `thinking` |
| `risk_model`, `risk_reasoning_effort` | `[model.risk]` |
| `[model].context_window` | `[model.main].context_window` |
| `[mcp].advertise = "deferred"` | `"on-request"` |

- **The judge default**: lagent's is written out, as
  `[model.risk].thinking = "none"`.
- **When it becomes `"on-request"`**: the list says that nagent then has the
  model call MCP tools through `mcp_call`, and that this is not measured with
  a local model as main (use `"all"` there). It was measured with Gemini only,
  so not with a hosted model either.
- **When `advertise` was not written**: it is nagent's default `"all"`, and the
  list says so.
- **`[approval].model_tier`**: it has no nagent key and is not carried. With
  `--auto` the model judges every Review call.

**Both imports.** The second import finds `config.toml` there, does not
replace it, and writes its model settings file alone (`models/local.toml`
when the first was gem-agent). The list says the following:

- **The rest of the configuration**: it is not carried, and the list says what
  it held.
- **How to use the added file**: `set` in `config.toml` is what to change.
- **When a model settings file of the same name is already there**: it is not
  written, and the list says so.
- **When `config.toml` alone was removed and the import run again**: the model
  settings file the new `config.toml` names is not one this import wrote, and
  was not replaced.

**The older runtime's variables.** The import names the ones set in the
shell (`GEMAGENT_*`, `LAGENT_*`), never their values. nagent does not read
them and leaves them in a child's environment, so unset them once you stop
using the older runtime.

**A project.** At startup, a project with `.gem-agent.toml` or
`.lagent.toml` and no `.nagent.toml` gets one line naming the file and the
command. `nagent import --project` copies it to `.nagent.toml` (name the
runtime when both are there).

- The older file is left as it is.
- A file nagent would not load is not written, and a link leaving the project
  is not read.
- nagent pins `.nagent.toml` like the project's other files, so in a trusted
  project the next start asks whether to trust it (gem-agent ADR-0074).

## Telemetry (gem-agent ADR-0035)

Audit events go to up to three destinations (design §6.1), each turned on
in its own table, all getting the same events:

| Table | Default | Destination |
|---|---|---|
| `[telemetry.local]` | on | `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`: one JSON line per event (`time`, `event`, `session_id`, `attributes`, `resource` — version, project, main's profile and kind) |
| `[telemetry.otlp]` | off | OpenTelemetry log records to your collector: `protocol` `grpc` or `http`, `endpoint`, `insecure`, `headers_file` |
| `[telemetry.cloud_logging]` | off | **Cloud Logging** via the same ADC Vertex uses — zero collector infrastructure, log name `nagent` in the Logs Explorer (needs `logging.googleapis.com` enabled and `roles/logging.logWriter`). `project` is required when it is enabled: without it the start stops and names the key. Where it writes is decided by the written `project` alone, and does not follow the model settings |

The local log's directory is 0700 and its files 0600. `max_file_bytes`
(16 MiB) caps a day's file, and `retain_days` (30) is how many days of files
the startup keeps; only files named like a day are removed.

The local log never waits: a line goes to one writer through a queue, and
a full queue, a full day's file or a failed write drops it and counts it.
`/usage` shows the count when there is one, and each session ends with a
`telemetry.dropped` event carrying the count for that session.

### Events

Every event also carries the service, session, project, host and main's profile
as resource attributes. An event of a delegated agent, such as the
file search, carries `agent` with its name. No event carries a runbook's body,
a task's text or a summary.

**The session and its model calls**

| Event | When | Attributes |
|---|---|---|
| `session.start` | A session started | `model` (main's), `sandbox`, `auto_approve`, `mcp_servers`, `mcp_preloaded_tools` (under `advertise = "on-request"`), and for each use `<use>.backend`, `<use>.backend_kind`, `<use>.model`, `<use>.thinking` |
| `session.end` | A session ended | — |
| `turn.end` | A turn ended | `rounds`, `duration_ms`, `outcome`, `started_by` (`operator`, or `notice` for a turn a notice started) |
| `model.usage` | A model call spent tokens | `purpose`, `backend`, `backend_kind`, the token counts (`prompt_tokens`, `output_tokens`, `thought_tokens`, `cached_tokens`, `cache_write_tokens`, `tool_prompt_tokens`, `total_tokens`), the times (`call_ms`, `attempt_ms`, `first_chunk_ms`, `since_prev_ms`), and on main's calls `prefix`, `history`, `history_cause` |
| `prompt.composition` | The system prompt or the tool declarations were built, before the next call of main | `causes`, `prefix`, `system_bytes`, `part_<name>_bytes` for each part, `decl_builtin`, `decl_builtin_bytes`, `decl_mcp`, `decl_mcp_bytes`; sizes only, never the text |
| `model.switch` | `/model` or a resume moved the conversation to another model settings file, or the move was declined | `cause` (`switch`, `resume`), `outcome` (`switched`, `declined`), `set`, `new_destinations` (a count), and each use as in `session.start`; never a project or an address (design §30.11) |
| `compaction` | The older part of the conversation was summarised | `messages_summarised`, `messages_kept` |
| `media.upload` | An attachment was uploaded to the bucket | `bytes`, `uri` |

**Tools, approvals and settings**

| Event | When | Attributes |
|---|---|---|
| `tool.call` | A tool was called | `tool`, `mutating`, `detail` and `purpose` (each cut at 300 characters), `duration_ms`, `outcome` (`ok`, `error`, `denied`, `skipped`, `interrupted`, `abandoned`), `via_mcp_call` (a call made through `mcp_call`), and for `shell_exec` `lane`: `read`, `write` or `operator`, prefixed `unverified:` or `unconfined:` when the sandbox did not back it |
| `tool.late_return` | A call nagent had stopped waiting for returned after all (gem-agent ADR-0065) | `tool`, `mutating`, `duration_ms`, `outcome`, `origin_session_id` |
| `approval.decision` | A call was approved or denied | `tool`, `decision` (`approved`, `denied`), `source` (what decided: `hook`, `ceiling`, `auto_rule`, `auto_model`, `gate`, or `operator` for lifting read-only), `must_prompt`, `reason`, `lane` |
| `mode.change` | A session setting changed while the session ran | `setting` (`auto_approve`, `read_only`, `read_only_auto`), `to`, `by` (`operator`, `auto`) |
| `integration.reload` | `/mcp reload` or `/skills reload` changed the tools that can be used (gem-agent ADR-0039) | `kind` (`mcp`, `skills`), `servers`, `tools` |

**Alarms, background jobs and notices**

| Event | When | Attributes |
|---|---|---|
| `background.alarm` | An alarm was set, went off or was cancelled (design §20.15) | `op` (`alarm_set`, `alarm_fired`, `alarm_cancelled`), `by`, `late_ms`, `origin_session_id`; never the memo |
| `background.job` | A background job started or ended | `op` (`job_started`, `job_ended`, `job_stopped`, `job_timed_out`, `job_failed`, `swept`), `by`, `lane`, `exit_status`, `duration_ms`, `origin_session_id`; never the command or its output |
| `notice.turn` | Notices started a turn, or were held at the limit | `outcome` (`started`, `held_at_bound`), `notices`, `chain` (turns started by notices since your last message) |

**The worker**

| Event | When | Attributes |
|---|---|---|
| `worker.state` | The worker's state changed | `from`, `to`, `reason`, `version` |
| `worker.day` | The worker ran on that day; written at its start and when the day changes | `date`, `max_file_bytes` |
| `trigger.fired` | A trigger started a runbook, or was due (design §10.10) | `kind`, `schedule`, `runbook`, `scheduled_at`, `fired_at`, `late_sec`, `outcome`; `cause` (`idle`, `ledger`) for a trigger by state; `source` (the caller's tag) and `calls` for a call from outside |
| `trigger.missed` | Scheduled times passed without a run (design §10.10) | `kind`, `schedule`, `count`, `from`, `to`, `reason` |
| `trigger.call` | A call from outside was judged (design §27.8, §29.12) | `call_id`, `runbook`, `source`, `outcome`, `reason`, and with inputs `inputs` (how many) and `input_bytes` (their size together); never their names or values |
| `discovery.result` | A discovery reported the tasks it found | `runbook`, `run_id`, and the counts `reported`, `accepted`, `duplicate`, `dropped`, `runbook_disabled` (sent to a disabled runbook) |
| `intake.evaluation` | An evaluator judged a discovered task | `id`, `runbook`, `evaluator`, `verdict`, `code`, `model_set`, `try` |
| `ledger.state` | An entry of the ledger changed state, by the worker or by you | `id`, `runbook`, `from`, `to`, `reason`, `attempts` |
| `runbook.change` | The runbook set changed (design §12.10) | `runbook`, `op`, `fingerprint`, `previous`, `loaded` (whether the worker loaded the new set) |
| `run.start` | A child started a runbook, or the evaluation of a discovered task (design §11.13) | `runbook`, `kind`, `run_id`, `entry_id`, `attempt`, `model_set`, `cleared_by` (what allowed it: `ledger`, `intake`, `confirmed`) |
| `run.end` | The run or the evaluation ended (design §11.13) | `runbook`, `kind`, `run_id`, `entry_id`, `attempt`, `outcome`, `reason`, `awake_sec` (seconds the Mac was awake), `missing_tools`, `tokens`, `denials` |
| `budget.usage` | What a child had spent when it ended | `run_id`, `kind`, `runbook`, `tokens`, `calls`, `unmetered` (calls that returned no usage), `web_search`, `day_total`, `daily_tokens`, `stopped` (the limit that stopped it) |
| `budget.exhausted` | A daily limit was reached, or its count could not be read | `budget` (`tokens`, `runs`, `intake`), `used`, `limit`, `unreadable` |
| `breaker.state` | A runbook's failures in a row changed, or the breaker tripped or was cleared | `runbook`, `count`, `limit`, `reason`, `tripped` |
| `notify.sent` | A notification was sent to one destination | `kind`, `channel` (`desktop`, `command`), `outcome` (`sent`, `failed`, `timeout`), `count`; never its text |

**The log and the import**

| Event | When | Attributes |
|---|---|---|
| `telemetry.dropped` | The session ended, with the local log on; written once, also when nothing was lost | `dropped` (how many events the local log lost in this session; 0 when none) |
| `import.done` | `nagent import` finished | `from`, and a count per kind of item |

**Metadata only.** Prompts, responses, file contents and thought summaries are
never written; the local transcript stays the full record. The exception to
keep in mind is `tool.call`: for a shell command its `detail` is the command
line, which is why the local files are owner-only.

### Destinations

- **Who can set them.** Only your global config can enable a destination or set
  an endpoint — a project's `.nagent.toml` structurally cannot.
- **Cloud Logging.** Entries carry the `global` monitored resource labelled with
  your `project_id`, declared rather than detected: creating the client contacts
  no network, so enabling it adds nothing to startup (gem-agent ADR-0068).
- **OTLP auth headers.** They come from `[telemetry.otlp].headers_file` — a
  mode-0600 JSON file (by convention `~/.config/nagent/auth.json`) of header
  name → value; a file survives launchd/cron/fresh shells where the environment
  variable does not. Unset falls back to the standard
  `OTEL_EXPORTER_OTLP_HEADERS`.
- **Failures.** Telemetry never blocks the session: export failures warn once on
  stderr, and the session goes on without further warnings; shutdown flushes
  with a 3s cap.

gem-agent's one-table `[telemetry]` (`enabled`, `backend`, `endpoint`,
`insecure`, `headers_file`) is refused at load with the tables to write.
`nagent import gem-agent` converts it:

- `backend = "gcp"` becomes `[telemetry.cloud_logging]`, with `[gcp]`'s
  `project` written as its `project`.
- The otlp backends become `[telemetry.otlp]` with their protocol.

## Content filters

Vertex applies content filters to both the request and the response.
When one fires, nagent says so explicitly — naming the reason the
API reported — rather than showing an empty answer, and **retries
once**.

It retries because the filter is not deterministic: what gets rated is
the text that attempt happened to generate, so the same request
usually goes through on the next try. Measured on ordinary security
material (an incident-response runbook in context): identical requests
were blocked on some attempts and passed on others, at every
`[backend.<name>].safety` setting.

If the retry is blocked too, the error says so; narrowing the request,
or `/clear` to drop large documents from the context, is what helps.

`[backend.<name>].safety` adjusts the four configurable harm categories —
useful for `SAFETY`-category blocks, but note that `PROHIBITED_CONTENT`
comes from a filter these settings do not cover:

| Value | Effect |
|---|---|
| `default` | the provider's own thresholds |
| `relaxed` | block only high-confidence hits |
| `off` | do not block on those categories |

Loosening it is a deliberate choice, so the default is left alone.

## Endpoints

`global` is the default; set `location = "us"` or `"eu"` when data residency
requires it. Which endpoints work depends on the model family:

- **Gemini 3**: as of 2026-09, served from the global endpoint and the `us` /
  `eu` multi-regions (per the Vertex model page; `global` and `us` verified
  live with gemini-3.8-flash and gemini-3.7-flash). Single regions such as
  `us-central1` return 404 (verified).
- **Gemini 2.5**: works from single regions such as `us-central1`; set
  `location` accordingly if you use one.

Transient Vertex failures (429/5xx) retry with exponential backoff.

## OpenAI-compatible profiles

A `kind = "openai"` profile reaches any server that speaks the
OpenAI-compatible chat/completions API: LM Studio, mlx-serve, Ollama
or another on this machine, or a hosted endpoint such as Amazon Bedrock
(manual 15.17). It connects over the standard library's HTTP client (no SDK;
lagent's client, design §3.3).

`provider` decides only where the context window is asked:

| Server | Where it is asked |
|---|---|
| LM Studio | `/api/v0/models/<id>` |
| mlx-serve | `/v1/models` |
| Ollama | `/api/show` |
| a plain `openai` server | nowhere; `[model.main].context_window` is required |

A 429, a 5xx, a dropped connection or a cut-off stream retries with the same
backoff as Vertex, but only while nothing has arrived.

On this kind a session differs from Vertex in these places, each said
where it happens:

| What | On kind=openai |
|---|---|
| `web_search` / `web_fetch` | Registered only when main's (`web_search`) or summary's (`web_fetch`) profile is kind=vertex. A startup note names each one left out and the MCP server that can stand in (brave-search, web-fetch) |
| PDF, audio, video | Not sent: an `@` reference to one and `read_document` on a PDF are refused with the reason. Images and the extracted text of Office files work as on Vertex |
| `thinking` | Sent as `reasoning_effort`, verbatim; `none` and `max` are accepted here only (design §2.3, §21.3) |
| Tokens written to the prompt cache | Read from the usage object's `prompt_tokens_details.cache_write_tokens` into the usage record's `cache_write`, as they come; 0 when the server does not return the count (design §21.4) |
| The context window | Asked of the server. Unanswered, nothing is assumed (Vertex assumes 1M): the window is unknown, the gauge and automatic compaction are off, and a notice names `[model.main].context_window` |
| Unparsed tool arguments | A call whose arguments are not a JSON object is answered with the reason and not run — no hook, approval or tool sees it. A call the output limit cut is told how to split the work without dropping content |
| `[model.risk]` on mlx-serve | A model name the server does not list stops the start: mlx-serve answers any name with the model it has loaded |
| The status line | Warns after 90 seconds with no data that the stream may have stalled (the Vertex transport names a dead connection itself) |
| The identity line of the system prompt | Says the model runs on an OpenAI-compatible server, not that it is Gemini |

**The API key.** For a key that must stay secret, name a key file with
`api_key_file` (design §10.6). An `api_key` written in a model settings file
can be read by a read-lane shell command such as `cat` — and by the model that
asked for it — because the configuration home stays readable to the read lane
(gem-agent ADR-0076).

The key file must meet both of these conditions, so that the read lane cannot
reach it:

- It is yours, mode 0600 or stricter.
- It sits where the sandbox already denies reads: `~/.config/nagent/keys/`, a
  credential directory.

nagent checks the key file as follows:

- **Links and `..`**: every one in the path is resolved first, and the real
  file must lie in a credential directory under the real home. A link that
  leads anywhere the read lane can read is refused.
- **Hard links**: a file with more than one name is refused.
- **How it is opened**: without following a link and without blocking (a FIFO
  is refused, not waited on).

Writing both `api_key` and `api_key_file` is an error. The `NAGENT_API_KEY`
variable is not read, and nagent does not start while it is set (design
§23.5).

**The trace.** With `trace` set, every attempt
writes `<time>-<n>-request.json` and `<time>-<n>-response.sse` into that
directory: the request body and the reply exactly as the server sent
it. They hold the whole conversation, reasoning included, so the
directory is created 0700 and the files 0600.
