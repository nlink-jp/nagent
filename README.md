# nagent

An agent runtime for macOS that works with Vertex AI Gemini and with local LLMs served over an OpenAI-compatible API, from one command. It brings together what gem-agent and lagent do: an auditable agent loop (read, edit, shell, MCP, approval) behind a kernel-enforced sandbox, with an approval ladder whose model tier evaluates risk.

The design is in [docs/en/INDEX.md](docs/en/INDEX.md).

## Backends

The configuration is two files.

| File | What it holds |
|---|---|
| `~/.config/nagent/config.toml` | The system settings. `set` in its `[model]` table names the model settings file to use |
| `~/.config/nagent/models/<name>.toml` | A model settings file: the servers and the models. Its name takes lowercase letters, digits and `-` only (`1.5` is written `1-5`) |

You can keep several of each. Start nagent on another `config.toml` with `--config`, and change the models by changing `set`. The templates are [`config.example.toml`](config.example.toml) and [`examples/models/`](examples/models).

A model settings file has two kinds of table:

- **`[backend.<name>]`** — a profile: one server to connect to. `kind` says which sort:
  - `kind = "vertex"`: Vertex AI Gemini.
  - `kind = "openai"`: an OpenAI-compatible server (LM Studio, mlx-serve, Ollama). It also reaches a hosted service that answers the same API, such as Amazon Bedrock ([the manual, 15.17](docs/en/manual.md#1517-an-openai-compatible-destination-that-is-not-on-your-mac)).
- **`[model.main]`, `[model.risk]`, `[model.summary]`, `[model.librarian]`** — the four uses. Each names the profile and the model it runs on.

See [the manual, 15.2–15.3](docs/en/manual.md#152-backendname--where-to-connect) and the [configuration reference](docs/en/reference/configuration.md#openai-compatible-profiles).

### Limits on an OpenAI-compatible server

- `web_search` and `web_fetch` are not available (MCP servers can stand in).
- PDF, audio and video cannot be given to the model.
- A context window the server does not report is left unknown.

### Where to keep an API key

An `api_key` written in a model settings file can be read by the model: the configuration directory stays readable to sandboxed `read`-lane commands such as `cat`.

Keep a secret key in a 0600 file under `~/.config/nagent/keys/` instead, and name it with `api_key_file`. Sandboxed commands cannot read that directory, and nagent never hands the key to a child process.

### Permissions for audio and video through a GCS bucket

With `bucket` set in a vertex profile, audio and video go through that bucket. The identity nagent runs as needs these roles:

| On | Roles | For |
|---|---|---|
| The bucket | `roles/storage.objectCreator`, `roles/storage.objectViewer` | Creating an object and checking whether one exists (it never deletes or overwrites) |
| The project | `roles/aiplatform.user`, `roles/serviceusage.serviceUsageConsumer` | Calling the models, and the quota of the storage calls, which name the configured project |

Vertex reads the object with its own service agent, which needs nothing more when the bucket is in the same project. This was measured with a service account holding only these roles; a bucket in another project was not measured.

## Many MCP servers

With many MCP servers, their tool declarations alone make the prompt large. `[mcp].advertise = "on-request"` leaves the MCP tools undeclared and loads them when they are needed.

- The system prompt lists the servers, and shows the forms of only the tools you preload.
- The model loads the other tools when a task needs them: `find_tools` asks a librarian model, `mcp_load` names a server.
- Every MCP tool is called through `mcp_call`. Approval, risk evaluation, hooks and records still see the real server and tool.
- The declarations never change during a session, so a load does not throw away the prompt cache.

With a local model as main, keep the default `"all"`. See [the manual, 12.5](docs/en/manual.md#125-when-there-are-many-tools).

## Audit log

nagent writes an audit log on this machine by default, in `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`: one JSON line per event.

- **Written**: sessions, tool calls and their outcomes, approval decisions, token usage.
- **Not written**: prompts, answers, file contents, thinking.
- **Take note**: **a tool call's detail and the purpose the model declared are written, cut at 300 characters. For a shell command, that is its command line.**
- **Permissions and retention**: readable by you only (the directory 0700, files 0600). Files older than 30 days are removed at startup.
- **Kept for developing nagent**: what each part of the system prompt weighs, whether the prompt changed and the earlier conversation was sent unchanged since the previous main call, and how long each model call took — as sizes, fixed words and times only.

`[telemetry.local] enabled = false` turns it off. `[telemetry.otlp]` and `[telemetry.cloud_logging]` also send the same events out. See [the manual, chapter 16](docs/en/manual.md#16-audit-logs).

## Alarms and background jobs

Work that goes on after the turn — an MCP server's asynchronous job, a build, a test suite — does not need the model to wait by polling. In the TUI the model uses one of these and ends its turn:

- **An alarm** — set with the `alarm` tool, with a memo saying what to do.
- **A background job** — `shell_exec` with `background: true`. The call returns at once and the command runs on in its lane and sandbox. Its output goes to a file in the session's work directory.

When the alarm fires or the job ends, a notice reaches the model, with the end of a job's output. Once you have left the input box alone for a few seconds, the notice starts a turn by itself. If you are busy, or you stopped the last turn, it goes with your next message.

| Command (works mid-turn too) | What it does |
|---|---|
| `/jobs` | Lists the alarms and the jobs |
| `/jobs output <id>` | Shows a job's output |
| `/jobs stop <id>` | Cancels an alarm or stops a job |

| Limit (`[background]`) | Default | What it bounds |
|---|---|---|
| `notice_turns` | 200 | Turns that notices may start between two of your messages |
| `max_alarms` | 32 | Alarms set at once |
| `max_jobs` | 4 | Jobs running at once |
| `job_timeout_sec` | 3600 (1 hour) | How long one job may run, counted while the Mac is awake |

Alarms and jobs end with the session, and `/clear` asks what happens to them. If nagent was killed and left jobs running, the next session started stops them. See [the manual, chapter 19](docs/en/manual.md#19-alarms-background-jobs-and-notices).

## Moving a conversation to another model

A session can go on with another model settings file.

| Operation | What it does |
|---|---|
| `/model` | Shows the file in use and the files there are |
| `/model <name>` | Moves the conversation to `models/<name>.toml` |
| `/model default` | Goes back to the file `config.toml` names (`config.toml` is not changed) |
| `-c`, `--resume` | Resumes on the model settings file the current `config.toml` names, if it is another one |

All four uses move together, with that file's thinking levels and the tools its profiles offer. What happens at the move:

- **Where it goes**: if the move would send the conversation to a Vertex AI project, an attachment bucket or an OpenAI-compatible server it has not been sent to, nagent asks first. Enter alone means "do not switch". A resume where nobody can be asked (in `-p`, or with stdin not a terminal) is refused.
- **Its length**: a conversation that does not fit the new model's context length is compacted before the next round. A switch with `/model` that it cannot be made to fit is refused.
- **Documents**: an OpenAI-compatible server takes text and images only, so documents read on Vertex are replaced by a note.

`nagent sessions` shows the latest model, marked `*` after a switch. See [the manual, 8.10](docs/en/manual.md#810-moving-the-conversation-to-another-model).

## Session titles

An interactive session can carry a title. `nagent sessions` shows it where it would show the beginning of the first message.

| Operation | What it does |
|---|---|
| `/title <text>` | Sets the title |
| `/title` | Shows the title |
| `--title <text>` | Sets it at the start; with `--resume` or `--continue`, on the resumed session. Not with `-p` |

A title is at most 80 characters, and the characters that drive a terminal are removed. The new session `/clear` starts has none.

**Automatic titles**: in a session with no title, after the first turn that ends without an error, your first message and the beginning of the first answer (1,000 characters of each) go once to the summary model, and the short title it returns is set.

- It never replaces a title you set. A failure only means no title, and `/title` says why.
- It is one more call on the summary model per session, and once for an untitled session from an earlier version when it is resumed.
- `[session] auto_title = false` turns it off.

**Where it shows**: in the TUI's footer, after the marks and ahead of the model name. With `[tui] window_title = true` it goes to the terminal window's title as well.

- When the session ends, iTerm2 and tmux return to the title they had, Terminal.app to its default.
- Inside tmux it becomes the pane's title. It reaches the outer window only with tmux's `set-titles on`.

## The resident worker

The worker is a resident process that does the jobs you set by itself, even while you are away. What to do is written in "runbooks". The steps for running it are in [the manual, chapter 18](docs/en/manual.md#18-running-autonomously).

### Registering and controlling it

```bash
nagent worker install
```

This registers nagent with launchd, which keeps it running in the background while you are logged in. `install` asks macOS for access to the worker's directories then and there: an access dialog that comes up while you are away is answered by nobody, and stops the worker.

| Command | What it does |
|---|---|
| `nagent worker status` | Shows its state |
| `nagent worker pause`, `resume`, `stop` | Pause, resume and stop it, from any state |
| `nagent worker ledger` | Shows the ledger, the list of tasks |
| `nagent worker events` | Shows what it did, day by day |
| `nagent worker uninstall` | Removes the registration |

With `--json`, `status`, `ledger` and `events` answer in [a versioned JSON form](docs/en/reference/worker-json.md), for a screen or a tool of your own. In the TUI, `/worker`, `/ledger` and `/runbook` manage the worker, the ledger and the runbook set.

### Kinds of runbook and what starts them

Runbooks are kept in `~/.config/nagent/runbooks`, or in the place `[worker].runbooks` names.

| Kind | When it starts |
|---|---|
| Discovery | At set times. It finds tasks and puts them in the ledger |
| Task | When the ledger has a task for it |
| Idle | When there is nothing else to do |

The worker keeps its own schedule and records what it missed while asleep or stopped. It runs runbooks in a child process, one at a time, and each task in a new process.

**Starting one from outside**: a runbook that declares `[trigger].external = true` can also be started by a cron line, a launchd job watching a folder, or a script of yours.

- Run `nagent worker fire <name>`. It exits with a fixed code a script can test.
- The call carries only the runbook's name, a tag and the inputs the runbook declares (`[[trigger.input]]`: an issue's number, an alert's text). The child gets the inputs as data, never as instructions.
- The worker judges the call against its own state, the day's budget and the runbook's `min_interval`. It holds the call while the Mac has just woken or the previous run still goes.

### Writing and confirming a runbook

Type `/runbook new` and the job in your own words in the TUI, and the model drafts a runbook.

- The model is guided by nagent's own notes on writing one (kinds, triggers, limits, completion criteria). A draft naming a tool its models cannot offer is refused.
- A discovery and the task it feeds can be drafted together.
- nagent prints the draft plainly and saves it only when you answer "Save". Earlier versions are kept.

A runbook runs **only as you last confirmed it**. Saving it confirms it. After editing it by hand, or after its power or destinations changed, confirm it again with `/runbook confirm`.

A runbook can run on other models than your sessions, such as a local server: name a file in `models/` with `model_set`. Where its data goes is part of what you approve. If that file's destinations have changed since, or it can no longer be read, the run does not start the work.

### What keeps a run safe

- **Only the tools it declares**: a runbook declares what it may do, in fixed words such as `read_project` and `run_read_commands`, or tool by tool. The child has no other tools.
- **What would need your approval is refused**: even with a declared tool, every write and every MCP call goes through the approval ladder. What would end in asking you is refused, as nobody is there to answer.
- **A discovered task is evaluated before it runs**: five evaluators each judge one perspective — injection, scope, exfiltration, irreversible effects and provenance — on the risk model of the runbook that takes the task. One rejection rejects.
  - To keep your own review after them, use `[intake] operator_review`.
  - To overturn a rejection, use `nagent worker ledger approve --overrule`, or `/ledger` in a session.
- **Tokens are bounded**: every model call a child makes is counted. A run stops at its `tokens_per_run`, and nothing starts past the day's `daily_tokens`. A task starts only while its whole run is left of the day. A task runbook whose run is larger than the whole day is warned of, since its tasks would never start.
- **Repeated failures stop it**: when one runbook fails three times in a row, the worker starts nothing until `nagent worker resume`.
- **It tells you**: what it stopped and the rejections you may overturn go to Notification Center and, if you name one, through a command of yours.

See [the manual, 15.13](docs/en/manual.md#1513-worker--the-resident-worker) for the `[worker]` table, and [the reference for autonomous runs](docs/en/reference/worker.md) for every key, state and limit.

### The permissions each runbook needs

What a worker's child can do through MCP is what the credentials of its MCP servers allow: nagent cannot narrow it further. Give each runbook only what its work needs.

- **One token per kind of work.** A runbook that labels issues needs a token that reads and writes that repository's issues, and nothing else.
- **Separate servers for reading and writing.** Register the same MCP server twice with different credentials: say `github-read` with a read-only token and `github-write` with the labelling token.
  - Name only `mcp__github-read__…` functions in a discovery runbook, and `mcp__github-write__…` functions in the task runbook.
  - A discovery runbook runs read-only, but an MCP call is outside the sandbox, so the token is what keeps it from writing.
- **Name functions, not whole servers,** where you can: `mcp__<server>__*` gives a runbook everything the server offers (a discovery runbook may not use it).
- **Never** give an MCP server credentials that can write the runbook set's directory or nagent's configuration: the runbooks are the worker's only instructions.

### How the runbooks and the configuration are protected

The model cannot write the runbook set, nagent's configuration or its state on its own, even in a session started in a directory that contains them and under auto-approval. The sandbox refuses the `read` and `write` lanes there, and a tool that writes files asks you every time, as it does for `AGENTS.md`.

These are not protected:

- **The session's own work directory**: it lies in the state directory and stays writable.
- **What a link deep inside leads to**: when a link lies more than one level inside one of those places (more than two levels for the configuration directory's `skills`), the file or directory it leads to can be written ([manual 6.4](docs/en/manual.md#64-the-three-lanes-of-a-shell-command)).
- **Writes by an MCP server**: MCP servers run outside the sandbox, so their credentials decide what they can do.

Keep the runbook set in its default place. gem-agent and lagent protect `~/.config/nagent` and nagent's state from their own models, but not a runbook set kept elsewhere. The other way round, nagent does not protect gem-agent's and lagent's places from its model ([design §12.7](docs/en/design.md)).

## Updating from v0.11 or earlier

The model settings moved out of `config.toml` into a file of their own, `models/<name>.toml` beside it, which `config.toml` names with `set` in its `[model]` table. A `config.toml` that still holds the `[backend.*]` and `[model.*]` tables stops at the start.

1. See what would be written. This command writes nothing.

   ```bash
   nagent migrate --dry-run
   ```

2. Run it without `--dry-run`. It asks, then writes.
3. With a worker installed, run `nagent worker reload`.

Your tables are moved as you wrote them, comments included, and the old file is kept as `config.toml.before-migrate`. Before anything is written, the new files are checked to give every use the same profile, model, thinking level and context window as before.

**Model settings are no longer read from the environment.** With `NAGENT_MODEL`, `NAGENT_PROJECT` or one of their six companions set, every command stops and names the key to write instead.

The steps to follow from the top are in [Moving from v0.11 to v0.12](docs/en/migrating-to-v0.12.md); the details are in [the configuration reference](docs/en/reference/configuration.md#moving-a-configtoml-from-v011-or-earlier).

## Coming from gem-agent or lagent

```bash
nagent import gem-agent --dry-run
```

This lists what would be copied and writes nothing. Without `--dry-run` it copies.

- **Copied**: the configuration (converted to profiles and uses), the MCP servers, instruction files, skills, risk rules, approval policy, memories and persistent-file snapshots.
- **Left alone**: the older runtime's directories are only read, and a file nagent already has is never replaced.
- **Coming from both**: `nagent import lagent` after it adds lagent's server as a second profile.
- **A project's settings**: in a project, `nagent import --project` copies `.gem-agent.toml` or `.lagent.toml` to `.nagent.toml`.

See [the configuration reference](docs/en/reference/configuration.md#importing-from-gem-agent-or-lagent).

## Build

```bash
make build
```

The binary is written to `dist/nagent`. `make check` runs vet, lint, the tests, the documentation checks and the release-gate self-test.

## Supported platform

macOS on Apple silicon (arm64) only. The sandbox is built on `sandbox-exec` (Seatbelt).

## License

MIT — see [LICENSE](LICENSE).
