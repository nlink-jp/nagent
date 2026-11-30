# nagent

An agent runtime for macOS that works with Vertex AI Gemini and with local LLMs served over an OpenAI-compatible API, from one command. It brings together what gem-agent and lagent do: an auditable agent loop (read, edit, shell, MCP, approval) behind a kernel-enforced sandbox, with an approval ladder whose model tier evaluates risk.

The design is in [docs/en/INDEX.md](docs/en/INDEX.md).

## Backends

A `[backend.<name>]` profile in `~/.config/nagent/config.toml` names a server: `kind = "vertex"` for Vertex AI Gemini, `kind = "openai"` for an OpenAI-compatible server (LM Studio, mlx-serve, Ollama). Each use — `[model.main]`, `[model.risk]`, `[model.summary]`, `[model.librarian]` — runs on one; see [the manual, 15.2–15.3](docs/en/manual.md#152-backendname--where-to-connect) and the [configuration reference](docs/en/reference/configuration.md#openai-compatible-profiles).

On a kind=openai profile, `web_search` and `web_fetch` are not registered (MCP servers can stand in), a PDF, audio or video cannot be given to the model, and a context window the server does not report is left unknown.

**Audio and video through a GCS bucket.** With `bucket` set in a vertex profile, the identity nagent runs as needs, on the bucket, `roles/storage.objectCreator` and `roles/storage.objectViewer` (it creates an object and checks whether one exists; it never deletes or overwrites), and on the project `roles/serviceusage.serviceUsageConsumer` beside `roles/aiplatform.user`, because the storage calls name the configured project for quota. Vertex reads the object with its own service agent, which needs nothing more when the bucket is in the same project. Measured with a service account holding only these roles; a bucket in another project was not measured.

**An API key in the config file is readable from the read lane.** The configuration directory stays readable to sandboxed read-lane commands, so a `[backend.<name>].api_key` written there can be read with `cat`. Pass a secret key with `NAGENT_API_KEY` instead: nagent reads it and never hands it to a child process.

## Audit log

nagent writes an audit log on this machine by default: one JSON line per event — sessions, tool calls and their outcomes, approval decisions, token usage — in `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`. Prompts, answers, file contents and thinking are not written, but **a tool call's detail and declared purpose are, cut at 300 characters: for a shell command, its command line**. The directory is owner-only (0700, files 0600), and files older than 30 days are removed at startup. `[telemetry.local] enabled = false` turns it off; `[telemetry.otlp]` and `[telemetry.cloud_logging]` also send the same events out. See [the manual, chapter 16](docs/en/manual.md#16-audit-logs).

## The resident worker

```bash
nagent worker install
```

registers nagent with launchd, which keeps it running in the background while you are logged in; `nagent worker status`, `pause`, `resume` and `stop` control it from any state, and `uninstall` removes it. The worker keeps its own schedule and records what it missed while asleep or stopped. **This release has no runbooks yet, so the worker starts nothing**; they arrive in a later release. `install` asks macOS for access to the worker's directories while you are there, because an access dialog nobody answers stops it. Under launchd there is no `NAGENT_API_KEY`: a key for an OpenAI-compatible server goes in a 0600 file under `~/.config/nagent/keys/`, named with `api_key_file`. See [the manual, 15.13](docs/en/manual.md#1513-worker--the-resident-worker).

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
