# AGENTS.md — nagent

An agent runtime for macOS that merges gem-agent (Vertex AI Gemini) and
lagent (local LLMs over an OpenAI-compatible API) into one superset product,
and later adds a resident digital worker. The approved design is being
implemented step by step (`docs/en/development-plan.md`); `git log` and the
CHANGELOG say which step is done.

- **Module:** `github.com/nlink-jp/nagent`
- **Series:** lab-series while it reaches parity; promoted to cli-series
  after Phase 2 (RFP §6).
- **Spec:** `docs/en/nagent-rfp.md` / `docs/ja/nagent-rfp.ja.md` (canonical)
- **Docs entry point:** `docs/en/INDEX.md` / `docs/ja/INDEX.ja.md`
- **Starting points:** gem-agent 97eb24f and lagent 8c9ad65 (ADR-0001)

## Build / test

| Task | Command |
|------|---------|
| Build | `make build` → `dist/nagent` (never `go build` directly) |
| Test | `make test` (or `go test ./...`) |
| Lint | `make lint` (golangci-lint, org config in `.golangci.yml`, with the gofmt formatter: a file gofmt would rewrite fails it) |
| Vet + lint + test + agent package under `-race` + docs mirror + release gate + build | `make check` |
| Agent package under the race detector only | `make race` |
| Docs mirror only | `make docs-check` |
| Release gate's own test | `make gate-check` — runs `verify-release` against synthetic bad zips |
| Release binaries | `make build-all` (darwin/arm64 only — signed and notarised by `make package`) |
| Known vulnerabilities this build can reach | `make vuln` (govulncheck; `make package` runs it first, `make check` does not) |
| Release archive | `make package` → `dist/nagent-vX.Y.Z-darwin-arm64.zip` |
| Release gate | `make verify-release` — refuses a zip with no notarisation marker, one rebuilt after its marker, one that does not unpack, or one whose binary does not run or reports another tag's version. Run it from the repo, then `gh` from here |
| Operator text, collected | `make labels` → `dist/labels.md` (UI catalog ja/en, cmd notes/errors/help, `--help` pages) |
| Inline-image row accounting | `make rowprobe` — draws payloads with declared heights and reports the rows each costs (gem-agent ADR-0089). Needs a terminal that draws; one that does not reports INCONCLUSIVE, not a verdict |
| Bottom pin under image lines | `make pinprobe` — runs the experiment under tmux and prints the table it measured (gem-agent ADR-0089): real model, real emit path, every case against its control, regime arranged from the terminal's height and reported per row |
| Resize: screen and scrollback | `make resizeprobe ARM=erase\|none` — runs the product's shrink (`erase`) or a model given no sweep writer (`none`) in THIS terminal (a spare tab: it clears the scrollback) and asks the operator to narrow, then widen, the window; real model, real emit path, `/show` pictures where the terminal draws. `pbpaste \| go run ./tools/resizeprobe -analyze` counts a copy of the tab's text (stale frames, black space, missing history); pictures are read by eye. `-steps fit,150` resizes the window itself (CSI 8 t; a terminal that ignores it — tmux does, measured — is noted and the run falls back to a drag). `-auto kitty\|iterm2` runs one arm in a NEW window of that terminal with nobody at the keyboard — exact widths (`-shrink fit,106`, `-pace 30ms` for a drag), screenshots at fixed moments, the whole text read back and analyzed, `-drag 1500ms` narrows with a synthesized mouse drag instead (drag.swift; refuses unless the window is topmost at the drag point; needs Accessibility), a trace of every flush and of the kernel's window size goes to `trace.txt`, results under `dist/resizeprobe/`; kitty through its remote control enabled for that instance only, iTerm2 through AppleScript (the first run asks macOS for Automation; screencapture needs Screen Recording). `-app nagent\|lagent -bin PATH` runs the BUILT BINARY that way instead — isolated config, `!` lines and `/show` typed through the terminal, the binary stopped before its window closes. `-drive` runs every arm under tmux — text only, a control |
| Compare two builds' telemetry | `make telemetry-bench` → `dist/telemetry-bench -a <old> -b <new> -config <file> -max-calls N -call-tokens N` (design §19.8; `-config-a <file>` hands A a configuration of its own when A is v0.11.0 or earlier, which cannot read the two files — the estimate is made from `-config`). Prints the estimate (models, remote audit destinations, runs, the main-call bound, input tokens) and runs nothing until `-yes`; then runs both on the fixed read-only prompts in `tools/work/telemetry-bench/prompts` against a copy of `fixture/`, each run with its own `NAGENT_STATE_DIR`, and prints `agent-report --by-version` (v0.5.0 or later) and its own tally. Its temporary directory is removed at the end; the children's usage records are copied to the real state root under the project `<wd>/telemetry-bench`. With a paid model, estimate the cost and get consent before `-yes` |
| Escapes in outside text | `make escprobe` — delivers hostile sequences, and character references a renderer decodes into them, on five of the channels text reaches the TUI by (reply live and flushed, thought, tool event, approval dialog) under a private tmux server and reports what the terminal did: title, clipboard buffer, cursor, screen (gem-agent ADR-0093). tmux parses the image protocols without drawing them |

Version is injected via `-X main.version` from `git describe` — never edit the
`version` var default.

Before a release, three passes run in this order, each by a reader who
did not write the change: (1) `make check`; (2) an independent review of
the release diff, findings triaged by the contributor (CONVENTIONS
§Verify with an independent pass); (3) **the label read-through** —
`make labels`, then `dist/labels.md` read end to end as the operator
reads it: every line is a session fact plus the next command, no design
reference, no reason clause, ja and en say the same thing, sample values
render sensibly. Text scattered over forty files cannot be read that way
in a diff; four releases shipped explanatory banners because nobody had
the whole in one place.

## Structure

```
docs/en, docs/ja     RFP, design documents, manual, reference, ADRs (an en/ja mirror)
docs/{en,ja}/work/   working material, in the mirror like the rest: coverage
                     table, settlement tables, test reconciliation, verification
                     records, issue drafts, upstream fixes. The Japanese is the
                     record (the issue drafts: the English, as filed)
tools/work/          the scripts that built the working tables (own go.mod each)
config.example.toml  shipped config.toml template: the system settings and [model] set
examples/models/     shipped model settings file templates (gemini.toml, local.toml);
                     a loader test loads them together with config.example.toml
nagent.example.project.toml  shipped <project>/.nagent.toml template
mcp.example.json     shipped MCP server template (pinned by a loader test)
main.go            entry point (package main, calls cmd.Execute(version))
cmd/               cobra root command, wiring, system prompt; runREPL (root.go) is
                   the prologue, the ten startup phases and the front-end choice (gem-agent ADR-0124)
cmd/startup.go     the startup phases in order, each taking what earlier phases returned
cmd/live.go        liveSession: the state holders and the post-startup mutators (clear,
                   the reloads, the hooks, turn, slash); its methods run between turns only
cmd/surface.go     where operator-facing output goes: the TUI program while it runs, else stderr
cmd/frontends.go   runOneShot, buildBanner, runTUI, runPlain
cmd/cleanups.go    the teardown stack: pushed as startup sets things up, run last-first once
cmd/title.go       sessionTitle: the session's title (/title, --title, the transcript's last
                   title record), its generation and cancellable context (design §26.3)
cmd/autotitle.go   automatic titling from the first exchange, one summary-use call (design §26.5)
cmd/windowtitle.go [tui].window_title: OSC 0 with a save before the first and an empty
                   title + restore after the last (nagent ADR-0006)
cmd/modelclient.go modelClient + newModelClient, the seam the characterization tests replace
cmd/modelbundle.go the model bundle (design §30.6): every client of an assignment, built by
                   buildModelBundle at startup and at /model; the tools that hold a client
cmd/modelswitch.go moving the conversation to another model (design §30, nagent ADR-0009): the
                   resume confirmation under the transcript's lock, /model, the destination lines
internal/config/   strict-decode TOML + flag precedence, in two parts (design §23.3):
                   config.toml (LoadSystemWithOverrides), then the one model settings
                   file [model] set names (modelfile.go: models/<name>.toml beside the
                   config file; ModelSet(name) resolves another by name, UseModelSet
                   puts it in use). No model setting is read from the environment
internal/configtest/ test support: one string written as config.toml + models/*.toml
internal/backend/  backend profiles and their assignment to the four uses (main, risk,
                   summary, librarian) — pure; gem-agent's slot rule plus the backend
                   axis (design §2.2); dest.go is where a use sends data (§14.5)
internal/llm/      Backend interface + Vertex AI impl (thought signatures, backoff) + OpenAI-compatible impl (openai.go, from lagent 8c9ad65: SSE, argument deltas, ArgsError, trace)
internal/agent/    tool-calling loop, approval dispatch, nonce wrapping, history,
                   compaction (compact.go, gem-agent ADR-0006)
internal/tools/    built-in tools, path confinement, lane-aware exec injection, Register
internal/inert/    the one predicate that makes outside text inert for a terminal
                   (gem-agent ADR-0093): control characters out, nothing else; Styled holds a
                   renderer's output to SGR (goldmark decodes &#27; into ESC).
                   Importers are pinned by import path to internal/tui/inert.go
                   (every message string by reflection at the top of Update, every
                   Options callback, the renderer factory) and cmd/inertstreams.go
                   (plain REPL / -p streams, terminal only)
internal/bounded/  the one place a read, listing or process output is capped —
                   every primitive returns the `more` fact (gem-agent ADR-0073 §4)
internal/archtest/ AST tests pinning confined opens, bounded reads and the
                   single decision point (gem-agent ADR-0073 §4)
internal/mcp/      .mcp.json parsing + stdio MCP client over nlink-jp/mcp (both eras; kill-and-respawn)
internal/mcpfilter/ the one predicate behind `[mcp] exclude` (gem-agent ADR-0077): is this
                   server, or this function of it, part of the session? Pure — the two
                   call sites are the connect loop (cmd/mcp.go) and the executor
internal/ignore/   ignore-aware enumeration (gem-agent ADR-0052): builtin dir list + full
                   gitignore matcher (in-repo, git check-ignore cross-checked)
internal/risk/     rule tier of the auto-approve ladder (pure, no model); exact
                   for file-tool paths (persistent files OperatorOnly, gem-agent ADR-0072;
                   credential paths OperatorOnly for the read tools, gem-agent ADR-0085),
                   a Block floor only for shell text — the lane decides the rest
                   (gem-agent ADR-0073); the shared lists come from internal/sandbox
internal/policy/   per-tool approval policy (gem-agent ADR-0008), pure resolver; also the
                   gem-agent ADR-0045 per-command vocabulary, parsed for file compatibility
                   but not applied since gem-agent ADR-0049
internal/riskbook/ the risk rulebook (gem-agent ADR-0050): layered operator guidance the
                   risk reviewer reads — aggregation, storage, compose
internal/skills/   Claude Code skill discovery/loading (gem-agent ADR-0010)
internal/memory/   agent memory across sessions (gem-agent ADR-0020): two scopes, budgeted injection
internal/docext/   stdlib-only Office XML text extraction (gem-agent ADR-0026): docx/xlsx/pptx
internal/mediastore/ GCS media uploads (gem-agent ADR-0027): content-addressed, quota project pinned
internal/uitext/   ja/en UI string catalogs (gem-agent ADR-0029): completeness enforced by test —
                   new operator-facing strings go in BOTH catalogs or make check fails
internal/banner/   the lines printed before the operator has typed (gem-agent ADR-0078): a line
                   earns a place only if nothing else will say it. Facts is the whole
                   of what the banner may know — a feature wanting a line adds a field
                   and answers why nothing else says it — and Sample() is what
                   `make labels` renders, so the first screen is readable in one place
internal/statedir/ shared per-project state convention (gem-agent ADR-0022): root+env override, escape, .project marker
internal/pathid/   Same/Within/Rel: every path comparison, Unicode-normalised (NFC), case not folded, no disk access (gem-agent ADR-0101)
internal/workdir/  per-session work directory (gem-agent ADR-0058): layout under the state root,
                   sweep report, empty-dir removal; NAGENT_WORK_DIR is exported at startup.
                   List/Remove back the workdirs cleanup command (gem-agent ADR-0059) —
                   confirmation-gated, never a live session's directory
cmd/workdirs.go    `workdirs` list + `clean` (gem-agent ADR-0059): the remedy the startup note points at
internal/worker/   Phase 3 step 1 (design §10): the schedule the worker keeps itself (cron and
                   intervals on the wall clock, misses recorded with a reason, nagent
                   ADR-0002), the desired state, the controls, the launchd registration.
                   Step 2 (design §11): RunbookDispatcher (one child at a time, the ledger,
                   state triggers, cleanup at start, caps), ExecLauncher (worker exec +
                   caffeinate), the run's files (spec.go)
cmd/workerexec.go  the hidden `worker exec`: the -p session narrowed to a runbook (ADR-0003) —
                   tool set = the declaration, no inherited never, no turn extension, no
                   [directories], SIGTERM = cancel (M3); report_result / submit_task
internal/worker/calls.go  design §27 (nagent ADR-0007): calls from outside — the worker takes
                   worker/calls/<id>.call by renaming it, judges it (TakeCalls, after the
                   Tick, before sup.Step), holds a queue per runbook — one slot for each
                   different set of inputs (§29.6) — and writes <id>.state until the call
                   ends; fire.go is the caller's side (Controller.Fire, the exit codes);
                   restore.go is what a start, and an uninstall, do with the calls with
                   inputs left behind (§29.7)
internal/runbook/input.go  [[trigger.input]] (design §29, nagent ADR-0008): the declaration's
                   checks, CheckInputs (the CLI and the worker both call it; the worker's
                   judgment counts) and CallLine, the one source of "how to call it";
                   inputdraft.go is what only propose_runbook refuses
cmd/workerfire.go  `worker fire` (design §27.4, §27.7, §29.5); fireExit is replaced by tests
cmd/workerledger.go `worker runbooks`, `reload`, `ledger` (show/approve/reject/cancel/retry);
                   the functions behind them (ledgerList … workerReload) take a writer, so
                   /ledger and /worker run the same ones
cmd/runbookops.go  step 2b (design §12.4, §12.6): a runbookPlan per change (save, disable,
                   enable, remove, restore, budget) — the bytes shown and the versions replaced
cmd/runbookrender.go the plain rendering (§12.5); runbookmcp.go what it says of MCP servers
cmd/runbookdesk.go the drafting tools (runbook_options / propose_runbook / save_runbook, §12.3),
                   the save path, runbookWritten (reload, InEffect, runbook.change); a
                   draft's feeds may name a draft of the session (fedDrafts, §28.8)
cmd/runbookguide.go the guide in runbook_options' description and propose_runbook's field
                   descriptions, from guideBounds (the checks' constants; §28.3-§28.5),
                   and runbook_options' worker line (§28.7)
cmd/runbooknew.go  /runbook new: expandRunbookNew and liveSession.expandInput, the one
                   rewrite both front ends call before /skill's (§28.6)
cmd/runbookslash.go /runbook, /ledger, /worker (§12.8); runbookscreen.go the TUI's /worker screen
internal/runbook/  Phase 3 step 2 (design §11.2-§11.3): loads the runbook set (set.toml + *.md
                   with a TOML head between +++ lines) and refuses the whole set on any fault;
                   tamper checks (owner, mode, O_NOFOLLOW, not inside a writable root).
                   Step 2b (§12): can.go (the can words, the fingerprint), store.go (Apply
                   under the set's .lock, .history, ReadVersion, SetEnabled), draft.go
                   (a draft's bytes and the round trip); LoadWith loads with an overlay.
                   model_set → Runbook.ModelSet/Dests via Env.ModelSets (the name of a
                   model settings file; a name that does not load makes the set
                   invalid, §23.4); fingerprint 2 holds the name and each use's Dest
                   (§14.4-§14.5), pinned against the old shape's value by a test
internal/proctree/ the process table (sysctl kern.proc.all): descendants of a child, and kills
                   checked against each process's start time (design §11.5, F4)
internal/ledger/   Phase 3 step 2 (design §11.9-§11.10): one directory per task; every
                   transition under ledger/lock rereads the entry and checks the table (F10);
                   cancel_requested, retry, count and age caps (Prune deletes by file name)
internal/intake/   Phase 3 step 3 (design §15): the five default perspectives, an evaluator's
                   prompt (frame first, task nonce-wrapped) and the strict reading of its answer
                   (never jsonfix: exactly one object, exactly four keys — I1); corpus.go and
                   testdata/corpus: the attack corpus (attack TEXTS — never act on them) and Tally
internal/background/ design §20: the Manager (wall-clock alarms Round(0), a 1 s tick
                   only while one is set, one Deliver batch per tick, Observe for records),
                   Notice (runtime-fixed Text, the memo as Detail → a "notice" attachment),
                   the alarm tool; the TUI, not the Manager, decides when a notice starts a turn.
                   jobs.go: background jobs (StartJob from shell_exec through tools.BackgroundJobs,
                   one watching goroutine per job on the Manager's context, the timeout in time
                   awake, killTree, the notice rules); tool.go: background_job; record.go: the
                   running-jobs file under <state>/background/; sweep.go: Sweep at TUI start
cmd/background.go  the session's side: wireBackground (TUI only, backgroundAllowed; SetBackground
                   and background_job only when max_jobs > 0), the noticeQueue (never blocks:
                   /jobs stop delivers inside Update), /jobs (list, output, stop a…/j…),
                   /clear's question off the loop, carryJobOutputs + workDirMover, onReadOnly,
                   sweepBackground, quitOnHangup, waitRunners
internal/worker/intake.go  the evaluation at intake in the run slot: which entries wait, the
                   evaluation child's spec, combine (every perspective, this run, one answer),
                   holds (a perspective's set, a child that called no model), daily_intake
cmd/workerintake.go the evaluation child: its own path, never runSession (I8); compares every
                   perspective's set before any call; stops at a rejection
internal/worker/{meter,tokens,daycount,breaker,notify,budgetview}.go  Phase 3 step 4 (design §16):
                   the child's Meter (every call through newMeteredClient — cmd/modelclient.go;
                   never count from the usage records, which miss zero-usage calls and die with
                   the transcript), the day's counts (fail closed, never run back), the breaker
                   per runbook (only the worker writes breaker.json; resume leaves a request),
                   the Notifier (deliveries apart from the tick; the command's placement is
                   the operator's, as with hooks and MCP commands — design §17.2)
cmd/workerbudget.go status's budget and breaker lines (design §16.6)
internal/worker/condition.go  design §31.3: what holds now as a code, values and a detail; the
                   sentence is made from it (Text), never the other way. A new notice is a new
                   code with a level, in worker-json.md's table (both languages)
internal/worker/{view,toolcalls}.go  Controller.Look (the state as a value), the ledger's
                   counts, the running child; the child's CallLog, checked when read
internal/workerview/ design §31, nagent ADR-0010: the JSON answers, from values already read.
                   testdata/*.shape is the promise: adding is free (UPDATE_SHAPE=1 go test
                   ./internal/workerview), taking away or retyping raises Schema. Outside
                   text is Foreign{text, from}; a plain string is nagent's word or an ident
cmd/workerjson.go  `status`/`ledger`/`ledger show` --json; workerevents.go `worker events`
cmd/addeddirs.go   --add-dir / --read-dir / [directories] judged by RefuseRoot at startup (gem-agent ADR-0099)
cmd/addedwatch.go  write roots' persistent files: snapshot at start, reported at /clear and exit (gem-agent ADR-0099 §10)
cmd/grant.go       the one mid-session grant path: /add-dir, /read-dir, /dirs and request_directory (gem-agent ADR-0099 §4, §11, §12)
internal/telemetry/ audit events (gem-agent ADR-0035, design §6): metadata only; the local log (on by default), OTLP and Cloud Logging at once; Sub(label) for child agents
cmd/filechild.go   the sandboxed child the covered reads run in (gem-agent ADR-0086):
                   the hidden `__file-read` subcommand, the spawn, the startup probe;
                   also write_file's copy source (tools.CopySourceOp, gem-agent ADR-0105 §2):
                   raw bytes up to 32 MiB, refused above, never a marked cut
cmd/mcpresult.go   the MCP intake: every text block saved under its full sha256
                   (gem-agent ADR-0105 §1), spill previews (gem-agent ADR-0096 §1); what it saved is
                   reported as tools.Saved, recorded through the context
                   (tools.RecordSaved) and kept as Message.Saved — the note the
                   model reads is the executor's, outside the nonce tag
tools/evidenceprobe/ the probe behind gem-agent ADR-0105: a bigquery-mcp-shaped stub over
                   sqlite3 × the real binary in -p; pre-registration in main.go;
                   a run's validity comes from how the transcript says the turn
                   ended (turnEnd), never from stderr text
cmd/settings.go    /settings panel content + edits (gem-agent ADR-0009)
internal/mention/  @-reference parsing, project-confined resolution, completion
internal/instructions/ AGENTS.md / AGENT.md / CLAUDE.md / GEMINI.md discovery
                   (ancestor walk, stops at $HOME)
internal/importer/ nagent import (design §4, §23.9): converts gem-agent's / lagent's
                   config.toml into config.toml + models/gemini.toml or local.toml
                   (tomlwrite.go writes them; config.CheckText checks the pair),
                   copies the rest, never replaces nagent's files;
                   project.go is --project and the startup notice
internal/migrate/  nagent migrate (design §23.10): moves an old-shape config.toml's
                   model tables to model settings files as the text the operator
                   wrote. split.go cuts the file into tables with their comments
                   and holds the cut to the file (Check) before anything is written;
                   plan.go builds the files, holds them to what the old file
                   resolved to (config.ResolveOldShape, internal/config/oldshape.go)
                   and writes them; cmd/migratecmd.go is the command
internal/trustpin/ content pins for the agent-facing files and the persistent-file
                   snapshot (gem-agent ADR-0074); cmd/pins.go applies them to the grant
internal/sandbox/  SBPL profile generation per lane (read/write/operator), the
                   shared scratch / persistent-file / credential lists,
                   sandbox-exec wrapping (gem-agent ADR-0001, gem-agent ADR-0073); roots.go is
                   the added-directory rule (RefuseRoot) and the per-root
                   probes (VerifyAddedRoots, gem-agent ADR-0099)
internal/approve/  MITL gate (y/n/N/a + session allowlist; N = deny with
                   a typed reason, gem-agent ADR-0060)
internal/hooks/    operator hooks on Claude Code's measured contracts: the
                   pre-tool floor (gem-agent ADR-0044) and the session-start /
                   prompt-submit context events (gem-agent ADR-0069, data lane)
internal/session/  JSONL transcript: logger + resume loader (gem-agent ADR-0005); NAGENT_SESSION_ID
                   is exported at startup beside NAGENT_WORK_DIR (gem-agent ADR-0069 addendum 2);
                   title.go: NormalizeTitle, the one entrance for a session title's text
internal/repl/     paste-safe input reader (plain REPL, non-TTY fallback)
internal/tui/      Bubble Tea inline TUI (gem-agent ADR-0002): model, approval gate; worker.go
                   the /worker screen (phaseWorker, in the settings panel's frame);
                   sweep.go holds SweepWriter, the shrink's erase of the
                   frame's rows, and the narrow-while-resizing tick (gem-agent ADR-0094);
                   shortrows.go ends every frame row at its last visible
                   cell (a padded row wraps when a repaint lands mid-resize)
internal/diagram/  mermaid fences in a reply (gem-agent ADR-0063/0092/0095): fence scanner;
                   pictures via mermaid-render where images draw (picture.go),
                   box art via mermaid-render's RenderText elsewhere
internal/termimg/  inline images in a DECLARED box (gem-agent ADR-0089): capability
                   detection before Bubble Tea owns stdin, iTerm2/kitty
                   payloads carrying the box, Fit clamping the width. The
                   row counter is told the box, never asked to measure —
                   an image payload is zero cells wide to every surface
                   the TUI has. What reaches the screen is authored: the
                   model's show_image, or the operator's /show (gem-agent ADR-0091,
                   which withdrew the MCP intake as the source)
scripts/           codesign-darwin.sh / notarize-darwin.sh (org templates, verbatim),
                   docs-mirror-check.sh, verify-release-selftest.sh (make check)
docs/en/, docs/ja/ INDEX + manual + reference/ + adr/ (en: no suffix; ja: .ja.md)
```

## Docs routing (change kind → documents)

"Update the docs in the same commit" names no document, so the ones
nearest the feature get updated and the ones describing the whole do
not — architecture.md missed five packages across three ADRs that way,
and configuration.md missed a subcommand. Route by the kind of change;
the rows marked *checked* fail `make check` when missed.

| Change | Update (en and ja) |
|---|---|
| a new or removed `internal/` package | architecture.md package map **and** this file's Structure (*checked*, both) |
| a new `agent.Options` callback or capability | architecture.md "the agent core knows nothing about the UI" (*checked*) |
| a new subcommand | configuration.md command table (*checked*), README usage block |
| a new flag or config key | configuration.md, config.example.toml, README where user-facing |
| approval, trust, sandbox or lane behaviour | approval.md; architecture.md §Approval; the RFP's gating table and §Security design; tools.md `shell_exec` when a lane's reach changes |
| a new transcript record or state-directory file | sessions.md (records and layout); an *Amended by* note under gem-agent ADR-0022 for a state file |
| `/clear`, reload or startup-order behaviour | integration.md (reloads), sessions.md §Session ids, architecture.md §Configuration |
| `!`, slash commands, keys, dialogs | interface.md |
| the worker, runbooks, the ledger, the evaluation at intake, the budget, the breaker or notifications | reference/worker.md (every key, state, reason code, event and file); worker-json.md when a `--json` answer or a condition changes; manual.md chapter 18 when an operator's step changes, and 15.13 for the `[worker]` table |
| anything an earlier ADR states differently | an *Amended by* line under that ADR's table (see gem-agent ADR-0001/0004/0022/0023) |
| anything an operator sees or does — a flag, key, default, limit, command, key binding, dialog, notice, file location | manual.md: the chapter that explains it **and** the appendix table that lists it (A flags, B slash commands, C tools, D files, E environment variables, F troubleshooting) |
| every behaviour change | CHANGELOG, README.md/README.ja.md, this file's Structure and Gotchas when non-obvious |

A `fix:` that changes structure (a new package, a single decision point,
a new hook) is an architecture change and takes the same rows as a
`feat:` — the gem-agent ADR-0072 review rounds updated the ADR and this file only.

## Gotchas

### nagent

- **Never keep a copy of the model bundle** (design §30.6): read
  `sess.models`, `sess.backend` and `sess.cfg.Uses` when needed. `/model`
  replaces them between turns, and a closure that captured one at startup
  keeps calling the earlier model. A tool that takes a client is in
  `modelToolNames` and registered from the bundle (`registerModelTools`,
  `registerFindTools`, `registerSessionAgenticSearch`).
- **A destination is trusted only by a record** (design §30.3): the
  header's `dest` or a `model_switch` record. One unreadable line makes the
  switch records count for nothing, and a header without `location` is not
  "the same place". The resume confirmation runs under `Reopen`'s lock and
  before the `resumed` marker: a stopped resume appends nothing.
- **An estimate compared with a window goes through the calibration**
  (design §30.19): compare `a.calibrated(estimate)` with the window, or an
  estimate with `a.estWindow(window)` — never a raw `estimateFixed` or
  `sizeTokens` with the window itself. The trigger compares the server's
  count (`lastPrompt`, `projectedPrompt`) with the real window.
- **A context length found for an earlier model is dropped**:
  `resolveWindow` copies the generation, the use and the client as it
  starts, and writes through `SetContextWindowAt` under `windowMu`. Never
  call `SetContextWindow` from a lookup that can outlive a switch.

- **The runbook guide writes no number by hand** (design §28.3, J-Q3):
  ranges, can words, the tools a child cannot use and `fire`'s exit codes
  come from guideBounds, and the tests pass other bounds to see the text
  follow. Write durations with runbook.ShortDuration (`1m`, not `1m0s`).
  The guide is fixed text in a tool description — never put text from
  outside (an MCP description, a path) in it: that would be unwrapped,
  and would change the cached prefix per configuration.
- **The unusable-tools judgment is runbook.UnusableTools, once**: the
  save's screen (modelLines) and propose_runbook's refusal call it.
- **`/runbook new` is not a /runbook command**: runbookSlashTurn leaves
  it out, and expandInput takes it before /skill in both front ends.
  Without the drafting tools it must still answer handled (with the
  refusal), or the line falls to an unknown command.
- **A notice turn's label is the agent's, never the caller's** (ADR-0004):
  `RunNotices` marks the turn, `rounds` labels the instruction "an earlier
  turn" in the round-limit prompt and the review, and the review gains
  `riskEvalEarlierAddendum`. `Reset` and `Restart` forget the instruction.
  A new entry point that runs the agent goes through `turnWith` or
  `noticeTurn` in `cmd/live.go` — the grant check precedes it there, and
  `TestEveryTurnGoesThroughTheGrantCheck` counts the sites. Only the
  operator's turn adds to `operatorMessages`.
- **The TUI decides when a notice starts a turn** (design §20.4): only in
  `phaseInput`, with an empty box, `NoticeQuiet` since the last key, not
  after an interrupted or failed turn (`stopped`), and under the chain's
  bound. A runner that ends must send `TurnDone` with `context.Canceled`
  when it was interrupted (`interruptedErr`), or held notices start a turn
  right after the operator's Ctrl+C.
- **The session ends on SIGHUP as on /quit** (design §20.12): `runTUI`
  quits the program, cancels the runners under `tuiCtx` and waits up to
  `runnerGrace`, then the cleanups run. The TUI test harness's `hangup`
  waits for the process to end — the cleanups write under the test's
  temporary home.
- **Never signal a pid without its start time** (design §20.12): a job's
  processes, the record file and the sweep all carry `proctree.Proc`
  (pid, pgid, start), and every stop goes through `proctree.Kill`, which
  signals only what is still the same process. The sweep reports a job
  only when `Kill` sent a signal.
- **`os.Root` follows a link that stays inside the root, even with
  `O_NOFOLLOW`** (measured). A file a writer outside nagent's control can
  replace — the background records, the runbook store — is opened with
  `bounded.OpenRootNoFollow` / `bounded.ReadRootFile`: `Lstat`, open, and
  `os.SameFile` on the two.
- **A background job's output file moves on `/clear` continue, the work
  directory does not go**: each work directory holds the sandbox's
  `scratch`, so `RemoveIfEmpty` leaves the old one. `workDirMover` moves a
  file directly inside the old directory into its sibling through one
  `os.Root` on the parent; the notices and `/jobs` take the new path from
  `ClearOutcome.Moved`.
- **`TestReadsAreBounded` matches method calls by name**: a call to a field
  named like an unbounded read (`Output`, `ReadAll`, …) is flagged. Name
  the field for what it does (`JobRequest.OpenOutput`) rather than adding
  an allowlist entry for something that reads nothing.

- **A worker's child is a -p session with `fl.worker` set** (design §11.5,
  ADR-0003). Its narrowing lives in four places, each pinned by a test in
  `cmd/workerexec_test.go` or `cmd/workerexec_mcp_test.go` (a fake stdio MCP
  server played by the test binary, `FAKE_MCP_NAME`): `workerChild.adjust` (config before anything is
  built), the `keep` filter in `admitProject` (no `never`, judged by
  `policy.Parse`), `connectMCPServers`'s `only` (unnamed servers never
  start), and `workerChild.restrict` (after `registerTools`, before the
  agent caches its declarations). A new tool registered later than
  `restrict` would escape the declaration.
- **The child's models are decided in `adjust`, before any client**
  (design §14.6, §23.4): `resolveRun` loads config.toml alone
  (`LoadSystemWithOverrides`), so `cfg.Uses` is empty until `adjust`.
  `adjust` resolves the one model settings file the spec names
  (`cfg.ModelSet`; `default` is the file `[model] set` names), stops with
  `model_set_missing` in child.json when it cannot be read or resolved —
  the default file too — compares `useDests` with `Spec.Dests` and stops
  with `model_set_changed`, then `UseModelSet`. A child never reads a
  model settings file its run does not use: a fault in the file `set`
  names does not stop a run on another. Anything that reads `cfg.Uses`
  before `adjust` reads nothing. The worker takes those two reasons back to review uncounted
  (`ledger.BackToReview`) and sets `reloadNow`, which `RetryLoad` hands the
  runner. Tests that start a child give the spec destinations
  (`asTheWorkerWrites`), as the worker always does.
- **Runs no ledger approval stands behind need a confirmed runbook**
  (design §14.13): `Set.IsConfirmed` (`.confirmed`, written only by
  `runbook.Apply`, and only for the names `Write.Confirm` lists — chosen by
  the operation in `runbookTarget.plan`, never by `Want`). The dispatcher
  judges per run (`heldReason`, `timedUnapproved`); the scheduler asks
  `HeldReason` before `Running`. Worker tests build sets with `testSet`,
  which marks every runbook confirmed; a test of an unconfirmed one calls
  `h.unconfirm`. `TestOnlyApplyWritesConfirmed` holds who may write it.
- **There is one reading of the configuration** (design §23.3, §23.5):
  no model setting comes from the environment or a flag, so
  `config.Load` gives a session, `loadRunbookSet`,
  `defaultRunbookTarget`, install and preflight the same assignment
  from the same files, and `LoadAsWorker` is gone. A new path that takes
  a destination from anywhere but the model settings file would let the
  shell change what is shown or approved. The one flag that touches a
  model, `--thinking`, is applied to main's table before the uses are
  resolved (the as-written file is cached only without it).
- **The removed variables are named only to refuse them** (design
  §23.5): `config.CheckRemovedEnv` is the one check of the eight
  `NAGENT_` variables that set a model, called at every command's entry
  (`commandEntry`, the root's and the worker's `PersistentPreRunE` — a
  subcommand with a hook of its own calls it too; a test walks every
  command) and in `LoadSystemWithOverrides`, for what reads the
  configuration without a command. It names the variables that are set
  and the key each one's value goes in, never a value.
  `internal/archtest` `TestRemovedVariablesAreNamedOnlyToRefuseThem`
  lists the files that may name them: a message or a comment that
  mentions one elsewhere fails it. `GOOGLE_CLOUD_PROJECT` and
  `GOOGLE_CLOUD_LOCATION` are not read and not refused (other tools own
  them); `GOOGLE_VERTEX_BASE_URL` stops `llm.NewVertex`, because the SDK
  would send every request there.
- **A model settings file is read when it is named, never all of them**
  (design §23.3): a start reads the file `[model] set` names;
  `cfg.ModelSet(name)` reads another when a runbook, a perspective or a
  child names it. A broken file nothing names stops nothing — do not add
  a load-time sweep of `models/`. `models/default.toml` is never read
  (`default` is the word for the file `set` names). Tests write both
  files from one string with `internal/configtest` (`Write`, `WriteAt`;
  `Rewrite` after editing the text, so a dropped file is gone).
- **Worker commands write to the terminal through the inert streams**
  (`workerCmd.PersistentPreRun`, gem-agent ADR-0093): the ledger holds
  outside text. Tests that touch launchd replace `workerLaunchd`; none may
  reach the worker installed on the machine.
- **Mutation checks treat a build failure as not caught**: an unrelated
  uncommitted file that breaks the build makes every mutation "fail".
- **A runbook's `Hash` is its fingerprint** (design §12.2a): bytes, resolved
  tools, shell lane and the named MCP servers' definitions as written
  (`mcpDefinitions`, both scopes, nothing expanded). Approvals and
  `Spec.Hash` bind to it; the child gets `Runbook.Tools` and `ShellLane`,
  never `Head.Tools`. `Runbook.Disabled` is the zero-safe field: a
  `Runbook` built in a test is enabled.
- **The runbook set is written only through `runbook.Apply`**, under the
  set's `.lock` (Load takes it shared). The lock is opened by path: on macOS
  an `openat` with `O_CREAT` from a directory descriptor — `os.Root`'s
  `OpenFile` too — fails with ENOENT for some of several callers creating
  the same name at once (measured; path `open` does not).
- **The /runbook family runs as a turn in the TUI** (`tui.SlashTurn`, G7):
  it asks and loads off the event loop. A TUI message carrying outside text
  needs exported fields — `inertMsg` sets only the fields it can.
- **Code that `rootCmd` reaches reads `appVersion`, not `rootCmd.Version`**:
  the latter is an initialization cycle (`workerSink` hit it once /ledger
  reached it from the TUI).

- **`nagent migrate` moves text and proves it before it writes** (design
  §23.10). `migrate.Build` does everything but write: it resolves the old
  file with `config.ResolveOldShape` — the one place the old shape is still
  read, by the model settings file's own rules, nothing from the
  environment — cuts the file with `Split`, holds the cut to the file
  (`Doc.Check`), builds the texts, and `verify` holds them to the old
  meaning: the pair loads (`config.CheckText`), main and each set resolve
  to the same `backend.Assignment` (`config.ResolveModelText`), and
  `config.toml` is what stayed plus `[model].set` and the Cloud Logging
  project, as a document and to the byte. Each of those checks catches
  something no other does (the mutation list in the commit); do not fold
  one into another. A new way to write is a new check there, not a write
  in `Apply`. `Apply` never replaces a file but `config.toml`, which it
  replaces last, so a run that stopped is finished by running again. The
  file that is replaced is the one named, or what it leads to when the
  file itself is a link; `models/` and the copy are beside the name, where
  `config.ModelsDir` reads them. `GOOGLE_CLOUD_PROJECT` and
  `GOOGLE_CLOUD_LOCATION` are named in `plan.go`'s `googleEnv` and nowhere
  else in the code (`TestGoogleCloudVariablesAreNamedInOnePlace`): only
  whether one is set is asked, to say that sessions from that shell ran on
  it. Two messages send the operator to the manual — `migrate`'s "the
  manual's migration guide shows the two files" (2.8, which also has the
  steps for moving by hand) and the load's "the manual's chapter on
  models" (2.4, 15.1–15.3): keep those sections when the manual is
  reorganised. `migrate` writes the lines it adds with the line ending
  most of the file's lines have (`Plan.nl`, `lineEnding`: one stray CRLF
  in an LF file does not turn the added lines), and its `writeNew` falls
  back to an exclusive create where there are no hard links, as the
  importer's does. That fallback is not all-or-nothing: a run killed in
  the middle of it leaves a partial file, which the next run refuses to
  replace (`config.toml` is replaced last, so it is still the old one).
  A write that fails (a full disk) does take the name back, so the next
  run finishes the move (`writeText` is the seam the test fails).
  `--config ""` and `--set ""` are refused, not read as "the default".
- **A model settings file's syntax error gives the place, never the
  text** (`modelFile.decoded`). The TOML decoder repeats up to 40
  characters of a value it cannot read as a number or a date (measured:
  `api_key = 9…` without its quotes came back whole in "invalid
  number"), and the error of a named file is shown where a model reads
  it: the runbook desk's list of model settings files, a runbook's
  notes. So a `*toml.ParseError` from one of these files is reported as
  its path, line and column only. Do not "improve" that message with the
  decoder's own. `config.toml` keeps the decoder's message: it holds no
  key once the model settings are moved.
- **A worker that started without its configuration restarts once it
  loads** (design §23.10; `Runner.ConfigLoads`). The telemetry sink, the
  notifier and the notice "the configuration does not load" are made
  once in `runWorkerRun`; a reload replaces the runbook set and nothing
  else. After `nagent migrate` and `nagent worker reload`, a worker that
  kept running would say the configuration does not load, write no
  Cloud Logging and ignore `[worker.notify]` until something restarted
  it. So `runWorkerRun` sets `ConfigLoads` only when the configuration
  did not load, the loop asks it only when the set is read again, and a
  yes takes the upgrade's way out (nothing new starts, the running child
  ends, exit 75, `worker.state` reason `config`). Do not ask it on every
  tick, and do not set it for a worker whose configuration loaded: an
  edit to `[worker.notify]` still takes `stop` and `resume`. A worker
  launchd did not start (`UnderLaunchd` false, `nagent worker run` by
  hand) must not take that way out — nothing would start it again — so
  it stays, says once to stop it and run it again, and carries that in
  every heartbeat (`byHand`). `configFault` makes the notice and the
  question together; the two fields it fills in the `Runner` literal
  are wired by hand, and no test holds that wiring.
- **What the worker's telemetry says of itself is kept, not dropped**
  (`workerSaid`, `Runner.MoreNotices`). `telemetry.New` reports a
  destination it could not make, and later an export that fails, through
  its `warn`; a session prints that on its terminal. The worker used to
  pass a function that did nothing, so a worker whose Cloud Logging
  could not be made wrote none and said nothing. `runWorkerRun` now
  passes `workerSaid.say`, which prints the line and keeps it, and the
  loop reads `MoreNotices` on every tick — not once at the start, since
  an export can begin to fail later. `workerSink(nil)` is for a command
  that only records (the ledger commands) and drops the words.
- **The commands' entry check lets cobra's own commands through only
  directly under the root** (`describesOnly`, design §23.5): `help`,
  `completion` and its per-shell children, `__complete` and
  `__completeNoDesc`. A command of ours with one of those names deeper
  in the tree is stopped like any other. The test decides which
  commands those are by their path (`suppliedByCobra`), not by asking
  `describesOnly` — a test that asks the function under test what to
  expect checks nothing.
- **A flag given with an empty value is refused at the commands' entry,
  for every flag at once** (`emptyFlag`, design §24). Inside the runtime
  an empty string means "nothing given" (a worker's spec says "the
  default configuration" that way), so `-p "$UNSET"` was an interactive
  start that read piped input as the operator's lines, and `--resume ""`
  a new session. Do not add a check per flag: `emptyFlag` walks the flags
  that were given, so a new string flag is covered, and held by the test
  that walks every command's flags, the day it is added. Give it words in
  `emptyFlagWords` only if leaving it out means something worth saying.
  `--model` is skipped (it answers "removed" whatever it holds). The
  check asks `Changed` as well as `Visit`: tests take a flag back by
  clearing `Changed`, which does not take it out of the set `Visit`
  walks. A test that calls a command's run function directly does not
  pass the entry; call `emptyFlag` first where the refusal matters.
- **`nagent import` writes only through its plan, and never over a file**
  (design §4.3). Every write is a temporary file linked to its name
  (`writeNew`: the link fails if the name was taken) or a temporary
  directory renamed into place. An existing config.toml is never
  appended to: the second import writes its model settings file alone,
  and the list says to change `set` (design §23.9). A new item kind is
  planned in `Build` with its reason in the list, and the two converted
  files go through `config.CheckText` as a pair before they are written.
  gem-agent's one-table `[telemetry]` is converted to the destination
  table it chose (`convert.go` `telemetry`).
- Behaviour differences between gem-agent and lagent are already settled in
  design §5 and the tables in `docs/ja/work/appendix/` (English in `docs/en/work/appendix/`). Do not re-decide one
  while moving code; if a case is not covered, it is a design question.
- `tools/work/` holds the comparison scripts used to build the
  tables. Each has its own `go.mod`, so `go test ./...` here does not build
  them.
- Fixes that landed in gem-agent or lagent after the pinned commits are taken
  in deliberately and recorded, one row each, in
  `docs/ja/work/upstream-fixes.ja.md` (`git log 97eb24f..` in gem-agent,
  `git log 8c9ad65..` in lagent). A row says the nagent commit or why not.
  The working records are a mirror pair like every document: a row added in
  Japanese is added to `docs/en/work/` in the same commit.
- **What a kind=openai main cannot do is decided by kind, at one place
  each** (design §3.3, J-tools-2): `webClients` (cmd/web.go) leaves
  `web_search`/`web_fetch` out unless their use is on kind=vertex;
  `agent.Options.ImagesOnly` refuses a PDF from `read_document` and a
  PDF/audio/video `@` reference; `systemPromptOn` changes only the
  identity line; `tui.Options.StallWarning` turns lagent's 90-second
  warning on; `resolveWindow` assumes no window; `agent.Options`
  `PredictCompaction`, `WindowLookup` and `EmptyReasks` carry lagent's
  compaction trigger, window wait and empty-response re-asks. A new
  kind-dependent behaviour gets its own switch at its own place, not a
  test of the client's type.
- **A compaction test needs a realistic window.** The automatic path
  declines a compaction that could not get under the threshold, counting
  the tool definitions and about 2,000 tokens for the summary
  (`summaryAllowance`); a 1,000-token window declines everything. Use
  100k-scale windows, or drop `a.toolDefs` as `compactingAgent` does.
- **The OpenAI-compatible client shares the Vertex client's retry
  constants and `retryBackoff`** (vertex.go): the values were the same,
  and TestTheOnlyBackoffIsRetryBackoff allows one constructor. Its own
  names are prefixed (`openaiTransient`, `openaiRetryCause`) because the
  package holds both.
- **Response endings are judged in both vocabularies** by
  `llm.Response.EndedEarly`: Gemini ends normally on `STOP`, an
  OpenAI-compatible server on `stop` or `tool_calls`. Testing
  `FinishReason != "STOP"` reported every kind=openai turn as cut off.
- **A refusal the runtime makes itself before Run returns `floorRefused`**,
  never `floorRan` (gem-agent 34c7b8f): `ran` feeds the remote-fault ledger
  and the attach branches, and a refusal reported as a run cleared a remote
  tool's failure streak. A gate or pre-tool hook denial keeps `floorRan` and
  is kept out of `ran` by its own `denied`/`hookDenied` flag.
- **nagent's own places are protected by one list, two enforcers** (design
  §12.7, G1): `cmd/protected.go` builds it (configuration home, state
  directory, configuration file and the `policy.toml`/`risk-rules.md` beside
  it, `models/` in the configuration home and beside the configuration in
  effect with the links directly inside each (design §23.7: a per-file link
  to a model settings file leads out of the home), the runbook sets of the
  default configuration and of `--config`, read
  with `config.WorkerRunbooks`, which reads that key alone; each in every
  spelling `sandbox.PlaceSpellings` gives — a link on the way is denied by
  `literal`, measured: a `subpath` on a link entry does not stop replacing
  it) into `RootContext.Protected`, which `runbookEnv` passes to the
  runbook checks too; the lanes get it as
  `sandbox.Spec.Protected` and the file tools through
  `Registry.Protected` → `risk.Protect` in `decide`. `rotateWorkDir` and the
  granter read it from the registry, so a lane rebuild cannot drop it. The
  write lane re-allows the session's own work directory and approved-lane
  cache, which live in the state directory. Measured on the real kernel:
  case variants and hard links to a place are refused.
- **A session's origin decides what `-c` resumes** (design §13): the header's
  `origin` is absent (interactive), `one-shot` or `worker`, decided by
  `sessionOrigin(fl)` where the transcript opens and never by `/clear`, which
  always opens an interactive one; `session.Latest` skips any origin, and
  `resolveResume` checks the cut listing before "not found". A worker child's
  transcript is written under the project's `WorkerSubdir` and swept after
  `session.WorkerKeep` (90 days) by the next child: `PruneWorker` reads every
  name, opens the directory without following a link, and locks and
  re-checks each file before `unlinkat`; `Reopen` re-checks the file it
  locked. **Never move existing transcripts**: gem-usage-lens keys usage
  records by path + offset and would count a moved file twice. Every
  `gate_decision` takes its source from `Agent.decisionSource`
  (`unattended` in one-shot and worker runs); `riskbook.Scan` skips those
  and reads only attended stretches, switching at each `resumed` record.
- **A file tool's write is judged again where it lands** (design §12.7):
  `replaceFile` opens the deepest existing directory once (`openDeepest`,
  each prefix opened from the root, deepest first, so a link that climbs out
  of its own directory works — before the judge) and holds it; it does the
  read-back (`landingPath`, spelled from the registry's root), the
  `WriteJudge` the agent puts on the context (`Agent.writeJudge`, which is
  `decide` on the landing path — `risk.Classify` stays in `decide`), the
  missing directories (`makeDirIn`, after the judge), the temporary file
  and the rename inside it, all in the held directory. Never walk the name
  again after the judge: a link swapped in after the answer
  would move the write (measured before the fix: a write judged ordinary
  landed in `.git/hooks`, `.claude/` and a place). A guarded landing must be
  `Decision.Target`, compared with case folded. `decide` judges a write's
  name (`writtenName`: cleaned, directory resolved, last component as written) as
  well as its link target, and keeps the stricter — the rename replaces the
  name.
  The judge runs on the tool's goroutine, which outlives an abandoned call,
  so `Registry.tools`/`order` are behind `toolsMu`: keep every access to them
  under it (`TestWriteJudgeRacesNoRegistryChange` catches it under `-race`
  only — `make test` does not run `-race`).
- The system prompt is built as named parts (`agent.PromptPart`, design
  §19.3): `composeParts` in cmd, joined by `agent.JoinParts`. A new section of
  the prompt needs its own part word in `agent.PartNames`; left unnamed it is
  counted as `other`, which `prompt_composition` records and the tests hold at
  0. Recompose only through `sess.recompose(cause)` / `RefreshTools(cause)`
  with a cause word from `agent.CauseWords` (`TestRecomposeCausesAreWired`
  reads the call sites).
- A model call's times are taken in the backend (`llm.Response.Timing`, the
  one-shot web calls return a `llm.Timing`), never around the call by its
  caller: the backend alone sees its retries and its first chunk. A new usage
  writer passes the call's `Timing` to `logUsage` / `logUsageAs` /
  `UsageRecord.SetTiming`; only a record that sums several calls passes
  `llm.Timing{}` (design §19.5).
- `tools/work/telemetry-bench` is in this module (it reads the session and
  config packages), so `go test ./...` builds and tests it. Its fixture's Go
  files carry a `.txt` suffix, dropped when the fixture is copied; without it
  they would be built as packages of this module. It hands agent-report only
  the runs' `sessions` trees: a state root also holds the local audit log,
  which agent-report would read as transcripts.
- **A session title has one entrance** (ADR-0006): every title — `/title`,
  `--title`, automatic, read back from a transcript — goes through
  `session.NormalizeTitle` (`internal/session/title.go`, allowed by
  `TestOnlyTheIngressesMakeTextInert`). The window title and the listing
  reach the terminal without the TUI's ingress or plain's output, so do not
  inert again where it is printed, and do not add a way in that skips it.
- **A call from outside is judged after the Tick, and handed over by
  rename** (design §27, ADR-0007). `TakeCalls` runs after `sched.Tick` so
  it sees the same `Waking()` and the slot the schedule just filled
  (`TestACallAtWakingIsHeld` catches the order). The caller withdraws with
  `os.Remove` of `.call` and the worker takes with `rename` to `.taken`:
  only one can win, so a withdrawn call is never also judged. Every path of
  `fire` and every end of a run settles the calls it carries
  (`endCalls`/`endRunCalls`); a new path that starts or drops work must
  too, or the caller waits to its timeout. The tag (`--source`) never
  reaches a child's spec or prompt.
- **A call's inputs are data everywhere but in the spec's own field**
  (design §29, ADR-0008). The child's instruction names them and says
  whether each was given; a value goes in as an attachment of its own
  (`attachInputs`). Never put one in `workerPrompt`, `judgedPrompt` (what
  the judge of a call reads), an error, a telemetry event of the worker or
  a line of `fire`'s: a caller's output may be logged, and what stands
  after the `=` may be a value typed where a path was meant.
- **A call with inputs starts at most once** (design §29.7). `started` is
  written, and synced, before the child is started; a call whose state
  does not say is looked up by its ledger key, and failed rather than
  started when it still cannot be told. Keep a write's error: a state that
  could not be written must not let the child start, nor its `.taken` go.
- **A side call that runs outside a turn does not ride main's client.**
  Without `[model.summary]` the summary use *is* main's client, observer
  and thoughts switch included; the TUI drops a side call's stream only
  while a tool runs inside a turn. Automatic titling runs between turns,
  so it calls a copy (`titleClient`: `WithModel`, then `WithThinking`
  with main's dial read when the turn ends — a copy made once at start
  would keep the starting level after `/thinking`).
- **`sessionTitle.Reset` belongs right after `/clear` opens the new
  transcript** (a test pins it in `clear()`): it advances the generation and
  cancels the old generation's context, so an automatic title in flight
  across `/clear` neither titles the new session nor writes into its
  transcript. A title change reaches the TUI through `surface.titleChanged`,
  which sends from a goroutine: `/title` runs inside Update, where a Send
  never returns. The scripted whole-session tests turn `[session]
  auto_title` off unless their config names `[session]`, since the titling
  call would take a scripted answer.
- Changing gem-agent, lagent or any other repository from this one is out of
  bounds (ADR-025); write an issue draft in `docs/en/work/issues/` (with its Japanese in
  `docs/ja/work/issues/`) instead.

### Carried over from gem-agent 97eb24f

The rest of this section is gem-agent's AGENTS.md §Gotchas at 97eb24f, with product names renamed and ADR references qualified as gem-agent's. It records what that code base learned; the code it describes is the code moved here.


- **The session is assembled from parts; keep it so** (gem-agent ADR-0124). A
  startup step goes into the phase it belongs to in `cmd/startup.go`,
  never back into `runREPL`; a phase that needs another's result takes
  it as an argument. State that `/clear` or a reload replaces lives on
  a holder in `cmd/live.go`, read through it, and what changes it after
  startup is a `liveSession` method. Output to the operator goes
  through `surface`, teardown through `cleanups.push`. **Tool
  registration order is the order of the declarations the model
  receives** — moving a registration changes the request.
- **The characterization tests judge what a session does**
  (`cmd/characterize_test.go`, gem-agent ADR-0124 §2.6): the whole start run as a
  child process against a scripted model, compared byte for byte with
  `cmd/testdata/characterize/` — stdout, stderr, transcripts, the
  system prompt and tool declarations the model received, the exit
  sequence. A refactor never runs `-update`; a change that is meant to
  alter a session records the new reference in its own commit, from
  code known to be right. Tests that pin wiring by reading source read
  `cmdSources` or `sessionWiringFiles` (`cmd/sources_test.go`), not one
  file — a check of a file the code left passes on nothing.
- **`search_files` is judged by its own references**
  (`internal/tools/searchjudge_test.go`, gem-agent ADR-0125): its output over
  generated trees equals `internal/tools/testdata/searchjudge/` byte for
  byte, at one worker and at eight. Everything that reaches the output
  is applied by the calling goroutine in walk order
  (`internal/tools/searchwalk.go`): a new count travels in the stream
  as an item, never kept by the walk or a worker, or a capped or
  cancelled result counts what one reader would not. `-update` only
  when the output is meant to change.
- **A project skill is compared when the list is built, not when it is
  used** (gem-agent ADR-0123 §2, superseding gem-agent ADR-0119). The list is built at
  startup, `/clear` and `/skills reload`, and that is where a changed
  skill is left out and named, as an instruction file is. A skill
  changed mid-session (a `git pull`) reaches the model until then: its
  author already writes the project's code, and the commands the text
  leads to still go through the lanes and the approval. A compare at
  use, its trust question, a disable state, `tools.NeedsOperator`, a
  dialog heading and walk bounds past the 2,000-file cap were built for
  it and taken out — do not build them again without the four answers
  of gem-agent ADR-0123 §1. The digest is the v0.103.1 path walk
  (`trustpin.Compute`), with the file cap met only by a file about to be
  added (`TestTheFileCapCountsFilesOnly`): v0.103.1 met it at the next
  entry of any kind and cut a skill of exactly 2,000 files.
- **Opens are the standard library's** (gem-agent ADR-0123 §4, superseding
  gem-agent ADR-0120). A FIFO where the runtime opens a name makes it wait until
  the operator interrupts; git carries no FIFO, so it takes an approved
  command or a process outside the lanes. The file tools' own
  non-waiting open (gem-agent ADR-0072 §4.8) is a different matter and stays.
- **The lanes' anchors are the first answer their names gave**
  (gem-agent ADR-0122 §2; `sandbox.ResolveKept`, `internal/sandbox/kept.go`) — the
  lanes are built again at `/clear` and at each grant, and a command in
  the write lane can replace its work directory, or a project with no
  protected name in it, by a link: resolved again, the name anchored
  the write lane on the link's target (measured). `buildLanes` and
  `ScratchDirs` resolve with `ResolveKept`, not `ResolveWriteDir`. That
  is the whole of it, on purpose: a first form compared the name at
  every rebuild, put every command before the operator when it
  differed and checked again before an MCP result was saved, and was
  cut before release. What it leaves open is listed in gem-agent ADR-0122 as
  accepted; gem-agent ADR-0122 §1 says what the sandbox is held against, and a
  finding is weighed by how it can start before anything is built.
- **The sandbox checks are not defended against a process that races
  them** (gem-agent ADR-0123 §5, superseding gem-agent ADR-0121). The probes are made under
  random names with `O_EXCL` (gem-agent ADR-0073 R1), the control is the same
  command outside the sandbox, and they are removed by path. A process
  that replaces a probe while a check runs needs a racing program
  (gem-agent ADR-0122 §1): a probe directory held open, a control written
  through a kept descriptor, a time bound with process groups and an
  archtest for them were built for it and taken out. Do not build them
  again for a finding of that kind.
- **A pin is compared with the policy file as it is at that moment,
  never with the copy read at startup** (`recordedPolicy`, cmd/pins.go;
  gem-agent ADR-0074's amendment). The session's copy follows the file only when
  this process writes it, so `/clear`, the reloads, the note after a
  `!` command and the check before an approved write all answered
  "changed" for a file the operator had re-trusted with `nagent trust
  --accept` in another terminal — the very thing the notice tells them
  to run. It is the read side of what `MutatePolicyFile` closed for
  writes. The read does not replace the session's copy (other
  goroutines read it). A file that is gone or does not parse leaves
  the session's copy as the record; a file that was read is the record,
  pins or none — the policy file is out of every lane's reach, and the
  session does not keep pins against it (gem-agent ADR-0123 §6; a fallback that
  did, and `adoptPolicy` that carried it through writes, were taken
  out). A write into a name the session left out is never re-pinned;
  `repinnable` answers false for it so the write says so, even when the
  record matches the file again. `TestNoPinIsComparedWithTheStartupCopy` keeps a new
  reader from going back to `policyFile.PinsFor`. lagent has the same
  fix.
- **A record a server can write is not a record.** gem-agent ADR-0105's first
  draft put the "saved: path, sha256" line into the result text; an
  independent review pointed out that a server can print the same line,
  and the transcript could not tell the two apart. Provenance goes in a
  field the executor sets (`Message.Saved`, like `Denial` and
  `RuntimeNote`) and reaches the model outside the nonce tag. Any new
  runtime fact about a tool result follows the same route.

- **`credentialRetry` is for the covered reads only.** It re-runs a
  call in process after the operator approves a kernel-refused read.
  A tool that reads AND writes (write_file `from`) must never reach it:
  the approval looks like a read and lands as a credential copied under
  an ordinary name. The gate is `risk.CredentialReadTool(tc.Name)` —
  not the child's tool list, which leaves out `summarize_file` — and the
  copy source maps the kernel's refusal to its own error as well.

- **A tool with no path argument is invisible to the rule layer.**
  `risk.credentialRead` judges a `path` (or `file_info`'s `paths`), so
  `search_files` — which takes a pattern and walks — is `Safe` and never
  gates. gem-agent ADR-0086 §5 nevertheless promised the matcher as the boundary
  when the file-read cage cannot be installed, and for the walk it was
  not: the degraded walk read `.env` and printed the matching lines. The
  walk now consults `sandbox.CredentialPath` itself in `readForSearch`.
  Before writing "layer X covers this when layer Y is absent", check
  that X can see the call at all.

- **Operator-facing text states the fact and the next command — never a
  design reference or a reason.** `(gem-agent ADR-0074)` in a banner note, or a
  clause explaining why a rule exists, shipped four times; the reasons
  live in the ADR, the reference docs and comments. `internal/archtest`
  `TestNoDesignReferencesInOperatorText` fails on any string literal in
  the operator- or model-facing packages that cites `ADR-nnnn`; the
  wording rule beyond that is the knowledge base's "status output is
  not documentation" (session facts in output, explanations in docs).

- **macOS-only by design** — isolation is built on sandbox-exec (gem-agent ADR-0001).
  Do not add linux/windows targets to the Makefile. A Linux version was
  measured and declined (gem-agent ADR-0115): Landlock and namespaces protect a
  persistent file that exists, and neither refuses the creation of a new
  one by name, so a write-lane `shell_exec` could plant an `AGENTS.md` or
  `.mcp.json`. Do not put `internal/sandbox` behind an interface for a
  second mechanism either; the ADR names what would reopen this.
- **Gemini 3 thought signatures** — a function-call response's Parts
  carry an opaque `ThoughtSignature` that must be echoed back on the
  next request; dropping it fails the second tool-call round with 400
  INVALID_ARGUMENT. Text-only turns carry none on gemini-3.8-flash
  (measured, `internal/llm/textsig_live_test.go`); the parts path
  replays them if a model ever sends them (gem-agent ADR-0072 §3).
- **`--version` must always answer** (pinned by `cmd/root_test.go`) — a future
  Homebrew formula's `brew test` runs it.
- **Drop-in compatibility is the point** — nagent reads the *target*
  project's AGENTS.md / CLAUDE.md / .mcp.json. Changes that require per-project
  setup in target repos defeat the tool's purpose.
- **Ignoring filters enumeration only** (gem-agent ADR-0052) — `internal/ignore` is
  consulted by the `list_tree`/`search_files` walks (and `list_files`' marker),
  never by explicit-path tools; do not wire it into `resolvePath`. The builtin
  dir list is a layer a `.gitignore` negation cannot re-include; the escape
  hatch is the `include_ignored` argument. Every skip must stay reported.
- Config: `~/.config/nagent/config.toml`, org-standard schema
  (`[gcp]` project/location, `[model]` name), precedence
  flags > `NAGENT_*` > `GOOGLE_CLOUD_*` > file > defaults. Strict decode —
  unknown keys are errors.
- **The Gemini 3 family is served from `global` and the `us` / `eu`
  multi-regions only** (`eu` per the Vertex model page) — `location =
  "global"` (the default). Single regions such as `us-central1` 404
  them (verified live 2026-09-04 with
  gemini-3.8-flash and gemini-3.7-flash: `global` and `us` answer,
  `us-central1` 404s); Gemini 2.5 works regionally.
- **stdout is model text only** — banner, prompts, tool events, and approval
  prompts go to stderr. Keep it that way; Phase 2's one-shot mode depends on it.
- **`-p` reads a non-terminal stdin to EOF** (gem-agent ADR-0055). A harness or
  scheduler that hands the child an idle inherited pipe makes it wait;
  after 2 s a stderr line says so (gem-agent ADR-0067). When scripting `-p` with no
  data intended, launch with `< /dev/null`.
- **Startup must not touch the network before the first model call**
  (gem-agent ADR-0068). Cloud Logging's `client.Logger` auto-detects the host's
  monitored resource by fetching from the GCE metadata server, and on
  a Mac that link-local fetch intermittently cost 4.5–7.2 s of silent
  startup (dial timeouts retried as transient while the kernel probed
  ARP). The gcp exporter passes `logging.CommonResource` — the
  `global` resource the detection would have fallen back to — and a
  test counts metadata-server hits (zero for our logger, one for the
  library's default path as the control). Keep client construction
  lazy: `logging.NewClient` and `genai.NewClient` dial on first use.
  If startup ever looks slow again, an env-gated per-step trace and a
  dozen runs is what caught this; the slow mode was 3 in 12.
- **REPL and approval gate share ONE bufio.Reader** (bufio.NewReader returns
  an existing *bufio.Reader unchanged). Wrapping os.Stdin twice strands
  buffered input — don't "simplify" this.
- **signal.NotifyContext's stop() cancels the context** — capture ctx.Err()
  before stop() or every backend error reads as a user interrupt (regression
  test in cmd/turn_test.go).
- **The MCP protocol is nlink-jp/mcp's, the process is ours** (gem-agent ADR-0126,
  organization ADR-030 §6). `internal/mcp` handles neither `initialize` nor
  `server/discover`: it spawns, opens one module `Client` per start, kills on
  a timeout, and reaps an ended start at once (the watcher — the module only
  closes `Done`). The hand-written handshakes in `internal/mcp/*_test.go` are
  stand-ins for misbehaving peers, exempt from ADR-030 §6 by name; they answer
  `server/discover` with -32601, or the probe waits out its 5-second default
  and eats the tests' start budget.
- **MCP's `notifications/cancelled` is not sent** — the spec defines it
  (since 2024-11-05) but the receiver may ignore it and acknowledges
  nothing, so a timed-out or cancelled call is ended by kill-and-respawn
  alone (internal/mcp/client.go). Do not describe this as "MCP has no
  cancel": it has one that may be ignored.
- **Every `Tool.Run` consults its context** (gem-agent ADR-0065). The agent's floor
  guarantees the RETURN of a cancelled call (abandoned 1 s after the cancel,
  result discarded, effect possibly still landing), never the STOP — a walk
  or read that ignores `ctx` keeps running in a leaked goroutine. Check
  `ctx.Err()` before every syscall-shaped step and return a labelled partial
  result. A tool that blocks on the operator's own input sets
  `WaitsOnOperator` so the floor leaves it alone (an abandoned stdin read is
  a second reader on the shared stdin). Keep `abandonGrace` longer than
  `tools.ShellWaitDelay` (pinned by a test).
- **A new config key means updating `config.example.toml`** — strict
  decode makes a stale template a hard startup error for users, so the
  loader tests parse the shipped templates and compare their values
  against the built-in defaults. Same for `mcp.example.json`.
- **Modifier+Enter is not a key you can rely on** — Shift+Enter always,
  and Option+Enter unless the terminal sends Meta, arrive as a plain CR
  that is byte-identical to submit. Any "insert newline" affordance must
  have a route that is a distinct key (Ctrl+J) or pure text (trailing
  backslash). Bubble Tea v1 does not decode the kitty/CSI-u protocols
  that would disambiguate them.
- **Every interactive answer needs an IME-free route** — with a Japanese
  IME on, letter keys are swallowed by composition; arrows, Tab, Enter,
  and Esc are not. Any new prompt must be answerable without typing
  letters (the approval dialog's selection model), and the selection must
  be marked with a glyph, not color alone.
- **Auto-approve fails closed, and Block is a floor** (gem-agent ADR-0004) — when
  changing the ladder, keep: Block never consults the model, model errors
  and malformed verdicts escalate, and confidence alone never approves.
  New dangerous patterns go in `internal/risk`, with a corpus test.
- **The rulebook biases, never bypasses** (gem-agent ADR-0050) — riskbook text
  reaches only the model tier: keep Block, hooks, the memory-write
  exclusion, and the confidence bar out of its reach, and keep the
  learn route's mandatory full-text review (the enumeration carries
  model-authored command lines; the review is the boundary that makes
  adopted text operator-authored). Never read a rulebook from the
  repository — the proposer's channel must not write the judge's
  guidance.
- **/learn is withdrawn — do not rebuild it casually** (gem-agent ADR-0049).
  Field-tested twice, failed twice in opposite directions; the
  operator judged the result dangerous. Per-item confirmation with
  full disclosure was NOT a durable boundary for loosening. What
  remains on purpose: `Approve` returns `(approved, fromAllowlist,
  denyReason)` (one `a` stands in for many calls and must not count as
  many decisions; denyReason is gem-agent ADR-0060's typed denial reason), the
  `gate_decision`/`auto_decision` records with key and
  source, and the per-command policy vocabulary — parsed for file
  compatibility, fed as nil into Build, never applied. Any successor
  starts from gem-agent ADR-0049's open questions, not from re-enabling this.
- **The write_file shrink guard is a safety floor, not a knob**
  (gem-agent ADR-0051) — overwriting an existing file ≥2KB with content under
  70% of its size fails without `allow_shrink: true`. Tests and
  fixtures that legitimately shrink such files must declare it; the
  thresholds are constants on purpose (revisit needs an ADR, not a
  config key). The companion `Annotate` hook on `tools.Tool` is
  display-only — it feeds the event detail via `Describe` and the
  approval detail via `approvalDetail`, and must
  never mutate anything or gate anything.
- **skillsList/mcpSummary/mcpClients are LIVE variables** (gem-agent ADR-0039) —
  /skills reload and /mcp reload reassign them mid-session, and every
  consumer reads them through a closure over the variable. Never bake
  the value into a constructor (that bug shipped twice pre-reload:
  slashCompletions and load_skill took the slice by value) — take a
  getter. After a registry change call ag.RefreshTools(); after a
  skills change rebuild the prompt via ag.SetSystem().
- **The agentic_file_search child loop writes no transcript** (gem-agent ADR-0037) —
  replaying child records into a resumed session would corrupt it; only the
  report enters the main history. The child shares the main backend (so the
  gem-agent ADR-0033 heartbeat keeps ticking during delegation) and its tool subset
  comes from `Registry.Subset`, which errors loudly on unknown names — the
  allowlist in `cmd/agentsearch.go` must stay read-only, and the tool must
  never appear in its own subset (recursion).
- **nlk/guard tags are per-LLM-call** — history stores raw tool results and
  the agent wraps them at send time; storing wrapped results would freeze
  the tag and break the guard contract.
- **.mcp.json is a foreign format** — unknown keys are tolerated there
  (Claude Code owns it); strict decode applies to our own config.toml only.
- **TUI is inline, never alt-screen** (gem-agent ADR-0002) — completed content goes
  through tea.Println into native scrollback; only the live region is
  managed. Switching to alt-screen would break scrollback/copy.
- **Two Println commands need tea.Sequence, never tea.Batch** — Batch
  runs commands concurrently, so their output lands in arbitrary order
  (measured: a `⚠` note printed 32 bytes *before* the `📎` line it was
  meant to follow). **Unit tests cannot catch this**: the test printer
  records at command-construction time, so it always sees the intended
  order. Only a pty run reveals it — check byte offsets, not eyeballs.
- **Rendering happens once per segment** — the live region shows raw
  streamed text; glamour renders at flush time (tool-call boundary or
  turn end). Rendering the live region per frame would duplicate work
  and flicker.
- **TUI E2E runs through a pty, and the pty needs an explicit size** —
  `set stty_init "rows 40 columns 120"` before `spawn`. Without it the
  terminal can report 0×0, the input box renders nothing, and every
  typing assertion fails in a way that looks like an app bug. (The app
  now floors the size, but the harness should still be honest.) Piped
  stdin exercises the plain-REPL fallback, not the TUI.
- **No managed view may be taller than the terminal, either** — the same
  failure on the other axis. A view of `height` lines or more scrolls the
  screen, and the inline renderer's line accounting drifts by exactly the
  overflow: closing the settings panel left the input block one row up.
  The bottom-pinning math reserves one line, so the invariant is
  `view lines <= height-1`, and `TestSettingsViewNeverExceedsTheTerminal`
  pins it across sizes and cursor positions. Budget a scrolling list
  against the *real* chrome (headers, "… more" markers, the footer, the
  trailing newline) — a guessed margin was 2-3 lines short — and count a
  window's cost exactly: the first rendered row always prints its section
  heading even when it shares one with the row above.
- **No managed-view line may reach the terminal width** — a soft-wrapped
  line desyncs the inline renderer's height math and stale frames stack
  up (the resize staircase). View() clips every line to width-1; a
  genuine shrink erases only the rows the drawn frame gained, through
  `tui.SweepWriter` (gem-agent ADR-0094) — never the screen, which lost every picture
  on it. View() also ends every row at its text (`shortRows`: a padded row
  wraps when a repaint lands mid-resize) and draws the frame narrow until
  width-changing reports stop (the terminal runs ahead of what it reports).
  A probe that reads the writer's `Trace()`/`Arms()` must call
  `EnableTrace()` first — a session's writer keeps nothing. Keep all
  of it when touching View(), keep `View()` calling `sweep.note` — K is
  measured on the frame the renderer actually drew — and keep the program
  built with `tea.WithOutput(sweep)`.
- **One width model: go-runewidth is pinned to Ambiguous=narrow in the TUI**
  (v0.37.1) — under a CJK locale it flips box-drawing/arrows/"…" to two
  cells while x/ansi, uniseg, and the terminal say one, and glamour's
  code-block padding (go-runewidth) then varies per line; the pin lives in
  `internal/tui` (`pinWidthModel`, honours an explicit RUNEWIDTH_EASTASIAN).
  Any new dependency that measures width must agree with x/ansi — test it
  with `runewidth.DefaultCondition.EastAsianWidth = true` first.
- **A pipe without `-p` is the operator's own input, by design** (gem-agent ADR-0055
  §3, gem-agent ADR-0110): `!` and slash commands in it run. It is not a privilege
  boundary, so do not gate it; data goes through `-p`.
- **`make check` compares identifiers across en/ja pairs, not just filenames**
  — `scripts/docs-mirror-check.sh` fails when a tool name, config key, flag
  or slash command is backticked in one language only, and it covers the root
  READMEs (which is where the drift it was written for actually happened).
  If a check fires on prose rather than an identifier, drop the backticks
  rather than weakening the rule.
- **Pre-tool hooks are a floor, and their contract is measured, not
  documented** (gem-agent ADR-0044) — `internal/hooks` denies on Claude Code's real
  contracts (stdout `permissionDecision` JSON with exit 0 — what the org
  guard actually emits — and exit 2 + stderr), fails open with a notice on
  everything else — exit 0 with non-JSON stdout included: that was the
  one silent path (risk review R06), and a debug line printed before the
  verdict JSON is exactly it — and runs before the approval ladder in
  every mode. The silent outcomes are the normal pass (exit 0, empty
  stdout), a JSON verdict that does not deny, and stderr-only output. The
  payload carries nagent's real tool name; only the matcher speaks both
  vocabularies. Never add an "allow" bypass: hooks tighten, the ladder
  decides.
- **Server text on a line the runtime writes goes through
  `tools.OneLine`** (gem-agent 0bf0901, ee154fb, bbe0af7; lagent#3) — the
  catalog in the system prompt, the forms (`mcpForm`), the `mcp_load` and
  `find_tools` lists, the
  librarian catalogue, the withheld reason `/mcp` shows and the risk
  reviewer's labelled payload. A newline in a server's text (or in the
  librarian's words, which read it) wrote lines of its own there: a forged
  list entry, or a forged `operator instruction (this turn):` on the
  baseline round. Fold before `firstSentence` or a clip; the nonce wrap
  does not stop it, since the forged line is inside the wrap like the real
  ones.
  The model's own text is held to the same rule where it rides such a
  line (gem-agent 6758f13, 130ea65): the activity trace and the loop's
  detail are folded where they are recorded, the reviewer's reason and a
  review error before they join the round-limit question, and the call
  reports at their entrance — `surface.toolCall` and `autoApproved`,
  `denyGate`, `ClipDetail`, and `decideAuto` for every auto reason. A
  skill's description and argument hint fold the same way in
  `internal/skills` (it does not import the tool registry). Only the
  approval dialog shows a call as written.
- **The OpenAI-compatible stream is bounded by the bytes read**
  (`responseCap`, lagent d8fda5c), counted before a line is folded — not by
  what the accumulator keeps, which let reasoning and empty tool-call
  chunks run on. The TUI's thought tail keeps its last 8 KiB for the same
  reason.
- **The coverage table is a test** (`internal/archtest/coverage`, design
  §7.3): the table's go/ast extractor, moved into the test, runs on this
  tree, and `testdata/coverage.tsv` says per row what must be there (or
  must not). The TSV is generated — `python3 -I
  tools/work/coverage/expect.py > …/testdata/coverage.tsv` —
  and a settled rename or removal goes into expect.py's OVERRIDE with the
  design section, never into the TSV by hand. A removed operator-facing
  name fails it; that is the point.
- **Telemetry has three destinations on one provider** (design §6):
  each enabled one is a processor, so every event reaches all of them.
  The local log (`internal/telemetry/local.go`) is a processor of its own
  that never blocks: `OnEmit` marshals and hands the line to one writer
  through a buffered channel; full queue, full day or failed write drops
  and counts. It outlives a `/clear` (Restart builds a new provider on
  the same log) and only `Sink.Shutdown` closes it. A usage record names
  its `Purpose` at the writer; `session.Logger` adds the profile from
  `SetUses`, so the writer never repeats the profile.
- **Context hooks inject DATA, never instructions or typed input**
  (gem-agent ADR-0069) — `session_start` (startup / resume / `/clear`) and
  `user_prompt_submit` output rides the next turn as a `hook`
  attachment through `Agent.AttachData` / `pendingAtts`, the gem-agent ADR-0055
  lane: nonce-wrapped, announced as quoted data, capped at 8000 runes.
  Never merge it into the system prompt (the cached prefix, gem-agent ADR-0018)
  or into `turnInput` (the risk reviewer's trusted channel) —
  `prompthook_test.go` pins the boundary. A prompt hook's block returns
  `ErrPromptBlocked` before anything is recorded; a session start
  cannot block. The stdin field for the typed text is `prompt` — the
  Claude Code docs say `user_input`, the measured payload does not. The
  `PreToolUse` payload also carries `session_id` / `transcript_path`
  (v0.65.1) — keep them: they are part of the hook payload contract
  (gem-agent ADR-0069 addendum), and a hook that holds per-session state needs them
  to tie a call to its session. Their first consumer, agent-board, is
  archived.
- **Session ids are UUID v4 and `/clear` is a new session** (gem-agent ADR-0071).
  `session.ValidID` accepts the legacy timestamp form too; never drop it
  (old transcripts must resume). `/clear` goes through `liveSession.clear`
  in `cmd/live.go`: the new transcript is opened FIRST (a failure leaves
  the session it found — cleared in place, told), then `session_end`,
  `Agent.Restart(newLog)` (no clear record), the old logger closed,
  `curLog` / `workDir` / `hookSession` reassigned (the cleanup stack
  reads them through the holders), env re-exported, `rotateWorkDir`, then
  `sink.Restart` (telemetry re-resourced with the new id in place —
  every holder of the `*Sink`, `Sub` sinks included, follows), the MCP
  servers reconnected through `reconnectMCP` (a server started with
  `${NAGENT_SESSION_ID}` in its args must come back with the new id;
  measured: the board's child kept the old one), `session.start`, and
  `session_start` with source `clear` (gem-agent ADR-0071 addendum).
- **The work directory has a list of consumers, and `/clear` walks it**
  (gem-agent ADR-0072 §2.1) — `rotateWorkDir` in `cmd/root.go`: the registry's
  second root (`UseWorkDir("")` removes it), the sandbox profile
  through `liveExec` (the registry calls the shell strategy through
  it; never hand `tools.New` a bare `buildExecFn` result again), the
  MCP intake (reads `registry.WorkDir` per call), and the system
  prompt. `TestRotateWorkDirMovesEveryConsumer` runs the real sandbox
  against both directories. The side-call tools log through `liveLog`,
  which reads the `sessionLog` variable — a constructor that takes the
  logger by value writes to the closed file after `/clear`.
- **Never `Program.Send` from a slash handler** (gem-agent ADR-0072 §2.2) — it
  runs inside the TUI's `Update`, Bubble Tea's message channel is
  unbuffered and `Update` is its only consumer, so the call never
  returns. `surface.hookNotice` collects into a list while `onClear` runs
  (`collectHookNotices`) and the notes ride back in the slash output; anything else raised from a
  slash path must do the same. So does anything written to a terminal
  stream: under the TUI the next redraw covers it (gem-agent ADR-0124 addendum,
  Found 4) — a reporter used at `/clear` and at exit takes its writer per
  call. A goroutine outside the session's own warns through
  `surface.backgroundWarning`, never `os.Stderr` (Found 6): it replays
  what the terminal showed before the TUI and prints what the TUI never
  took. After the TUI ends `runTUI` calls `surface.endTUI`: an ended
  program drops what it is sent, so the exit's notices go to the stream
  and everything else is dropped — a turn left running must not print
  after the exit summary (Found 5). Text an operator or a model reads
  never names a variable: `TestNoStringLiteralNamesAWiringLocal` refuses
  a literal naming a wiring local, which a rename once reached.
- **`Restart` drops the old session's state** (gem-agent ADR-0072 §2.3) —
  `pendingAtts`, `lateNotices`, the compaction failure count and its
  warning, and `logDead`; `Reset` keeps them (same session). The
  logger is read under `mu` beside `logDead`: an abandoned call's
  late-return goroutine may record while `/clear` swaps it.
- **The attach branches key on `ran`** (gem-agent ADR-0072 §1.1) — `execCall`
  returns `(result, denied, ran)`; `view_image` / `read_document`
  attach their bytes only when `ran` is true. Neither the gate's
  `denied` flag nor the `error:` prefix is enough: a pre-tool hook
  refuses before the gate with a result that carries neither.
- **The context is re-checked after every layer of the ladder**
  (gem-agent ADR-0072 §1.2) — after the pre-tool hook and after `decideAuto`, a
  cancelled turn returns `interrupted` instead of reaching the gate.
- **The file tools open through `os.Root`** (gem-agent ADR-0072 §4) —
  `resolvePath` still answers "is this path inside the roots", but the
  open is `openRead` / `openWrite` / `statIn` on the registry's
  `projectRoot` / `workRoot` handles: a symlink swapped between the
  check and the use is refused at the open. Never add an
  `os.Open(abs)` / `os.ReadFile(abs)` / `os.WriteFile(abs)` /
  `os.ReadDir(abs)` on a resolved path — the walks use `readDirIn`,
  `lstatIn`, `readlinkIn`, `readFileCapped` (gem-agent ADR-0072 §4.1). The
  roots are `rootHandle`s with a holder count: `rootFor` acquires
  under `rootsMu` and returns a `release` the caller owes after its
  open; `UseWorkDir` retires the old handle, which closes when its
  last holder releases it (gem-agent ADR-0072 §4.2). A `Subset` reads its
  parent's roots. `.gitignore` is read through the roots too —
  `ignore.RootWith(…, r.gitignoreReader)`, never `ignore.Root` from
  the tools; `search_files` skips a file that outgrew the cap
  (`readForSearch`).
  Reads stream
  (`readWindow`, `readAllCapped`) — nothing holds a file whole before
  a cap, and size gates run before the read.
- **An abandoned call carries its session epoch** (gem-agent ADR-0072 §4) —
  `Agent.epoch` advances on `Reset` / `Restart`; the late-return
  goroutine drops its note and writes its record to the captured
  logger when the epoch moved, and its audit event carries
  `origin_session_id` (captured from `Sink.SessionID()` at the start;
  after a `/clear` the resource names the new session). `exportWorkDir("")` UNSETS the variable
  — a stale value is inherited by the next MCP reconnect.
- **The rule tier does not read shell text for Safe** (gem-agent ADR-0073) — a
  `shell_exec` call's tier comes from the lane it declares (`access`:
  read / write / operator), enforced by Seatbelt (`sandbox.LaneProfile`);
  the text rules that remain (`blockPatterns`, `rmRecursiveForce`,
  `gitBranchForceDelete`, credential paths) are the Block floor and may
  only raise a verdict. Do not add a "read-only command" or "mutating
  flag" rule back: if a lane lets something through that it should not,
  fix the profile (and extend `TestLaneEnforcement`), never the regex.
  A read-lane call is non-mutating (`Tool.MutatesWith`) only when the
  registry has a verified read lane (`SetLaneExec(fn, sandbox.Enforcement{Confined: true, ReadLane: true})`).
- **The kernel reads the file** (gem-agent ADR-0086) — the covered reads
  (`read_file`, `view_image`, `read_document`, `file_info`,
  `search_files`, and `summarize_file` through `read_file`) run in a
  child of this binary under `sandbox.FileReadProfile`, which denies
  `sandbox.CredentialFilters` at the kernel. `Registry.SetFileChild`
  injects it the way `SetLaneExec` injects the lanes, after
  `sandbox.VerifyFileReadLane` proves on this machine that the cage
  refuses `.env` and reads an ordinary file; unproven, the reads stay
  in process and the note says so. A refused open comes back as
  `tools.ErrCredentialRead`, which `Agent.credentialRetry` turns into
  the operator's question and, on a yes, re-runs under
  `tools.WithDirectRead` — the operator lane's authority, and the
  reason an approved credential read must NOT go to the child. So the
  Go matcher raises the prompt and the kernel is the boundary: a miss
  costs a spawn and a blunter prompt, never a leak. **Never add a
  matching rule to close a reported "hole"** — an entry in
  `internal/sandbox` is the mechanism working; a rule about how paths
  compare is the signal the boundary is in the wrong place (the
  matcher changed six times in one release before this).
  Hard links, copies and secrets in unlisted files are the written
  ceiling, not holes.
- **Added directories are one list with levels, read by every root
  consumer** (gem-agent ADR-0099) — `Registry.AddedDirs()` is the list; the
  profiles (`Spec.Added`), the file-read child (`fileChildRequest.Added`
  — a read in an added root must never fall back to in-process, and the
  child opens only `rootsNamedBy`'s, gem-agent ADR-0114 §4, which joins a relative
  argument to the project as `resolvePath` does), the
  verdict (`risk.Classify(..., added...)`), the reviewer's payload, `@`
  mentions and the system prompt take it. A new consumer of "the
  project and the work directory" takes it too, or the feature fails
  there. A write goes through `rootForWrite`, which refuses a read root
  whatever the verdict said — never `rootFor`. Whether a path may be a
  root is `sandbox.RefuseRoot` alone (under `~/Library` only
  `SyncedFolder` may be written — strictly inside `CloudStorage`, or
  iCloud Drive; gem-agent ADR-0107. The rest of `Mobile Documents` is app
  containers that hold what the apps run: do not widen it. The probes'
  leftovers travel apart from their notes — `buildLanes` returns them
  whatever the result, and the grant path routes them to the operator
  because its error is the model's to read: do not fold them into the
  notes or the error there). A path argument typed through a link outside
  every root is rewritten once, in the tool-call loop (`Agent.intoRoots`
  → `sandbox.IntoRoot`, gem-agent ADR-0108), so the approval, verdict, hooks, run
  and audit share one string (the history keeps the model's own message);
  only the tools in `pathArgTools` are touched: do not resolve it again later, or the verdict
  and the run part (the swap window the design review found); nothing in an added directory is
  loaded (no instructions, `.mcp.json`, policy, skills — the operator's
  decision). `.nagent.toml` cannot add one because `LoadProject`
  refuses unknown keys: keep it that way. Startup probes failing on an
  added root are a startup error, not the unconfined fallback.
  `resolveAddedDirs` skips a configured path only for a refusal
  `sandbox.Situational` accepts (gem-agent ADR-0114 §1); a flag still stops the start.
  `RefuseRoot` keeps the `reachDenied` trees themselves out (gem-agent ADR-0114 §3):
  a root's re-allow comes after the deny and would reopen them. A write
  root's persistent files are watched by `addedWatch` (cmd/addedwatch.go,
  gem-agent ADR-0099 §10) with the project's own `trustpin.Snapshot`: the
  ancestor instruction files a later project under the root loads
  ungated are why — report, never block. A mid-session grant goes
  through `dirGranter.grant` (cmd/grant.go, §12) and nothing else: it
  holds the same lock as `/clear`'s swap (`granter.beginClear` /
  `endClear`, from the hooks through `rotateWorkDir`, which leaves out a
  root that no longer passes its probes and tells `dirGranter.forget`,
  gem-agent ADR-0114 §2, because the file tools have already moved), drops a
  grant whose epoch or context moved on, refuses one that would change
  `Registry.Enforcement()`, replaces an entry in place
  (`Registry.GrantAddedDir`) rather than appending a duplicate, and
  marks the system prompt stale for the next turn boundary — never
  `SetSystem` from inside a tool call, and never `g.notice` with `g.mu`
  held (gem-agent ADR-0114 §5: `prog.Send` waits on the loop that takes that
  lock). Its link check is
  `ResolveWriteDir(typed) != typed`, byte for byte: resolving keeps each
  non-link component as typed, so the volume's case and Unicode folding
  never read as a link (an `EqualFold` against the kernel's name refused
  a decomposed Japanese name for ever). Kernel names are compared
  exactly, and after the open `typedStillNames` checks the typed path
  again — the first check runs before the open, and a write-lane process
  can swap a link in between. A request's result is the model's
  (English); the operator's lines about it go through `granter.notice`. `sandbox.CanonicalDir` opens `O_NONBLOCK|O_DIRECTORY` — a
  plain open of a FIFO blocks the TUI's event loop. An unconfined
  session's grant builds no profile and keeps its runner. The grant's
  operator words live in `uitext` (`Grant*`, `Dirs*`).
- **A project is its directory, not its spelling** (gem-agent ADR-0101). The
  project path comes from `cmd.currentProject` (`syscall.Getwd`, then
  `sandbox.CanonicalDir`) — `os.Getwd` returns `$PWD`, and an NFC-typed
  `cd` into an NFD directory made a second project string; an archtest
  refuses `os.Getwd` in the module. Paths are compared through
  `internal/pathid` (NFC-normalised, case not folded, no stat), never
  `==` or a raw `HasPrefix(p, base+separator)` — a second archtest
  refuses the latter: recorded projects (transcripts, the state marker,
  `policy.toml` via `PolicyFile.ProjectKey` — setters resolve the key
  once, deletes included — and `trusted_projects`), and containment
  (`pathid.Within`, with `pathid.Rel` for the path inside). The grant
  link check `ResolveWriteDir(typed) != typed` stays exact on purpose.
  Fixed in lagent the same day (lagent ADR-0035).
- **The session's roots are read under a reach denial** (gem-agent ADR-0102,
  `ownRootsUnderReach`, beside gem-agent ADR-0099 §1's added roots in the same
  allow block): a project or work directory strictly inside `~/Library`
  (cloud storage lives in `~/Library/CloudStorage`), `/Volumes` or
  `/Network` is re-allowed for reading in the read lane — without it the
  lane could not even `getcwd`. Never a root that is or contains a denied
  tree: a project at the home would re-open `~/Library` (last-match-wins),
  and so would one at or above a home under `/Volumes`. `spec.Home` is
  resolved (`ResolveWriteDir`) like the project, so the trees compare
  like with like.
- **Two persistent-state residuals were weighed and kept** (pre-release
  review, 2026-10-29) — after a walk cut at `trustpin.WalkEntries`,
  `reportPersistent` makes the partial snapshot the new baseline, so
  `/clear`'s `PersistentParents` lose the directories past the cut until
  the next start (only a project past 20,000 entries, and the cut is now
  noted); `internal/riskbook/store.go` still saves through a fixed
  temporary name (its writes are operator edits, not concurrent session
  ends). Move either to `replaceStateFile` / a merged baseline if that
  changes, not before.
- **The credential block is a lane profile's last file-read rule** —
  Seatbelt is last-match-wins, so a `(allow file-read* …)` written after
  `writeCredentialBlock` re-opens every credential name inside that tree:
  the read lane's `~/Library` toolchain re-allow once followed it, and
  `~/Library/Caches/.env` was readable unasked (review of gem-agent ADR-0099, #4).
  Any new read re-allow goes before `writeCredentialBlock`;
  `TestCredentialBlockIsTheLastReadRule` fails the build otherwise.
- **One list, four enforcers** (gem-agent ADR-0073 §3, gem-agent ADR-0085) —
  `sandbox.PersistentFiles` / `PersistentFile` and
  `sandbox.CredentialFilters` / `CredentialPath` are read by the profile
  builder, by the write tools' verdict (Block), by the shell Block floor
  and, since gem-agent ADR-0085, by the read tools: `read_file` / `view_image` /
  `read_document` / `file_info` / `summarize_file` on a credential path
  are `Review` + `OperatorOnly` (must-prompt in every mode, denied in
  `-p`, the model tier never consulted — `credentialRead` in
  `internal/risk`, judged on the real path like the write tools), and
  the walks judge no names at all since gem-agent ADR-0086 §3: they list every
  entry and `search_files` names what the kernel would not let it read.
  `ScratchDirs` / `ScratchFiles` likewise. Adding a
  persistent file or a credential location means adding it there,
  nowhere else — never a second check in a tool. **Name checks
  fold case**: the default APFS volume does, so a check keyed on exact
  case protects nothing there (`agents.md` is `AGENTS.md`; a created
  `.git/hooks/PRE-COMMIT` runs). Seatbelt was measured to fold already;
  `PersistentFile`, the rule tier's `.git` Block and `trustpin.PinName`
  fold by rule (`TestLanesFoldCase`, `TestPersistentFileFoldsCase`).
- **The architecture tests are the rule** (gem-agent ADR-0073 §4) —
  `internal/archtest` fails the build on a raw `os.Open`/`Stat`/… in a
  path-taking package, on `io.ReadAll`/`os.ReadFile`/`os.ReadDir`/
  `bufio.NewScanner`/`CombinedOutput`/`Output` outside `internal/bounded`,
  and on any `risk.Classify` call outside `Agent.decide`. An exemption
  goes in the allowlist WITH its reason; a stale exemption fails too.
  `bounded.ReadAll` returns exactly `cap` bytes with `more`; use
  `bounded.TrimIncompleteRune` (or `CutRunes` on a longer buffer) before
  showing a cut
- **Trust is keyed on content** (gem-agent ADR-0074) — `projectGrant` (cmd/pins.go)
  is what the loaders read: `trusted` from gem-agent ADR-0023 and `excluded` from
  the pin check. Every loader of project content (`loadInstructions`,
  `discoverSkills`, `connectMCPServers`, the `.nagent.toml` policy
  half) takes the grant; never re-add a bare `projectTrusted` parameter
  (an archtest pins the call sites). `checkPins` prompts at an
  interactive startup only; `/clear` and the reloads exclude and note;
  with no pins recorded it pins only interactively (a `-p` run loads as
  before and says so) — `pinned_at` is the "recorded" marker, so an
  empty set is an answer, not "never pinned".
  Re-pin only what the operator saw: an approved OperatorOnly
  `write_file`/`edit_file` re-pins that one name, and only when
  `pinIsCurrent` held as the write began (`BeforeOperatorWrite` /
  `OnOperatorWrite` pair, `writeGuard`); an operator-lane or `!`
  command re-pins nothing and reports the pins that now differ. Pins
  are edited under the policy-file lock (`mutatePins`), never saved
  from a snapshot. **Never run
  an E2E script whose project directory could be empty inside this
  repository**: one did, and committed a two-line `AGENTS.md`
  (review of gem-agent ADR-0074, F-01) — `make check` now refuses an AGENTS.md
  without its Gotchas.
- **Both lanes are verified claims, and unconfined is a mode**
  (gem-agent ADR-0073 §5/§7) — `sandbox.Enforcement{Confined, ReadLane}` is what the
  runtime measured: `buildExecFn` runs `VerifyReadLane` (read lane off
  with a note when a probe misbehaves) and `VerifyWriteLane` (the whole
  session unconfined — `Enforcement{}` — when the write lane's denials
  cannot be confirmed: a stubbed sandbox check or a foreign
  `sandbox-exec` degrades to "every command asks the human", never to
  the model tier). Never set `Confined` from configuration. A sandbox
  that is on but cannot apply is a startup error, never a fallback;
  `--no-sandbox` makes every shell call OperatorOnly in `Agent.decide`
  (`registry.Confined()` false). The read lane's denials are capability
  families (`readLaneDenies`), not the program list — the list is
  defence in depth. Do not add `sysctl-write` (uname, node) and do not
  expect `ps` to run under any profile. Read-lane commands get
  `TMPDIR=<work dir>/scratch`; a probe of Apple Events must send a real
  event (`get name` of an application does not)
- **`/dev` is never writable as a whole** (gem-agent ADR-0072 §4.3) — the
  profiles allow `sandbox.ScratchFiles()` as literals and, in the write
  and operator lanes, `/dev/fd` as a directory; the read lane allows
  `/dev/fd` too (descriptors the command already holds). Adding a device
  means adding it to `ScratchFiles`, not widening a subpath.
- **Skills are copied into `~/.config/nagent/skills`, never linked
  from `~/.claude`** (gem-agent ADR-0076) — `~/.claude` is on the credential list
  and Seatbelt matches the resolved path, so a linked skill's scripts
  fail in the read and write lanes. Discovery still follows symlinks;
  the recommendation is what changed. The configuration home itself is
  not denied to the lanes: the same ADR records why (one deny bred four
  re-allow rules — the kernel sees the syscall, not the intent).
- **A skill is read through its own `os.Root`** (gem-agent ADR-0072 §4.4) —
  `readSkill` opens the root first and reads SKILL.md through it;
  `Body` / `File` read capped through `readCapped`; `reloadSkills`
  calls `skills.CloseAll` on the list it replaces.
- **Instruction files are read through an `os.Root` at their
  directory** (gem-agent ADR-0072 §4.4) — `readInstruction`; a link out of the
  directory is refused and noted, a sibling link resolves.
- **OperatorOnly is a floor like Block** (gem-agent ADR-0072 §4.5, §4.9) — it
  sets `mustPrompt`, so the session allowlist never answers it, and
  `gated()` keeps it under a `never` policy / a one-shot `--allow`
  grant (found live: `--allow write_file --auto` wrote AGENTS.md).
  Any new place that reads `v.Tier == risk.Block` must read
  `|| v.OperatorOnly` beside it — or better, read `Decision.Floor()`.
  Process output is bounded as it arrives (`bounded.HeadTail` for
  `shell_exec`, `bounded.Writer` in hooks) — never `CombinedOutput` on a
  command the model wrote. `shell_exec`'s spool is written by nagent,
  which holds the pipe, never by the command — and never for the
  operator lane or an unsandboxed shell, whose output may carry
  credentials that `read_file` would then open without approval; the
  file is `0600` (gem-agent ADR-0096 §3). `DeniedHint` reads the command's own
  text (`CommandText`), not the runtime's note after it.
  `readDirIn` returns `(entries, more, err)`: every caller renders
  `more`. Project files read before the trust prompt go through
  `readCapped` (1 MiB).
- **The media upload takes the opened file** (gem-agent ADR-0072 §4.7) —
  `mention.Limits.UploadMedia` and `agent.Options.MediaUpload` receive
  `*os.File` (opened through the root) plus the reference name;
  `mediastore.UploadFile` hashes and streams that descriptor. Never
  reintroduce a path parameter the callee reopens. `workdir.List`
  returns `(infos, more, err)` and `Info.Partial`; every consumer
  renders the cut.
- **Read opens are `O_NONBLOCK` and admit regular files and
  directories only** (gem-agent ADR-0072 §4.8) — `openRegular` in tools and
  mention; a FIFO or device is refused on the opened descriptor.
  Never add a plain `Open` on a model- or operator-named path. A
  directory the walks open as a root goes through `openDirRoot`
  (`name/.`): `os.Root.OpenRoot` sets neither `O_DIRECTORY` nor
  `O_NONBLOCK`, so a FIFO put where a directory was listed held a walk
  past an interrupt (gem-agent ADR-0125). `TestFileToolOpensDoNotWait`
  (`internal/tools/opens_test.go`) judges every open in tools and
  `internal/ignore`, and admits a new one only with its reason. HEIC
  is sniffed by `heifMIME` (ftyp box, length-checked) in both
  packages; keep them identical. `osascript` alone is Review by
  policy — only `with administrator privileges` is the Block.
- **Every cut is a rune cut** (gem-agent ADR-0072 §4.3) — `cutRunes` in tools,
  skills, memory, instructions, `clipText` in docext: never `s[:n]`
  on text the model will see.
- **Persistent files are `OperatorOnly`** (gem-agent ADR-0072 §1.4) —
  `persistentTarget` makes `.git/` writes Block and writes to
  `AGENTS.md` / `AGENT.md` / `CLAUDE.md` / `GEMINI.md` / `.mcp.json` /
  `.nagent.toml` / `.gem-agent.toml` / `.lagent.toml` / `.claude/` Review with `Verdict.OperatorOnly`,
  which `decideAuto` honours exactly like the memory exclusion: the
  model tier is never consulted. It applies to the file tools and to
  shell redirects; do not "optimise" it back to Safe for the org's own
  AGENTS.md edits — one prompt is the price of the evaluator not being
  the proposer. The older runtimes' `.gem-agent.toml` and `.lagent.toml`
  are on the list (they may open the same projects, and every runtime
  protects the others' files — design §3.4) but not in
  `trustpin.ConfigNames`: nagent never reads them (design §4.4), so
  there is nothing for a pin to guard.
- **The file-search child runs no pre-tool hook and no per-tool policy**
  (gem-agent ADR-0072 §3, gem-agent ADR-0113) — its subset is read-only and `searchDenyGate`
  refuses mutation; an org guard or an `always` keyed on reads does not see
  the child's. The one place these do not apply; a change needs an ADR.
- **The approval and ask dialogs wrap to the box** (gem-agent ADR-0072 §2.7) —
  detail, purpose and reason go through `ansi.Hardwrap` at
  `width-6` before the line budget, and the extra rows the purpose and
  reason take come out of the detail budget; the ask dialog budgets
  its option rows and discloses cuts. `clipLines` is the last resort,
  never the wrap.
- **`session_start` on `/clear` has source `clear`** (gem-agent ADR-0072 §2.5) —
  gem-agent ADR-0071 §4 wrote `startup` and shipped that way; the template, the
  reference and Claude Code say `clear`.
- **The declared `nagent_purpose` is displayed and nothing else** (gem-agent ADR-0047) —
  `internal/agent/purpose.go` injects the argument into every `Mutating`
  tool's advertised schema and strips it again before `Run`, before the
  risk-evaluation payload, and out of the loop signature. It is written by
  the party being judged, so it must never reach a gate: if a future
  change wants to "use the stated intent" for a decision, that is the
  evaluator-is-the-proposer failure with a friendlier name. Scope stays
  the static `Mutating` flag — keying it to the live policy would change
  the advertised schema mid-session and re-warm the implicit cache.
- **Memory writes never auto-approve, and the prompt says when to save**
  (gem-agent ADR-0020 §5–6) — `save_memory`/`delete_memory` are excluded from the
  model tier in `decideAuto`: the evaluator is the same party that
  proposed the write, so it cannot be the defence against a poisoned
  tool result talking the agent into remembering an instruction. The
  memory prompt carries an explicit trigger (work finishes → did I learn
  something that would have saved work at the start → save without being
  asked); before it existed the model proposed a memory 0 times in 39
  sessions. When editing that prompt, keep the positive case at least as
  concrete and as long as the prohibitions — a test enforces it.
- **internal/diagram is a view-layer rewrite, and the model is told
  nothing about it** (gem-agent ADR-0063, superseding gem-agent ADR-0043's tool). The TUI's
  `renderReply` calls `diagram.Split` on completed segments: a
  mermaid fence the engine draws becomes box art in place, one it
  refuses stays source with a one-line reader-facing note, unsupported
  types pass silently. There is no width or height gate — overflow wraps
  at the terminal and loses nothing (measured). Do not add diagram
  wording to the system prompt or a diagram tool to the registry: both
  the fence prohibition and a format instruction were measured steering
  the model into hand-drawn box art (gem-agent ADR-0063 context). The transcript
  keeps the model's source verbatim.
- **Where images draw, a fence is a picture, never art** (gem-agent ADR-0092).
  `diagram.Split(text, pic)` offers every fence to the Picture as written;
  a refusal is source + note — no fallback to art
  (B4). The TUI's `renderReply` returns `[]Segment`; a picture segment
  carries its source, so `pictureSegments` shows source + note when the
  payload cannot be built (a silent `drawImage`-style refusal would lose
  both). The box is `termimg.DiagramBox` (1 em = 1 line, width from the
  aspect of the cell read by `termimg.CellSize`, an ioctl — never a query);
  tall pictures are not shrunk (operator's decision); on kitty only they are
  drawn in bands of at most half the screen (`termimg.Bands`): kitty clips a
  picture taller than the screen, while bands on iTerm2 showed seams and a
  missing corner (both measured). The font is read in
  cmd (`diagramPicture`), only when images draw; a bad `[tui.diagram]`
  is a banner warning, never a refusal to start. Rendering runs in
  `takeLive` on the update path, under `recover` in `drawPicture`.
- **Box art is mermaid-render's, and nothing here second-guesses it**
  (gem-agent ADR-0095, superseding gem-agent ADR-0042's table and guards). `render` parses
  the fence as written and calls `raster.RenderText` with the TUI's own
  cell measure (`ansi.StringWidth` per rune), so the art's columns and the
  screen agree; the engine checks every render on its grid and refuses a
  fault. Do not add a rewrite, a guard or a per-construct blacklist here:
  a diagram that draws wrong is an engine defect, fixed in mermaid-render
  with a test there. The engine runs under `recover` in `render`, on the
  update path. The rewrite runs inside the TUI renderer only — never in
  the plain REPL or one-shot, whose stdout is verbatim model text; art
  goes through `inertArt` and past glamour.
- **The live region expands tabs too** (review round 3) — `ansi.Truncate`
  counts `\t` as zero cells while the terminal advances to the next stop,
  so a tab-indented code line passed the width clip and soft-wrapped the
  managed view. `liveView` runs `expandTabs` before `clipLines`; keep it.
- **`toolRunning` is bounded by ToolCall…ToolDone, never by chunks** — during
  a tool the only streams are side-calls (risk/progress review); clearing
  on a chunk mis-attributed their thoughts to the main model.
  The agent emits OnToolDone after every call; the TUI clears it on that.
  Set the flag AFTER `beginTurnStats()`, which resets it — the
  `/riskbook learn` path set it before and silently lost it.
- **The model tier has its own backend and model name** (gem-agent ADR-0082) —
  `a.tierBackend()` / `a.tierModel()` answer the risk evaluation, the
  progress review and the read-only watcher, and their `usage` records
  and `auto_decision.evaluator_model` carry `tierModel()`. Both resolve
  to the main backend/name while `[model].risk` and
  `[model].risk_thinking` are unset (the stored `riskBackend` /
  `riskModel` are nil/"" then — never read them directly); once either
  is set the slot is `backend.WithModel(...).WithThinking(...)`, in that
  order (`WithModel` resets the level by design), and never inherits
  `[model].thinking`. A new model-tier call site must use the accessors
  and `logUsageAs(source, a.tierModel(), …)`, or it bills and judges on
  the wrong model; a child agent (`cmd/agentsearch.go`) must be handed
  `RiskBackend`/`RiskModel` too. Compaction stays on the main backend.
- **The review's two judgments run at once** (nagent ADR-0005, design §25)
  — `decideAutoLadder` starts the aligned round on a goroutine with a
  cancellable `cut` context and the baseline on `ctx`. So every fake
  backend and every log a ladder test hands the agent is called from two
  goroutines: lock it (`mockBackend`, `rlBackend`, `capturingLog` do), and
  tell the two judgments apart by their system prompt
  (`secondJudgment`) — never by arrival order or by the payload, which a
  test plants forged headings in. A baseline that does not approve must
  cancel the aligned round, WAIT for it, and never use its answer or its
  failure; `judgeFailed` gets `ctx`, never `cut`. The `risk` usage
  records of one call land in either order, and a cut-off round writes
  `risk_cut` instead of `usage`. `RiskInOrder` (set from the review
  use's kind in `cmd/riskinorder.go`, true on kind=openai) keeps the old
  order; the file-search child never auto-approves and is not handed it.
  `make check` runs the package under `-race` (`make race`); the
  mutations of design §25.9 are each caught by `riskconcurrent_test.go`.
- **The main backend's thinking level is a live dial** (gem-agent ADR-0098) —
  `Vertex.thinking` is a `*atomic.Pointer`, read once per `ChatStream`
  (request and 400 hint use that one reading). `WithModel` and
  `WithThinking` MUST give their copy a fresh dial (`newThinking`): the
  struct copy `out := *v` would otherwise share the pointer and move every
  slot with `/thinking`. Read the live level with `backend.Thinking()`,
  never `cfg.Model.Thinking` (that is the startup value, kept for the
  /settings source column). `TestSetThinkingIsSafeForConcurrentUse` only
  proves anything under `go test -race` — `make test` does not pass it,
  so run the llm package with `-race` after touching the dial. Both slash
  surfaces share one `reloads` value; add a closure there, not per site.
- **A config file that is named must exist** (design §22) —
  `config.NamedPath`, reached through `configPath` in `cmd` by both
  commands that take `--config` (the root command and `nagent trust`)
  and by both of a worker's children. The loader itself still reads a
  missing path as an empty file: that is how the default location is
  read, where the environment alone may be the whole configuration. A
  new flag, command or spec field that takes a config path goes through
  `configPath`; passing the value straight to `config.Load*` brings the
  silent start back — and an empty value, which means "the default one",
  reads no file at all there: the worker's evaluation child stopped on
  "no backend profile" from v0.6.0 until this was found. A worker's spec
  names no configuration (`RunbookDispatcher.Config` is unset in
  `cmd/worker.go`), and the tests' `asTheWorkerWrites` leaves it empty
  for that reason: do not fill it in. The commands' entry refuses
  `--config ""` (`emptyFlag`, design §24). `nagent trust` asks the file two
  things through `config.ReadFileTrust` (is the project listed, is
  content compared), which decodes the file alone and returns its
  error: do not go back to `config.Load*` there and drop the error — a
  start reads the model settings file too, so a fault there fails the
  whole load, and the list was silently lost with it (it answers the
  same with `models/` missing or broken; a test holds that). A setting that changes what a start does with the trusted files is
  read there too, or the command describes a start that does not happen
  (`pin_trusted_files`).
- **A thinking level is a word in one list** (gem-agent ADR-0118) —
  `backend.ThinkingLevels()` (`config.ThinkingLevels()` passes it on),
  the words every kind takes. The predicate every key, the flag and
  `/thinking` use, the three startup errors, and the /settings cycle read
  the words of the profile's kind, built from it in one function (below).
  Three places still spell the word by
  hand: `llm.ThinkingLevel` (the wire value), the usage and /help lines
  in `uitext` (en and ja), and the `--thinking` flag's help in
  `cmd/root.go`; `TestEveryLevelIsSpelledWhereverItIsRead` fails until
  they do. **The words of one kind come from `backend.ThinkingWords(kind)`**
  (design §21.3): the common ones, and on kind=openai `none` below and
  `max` above them. Never rebuild that list where it is read — the
  configuration error, the `/thinking` and /settings choices and the
  importer's "not carried" line each call it, and each has a test that reads its text for `max`. A
  kind=openai-only word (`backend.OpenAIOnlyThinking`) has no Vertex wire
  value and is not in the /help line; the same test asks for it in the
  flag's help and the usage line only. No test
  holds the documents that list the words — `config.example.toml`,
  configuration.md and interface.md (en and ja) — or the live test's
  default list; grep for the last word in the list when adding one. `xhigh`
  has no SDK constant: `thinkingLevelXHigh` spells the wire string, and
  `TestXHighReachesTheWire` holds it. Which model takes a level is never
  decided here — no table of models; the API refuses and the 400 hint
  names the way back. `internal/llm/levels_live_test.go` measures what a
  model accepts, `levelswitch_live_test.go` a switch between two levels.
- **Registered is not declared under `[mcp].advertise = "on-request"`**
  (gem-agent ADR-0083; design §18) — no MCP tool is declared: the model
  reads a tool's form as text and calls it through `mcp_call`.
  `cmd/mcpadvertise.go` owns the loaded and withheld sets. Declaring and
  accepting are SEPARATE predicates: `Options.Declare` (`toolDefs`; the
  built-ins only, never looking at loads, so the declarations do not
  change by a byte in a session) and `Options.Callable` (dispatch; a
  refusal carries its own text and is recorded as `tool_not_advertised`).
  `Options.Route` (`routeMCPCall`, `cmd/mcpcall.go`) resolves `mcp_call` in
  the per-call loop after the argument cut and before `OnToolCall`:
  everything after it — display, hooks, the ceiling, approval, risk,
  `execCall`, records, telemetry — sees the real name. The one exception
  is the tool message: its `ToolName` stays `mcp_call` (Vertex answers a
  function under its call's name) and `RoutedTo` holds the real name. An
  unresolved `mcp_call` is answered in the loop (`mcp_call_unresolved`)
  and runs nothing. The purpose argument is mcp_call's: the strip table
  covers every registered gated tool, loaded or not. Writing forms and
  routing read `tools.Tool.MCP` (`MCPOrigin`), never a split of the
  registered name; the server matches only by its exact configured name.
  A load is never applied inside a tool's `Run` — that goroutine may be
  abandoned (gem-agent ADR-0065) — it is staged under `tools.CallID(ctx)`
  and committed by `Options.AfterTool` on the loop's goroutine; under
  on-request `AfterTool` returns false (nothing to re-declare).
  `find_tools` (the librarian, `cmd/librarian.go`) and `mcp_load` stage;
  `/mcp load` and a resume replay apply directly, between turns. The forms
  shown from the start sit in the system prompt inside a per-session tag
  (`liveSession.formsTag`), with `{{DATA_TAG}}` defused. Under `"all"` all
  four options are nil and `mcp_call` is not registered: do not route
  anything through the advertiser unless `cfg.MCP.OnRequest()`. A worker's
  child always runs under `"all"`.
- **The shell's environment is `laneEnv`, and toolchain caches live in the
  scratch** (gem-agent ADR-0084) — `toolchainCacheEnv` renders the operator's table
  `[sandbox].scratch_caches` (`config.SandboxConfig.Caches()`; shipped row
  `GOCACHE = "go-build"`) as variables pointed under the read lane's
  scratch. Do not add a toolchain in code: it is a row in the table. The
  read lane's directory (the row's name, in the scratch) and the approved
  lanes' (the same name in `sandbox.Spec.ApprovedCacheRoot`, the session's
  `approved-cache/<id>` beside `work/`) are separate, and neither is the operator's
  `~/Library/Caches`: the read lane runs unasked and a shared
  content-addressed cache is a poisoning route into whatever consumes it
  next. The approved root must stay outside the work directory (the file
  tools write there as Safe) and outside any shared temporary root (every
  session's approved lanes write those) (gem-agent ADR-0109). `validateScratchCaches` refuses the loader variables and the ones
  `laneEnv` decides; the table is global config only (the project file's
  struct has no `[sandbox]`). **The operator's environment is not
  filtered** (gem-agent ADR-0087) — no lane, no MCP server, no hook gets a
  scrubbed environment, because which variable a program needs is not
  answerable here; the withdrawn scrub covered one child of six and
  passed `OPENAI_KEY` while catching `NPM_TOKEN`. What every child
  loses is the runtime's own namespace: `sandbox.ChildEnv` removes
  `sandbox.runtimeOwnEnv` and keeps `sandbox.childExportEnv` (the
  three `workdir` / `session` constants). The two halves partition
  `NAGENT_`, and `internal/archtest`
  `TestRuntimeEnvNamespaceIsPartitioned` fails on a `NAGENT_` literal
  in neither half or a listed name the tree no longer uses — so a later
  `NAGENT_API_KEY` cannot reach a child, and nothing has to recognise
  the word `key`. Apply `ChildEnv` at any new spawn site. The
  prompt says compile/vet/test are read-lane work; keep the prompt, the
  `shell_exec` description and this fact in agreement. A one-shot run
  passes `Options.Unattended`, and denial text comes from
  `a.deniedText()` / `a.deniedWithReason()` / `a.ceilingRefused()` — do
  not add a refusal string that tells an unattended model to "ask the
  user", and do not route it to the write tools, which are exactly what
  a plain `-p` run denies (`unattendedRoute` is the one closing line).
- **One model call is one request** (gem-agent ADR-0117) — every
  `genai.GenerateContentConfig` in `internal/llm` sets
  `AutomaticContinuation: oneRequest()`; a source test fails one that does
  not. The SDK's default (v1.74.0 on) re-sends a request on a continuation
  token and sums the usage, which would break the usage record, the retry
  record and the compaction trigger at once.
- **Updating the SDK: probe both versions, do not read for defaults.** The
  v1.71.0 → v1.77.0 update compiled and passed every test unchanged and
  carried two behaviour changes — one a new default under Features, one
  under Bug Fixes (an error sent as a stream event is now raised). Run the
  same local endpoint against the old and the new tree for every shape of
  response the runtime handles (`internal/llm/onerequest_test.go` holds
  the cases found so far), and pin what the SDK now does with an offline
  test: it is the dependency's behaviour, and nothing else will notice it
  change back. The SDK's stream reader runs inside `ChatStream`'s loop;
  the recover there is what stands between its panics and the terminal.
- **`make package` runs `make vuln` first** (govulncheck). It is not in
  `make check` — it needs the network and its database moves under an
  unchanged tree. `go.mod`'s `go` line is the floor for the standard
  library that carries the Vertex connection (this runtime's own
  transport, gem-agent ADR-0100, uses the standard library's HTTP/2, not
  `x/net`'s): raise it when an advisory there is fixed in a newer Go.
- **Every model call names its source, and every retry loop reports**
  (gem-agent ADR-0116) — a `model_retry` record carries `source` from the call
  site's `llm.WithSource(ctx, session.UsageX)`; `archtest` fails a
  `ChatStream` call without it. A new retry loop in `internal/llm` must
  call `retried` before it waits, and a new way of copying a `Vertex`
  must keep `retries` (the copies share one recorder on purpose, unlike
  the observer and the thinking dial). Nothing of the endpoint's message
  goes into the record: status code and status token only. The recorder
  is installed by one line of `cmd/root.go`, pinned by
  `TestRetryRecorderIsWired`.
- **Every model call must leave a `usage` record** (gem-agent ADR-0057) — the API
  reports tokens and never money, so cost is reconstructed from the
  transcript; a new backend call site that skips `logUsage` (agent side)
  or `logUsage(log, source, model, usage)` (cmd side) silently un-prices
  every session that uses it. Tokens live in the `usage` record and
  NOWHERE else: descriptive records carrying them too is a
  double-counting bug. Thoughts are a separate bucket from output (and
  bill as output), cached is a share of prompt, `tool_prompt` is the
  built-in tool results fed back as input (non-zero only on the web
  side calls; gem-agent ADR-0066), and `total` is the API's own checksum —
  `prompt + output + thoughts + tool_prompt`. The SDK defines total as
  the sum of FOUR counts; gem-agent ADR-0057's three-term probe missed the fourth
  because the main loop never enables a provider tool. `tool_prompt` is
  written always, zero included — a missing key is how an aggregator
  tells a pre-0066 record from a measured zero; do not add `omitempty`.
  `cache_write` (design §21.4) follows the same rule: it is what a
  kind=openai destination says the call wrote to its prompt cache, read
  from `prompt_tokens_details.cache_write_tokens` and kept as it came —
  not an addend of the checksum, never corrected against `prompt`.
- **Token counts are copied in four functions and nowhere else**
  (design §21.4) — `llm.Response.Usage()` and `llm.Usage.Add` in
  `internal/llm`, `session.UsageRecord`'s `SetTokens` and `Tokens`.
  One more names the counts: `sideUsage` (`internal/llm/web.go`) reads
  Vertex AI's own usage metadata, which has no `Response` to copy from.
  Seven places once named the counts one by one, and a count added to
  `llm.Usage` had to find all seven; since every count is written always,
  the one that missed wrote a zero nobody measured.
  `agent.UsageStats` embeds `llm.Usage` as the main loop's running total
  and grows by `Add`. `TestTokenCountsAreCopiedInOnePlaceEach` reads the
  source of `cmd`, `internal` and `main.go` and fails, outside those
  functions, on an assignment to a field named as a count (`=`, `+=`, a
  tuple, `++`) and on a literal of either type that names a count or
  lists them by position; `TestHandCopiesSeesEveryShape` holds it to
  each shape. It reads syntax, not types: another type's field that
  shares a count's name needs an exemption by function, with its reason
  (`intake.Tally` has one). Three reflection tests walk `llm.Usage`'s
  fields so that a new count left out of any of the functions fails. To
  add a count: the field in `llm.Usage` and `session.UsageRecord`, the
  four functions (`sideUsage` too if Vertex AI reports it), the read in
  the backend, the telemetry attribute.
- **A silent stream is not a dead stream** (gem-agent ADR-0056, gem-agent ADR-0100) — the wire
  carries nothing while the model composes a function call (one whole
  part: 40s for 21KB) or the server reads a long context (79–205s
  measured on live connections). Nothing in the content tells these from
  a dead connection, but the connection itself does: `llm/transport.go`
  owns an HTTP/2 health check (ping after 31s without a frame, 15s to
  answer) that fails the stream as `ErrConnectionLost`, which the agent
  says in the operator's words. So the TUI never warns about silence —
  do not bring back a seconds threshold, and do not put the supplier's
  reasons on screen (rejected on review; they go in ADRs). Keep the
  client construction in `NewVertex`: left to genai, the health check is
  a dependency's undocumented default. The SDK prints a failed stream
  with `log.Printf`; under the TUI `quietStdLog` sends the standard
  logger to the session log (`library_log` records) so that line cannot
  draw over the screen. The file-search child's lost connection goes to
  the main model as the transport's text, never as the operator's
  advice.
- **The running status line must keep `(Ctrl+C interrupts)` at 80 columns**
  — it is clipped per line, so anything appended to it eats the way out;
  a test pins it in both languages.
- **A model-authored agent input must set `NoMentions`** — the @ grammar's
  out-of-project grants assume operator-typed input; the file-search child
  is the one such input today, and any future delegate must opt out too.
- **Scrollback lines have the SAME width rule** — "a wrapped Println is
  harmless" was wrong: bubbletea prints queued message lines verbatim
  (no truncation, and no EraseLineRight at or beyond the width), so one
  over-wide ⚙ tool line desynced the cursor accounting and leaked the
  frame's thought/status rows into scrollback (v0.34.1). emit()
  hard-wraps everything through wrapForScrollback (wraps, never
  truncates — tool details are evidence); every print must keep going
  through emit.
- **Never query the terminal after Bubble Tea starts** — OSC queries
  (glamour WithAutoStyle, termenv/lipgloss HasDarkBackground) get their
  "rgb:..." reply delivered as phantom keystrokes once raw mode owns
  stdin. Theme is detected once in cmd before the program runs; renderer
  rebuilds go through a factory that never touches the terminal
  (TestResizeNeverQueriesTerminal). Note: expect-based pty E2E cannot
  catch this class — expect answers no OSC queries; only real terminals do.
- **An edit that shifts a cited line: `scripts/remap-adr-citations.py`**, not a
  hand repair. The ADRs cite code as `file.go:NNN` and
  `TestADRFileCitationsResolve` fails when a cited line moves — but only when it
  lands on a line without one of its paragraph's identifiers, so fixing the one
  it names can leave others pointing at the wrong line and passing. The script
  maps every citation into every file changed since a base ref (default `HEAD`)
  by diffing the two texts; run it before committing a change that adds or
  removes lines in a cited file.
- **`/show` takes a path, not a reference** — `mention.Image`, never
  `mention.Expand("@"+path)`. The `@` grammar finds references in running
  text and ends one at the first space; `/show Screenshot 2026-09-21 at
  10.00.00.png` looked for "Screenshot". `UnquotePath` accepts what a
  terminal delivers (quotes, backslash-escaped spaces from a dragged file).
  `showslash_test.go` hands the slash handler a fake `show`, so it could
  only ever prove the layer above the defect; `showpath_test.go` runs the
  real `newShowPath`.
- **A waiting dialog's notice (gem-agent ADR-0104) lives in `internal/tui/notify.go`**
  — every dialog opening (`ApprovalRequest`, `AskRequest`) bumps
  `noticeGen` and schedules a `noticeCheck` every `NoticeQuiet`; a
  `tea.KeyMsg` while a dialog is open moves `noticeKeyAt`, so the next check
  passes (it does not restart a timer — Claude Code was measured to work
  this way). The bytes come from `tui.Notice([tui].notify)` and are written
  by `noticeWriter` (`cmd/notice.go`, nil for `"off"`) through `SweepWriter.Inject`, between two renderer
  flushes, from a `tea.Cmd` — never from `View()`, which repaints, and never
  through the plain REPL's inert streams, which strip BEL. `"off"` passes
  no notifier, and then nothing is scheduled. The model's `now` is the
  test clock (`notify_test.go`).
- **An image's box is the screen, capped at the picture (gem-agent ADR-0103)** —
  `termimg.BoxFor` takes the terminal's width less one, `maxImageRows`
  (the screen above the frame as `frameRows` measures it — `viewContent`,
  never `view`, which writes the hold), and the cell `termimg.CellSize`
  read; the box never exceeds the picture at one pixel per reported pixel.
  Changing line counts in `internal/tui/model.go` above a line an ADR cites
  fails `TestADRFileCitationsResolve` — gem-agent ADR-0089 cites model.go by line.
- **What `show_image` promises is what `termimg` decodes** — `termimg.Formats`
  sits beside the decoder imports, `tools.ShowImageFormats` repeats it
  (tools cannot import the drawing package) and
  `TestShowImagePromisesWhatTheScreenDraws` holds them equal. The description
  once carried `view_image`'s list — what the MODEL can read — so WebP, GIF
  and HEIC were accepted, read and then always refused at the draw.
- **kitty gets PNG, whatever arrived.** `f=100` is the protocol's PNG and it
  has no JPEG format, while `Measure` admits JPEG. A JPEG sent as `f=100`
  drew nothing on kitty (the operator, 2026-09-22; after the fix lagent, whose
  termimg is this file, drew one there — nagent itself was not run on kitty), `q=2` hid the rejection,
  and `emitSegments` credited rows the terminal never used — gem-agent ADR-0089's
  failure. `kittyPNG` passes a PNG through and decodes anything else,
  scales it down to what the box can show (`kittyPxPerCol` /
  `kittyPxPerRow`, generous so the terminal still scales down) and
  re-encodes it as PNG; a picture it cannot decode gets no payload. iTerm2's
  `File=` names no format and draws JPEG itself, so that path sends the
  bytes as they are. Adding a decoder to `measure.go` means a new format
  reaches `kittyPNG` — it converts anything `image.Decode` can read.
- **An MCP time budget is stated once, by the work that owns it** —
  `WithBudget` in `internal/mcp/client.go`. The start (spawn and the module's
  `Open`) runs under `mcp.startup_timeout_sec`, an ordinary call under
  `mcp.call_timeout_sec`; each request takes the budget its context already
  states instead of layering `c.timeout` on top. Layered, a startup budget longer than the
  call budget was silently cut at the call's, and every timeout — the
  handshake's included — was reported as `c.timeout`, sending the operator to
  the wrong setting. Error text names `budgetOf(ctx)`. Listing servers at
  start-up runs in parallel into an index-addressed slice; attaching stays
  serial, in configured order, so the tool list is deterministic.
- **A terminal query leaves no reader behind** — read the reply on the
  calling goroutine, every wait bounded by `select(2)` (`waitReadable` /
  `readReady` in `internal/termimg`; `poll` does not work on macOS's
  `/dev/tty`), and read until the LAST thing the query asked for has
  answered. The image probe first read from a goroutine and returned on the
  verdict: `/dev/tty` is a blocking descriptor on macOS, `Close` does not
  wake a read already in it, and the stale reader took the terminal's next
  input — the OSC 11 reply `theme = "auto"` was waiting for, or the
  operator's first key (measured on Apple Terminal, gem-agent ADR-0089 §7). It also
  hid that the parser never read the DA1 reply. Only a real terminal or a
  pseudo-terminal test sees this; `askkitty_darwin_test.go` holds the
  property, and fails on the first implementation.
- **The transcript is the resume format** (gem-agent ADR-0005) — `llm.Message`'s JSON
  tags are a persisted schema, not decoration, and every history append
  goes through `appendMessage` so the conversation and the transcript
  cannot drift. Clipping a `message` record would silently amputate a
  resumed session; clip diagnostic records instead. Bump
  `session.SchemaVersion` on a breaking change.
- **Resume replays thought signatures across processes** — verified live
  (2026-08-19). That is why resume refuses a different model and a
  different project directory rather than warning: the failure would be a
  400 after the operator believed they were back at work.
- **A compaction cut must never land on a tool result** (gem-agent ADR-0006) —
  Gemini requires every function call to be paired with its response in
  one request. Cutting only at user messages looks safer but cannot
  compact a long agent loop, which contains exactly one user message.
- **Compaction fails safe** — on any summariser error the history is left
  untouched and the turn continues; auto-compaction switches itself off
  after two failures rather than paying for a failing call every round.
- **Auto-compaction needs the context window, and the window resolves
  asynchronously** — `resolveWindow` must run in *every* mode. It
  originally ran only on the interactive paths, so one-shot never knew
  the window and compaction silently never fired (measured, not reasoned).
- **A new docs file needs its mirror in the same commit** — `make check`
  runs `scripts/docs-mirror-check.sh`, because a missing translation is
  invisible in review: it looks exactly like a document nobody has
  written yet.
- **The drill runbook is executable, and its steps were wrong until they
  were run.** Two of them tested nothing (a question the injected
  instruction files already answered; a containment check the model could
  satisfy by politely declining). When editing
  `docs/*/reference/drill*.md`, run the step you changed.
- **Keys during a running turn are not "ignored"** (gem-agent ADR-0007) — the input
  box stays live, Enter queues one message, and it auto-sends only when
  the turn finished cleanly; on error or interrupt it is handed back
  unsent. Ctrl+C stays the unconditional interrupt while running, and the
  approval dialog still owns every key while it is open.
- **Two renderings of a call, on purpose** (gem-agent ADR-0112): `Describe` /
  `CallDetail` are clipped one-liners for events and records;
  `approvalDetail` / `FullCallDetail` are the whole call, for the gates.
  Never pass a clipped detail to a question the operator answers.
- **`session.ShellContextPrefix` is shared on purpose** — the `!` shell
  context message is injected as a user-role message (the command as text,
  its output as a data attachment, gem-agent ADR-0111), and the session
  listing needs to tell it from something the operator typed. Sniffing
  for the sentence in two places would drift.
- **A project file may tighten the gate, never loosen it unless trusted**
  (gem-agent ADR-0008) — `<project>/.nagent.toml` carries `[approval.tools]` and
  nothing else, and a `"never"` entry is dropped (loudly) unless the
  project path is in `[approval].trusted_projects`. A checked-out
  repository must not be able to disarm the approval gate. When touching
  `internal/policy`, keep that direction rule and the bare-`"*"`
  rejection; both have tests that state why.
- **`"never"` never lifts the rule tier's Block floor** — otherwise
  `shell_exec = "never"` would mean "run anything unattended". The model
  tier *is* skipped under both `never` and `always`: the operator has
  already decided, and paying for a model round could answer it
  differently.
- **One-shot approval has exactly two openings** (gem-agent ADR-0053):
  `effectiveAuto` in `cmd/root.go` is the single derivation of the auto
  state — config never arms `-p`, only `--auto` does, and telemetry
  reads the same value. `--allow` entries compile into the normal
  policy build (global scope, flag precedence) — never add a parallel
  bypass, or the floors (Block, project tighten, hooks, bare-`"*"`)
  stop applying to it. `denyGate` must keep printing the reason it is
  handed. Live-testing a mutating tool in `-p` is now
  `--allow <tool>`, which beats editing a policy file.
- **Piped stdin is data, never instruction** (gem-agent ADR-0055): one-shot
  stdin arrives via `Agent.AttachData` as a nonce-wrapped attachment.
  Never concatenate it into the `-p` prompt or `turnInput` — that
  channel is trusted by the risk evaluator (gem-agent ADR-0038/0054) precisely
  because an injection attacker cannot write it, and a pipe is
  attacker-writable by definition (the triggering example piped a
  fetched HTTP response). `attachdata_test.go` pins the boundary.
- **The settings panel never writes `config.toml`** (gem-agent ADR-0009) — the TOML
  encoder does not preserve comments, and that file is hand-written with
  well over a hundred lines of them (`config.example.toml`; the count is not
  written here because a count written here goes stale). Persisted policy goes to the machine-owned
  `policy.toml`, which wins collisions so a UI change is never silently
  overridden, and every row shows which file decided it.
- **`cmd.settingsStore` owns the merge; `internal/tui` only renders.**
  Apply returns the refreshed data, so the panel shows what was stored
  rather than what the keypress asked for, and `SetPolicy` hands the
  result to the running agent in the same step — panel and agent cannot
  disagree.
- **Anything the agent reads per tool call and the UI writes needs the
  mutex** — policy, auto-approve, auto-compact all crossed that line when
  the panel arrived (`go test -race` covers it).
- **A failed MCP call is a typed `tools.RemoteError`, never a string**
  (gem-agent ADR-0075) — the adapter maps the server's `isError` result, the
  server's JSON-RPC error (an `*mcp.RPCError` inside `*mcp.CallError`)
  and a transport cause to three kinds, and carries `Sent` — whether
  the call's arguments were written to the server; an `RPCError` from a
  call that was never sent is the server refusing to start, not a
  rejection of the call. The executor reads the kind with `errors.As`,
  renders the provenance, and counts identical texts per tool per turn
  (`remoteFault`); the note has a variant for calls that never left.
  `llm.Message.RuntimeNote` and
  `Denial` are the two provenance fields the wrap trusts — set only in
  `Agent.rounds` (the round loop `Run` and `RunNotices` share);
  `TestProvenanceFieldsAreSetOnce` fails anywhere else.
  The note names the registry tool name, not the server's.
- **`load_skill` is the only tool whose results skip the nonce wrap**
  (gem-agent ADR-0010) — skill bodies are operator-installed instructions, same
  trust tier as AGENTS.md. The exemption is safe only because
  `Skill.Body`/`Skill.File` confine reads to discovered skill
  directories (symlinks resolved and re-checked). Any change that widens
  where `load_skill` can read, or adds another tool to
  `agent.Options.InstructionTools`, must revisit gem-agent ADR-0010 first.
- **`SKILL.md` frontmatter is someone else's schema** — parse the keys
  we use, ignore the rest (`allowed-tools` deliberately so: honouring a
  foreign permission grant would bypass gem-agent ADR-0004/0008). Never write to
  skill directories.
- **A loaded skill names its directory in Claude Code's words**
  (gem-agent ADR-0070 §1) — `skills.BaseDirLine` renders
  `Base directory for this skill: <dir>` at the top of the
  `load_skill(name)` result and the `/skill` turn. SKILL.md files are
  written against that exact sentence (`SKILL_DIR/scripts/…`); keep the
  wording, and keep it out of the system-prompt line (the location
  belongs with the body). Without it a global skill's scripts are
  reachable by no path the model knows, and it went looking with
  `find /` (session 20260904-225330).
- **The rule tier and the sandbox share one list of writable scratch
  roots** (gem-agent ADR-0070 §2) — `sandbox.ScratchDirs()` (`TMPDIR`,
  `/private/tmp`, `/dev`). Never add a directory to the profile in
  `buildExecFn` or a root in `internal/risk` separately; the redirect
  rule's reason must be what Seatbelt will do. `/dev/null` and `2>&1`
  redirects do not cost a command its Safe verdict.
- **Read-only is not harmless** (gem-agent ADR-0070 §3) — reads are
  `(allow default)` under the profile, so a tree walk (`find`, `fd`,
  `du`, `rg`, recursive `grep`) from `/`, `~`, or an absolute path
  outside the roots is Review, never Safe. Not Block: nothing is
  destroyed; Block stays the floor for the irreversible.
- **The session allowlist sits below the Block floor (gem-agent ADR-0021)** —
  `Approver.Approve` carries `mustPrompt`, set by the agent for
  Block-tier calls and always-policy tools; both gates skip their
  allowlist when it is set. Removing that flag, or consulting the
  allowlist before the risk verdict, reopens the measured hole where
  one 'a' on a benign call waved every later `sudo`/`rm -rf` through.
- **The transcript loader is line-based and tolerant (gem-agent ADR-0021)** —
  corrupt lines are skipped with a reported count, never treated as
  EOF; a compaction record after skipped lines refuses; `/clear` is a
  recorded event replayed on load. Every history mutation needs a
  matching record kind — Reset was the one that did not, and cleared
  conversations resurrected.
- **Policy resolves scope before specificity (gem-agent ADR-0021)** — project
  rules beat global rules for the tools they match; sorting one merged
  list by specificity broke "a project may tighten freely".
- **The first-run trust gate covers everything a project provides
  (gem-agent ADR-0023)** — instruction files, `.mcp.json`, and `.claude/skills`
  load only for trusted projects (persisted in policy.toml `trust`).
  Adding a new project-provided input channel means adding it to
  `probeProject` and gating its load — a channel outside the gate is
  the false-comfort hole the ADR exists to close. Broad roots (/, home,
  ancestors of home) confirm interactively and refuse non-interactively.
- **Sessions are per-project; legacy flat files are read in place
  (gem-agent ADR-0022)** — Open/Reopen/Find take projectDir, new transcripts go
  under `sessions/projects/<escaped>/`, and flat pre-0.18 files must
  keep listing and resuming where they are. Do not add migration code
  that moves them without revisiting gem-agent ADR-0022 (the operator explicitly
  chose zero file motion). E2E and drills set `NAGENT_STATE_DIR` to a
  scratch tree — never run destructive tests against the real state
  root.
- **Memory writes are the trust boundary (gem-agent ADR-0020)** — `save_memory` /
  `delete_memory` stay Mutating and `risk.Classify` keeps them at
  Review, never Safe: a persisted memory reappears in every later
  session's prompt, so it is a persistence vector for injected
  instructions. The injected section is framed as agent-recorded
  background, not instructions; do not promote it to the AGENTS.md trust
  tier. Memory lives under `~/.local/state/nagent/memory/` — never in
  the project tree, and the lossy path-escape is guarded by the
  `.project` marker (a mismatch skips the directory; misattribution
  would be worse than not loading).
- **A `/settings` MCP toggle reconnects ONE server** (`reconnectMCPServer`,
  cmd/mcp.go): the store's `reloadMCP(server)` removes exactly the
  registry names that server's attach recorded (`inv.registered` — not
  by prefix: `foo__bar` shares `foo`'s prefix, and a long name is
  truncated past it), then re-lists a running client (no respawn),
  closes one that is now excluded, or starts one that is now allowed —
  and re-runs the stale-entry check against the whole inventory.
  `mcpInventory` therefore carries what a single reconnect needs from the
  files (`configs`, `configured`, `complete`, `summary`, `registered`). The whole-set
  path (`reconnectMCP`) is `/mcp reload` and `/clear` only. Reconnecting
  everything on a toggle respawned 25 processes inside the Bubble Tea
  update loop; the keys typed meanwhile queued behind it (field report,
  post-v0.72.0).
- **The footer's `ctx`/`cache` gauge is a mirror.** It follows each
  round's `Usage` message and is reset on the `/clear` command word in
  `internal/tui/model.go` — the shared slash handler empties the
  conversation but cannot see the model (the same shape as the `/auto`
  marker). A new slash command that empties the conversation must reset
  it the same way; a third such case is the signal to make the handler
  declare its effect instead of matching command words.
