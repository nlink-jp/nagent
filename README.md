# nagent

An agent runtime for macOS that works with Vertex AI Gemini and with local LLMs served over an OpenAI-compatible API, from one command. It brings together what gem-agent and lagent do: an auditable agent loop (read, edit, shell, MCP, approval) behind a kernel-enforced sandbox, with an approval ladder whose model tier evaluates risk.

The design is in [docs/en/INDEX.md](docs/en/INDEX.md).

## Backends

The configuration is two files. `~/.config/nagent/config.toml` holds the system settings and names a model settings file with `set` in its `[model]` table; that file, `~/.config/nagent/models/<name>.toml`, holds the models. Its name takes lowercase letters, digits and `-` only (`1.5` is written `1-5`). You can keep several of each: start nagent on another `config.toml` with `--config`, and point a `config.toml` at another model settings file by changing `set` ([`config.example.toml`](config.example.toml) and [`examples/models/`](examples/models) are the templates). In a model settings file, a `[backend.<name>]` profile names a server: `kind = "vertex"` for Vertex AI Gemini, `kind = "openai"` for an OpenAI-compatible server (LM Studio, mlx-serve, Ollama). The same kind points at a hosted endpoint that answers that API, such as Amazon Bedrock ([the manual, 15.17](docs/en/manual.md#1517-an-openai-compatible-destination-that-is-not-on-your-mac)). Each use — `[model.main]`, `[model.risk]`, `[model.summary]`, `[model.librarian]` — runs on one; see [the manual, 15.2–15.3](docs/en/manual.md#152-backendname--where-to-connect) and the [configuration reference](docs/en/reference/configuration.md#openai-compatible-profiles).

On a kind=openai profile, `web_search` and `web_fetch` are not registered (MCP servers can stand in), a PDF, audio or video cannot be given to the model, and a context window the server does not report is left unknown.

**Audio and video through a GCS bucket.** With `bucket` set in a vertex profile, the identity nagent runs as needs, on the bucket, `roles/storage.objectCreator` and `roles/storage.objectViewer` (it creates an object and checks whether one exists; it never deletes or overwrites), and on the project `roles/serviceusage.serviceUsageConsumer` beside `roles/aiplatform.user`, because the storage calls name the configured project for quota. Vertex reads the object with its own service agent, which needs nothing more when the bucket is in the same project. Measured with a service account holding only these roles; a bucket in another project was not measured.

**An API key in a model settings file is readable from the read lane.** The configuration directory stays readable to sandboxed read-lane commands, so a `[backend.<name>].api_key` written there can be read with `cat`. Keep a secret key in a 0600 file under `~/.config/nagent/keys/` instead and name it with `api_key_file`: sandboxed commands cannot read that directory, and nagent never hands the key to a child process.

## Many MCP servers

With many MCP servers, `[mcp].advertise = "on-request"` keeps their tools out of what is declared to the model: the system prompt lists the servers and shows the forms of the tools you preload, the model loads the others when a task needs them (`find_tools` asks a librarian model, `mcp_load` names a server) and calls every MCP tool through `mcp_call`. The declarations never change during a session, so a load does not throw away the prompt cache; approval, risk evaluation, hooks and records still see the real server and tool. With a local model as main, keep the default `"all"`. See [the manual, 12.5](docs/en/manual.md#125-when-there-are-many-tools).

## Audit log

nagent writes an audit log on this machine by default: one JSON line per event — sessions, tool calls and their outcomes, approval decisions, token usage — in `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`. Prompts, answers, file contents and thinking are not written, but **a tool call's detail and declared purpose are, cut at 300 characters: for a shell command, its command line**. The directory is owner-only (0700, files 0600), and files older than 30 days are removed at startup. For developing nagent it also records, as sizes, fixed words and times only, what each part of the system prompt weighs, whether the prompt changed and the earlier conversation was sent unchanged since the previous main call, and how long each model call took. `[telemetry.local] enabled = false` turns it off; `[telemetry.otlp]` and `[telemetry.cloud_logging]` also send the same events out. See [the manual, chapter 16](docs/en/manual.md#16-audit-logs).

## Alarms and background jobs

Work that finishes after the turn — an MCP server's asynchronous job, a build, a test suite — no longer needs the model to wait by polling. In the TUI the model sets an alarm with the `alarm` tool, with a memo saying what to do, and ends its turn; or it runs a command with `shell_exec` and `background: true`, which returns at once while the command runs on in its lane and sandbox, its output going to a file in the session's work directory. When the alarm fires or the job ends, a notice reaches the model, with the end of a job's output: it starts a turn by itself once you have left the input box alone for a few seconds, or goes with your next message if you are busy or stopped the last turn. `[background].notice_turns` (default 200) bounds the turns notices may start between two of your messages; `max_alarms` (default 32) bounds the alarms set at once; `max_jobs` (default 4) and `job_timeout_sec` (default an hour awake) bound the jobs. `/jobs` lists them, `/jobs output <id>` shows a job's output and `/jobs stop <id>` stops one, even mid-turn; `/clear` asks what happens to them. Jobs and alarms end with the session, and a session started after a nagent was killed stops the jobs it left running. See [the manual, chapter 19](docs/en/manual.md#19-alarms-background-jobs-and-notices).

## Moving a conversation to another model

A session can go on with another model settings file. `/model` shows the file in use and the files there are, and `/model <name>` moves the conversation to `models/<name>.toml` — all four uses together, with that file's thinking levels and the tools its profiles offer (`/model default` goes back to the one `config.toml` names, which is not changed). Resuming with `-c` or `--resume` under a configuration whose model settings file is another one resumes on it. Before the conversation goes to a Vertex AI project, an attachment bucket or an OpenAI-compatible server it has not been sent to, nagent asks, with "do not switch" as the answer to Enter; a resume in `-p` or with stdin not a terminal is refused instead. The conversation must fit the new model's context length: automatic compaction shortens it before the next round, and a switch it cannot be made to fit is refused. Documents read on Vertex are replaced by a note when the conversation moves to an OpenAI-compatible server, which takes text and images only. `nagent sessions` shows the latest model, marked `*` after a switch. See [the manual, 8.10](docs/en/manual.md#810-moving-the-conversation-to-another-model).

## Session titles

An interactive session can carry a title. `/title <text>` sets it, `/title` shows it, and `--title <text>` sets it at the start (with `--resume` or `--continue`, on the resumed session; not with `-p`). `nagent sessions` shows a session's title where it would show the beginning of its first message. A title is at most 80 characters; the characters that drive a terminal are removed. `/clear` starts a new session without one.

In the TUI the title shows in the footer, after the marks and ahead of the model name. With `[tui] window_title = true` it goes to the terminal window's title as well, and the window gets its title back when the session ends: iTerm2 and tmux return to the title they had, Terminal.app to its default. Inside tmux it becomes the pane's title, which reaches the outer window only with tmux's `set-titles on`.

A session with no title is titled automatically: after the first turn that ends without an error, your first message and the beginning of the first answer (1,000 characters of each) go once to the summary model, and the short title it returns is set. It never replaces a title you set, and a failure only means no title (`/title` says why). This is one more call on the summary model per session — and once for an untitled session from an earlier version when it is resumed. `[session] auto_title = false` turns it off.

## The resident worker

```bash
nagent worker install
```

registers nagent with launchd, which keeps it running in the background while you are logged in; `nagent worker status`, `pause`, `resume` and `stop` control it from any state, and `uninstall` removes it. `status`, `ledger` and `events` (what it did, day by day) answer in [a versioned JSON form](docs/en/reference/worker-json.md) with `--json`, for a screen or a tool of your own. The worker keeps its own schedule and records what it missed while asleep or stopped. It runs the runbooks of its set — `~/.config/nagent/runbooks`, or the one `[worker].runbooks` names — discovery runbooks on the clock, idle runbooks when there is nothing else to do, and task runbooks for the tasks in its ledger — one child at a time, each task in a new process. A runbook that declares `[trigger].external = true` can also be started from outside — a cron line, a launchd job watching a folder, a script of yours — with `nagent worker fire <name>`, which exits with a fixed code a script can test; the call carries only the runbook's name, a tag and the inputs the runbook declares (`[[trigger.input]]`: an issue's number, an alert's text), which the child gets as data and never as instructions, and the worker still judges it against its state, the day's budget and the runbook's `min_interval`, holding it while the Mac has just woken or the previous run still goes. A runbook declares what it may do — in fixed words such as `read_project` and `run_read_commands`, or tool by tool — and a child has no other tools; every write and every MCP call still goes through the approval ladder, and with nobody there what would ask is refused. What a discovery finds is evaluated before it runs by five evaluators, each judging one perspective — injection, scope, exfiltration, irreversible effects and provenance — on the taking runbook's risk model; one rejection rejects, and you can keep your own review after them (`[intake] operator_review`) or overturn a rejection (`nagent worker ledger approve --overrule`, or `/ledger` in a session). Every model call a child makes is counted: a run stops at its `tokens_per_run`, nothing starts past the day's `daily_tokens`, and a task starts only while its whole run is left of the day — a task runbook whose run is larger than the whole day is warned of, since its tasks would never start. When one runbook fails three times in a row the worker holds until `nagent worker resume`, and it tells you what it stopped and what you may overturn in Notification Center and, if you name one, through a command of yours. Type `/runbook new` and the job in your own words in the TUI and the model drafts a runbook, guided by nagent's own notes on writing one — kinds, triggers, limits, completion criteria — and refused a tool its models cannot offer; a discovery and the task it feeds can be drafted together. nagent prints it plainly and saves it only when you answer "Save", keeping earlier versions. A runbook can run on other models than your sessions — a local server, say — by naming another model settings file (`model_set`, the name of a file in `models/`); where its data goes is part of what you approve, and a run whose file has moved elsewhere since — or can no longer be read — does not start the work. A runbook runs on the clock only as you last confirmed it — by saving it, or with `/runbook confirm` after editing it by hand or after its power or destinations changed. `/runbook`, `/ledger` and the TUI's `/worker` screen manage the set, the ledger and the worker. `install` asks macOS for access to the worker's directories while you are there, because an access dialog nobody answers stops it. A key for an OpenAI-compatible server goes in a 0600 file under `~/.config/nagent/keys/`, named with `api_key_file`. See [the manual, chapter 18](docs/en/manual.md#18-running-autonomously) for the steps, [15.13](docs/en/manual.md#1513-worker--the-resident-worker) for the `[worker]` table, and [the reference for autonomous runs](docs/en/reference/worker.md) for every key, state and limit.

### The permissions each runbook needs

What a worker's child can do through MCP is what the credentials of its MCP servers allow: nagent cannot narrow it further. Give each runbook only what its work needs.

- **One token per kind of work.** A runbook that labels issues needs a token that reads and writes that repository's issues, and nothing else.
- **Separate servers for reading and writing.** Register the same MCP server twice with different credentials — say `github-read` with a read-only token and `github-write` with the labelling token — and name only `mcp__github-read__…` functions in a discovery runbook and `mcp__github-write__…` functions in the task runbook. A discovery runbook runs read-only, but an MCP call is outside the sandbox, so the token is what keeps it from writing.
- **Name functions, not whole servers,** where you can: `mcp__<server>__*` gives a runbook everything the server offers (a discovery runbook may not use it).
- **Never** give an MCP server credentials that can write the runbook set's directory or nagent's configuration: the runbooks are the worker's only instructions.

The model cannot write the runbook set, nagent's configuration or its state on its own from any session, even one started in a directory that contains them and under auto-approval: the sandbox refuses the `read` and `write` lanes there, and a tool that writes files asks you every time, as it does for `AGENTS.md`. The exceptions are the session's own work directory, which lies in the state directory and stays writable, and a link more than one level inside one of those places (more than two levels for the configuration directory's `skills`), which is not protected: what it leads to can be written ([manual 6.4](docs/en/manual.md#64-the-three-lanes-of-a-shell-command)). MCP servers run outside the sandbox, which is why their credentials matter. gem-agent and lagent protect `~/.config/nagent` and nagent's state from their own models, but not a runbook set kept elsewhere; nagent does not protect their places from its model ([design §12.7](docs/en/design.md)). Keep the runbook set in its default place.

## Updating from v0.11 or earlier

The model settings moved out of `config.toml` into a file of their own, `models/<name>.toml` beside it, which `config.toml` names with `set` in its `[model]` table. A `config.toml` that still holds the `[backend.*]` and `[model.*]` tables stops at the start. Move them with:

```bash
nagent migrate --dry-run
```

It shows the files it would write and writes nothing; without `--dry-run` it asks, then writes. Your tables are moved as you wrote them, comments included; the old file is kept as `config.toml.before-migrate`; and before anything is written the new files are checked to give every use the same profile, model, thinking level and context window as before. With a worker installed, follow it with `nagent worker reload`. No model setting is read from the environment any more: with `NAGENT_MODEL`, `NAGENT_PROJECT` or one of their six companions set, every command stops and names the key to write instead. See [the configuration reference](docs/en/reference/configuration.md#moving-a-configtoml-from-v011-or-earlier). The steps for moving from v0.11 are set out, to be followed from the top, in [Moving from v0.11 to v0.12](docs/en/migrating-to-v0.12.md).

## Coming from gem-agent or lagent

```bash
nagent import gem-agent --dry-run
```

lists what would be copied into nagent's places — the configuration (converted to profiles and uses), the MCP servers, instruction files, skills, risk rules, approval policy, memories and persistent-file snapshots — and writes nothing; without `--dry-run` it copies. The older runtime's directories are only read, and a file nagent already has is never replaced. `nagent import lagent` after it adds lagent's server as a second profile. In a project, `nagent import --project` copies `.gem-agent.toml` or `.lagent.toml` to `.nagent.toml`. See [the configuration reference](docs/en/reference/configuration.md#importing-from-gem-agent-or-lagent).

## Build

```bash
make build
```

The binary is written to `dist/nagent`. `make check` runs vet, lint, the tests, the documentation checks and the release-gate self-test.

## Supported platform

macOS on Apple silicon (arm64) only. The sandbox is built on `sandbox-exec` (Seatbelt).

## License

MIT — see [LICENSE](LICENSE).
