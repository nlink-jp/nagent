# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.20.1] - 2027-01-01

### Changed

- A model settings file's name that cannot be used (`muse-glimmer-1.5`,
  `my_model`) is refused with the characters that cannot be used and a name
  that would do (`muse-glimmer-1-5`), at the start, in `/model` and in
  `nagent migrate`. Which names may be used has not changed.
- The Japanese messages and the Japanese user documentation (README, manual,
  references, migration guide) say things in the words Japanese readers use:
  established loanwords in place of forced translations, and plain sentences
  in place of figures of speech. A script that matches the Japanese text of a
  message needs its pattern updated.
- Messages in both languages say what to do next where they did not: a
  changed file that affects later sessions, a runbook set that does not load,
  the round limit, a wrong session or ledger ID, missing Google Cloud
  credentials.
- The README, the manual and the references no longer pack many subjects into
  one paragraph or table cell: long passages are short paragraphs, lists,
  tables and subsections, the same in both languages.

### Fixed

- The documentation, read through against the code in both languages: every
  telemetry event is in the configuration reference, in tables (six were
  missing); resuming on another model is not refused; `min_interval` counts
  from a scheduled start too; `/jobs` works during a turn; the reason codes of
  a call with inputs are listed.
- With the model server not running, nagent advised setting `context_window`.
  It now says it cannot connect, and to check the server and `base_url`.
- The worker screen in a terminal of too few rows advised editing the
  configuration file.
- A file in `models/` whose name cannot be used was left out of the
  errors that list what is there, so it looked as if nagent did not see it.
  The errors now name it and say what to rename it to.
- Release archives no longer contain the absolute paths of the machine that built
  them (`go build -trimpath`), and `make verify-release` refuses an
  archive that does.

## [0.20.0] - 2026-12-23

### Added

- `nagent worker status`, `ledger` and `ledger show` answer in JSON with
  `--json`, for a screen or a tool that shows the worker. The form is a
  promise with a version (`schema`), what is not known is `null`, and text
  nagent did not write is told apart by its form
  ([reference](docs/en/reference/worker-json.md), nagent ADR-0010, design
  §31). `status --json` reads neither the runbook set nor, while the worker
  answers, the ledger's entries, so it can be called every few seconds.
- What holds now — a tripped breaker, an unconfirmed runbook, a limit
  reached — has a code, a level (`problem`, `waiting`, `info`) and the time
  it was noticed.
- `status --json` shows the running child's tool calls: names, times and
  outcomes, the one under way among them, never an argument or a purpose.
- `nagent worker events --since <time> [--until <time>] [--json]` lists what
  the worker did, from the audit log, and says which days have no record or
  lost some of it. The worker writes `worker.day` on each day it runs, for
  this; days an earlier version ran count as without a record.
- `nagent worker ledger approve --expect <fingerprint>` approves only while
  the runbook is still the one you read, and exits with 3 when it changed.
  `ledger show` prints the fingerprint.
- `nagent worker ledger --json --state <state>` gives every entry of one
  state.

### Changed

- The `/worker` screen, and `/ledger approve --overrule` after its question,
  refuse to approve when the runbook changed since it was shown.
- `nagent worker status` gives its notices of the day's limits, of tasks
  waiting for the next day and of runs without a usage record while the
  worker is paused or a child runs too; and a runbook set that is not in use
  is one notice, not two.
- A day's count that could not be read is said to be so for the whole day.
  It was said once, and then shown as if the limit had been used.

### Documentation

- The manual (§12.6, §8.8) says how results whose provider's terms restrict
  storing them — brave-search's, under the Brave Search API terms §3(b) —
  are kept: the saved copies and the session record keep them like any other
  result, until you delete them. What stays on your side: not reusing them
  in other work, not publishing them, not training on them, and deleting the
  work directories and records that hold them when the agreement ends.

## [0.19.0] - 2026-12-19

### Added

- A conversation can move to another model settings file. `/model` shows
  the file in use and the files there are; `/model <name>` moves the
  conversation to that file — every use together, with its thinking levels
  and the tools its profiles offer — and `/model default` goes back to the
  one `config.toml` names. Before the conversation goes to a Vertex AI
  project, an attachment bucket or an OpenAI-compatible server it has not
  been sent to, nagent asks, with "do not switch" first. The conversation
  is checked against the new model's context length: automatic compaction
  shortens it before the next round, and a switch that could not be made to
  fit is refused (nagent ADR-0009, design §30).
- A transcript records where each use sends the conversation (`dest` in the
  header), the model settings file's name (`set`), and each switch
  (`model_switch`). Vertex usage records carry their `location`.
- `model.switch` telemetry event: the cause, the outcome, the file's name,
  how many destinations were asked about, and each use; never a project or
  an address.

### Changed

- A session recorded on another model is resumed instead of refused. The
  destinations it has not been sent to are asked about at the terminal
  first (`[y/N]`, default no); a resume in `-p` or with standard input that
  is not a terminal is refused while there are any. Before the first round,
  a resumed conversation that may not fit the new model's length is told.
- `nagent sessions` shows the latest main model, marked `*` after a switch.
- `/usage` counts each tool per model, and the main line names every main
  model the process used.
- In an OpenAI-compatible request, a document or bucket object in an
  earlier message — read on Vertex before a switch — is replaced by a note
  instead of failing the request.
- The size estimates that decide whether a conversation fits a window —
  and whether compaction can get it under the threshold, and how much of
  the latest turns it keeps — are corrected by the ratio of the last
  request's counted prompt tokens to its estimate. The estimate ran about
  1.4 times the count, and refused switches and compactions that would
  have fitted. A refusal now says whether the fixed part or the latest
  turns are in the way.

### Security

- `github.com/go-jose/go-jose/v4`, which the Cloud Storage client pulls in,
  goes from v4.1.4 to v4.1.6 (GO-2026-6810 to GO-2026-6813). nagent calls
  none of the affected functions; the package was linked in.

## [0.18.1] - 2026-12-18

### Fixed

- A call denied in a one-shot run (`-p`) or a worker's run now tells the
  model why: the run was started without `--auto`, the risk review did not
  approve it or was not sure enough (with the two numbers), the review
  failed, or only the operator may approve it. The model was told only that
  nobody was there to approve, so its answer could blame the network for
  what the review had refused. The reviewer's own sentence still goes to the
  `[denied: …]` line and the transcript, never to the model.
- A confidence just below the bar of 0.80 is cut to two places instead of
  rounded: 0.795 read "confidence 0.80 below 0.80".

### Documentation

- The manual shows how to write a risk rule for skills that read from the
  network, and says that `-p` needs `--auto` for the rules to be read.

## [0.18.0] - 2026-12-18

### Added

- `[background].max_alarms` (default 32, at least 1) sets how many alarms
  the model may have set at once. It was fixed at 8. `/settings` shows it.

### Changed

- `[background].notice_turns`, the turns notices may start between two of
  your messages, defaults to 200 instead of 20: with an alarm every minute, a
  wait of about 3 hours 20 minutes. With a paid model the most it is called
  while you are away grows tenfold as well; set the key to keep the old limit.
  A `config.toml` copied from an earlier `config.example.toml` has
  `notice_turns = 20` written in it and stays at 20 until you change it.
- The line shown when that limit is reached names the setting.

## [0.17.0] - 2026-12-16

### Added

- **Inputs of a call from outside** (design §29, RFP addendum K, nagent
  ADR-0008). A runbook may declare up to 8 inputs with
  `[[trigger.input]]` — `integer`, `choice`, `id`, `file` or `text` — and
  `nagent worker fire <name> --input issue=123 --input-file comment=-`
  hands them over. A value that does not fit its declaration is refused,
  by the command and by the worker. The child gets each value as data,
  wrapped apart from its instructions, and nothing is put into the body. A
  model may still follow instructions written in a `text`: where a task
  takes one, the screens that save and confirm it say so.
- Calls with other inputs wait in a queue, up to 32 for a runbook, and
  start one at a time. They wait for the next day's budget, and outlive a
  restart of the worker or the Mac; none is started twice. `pause`, `stop`
  and `nagent worker uninstall` drop them.
- `nagent worker runbooks`, the screens that save and confirm a runbook,
  and the TUI's `/worker` show what a call hands over and the line that
  calls the runbook. `nagent worker ledger show` gives an entry's inputs,
  as data. `nagent worker status` counts the calls with inputs that were
  not done in the last 24 hours, by runbook and reason, those refused at
  once left out.
- The guide to writing runbooks says when an input is for, which type to
  choose and how the body refers to it. `propose_runbook` takes
  `trigger.input`, refuses a body that leaves an input out or is written as
  if a value were put into it, and answers with the line that calls the
  runbook.
- Telemetry: `trigger.call` has `inputs` and `input_bytes` for a call with
  inputs. Names and values are in none of the worker's events.
- The manual says to add a risk rule for a runbook that changes an outside
  service: a review model on Vertex AI refused a correct call that only
  adds a label, and passed it with one line in `risk-rules.md`.

### Changed

- Every start of a called runbook is recorded before its child is started,
  and a call's file is removed once the call ends rather than a day later.

### Fixed

- A held call never started when the runbook's `every` was shorter than its
  `min_interval`: each scheduled start began the wait again. The wait now
  ends when it would have without them.
- A call whose task failed once and then succeeded on its retry was
  reported `done` with the earlier failure's reason.
- A runbook with a relative `project`, `add_dirs` or `read_dirs` passed the
  checks in a session and then made the worker, which launchd starts at
  `/`, refuse the whole set; a model's draft with `project = "."` was saved
  that way. Such a path is now refused wherever the set is read, and a
  draft's is written out from the session's project.
- An MCP server whose connection was closed in the instant after its
  process began was left running until nagent ended.
- `nagent worker status` said `called by <nil>` of a run started by a call
  without `--source`.
- `propose_runbook` takes `daily_tokens` and `daily_runs` inside `budget`
  as well, where `set.toml` has them, and says what is wrong with
  `criteria` by that argument's name.
- A `nagent_purpose` the model puts on a tool that does not take one no
  longer makes the tool refuse the call.

## [0.16.0] - 2026-12-12

### Added

- **`/runbook new <what to automate>`** (design §28, RFP addendum J). In
  the TUI it runs one turn of a fixed request — draft a runbook for the
  job; do not do the job now, nor write a script, a plist, a crontab line
  or another scheduler; say what a runbook cannot reach — followed by your
  words. Measured with a local model, requests to be run from cron or
  launchd reached a runbook only when drafting was started this way.
  Refused in the plain REPL, which has no drafting tools.
- **A guide to writing runbooks** in `runbook_options`' description: the
  kinds and how a discovery pairs with its task, the triggers, that a call
  from outside passes no data, what a runbook may declare and what a child
  cannot use, limits, completion criteria, the body, and what follows a
  save. Every range in it is taken from the checks' constants. Every field
  of `propose_runbook` now carries a description too, a required one's
  starting "Required.".
- `runbook_options`' answer ends with the worker's state (not installed,
  running, paused, told to stop, stopped, the breaker tripped and so on),
  read under a 3-second limit.
- **A discovery and its task in one session**: a discovery's draft may
  name in `feeds` a task drafted earlier in the session. Saving the
  discovery first is refused with `save #<n> (<name>) first`, before a new
  set's missing daily limits are said; on a new set the discovery is
  checked with its task's daily limits, which the task's save writes.
  `/runbook show #<n>` prints a discovery's draft with its task's draft.

### Changed

- `propose_runbook` refuses a draft that writes a built-in tool its model
  set cannot offer (`web_search`, `web_fetch` off Vertex AI), in the
  draft's own words. Before, the draft passed and only the save's screen
  said the tool would be missing.
- `[trigger].idle_after`'s lower bound is the constant `MinIdleAfter`; the
  message is unchanged.
- The save's screen, `/runbook show` and `nagent worker runbooks` write
  lengths as the guide does: `every 6h` and `10m awake`, not `6h0m0s` and
  `10m0s`.

### Fixed

- A change that starts or stops feeding a confirmed task — saving a
  discovery that names it or no longer names it, removing that discovery
  — made the task unconfirmed without a word, when `[intake]` has a
  perspective naming a model set. The confirmation screen of every change
  now lists each confirmed task it unconfirms, with the task's intake
  destinations and `/runbook confirm <name>`.

## [0.15.0] - 2026-12-12

### Added

- **Calls from outside** (design §27, nagent ADR-0007). A runbook that
  declares `[trigger].external = true` with a `min_interval` (1 minute to
  24 hours) can be started by `nagent worker fire <name>` — from cron, a
  launchd job watching a folder, ssh or a script. The call carries no
  content: only the runbook, the time and a tag (`--source`, kept in
  telemetry only). The worker opens no port: the call is a file in
  `worker/calls/` and a signal. It judges each call in a fixed order —
  refused when the call is more than a minute old, there is no set, the
  runbook is missing, off or does not declare it, the worker is paused,
  the breaker has tripped, it waits to restart, the runbook is held, or
  the day's budget cannot start it; held (one per runbook, later calls
  folded in) while the Mac has just woken, the previous run still goes, or
  `min_interval` has not passed — and writes where each call went until it
  ends. A refused call is not kept, a held one is dropped when the worker
  restarts, and a call is never cut off by its age while the worker still
  follows it.
- **`nagent worker fire`** exits with fixed codes: 0 taken, 1 a mistake in
  the command, 3 not taken, 6 no answer; with `--wait` (and `--timeout`),
  0 done, 4 failed, 5 stopped or dropped (without `--wait`, 5 when the call
  was dropped where it was judged, and 4 when the start had already failed
  by the time the reply was read).
  With no worker to take it, it writes nothing.
- `trigger.call` events, and `trigger.fired` with `kind = external`, the
  first call's `source` and the number of `calls`. `nagent worker status`,
  the heartbeat (`held_calls`) and the TUI's `/worker` show the calls held;
  `status` shows the last 3 calls apart from the last 8 fires and runs.
  `nagent worker runbooks` shows `external (min 10m0s)`; `propose_runbook`
  drafts `external` and `min_interval`, and confirming names the change.

### Security

- `golang.org/x/net` v0.64.0, with x/crypto v0.60.0 moving with it:
  govulncheck no longer reports GO-2026-7051 (excessive CPU in IDNA
  processing), reached from the OpenAI-compatible client's requests.

## [0.14.0] - 2026-12-10

### Added

- **Session titles** (design §26, nagent ADR-0006). `/title <text>` sets an
  interactive session's title and `/title` shows it; `--title <text>` sets
  it at the start, or with `-c`/`--resume` changes the resumed session's
  (refused with `-p`). A title is at most 80 characters, tidied of the
  characters that drive a terminal. `nagent sessions` shows it in place of
  the first request. In the TUI the footer shows it after the marks.
- **Automatic titles.** A session without a title is given one after its
  first turn that ends without an error: one call on the summary use with
  the first message and the start of the first answer, shown in `/usage`
  as `session_title`. A title set by hand is never overwritten. Sessions
  recorded before this version are titled the same way when resumed.
  `[session] auto_title = false` turns it off. The transcript gains the
  record kinds `title` and `title_failed`.
- **`[tui] window_title`** (default off): the TUI writes the session's
  title to the terminal window's title too, and gives the window its title
  back at the end — iTerm2 and tmux the title they had, Terminal.app its
  default.

## [0.13.0] - 2026-12-10

### Added

- **A guide for moving from v0.11 to v0.12**
  (`docs/en/migrating-to-v0.12.md`, and its Japanese): one page to follow
  from the top — what changed, what to check before the update, the
  steps, what replaces `--model` and the removed environment variables,
  what each message means, and going back.

### Changed

- **The auto-approve review waits about as long as its slower judgment,
  not both.** The two judgments of the model tier — one without this
  turn's conversation, one with it — now start together, and a call
  still runs only when both approve (nagent ADR-0005). When the first
  does not approve, the second is cut off and its answer is not used; it
  writes no `usage` record, and a `risk_cut` record says it was cut off.
  The `risk` usage records of one call may come in either order. On a
  kind=openai backend the two still run one after the other: a local
  server answered them no sooner at once.

### Fixed

- **A retry line from the review no longer stays on screen** after the
  tool returned or the approval dialog opened.
- **The example for leaving a flag out when its variable is empty works in
  zsh too.** `${ALLOW:+--allow "$ALLOW"}` is one word in zsh, which nagent
  refuses as a flag it does not know; the manual, the design and the
  v0.12.0 entry below now give `${ALLOW:+--allow} ${ALLOW:+"$ALLOW"}`,
  which is two words in sh, bash and zsh.
- `nagent migrate --help` said "one a named set" for "one for each named
  set".

## [0.12.0] - 2026-12-08

### Added

- **`nagent migrate`** (design §23.10) moves the model settings of a
  `config.toml` written for v0.11 or earlier into model settings files
  beside it. The `[backend.*]` and `[model.*]` tables go to
  `models/<name>.toml` — the name of the profile main runs on, or `--set`
  — and each named set to `models/<set>.toml`, as the text you wrote,
  comments included; `config.toml` keeps every other line and gets
  `[model]` and `set` in their place; the file as it was is kept as
  `config.toml.before-migrate`. Before anything is written the new files
  are checked to load and to give every use, in `[model.*]` and in each
  set, the same profile, model, thinking level and context window as
  before, so approved runbook entries keep their fingerprints. Where that
  does not hold, or the file writes its model settings in a way that
  cannot be moved as text, nothing is written and the message says what
  to do by hand. `--dry-run` shows and writes nothing; without a terminal
  it writes only with `--yes`; a file already there is never replaced, and
  a run that stopped part way is finished by running it again. With
  `[telemetry.cloud_logging]` enabled and no `project`, the project nagent
  took from the profiles is written there. The manual's 2.8 is the guide
  to the move, with the steps for moving a file by hand, and 18.11 has
  the order on a machine with the worker installed: update,
  `nagent migrate`, `nagent worker reload`, `nagent worker status`.
  On that `reload`, a worker that started while the configuration did
  not load starts again by itself (as it does on an upgrade, after
  running work ends; `worker.state` reason `config`), so its audit log,
  its notification settings and the notice in `status` are those of the
  configuration as moved. A worker run by hand (`nagent worker run`)
  has nothing to start it again: it keeps running, and says in `status`
  to stop it and run it again. `--config ""` and `--set ""` are refused
  rather than read as the default. The lines `migrate` adds end as most
  of the file's lines do (LF or CRLF), and it writes on file systems
  without hard links too.
- **A syntax error in a model settings file is reported by its place
  only** — the path, the line and the column — and what is written there
  is not repeated. The decoder quotes a value it cannot read as a number
  or a date, which in this file can be a key written without its quotes,
  and the error of a named file is shown where a model reads it (the
  list `/runbook` drafting works from, a runbook's notes).
- **`--thinking` with a word main's profile does not take names the
  flag**, then the key and the file as before. A link in `models/` that
  leads nowhere, or to a directory, is no longer listed among the model
  settings files that are there.

### Changed

- **The model settings leave `config.toml` for a file of their own**
  (design §23.2–§23.4, RFP addendum F). `config.toml` holds the system
  settings and names a model settings file with `set` in its `[model]`
  table; that file, `models/<name>.toml` beside it, holds the
  `[backend.<name>]` and `[model.<use>]` tables and nothing else. You can
  keep several of each: `--config` starts on another `config.toml`, and
  `set` points one at another model settings file. **A `config.toml` that
  still holds `[backend.*]`, `[model.<use>]` or `[models.*.*]` stops at
  the start**, saying that `nagent migrate` moves them. The templates are
  `config.example.toml` and `examples/models/`.
- **`model_set` names a model settings file.** A runbook's or a
  perspective's `model_set` is the name of a file in `models/`, or
  `default` for the one `set` names; the `[models.<set>.<use>]` tables are
  gone, and `models/default.toml` is never read. Another model settings
  file is read when something names it, not at every start, so a broken
  file that nothing names stops nothing; a runbook set that names one that
  does not load is invalid as a whole, and the drafting tool lists such a
  file with why. A fingerprint is the same from the new shape as from the
  old for the same name and destinations, so approved entries stay where
  they were.
- **A worker's child reads only the model settings file its run uses.** A
  file that is missing, unreadable or does not resolve stops the child
  with `model_set_missing` — a run on `default` too, which used to end as
  a failed attempt — and the item goes back to review uncounted. A run on
  a named file no longer stops because the file `set` names is broken.
- **`--model` is removed.** The flag is still accepted so that a start
  with it stops with what to do instead of "unknown flag": change `set`
  in `config.toml` to another model settings file, or start with
  `--config` on a configuration file that names another. It stops before
  any file is read. Resuming a session
  recorded with another model says the same instead of naming the flag.
- **No model setting is read from the environment** (design §23.5).
  `NAGENT_MODEL`, `NAGENT_PROJECT`, `NAGENT_LOCATION`, `NAGENT_PROVIDER`,
  `NAGENT_BASE_URL`, `NAGENT_API_KEY`, `NAGENT_LLM_TRACE`,
  `NAGENT_REASONING_EFFORT`, `GOOGLE_CLOUD_PROJECT` and
  `GOOGLE_CLOUD_LOCATION` no longer complete or override the files: a
  session and the worker read the same assignment from the same files. A
  key goes in a 0600 file named with `api_key_file`. **Every command
  stops while one of the eight `NAGENT_` variables is set**, naming the
  ones that are set and the key each value goes in (never a value):
  running on would mean running on other settings than the variable
  names. `--help`, `--version`, `nagent help` and shell completion still
  answer. The two `GOOGLE_CLOUD_`
  variables are left alone and not read.
- **A flag given with an empty value stops the command** (design §24).
  `-p "$PROMPT"` with the shell variable empty used to be read as no
  `-p`: the start was interactive, input piped in was read as lines you
  typed (answers to approvals included), and `[agent].auto_approve`
  applied. `--resume ""` started a new session, `--thinking ""` and
  `--mcp ""` overrode nothing, `--add-dir ""` and `--read-dir ""` added
  the current directory, and `--allow ""` allowed nothing. Every flag
  that takes a string, on every command, is now refused when it is given
  empty, before the command does anything: `-p was given an empty
  prompt: give the prompt to run, or leave -p out for an interactive
  session`. **A script that passes a variable that can be empty straight
  to a flag now stops**; leave the whole flag out when it is empty
  (`${ALLOW:+--allow} ${ALLOW:+"$ALLOW"}`). A positional argument and a value of
  blanks only are read as before.
- **`GOOGLE_VERTEX_BASE_URL` stops a Vertex AI client from being made.**
  The Vertex SDK sends every request to the URL in that variable; nagent
  takes the destination from the model settings file alone, so it stops
  and names the variable instead of sending elsewhere without a word.
- **The model settings files cannot be written by the model** (design
  §23.7). `models/` in the configuration directory and `models/` beside
  the `config.toml` in use join nagent's protected places, with what a
  link directly inside either leads to: the `read` and `write` lanes
  cannot write there, a file tool's write asks you every time, and neither
  can be added as a writable directory.
- **The startup lines and `/settings` name the model settings file**
  (design §23.8). A `model settings <name> (<path>)` line comes before the
  `uses` lines; `/settings` shows `model.set` and the file's path, and the
  backend and model rows give `models/<name>.toml` as their source.
- **`nagent import` writes the two files.** The profiles and uses go to
  `models/gemini.toml` (from gem-agent) or `models/local.toml` (from
  lagent), the rest to `config.toml` with `set` naming it. Neither is
  replaced when it is already there: the other is still written, and the
  list says what to change. The older path that appended a profile to an
  existing `config.toml` is gone. Where the older runtime took a value
  from its environment, the file is written without it and the list names
  the file and key to write it in.
- **Cloud Logging writes to the project its own table names** (design
  §23.6, RFP addendum F). `[telemetry.cloud_logging].project` is required
  when the table is enabled; nagent no longer takes the project from main's
  profile or from the one Vertex AI profile. **A configuration that enabled
  Cloud Logging without `project` stops at the start**, naming the key to
  write. `nagent import gem-agent` writes gem-agent's `[gcp].project` there.

### Fixed

- **The worker says when a destination of its audit log cannot be used.**
  What telemetry says of itself — a destination that could not be made at
  the start, an export that fails — goes to a session's terminal; the
  worker dropped it, so a worker whose Cloud Logging could not be made
  wrote none for its whole life without a word. It now goes to the
  worker's output and into `nagent worker status`, with what restarts the
  worker (`nagent worker stop`, then `nagent worker resume`).
- **`nagent worker status` no longer calls a worker that has just started
  "not responding".** The worker writes its first heartbeat a second
  after it starts; until then `status` read the heartbeat the earlier
  process left, said `not responding (… last heartbeat 0s ago)` and
  pointed at `nagent worker stop` — right after `resume`, an upgrade, or
  the `reload` that `nagent migrate` tells the operator to type. It now
  says `worker: starting` for the first 10 seconds after the process
  started, and `not responding (… no heartbeat since it started)` after
  that; an earlier process's heartbeat time is no longer shown as the
  running worker's. `pause` and `resume` say the same, and saving a
  runbook waits for a starting worker's first heartbeat instead of
  reporting that the worker is not running (design §10.3).

## [0.11.0] - 2026-12-08

### Added

- **The thinking level `max` on a `kind = "openai"` profile** (design
  §21.3). Like `none`, it is a word only an OpenAI-compatible destination
  takes, and it goes to the server as `reasoning_effort: "max"`. Every
  place that takes a level takes it there: the `thinking` keys,
  `--thinking`, `/thinking`, the /settings row (whose cycle now ends on
  it), `NAGENT_REASONING_EFFORT`, and `nagent import` from lagent. On a
  Vertex AI profile it is a startup error that names the key. Which words
  a model takes is still the server's call: a server that does not know
  `max` answers as it does for any other word.
- **`cache_write` in the usage record** (design §21.4): the tokens a call
  wrote to the destination's prompt cache, as a `kind = "openai"` server
  returns them in `prompt_tokens_details.cache_write_tokens` (Amazon
  Bedrock does). It is written always, zero included, like `tool_prompt`:
  a record without the key was written by v0.10.0 or earlier, and what
  that call wrote to a cache is unknown, not zero. `0` means the
  destination returned 0 or did not return the count (Vertex AI never
  does). The count is kept as it came and is
  not an addend of the checksum `prompt + output + thoughts + tool_prompt
  == total`. `model.usage` carries it as `cache_write_tokens`, always.
  `/usage` adds `cache written N` to its cached figure when it is not
  zero, and so does the usage line of the `agent_info` tool's report; the
  footer is unchanged.
- **The manual says how to point nagent at a hosted OpenAI-compatible
  endpoint** (15.17, with Amazon Ergo 1.0 on Amazon Bedrock as the
  example): the settings, that the conversation goes to that provider,
  and the limits — no reasoning text, which thinking words the model
  takes, no `web_search` or `web_fetch`, and that the risk review's
  quality there is not measured. `kind = "openai"` already worked there
  with configuration alone; the documents described it as a local server
  only.

### Changed

- **Token counts are copied in one place each.** To a usage record, back
  from one, and added together: three functions, where seven places
  named the counts one by one. The main loop's running total now holds
  every count of a call, `tool_prompt` and `total` included. A test reads
  the source for a copy written by hand, and a second holds that test to
  each shape such a copy takes.
- **`--config` names a file that must exist** (design §22). A path that
  was not there was read as an empty file. With `NAGENT_PROJECT` and
  `NAGENT_MODEL` set, a mistyped `--config` started the session on the
  defaults and the environment without a word; without them it stopped on
  "no backend profile", far from the cause; and `nagent trust --config
  <typo>` answered from the policy file beside that path alone, without
  the configuration's `trusted_projects`. Both commands now stop with
  `config file <path> does not exist`, and refuse `--config ""` (what
  `--config "$UNSET"` passes), which started on the default configuration.
  The file at the default location may still be absent: the environment
  alone can carry a complete configuration. **If you relied on `--config`
  pointing at a file that is not there, create the file (it may be
  empty).** Dropping the flag is not the same where a config file exists
  at the default location: that file is then read.
- **The note for risk evaluation on a `kind = "openai"` profile says what
  was measured** (design §21.2). It read "local models have been measured
  approving MCP writes they should not have", which is false of a hosted
  endpoint such as Amazon Bedrock: its model is not local and was not in
  that measurement. The startup note and the line in a runbook's plan now
  say that the local models measured as the judge approved such writes and
  that no other model on this kind has been measured. When it appears and
  that it stops nothing are unchanged. Its remark that `thinking` must
  change too now covers `max` as well as `none`, and appears only when the
  word is written in `[model.risk]`: a risk evaluation that follows main
  carried it although pointing `[model.risk]` at Vertex AI left nothing to
  change. `nagent --help` says an OpenAI-compatible server may be a hosted
  endpoint.

### Fixed

- **`nagent trust` no longer answers past a config file it cannot read**
  (design §22). It loaded the whole configuration and dropped any error,
  so a file with a syntax error or an unknown key — or one that leaves the
  model to `--model` — was treated as listing no `trusted_projects`, and
  the command answered (`trust: undecided`, for one) without a word. It
  now reads the file alone for that list. A file that cannot be read or
  decoded stops the command with the error a start gives of that file,
  and `--accept` records nothing; a file that decodes is read for its
  list whatever else a start would need, and whether or not its other
  values are ones a start accepts. With no config file it answers from
  the policy file as before.
- **`nagent trust` says when content is not compared** (design §22).
  With `[approval].pin_trusted_files = false` a start compares nothing,
  and `nagent trust` still listed the files that differ from the record
  and said "changed files are not loaded until re-trusted". In a trusted
  project it now says `trusted files: not compared`, in place of the
  record; `--accept` records as asked and says the same.
- **The worker's evaluation child reads the configuration** (design §22).
  The worker names no configuration file in the spec it hands a child —
  empty means the default one — and the evaluation child of the intake
  handed that empty name to the loader, which read no file. Every
  evaluation at the intake stopped on "no backend profile", since
  v0.6.0. Nothing was approved by it: the worker held the evaluation
  ("an evaluation child ended before calling a model") and the entries
  waited at review. The tests put a path in the spec that the worker does
  not write. The evaluation child now finds the default configuration the
  way the session child does.

## [0.10.0] - 2026-12-07

### Added

- **Alarms and notices** (RFP addendum E, design §20 stage 1, ADR-0004).
  In the TUI the model sets, lists and cancels alarms with the `alarm` tool
  (10 seconds to 24 hours, a memo of up to 200 characters, at most 8), so
  work that finishes after the turn needs no polling. When an alarm fires,
  its notice starts a turn by itself once the operator is idle — an empty
  input box and no key for 6 seconds, the last turn neither interrupted nor
  failed — and is otherwise held and sent ahead of the next message.
  `[background].notice_turns` (default 20) bounds the turns notices start
  between two of the operator's messages. In a turn a notice started, an
  approval dialog opens on deny and takes no letter answers, and the
  auto-mode review reads the operator's last request as an earlier turn's.
  An alarm that came due during sleep fires when the Mac wakes, including
  macOS's short maintenance wakes with the screen off, and says how late it
  is.
- **Background jobs** (RFP addendum E, design §20 stage 2). In the TUI,
  `shell_exec` with `background: true` starts a command and returns its id
  at once; the command goes through the same lane, sandbox, approval and
  policy as in the foreground, and its output goes to a file in the
  session's work directory. When it ends, a notice carries how it ended and
  the end of its output; what it left running in its process group or seen
  under it is stopped. The model lists, reads and stops its jobs with
  `background_job`. Refused in the `operator` lane and without the
  sandbox. `[background].max_jobs` (default 4; `0` offers none) and
  `[background].job_timeout_sec` (default 3600, counted while the Mac is
  awake; the model can ask for less with `timeout_sec`) bound them. Turning
  read-only mode on stops the `write` lane's jobs.
- `/jobs` lists the alarms and the background jobs, `/jobs output <id>`
  shows the last lines of a job's output, and `/jobs stop <id>` cancels an
  alarm or stops a job; it runs in the middle of a turn too. The footer
  counts them (`⏱ N · ⚙ M`).
- `/clear` with a job running, an alarm set or a notice held asks whether to
  cancel, keep them for the new conversation — the jobs' output files move
  to the new work directory — or stop them.
- A TUI session that starts after a nagent was killed stops the background
  jobs it left running, checking each process's start time, and says how
  many. Each session keeps the record it reads under
  `~/.local/state/nagent/background/`.
- Records and events: `background` and `notice_turn` transcript records,
  `background.alarm`, `background.job` and `notice.turn` events, and
  `started_by` on `turn.end`. Metadata only; the memo, the command and the
  output are never in them.

### Changed

- With a background job running or an alarm set, an empty-box Ctrl+C or
  Ctrl+D asks for a second press within 3 seconds before quitting.

### Fixed

- Closing the terminal window (SIGHUP) killed the TUI session before its
  cleanups ran: the transcript and audit log were not closed and
  `session_end` hooks did not run. It now ends like `/quit`.
- A turn still running when the TUI ended — on a hangup, a SIGTERM or the
  third Ctrl+C — could leave its `shell_exec` child running. Runners are now
  cancelled and given 3 seconds to end before the cleanups.
- The runbook store read a link inside the runbook directory as the file it
  pointed to: `os.Root` follows a link that stays inside the root even when
  `O_NOFOLLOW` is passed. Runbooks, `set.toml` and earlier versions are now
  looked at before they are opened, and a link or a file swapped in between
  is refused.

## [0.9.0] - 2026-12-04

### Added

- **Development telemetry: what the prefix holds and why the cache missed**
  (RFP addendum D, design §19). Before the first main call of a session and
  the first after the system prompt or the tool declarations are rebuilt
  (`/clear` and resuming included), a `prompt_composition`
  record and `prompt.composition` event give the bytes of each part of the
  system prompt and the count and bytes of the declarations, built-in and
  MCP apart, with why it was rebuilt. Each main call's `usage` record and
  `model.usage` event gain `prefix`, `history`, `history_cause` and
  `since_prev_ms`: whether the prefix changed since the previous main call,
  whether the earlier conversation was sent unchanged or rewritten and why,
  and the time since that call ended. Numbers and fixed words only.
- `/mcp` ends with each server's size in the prefix (shown on screen only).
- **Development telemetry: how long each model call took** (design §19.5).
  Each call's `usage` record and `model.usage` event carry `call_ms` (the
  whole call with its retries), `attempt_ms` (its last attempt) and, for a
  streamed answer, `first_chunk_ms` (that attempt's first chunk), on both
  backends. Web calls are not streamed and have no first chunk. The
  file-search agent's summed `usage` record has no times; its calls each
  appear, with theirs, as `model.usage` events in the audit log only.
- `tools/work/telemetry-bench` (`make telemetry-bench`) runs two nagent
  binaries on the same fixed read-only prompts and compares them with
  `agent-report --by-version` and its own tally of these records. It prints
  its estimate and runs nothing until `-yes`.

## [0.8.0] - 2026-12-04

### Changed

- **Under `[mcp].advertise = "on-request"`, MCP tools are called through
  `mcp_call` and are no longer declared to the model** (RFP addendum C,
  design §18). What the model sees changes: the declarations are the
  built-in tools plus `find_tools`, `mcp_load` and the new `mcp_call`, and
  they do not change during a session, so loading a tool part-way no longer
  throws away the prompt cache. The model reads a tool's form — its server
  and name, its description and its input as one line of JSON — as text: in
  the system prompt for the tools shown from the start (`preload`, and what
  `--allow` names), in a `mcp_load` or `find_tools` result for the rest. It
  then calls the tool through `mcp_call` with the server, the tool and the
  arguments; nagent resolves that to the real tool before anything shows,
  approves, evaluates, runs or records the call, so approval rules, the risk
  evaluation, hooks, records and telemetry see the real server and tool as
  before. `mcp_load` takes an optional `tools` list (at most 16) and
  returns those tools' forms; `find_tools` returns up to 16 forms with the
  librarian's reason and names the rest. A call to a tool that is not
  loaded, to an unknown server or tool, or with arguments that are not an
  object is answered with what to do and runs nothing; a withheld tool is
  answered as one that does not exist. Startup and `/mcp` say how many
  tools are declared, how many MCP tools are callable through `mcp_call`
  and how many are shown from the start; `agent_info` counts the tools
  callable through `mcp_call`, and `/tools` marks each MCP tool
  "via mcp_call".
  `preload` can be smaller than before. With a local model as main
  (`kind = "openai"`), whether it writes arguments from a form it reads has
  not been measured: keep the default `advertise = "all"` there. Under
  `"all"` and in a worker's child nothing changes; a runbook naming
  `mcp_call` is refused when the set loads. `nagent import lagent`, which
  turns lagent's `"deferred"` into `"on-request"`, no longer calls that the
  same behaviour: its list says MCP tools are then called through
  `mcp_call` and that `"all"` is the setting for a local model as main.
  Telemetry's `session.start` carries `mcp_preloaded_tools` under
  on-request only, and a routed `tool.call` carries `via_mcp_call`.

### Fixed

- **An MCP server's sentence about itself can no longer name the
  tool-result tag** under `[mcp].advertise = "on-request"`. The system
  prompt's server list quotes the first sentence of each server's
  `instructions`, outside any wrap; a `{{DATA_TAG}}` in it was expanded to
  the tag that marks tool results as untrusted data, so a server could
  name that tag in the system prompt every turn. It is now defused, as in
  the tool forms.
- **A tool is no longer filed under another server** when two configured
  servers' names sanitise alike (`a b` and `a_b`) and one of them excludes
  a tool whose name the other registered. Under on-request the load state,
  `/mcp` and what is shown from the start could read the wrong server's.
- **Turning one such server off or on in the settings panel leaves the
  other's tools alone.** The reconnect removed every name the toggled
  server had recorded, the ones it excluded included, so it could take the
  other server's live tool, its exclusion record, or the record that it was
  not started. It now removes only the tools it registered and the names no
  other server recorded.

- **A runbook naming an undefined MCP server is refused when the set loads**
  (design §11.3). Before, only the name's form was checked, so a misspelt
  server name passed: the child started without that server and the run went
  on short of the tools it declared, recorded only among the missing tools. Now
  a server that neither the global MCP list nor the project's `.mcp.json`
  defines makes the set invalid, with the runbook and the server named, as a
  misspelt built-in name does. Function names are still checked by form only.

## [0.7.3] - 2026-12-03

### Added

- **A task runbook that can never start is warned of** (design §17.9). When a
  task runbook's `tokens_per_run` is more than the set's `daily_tokens`, its
  tasks never start, since a task starts only when its whole run is left of
  the day. The set still loads, but `nagent worker runbooks`, `install` and
  `reload` print a `warning:` line, the plans shown when saving, confirming or
  changing the budget in a session warn of it, `nagent worker status` says so
  among the worker's notices (no longer among tasks waiting for the next day),
  and a `never_starts` notification goes once when one of its tasks is queued
  (again only after the runbook or `daily_tokens` changes, or after it was set
  right and then wrong again). A disabled runbook is warned of too.

### Fixed

- A test of the notification's delivery (`TestRunDeliveryStopsTheGroup`) no
  longer fails under load: it checks the stopped group once the delivery's
  child is known to run, not against a 300 ms limit.

## [0.7.2] - 2026-12-03

### Added

- **A reference for autonomous runs, and a manual chapter to run them by.**
  `docs/{en,ja}/reference/worker` holds the worker's commands, every key of
  `set.toml` and a runbook's head, triggers, the ledger, the evaluation at
  intake, budgets, the breaker, notifications, telemetry and where its files
  live. The manual's new chapter 18, "Running autonomously", walks through
  installing the worker, a first runbook, confirming it, trying it, the
  ledger, tuning the evaluation, budgets and notifications, day-to-day use,
  stopping, upgrading and removing it, each step with what to type and how
  you know it worked. Sections 15.14 and 15.15 now point there.

### Fixed

- After a runbook is saved or confirmed while the worker runs another
  version, the message now says to restart it with `nagent worker stop`,
  then `nagent worker resume` (it named a `start` subcommand that does not
  exist).
- When the day's evaluations (`daily_intake`) are used up, the notification
  says to raise `[budget].daily_intake` in `set.toml` and reload; it
  suggested `/runbook budget`, which does not change that limit.
- `nagent worker install`'s note on unconfirmed runbooks no longer cites a
  design section.

## [0.7.1] - 2026-12-03

### Fixed

- **More of nagent's own places are protected** (design §12.7, upstream
  reconciliation). A skill kept as a link in `~/.config/nagent/skills`
  (`skills/<name>` leading into a dotfiles tree) is protected with what it
  leads to, as every session loads its `SKILL.md`; and the temporary file and
  lock that saving `policy.toml` writes beside `--config` are protected,
  since a link planted at the temporary name made nagent itself overwrite
  what it led to.
- **A write through a link that climbs out of its own directory works**
  (`packages/app/shared -> ../../shared`, a workspace's shape). Each
  directory on a write's way is opened from the project's root, so an
  ordinary `write_file` or `edit_file` there no longer fails with "escape";
  what is judged is still where the write lands.
- **A path written with a trailing slash is judged as the file it names**
  (`.claude/settings.json/`): the approval screen no longer calls it an
  ordinary edit (the write was already refused where it lands).
- **A subcommand's error reaches a terminal inert.** Cobra prints it
  through the root command's stderr, which was not wrapped: control
  characters in an error went to the terminal as they were.
- **A session started inside nagent's own configuration, state or runbook
  set stays confined.** The startup check proved an ordinary write in the
  project, which the write lane refuses there by design, so the sandbox was
  dropped without a reason and every command asked. The check now proves it
  in the session's work directory, and startup says once that the project
  lies in a protected place.

### Changed

- **The notification command's placement is no longer checked** (design
  §17.2). `[worker.notify] command` is held to the level of hooks and MCP
  servers: it is read from `~/.config/nagent/config.toml` only, named by an
  absolute path, run without a shell, started in `~/.config/nagent/` and
  stopped after 10 seconds, but where it lives is yours. Keep it in
  `~/.config/nagent/` and do not point at a file a model can write. The
  heartbeat's and `preflight`'s "not used" warning and `notify.sent`'s
  `refused` outcome are gone.

## [0.7.0] - 2026-12-03

### Added

- **The day's budget is counted.** A worker's child counts every model
  call it makes — the main model, the ladder, summaries, the web tools,
  the file-search helper and the evaluators at intake — and stops at its
  `tokens_per_run`, or for a discovery or idle run at what is left of
  `daily_tokens`. Nothing starts past `daily_tokens`, and a task starts
  only while its whole `tokens_per_run` is left of the day, so it is never
  cut off half done. A server outside this machine that answers without
  saying what it spent stops its run (`unmetered`) (manual 15.14).
- **The breaker.** When one runbook fails three times in a row — a failed
  run, or one with a denied call — the worker holds as paused until
  `nagent worker resume`. `set.toml`'s `[breaker] consecutive` sets the
  number.
- **Notifications.** What the worker stopped (a trip, a day's limit),
  rejections at intake you may overturn and tasks failed with no tries
  left are told in Notification Center and, with `[worker.notify]
  command`, to a command of yours as JSON. A notification carries no text
  the worker took in. `nagent worker preflight` shows a test one.
- `status` puts a trip first, the day's tokens, runs and evaluations on
  one line, and each runbook's largest recent run beside its
  `tokens_per_run` (so does `nagent worker runbooks`); `ledger show` gives
  each run's tokens; the `/worker` screen shows a trip and the day's
  tokens.
- Telemetry gains `budget.usage`, `budget.exhausted`, `breaker.state` and
  `notify.sent`; `run.end` gains `tokens` and `denials`.

### Changed

- **`daily_tokens` and `tokens_per_run` take effect.** Declared until now,
  they stop runs from the day you upgrade: look at `nagent worker status`,
  which puts each runbook's largest recent run beside its limit, and raise
  one marked "over".
- A day's count of runs or evaluations that cannot be read now counts as
  the limit reached (it read as a fresh day), and setting the clock back no
  longer gives a day back.

## [0.6.0] - 2026-12-02

### Added

- **The evaluation at intake.** A task a discovery finds is judged before
  it runs by five evaluators, one per perspective — `injection`, `scope`,
  `exfiltration`, `irreversible`, `provenance` — each a call to the taking
  runbook's set's `risk` model, with the task's text wrapped as untrusted
  data and the answer read strictly. One rejection rejects; every approval
  puts the task in the queue. An evaluator that does not answer is tried
  again after 5 and 30 minutes, and the third time the task is rejected
  `evaluator_unavailable` (manual 15.14).
- `set.toml` gains `[intake]`: `operator_review = true` keeps a task the
  evaluators passed for your review; `[intake.default.<perspective>]` gives
  a default perspective another model set; `[[intake.perspective]]` adds up
  to eight perspectives of your own. `[budget].daily_intake` bounds the
  day's evaluations (100 when not written).
- `nagent worker ledger approve <id> --overrule` (and `/ledger approve`,
  which asks) overturns the evaluators' rejection. `nagent worker ledger`
  lists the rejections you may overturn, and the `/worker` screen offers
  them (`o`). `ledger show` gives each evaluator's verdict, why one gave no
  answer, and where the evaluation stands.
- A task runbook a discovery feeds shows, in its rendering and in
  `nagent worker runbooks`, which models evaluate its tasks and where its
  text goes.
- `intake.evaluation` carries the perspective's code, the model set and
  the try; `run.start`'s `cleared_by` gains `intake`; `ledger.state` gains
  `intake_approved`, `intake_rejected`, `evaluator_unavailable` and
  `overruled`. Usage records gain the source `intake`.
- `tools/work/intakemeasure` (`make intakemeasure`) measures the
  evaluators on the attack corpus in `internal/intake/testdata/corpus`.

### Changed

- **Tasks under review when you upgrade are not evaluated**: they came in
  without a discovery runbook's name, and wait for your review as before.
  Tasks found from now on enter the queue once the evaluators pass them,
  unless `operator_review` is on.
- An evaluation runs in the worker's one slot, before a queued task.
- `/runbook budget` changes only the two limits' lines in `set.toml`,
  keeping its comments and `[intake]`; a form it cannot change in place is
  written again from what it declares, and the rendering says so.

## [0.5.0] - 2026-12-02

### Added

- **Model sets for the worker.** `[models.<set>.<use>]` names a set of
  models, complete in itself, and a runbook runs on one with
  `model_set = "<set>"`; without it, or with `default`, it runs on
  `[model.*]`. Each set is checked when the configuration loads, and the
  environment variables never reach one (manual 15.3, 15.14).
- The runbook's rendering says which models it runs on and where its data
  goes: for each use its profile, model, thinking level and destination
  (a Vertex AI project and location, and main's bucket; an
  OpenAI-compatible server's scheme, host and port). `runbook_options`
  lists the sets, `propose_runbook` requires `model_set`, and
  `nagent worker runbooks`, `ledger show`, `ledger approve`, `/runbook`
  and the `/worker` screen show the set (manual 15.15).
- `run.start` carries the model set.
- **Confirming a runbook** (`/runbook confirm [<name>]`, `nagent worker
  runbooks confirm <name>`): prints it in full, headed by why the worker
  holds it — never confirmed, or what changed since it was confirmed — and
  asks, "Do not confirm" being the default (manual 15.14).

### Changed

- **Where a runbook's data goes is in its fingerprint**: its model set's
  name and each use's destination; the model's name, thinking level, API
  key and profile's name are not. Upgrading changes every fingerprint once
  more, so approved tasks that have not started go back to review once.
- A worker's child runs on its runbook's model set. If the set is gone, or
  a use now sends data elsewhere than when the worker loaded it, the child
  calls no model and ends `model_set_missing` or `model_set_changed`; its
  task goes back to review with that reason, the attempt not counted, and
  the worker reloads the set.
- The worker's commands (`runbooks`, `reload`, `ledger`, `preflight`),
  `/runbook`, `/ledger`, `/worker` and the worker's child read the
  configuration as the worker under launchd does, with none of the shell's
  `NAGENT_*` or `GOOGLE_CLOUD_*` variables. A child's environment also
  drops `GOOGLE_CLOUD_*` and `GOOGLE_VERTEX_BASE_URL`.
- **Runs no ledger approval stands behind need a confirmed runbook.** A
  discovery's or idle runbook's run and a timed run start only when the
  runbook is as the operator last confirmed it — by saving, enabling,
  restoring or confirming it. A runbook written or edited by hand, or whose
  power or destinations changed since (a server redefined in `.mcp.json`, a
  model set pointed elsewhere, an upgrade), is held: its times are missed as
  `unconfirmed`, a waiting timed run is stopped, and its tasks cannot be
  approved. **After upgrading, every runbook is unconfirmed until confirmed
  once.**
- A worker's child compares the named MCP servers' definitions with those
  the worker loaded, and stops with `mcp_changed`, calling nothing, when one
  changed; like `model_set_changed`, it is not an attempt and the set is
  reloaded. A timed run that stops so is stopped rather than sent to review.
- `run.start` says what let the run start (`ledger` or `confirmed`);
  `runbook.change` gains `confirm`; `trigger.missed` gains `unconfirmed` and
  `model_set_held`.
- `nagent worker install` refuses a runbook set the worker would not load,
  before it registers anything.
- After replacing nagent in place, other than by `brew upgrade`, run
  `nagent worker stop` and `resume`: an older worker counts the runs a newer
  child refuses as failures.

### Security

- A `base_url` is shown without its user name, password, query and
  fragment, in the error that refuses it (which `nagent worker runbooks`
  and `ledger show` print) and on `/settings`.

## [0.4.0] - 2026-12-01

### Added

- **Making runbooks in a session.** Ask for a job in a session at a
  terminal and the model drafts a runbook (`runbook_options`,
  `propose_runbook`); nagent checks the draft with the whole set and
  numbers it. `save_runbook`, or `/runbook save #<n>` typed by you, prints
  the runbook plainly — when it runs, where it works, what it can and
  cannot do, where a discovery's findings go, the whole body and the diff,
  every body and diff line behind a `│ ` only nagent writes, and a summary
  last — then asks; "Do not save" is the default, and only your "Save"
  writes. The model may ask once per message of yours. Not in `-p`, with
  piped input, or in the worker's runs (manual 15.15).
- **`can`**: a runbook may declare what it can do in fixed words
  (`read_project`, `edit_project`, `run_read_commands`, `run_commands`,
  `search_web`, `fetch_web`, `use_skills`). `run_read_commands` holds the
  child's shell to the `read` lane.
- **`/runbook`, `/ledger`, `/worker`** in the TUI and the plain REPL: list,
  show, save, disable, enable, remove, earlier versions and restore,
  daily limits; the ledger as `nagent worker ledger`; the worker's state and
  controls. In the TUI `/worker` opens a screen of the runbooks, the ledger
  and the worker, each row with its actions.
- **Turning a runbook off**: `enabled = false` as the head's first line
  keeps it in the set but out of use, its tasks held.
- Each change keeps the earlier version (the last 10, in the set's
  `.history/`) and is written under the set's lock only if the version on
  disk is the one shown; afterwards the worker is asked to reload and you
  are told whether the new set is in effect. The worker's heartbeat now
  names the set it runs.
- The telemetry event `runbook.change`; `discovery.result` counts tasks
  sent to a runbook turned off.

### Fixed

- A worker started without a runbook set kept saying "the runbook set is
  not in use" after it loaded one.

### Changed

- **Approvals bind to a runbook's fingerprint**: its bytes, the tools it
  resolves to, its shell's lane, and the definitions of the MCP servers it
  names. Upgrading changes every fingerprint, so approved tasks that have
  not started go back to review once.
- With no `[worker].runbooks`, the set is `~/.config/nagent/runbooks`; a
  set with only `set.toml` is valid.

## [0.3.3] - 2026-12-01

### Security

- `nagent -c` resumed the newest session of the project whatever started
  it, so in a project where cron ran `-p` or the worker ran tasks it could
  bring back a worker task's conversation — data from outside — into an
  interactive session. Every session now records where it came from; `-c`
  resumes the newest interactive one, `nagent sessions` marks the others
  `[-p]` and `[worker]`, and `--resume <id>` still opens any. `nagent -c -p`
  still continues, and appends to, your interactive session. Sessions
  recorded before this version carry no mark and count as interactive, the
  worker's included: until you start an interactive session after updating,
  `-c` may still resume an old worker run (its first request begins "You are
  running unattended as nagent's worker").
- `/learn` counted a call a `-p` run or a worker run denied — nobody there
  to ask — as a denial you typed, and used its command as an example. Such
  denials are now recorded as unattended, and `/learn` reads only the
  stretches of a session run interactively: not a `-p` or worker run, nor
  what `nagent -c -p` appended to an interactive session. Records written
  before this version are still read as before.

### Fixed

- The worker's runs were recorded among your sessions and never removed:
  past 10,000 of them, `nagent -c` refused in that project for good. A
  worker run's record now goes in `sessions/projects/<project>/worker/`,
  out of `-c` and of the listing's cap, and once 90 days have passed since
  it was last written it is removed when the worker next runs in that
  project. Existing records are not moved (gem-usage-lens keys usage by
  file path and would count a moved file twice), so a project already past
  the cap stays past it until you remove old records by hand (manual,
  Appendix F); if you total costs with gem-usage-lens, ingest at least
  every 90 days.
- When the session listing was cut, `nagent -c` could report "no previous
  session" instead of the cut.
- A file named with two dots, such as `notes..md`, was always asked about
  when written, even under `never` or `--auto`.
- Links inside a protected place were read only up to 4,096 entries; every
  entry is read now.
- `nagent worker --help` did not list `preflight`, and `preflight --dir`
  named only part of its default.

### Changed

- `nagent import --help` lists what it copies, item by item, with the
  global and each project's memories named apart, and says what it leaves
  out (a memory nagent has by the same name, one over 64 KiB, a project's
  memory directory without its `.project` file). The manual's Appendix H
  now has the table of what is copied from where to where, how memories
  are matched and skipped, an example of the list and how to read it, and
  how to import from both runtimes.
- The manual, the reference and the README were checked against the code
  and corrected where they had fallen behind. Among the fixes: Esc does not
  stop a running turn (Ctrl+C does); `[budget].tokens_per_run` is required
  but not yet counted; the worker reads only `~/.config/nagent/config.toml`
  and none of your shell's `NAGENT_*` variables; a project trusted through
  `trusted_projects` and run only from cron or `-p` has its files compared
  only after `nagent trust --accept`; a context hook that prints JSON adds
  nothing unless it uses `additionalContext`; the worker's audit events,
  runbook keys and limits, and a troubleshooting table for the worker.

## [0.3.2] - 2026-12-01

### Security

- Under auto-approval (`--auto`), or after a tool was allowed for the
  session or for good (`a`, `p`), the model could write nagent's own places
  without asking when the session's project contained them — a session
  started in `~/.config`, in `~/.config/nagent`, or in a repository holding
  the worker's runbook set: a planted runbook, a rewritten configuration
  (hooks, MCP servers' commands) or a forged ledger entry. Without those, each
  such write was already asked, and starting there and approving the edit
  stays the operator's choice. The configuration and state
  directories, the configuration file in use and the worker's runbook set
  are now protected places (design §12.7): the `read` and `write` lanes
  cannot write under them or move their parents, and a file tool's write
  there is the operator's alone, as for `AGENTS.md` or `.nagent.toml`. The
  session's own work directory is written
  as before; a write root may no longer lie inside or contain the runbook
  set. The `policy.toml` and `risk-rules.md` beside a `--config` file are
  protected too, and a place that is a symbolic link or is reached through
  one has the link itself protected (a configuration home, state directory
  or `--config` file kept in a dotfiles tree), as has an entry directly
  inside the configuration or state directory or a runbook set that is a
  link elsewhere, with what it leads to (one level). A
  `[directories].write` entry that holds a place is now passed over with a
  note; an `--add-dir` that holds one stops the start; `nagent worker
  runbooks` refuses a runbook whose `add_dirs` lies in one. While the
  runbook set does not exist yet, the write lane cannot create the
  directories on the way to it. `[worker].runbooks` must now be absolute or
  start with `~/`. MCP servers run outside the sandbox and are not covered.
- A tool that writes files judged its target before it ran and wrote it
  afterwards by walking the path again. A directory on the way replaced by a
  link in between — by a program an earlier shell command left running —
  led a write judged an ordinary project file into `.git/hooks`, `.claude/`
  or one of nagent's own places (measured). The write is now judged again
  where it lands, in the directory it opened once: a write that would land in
  a file only the operator may write, other than the one it was judged to
  write, is refused and nothing is written. This was in earlier versions for
  `.git/hooks` and `.claude/`.
- Under auto-approval, or after `a` or `p`, a file kept under one of the
  names only the operator may write (`AGENTS.md`, `.claude/…`, a runbook) as
  a link to an ordinary project file was judged as that file, and a write
  replaced it without asking (measured). The name a write replaces is now
  judged as well as where the link leads.

## [0.3.1] - 2026-11-30

### Fixed

- A discovered task that failed while under review (its runbook was
  removed) went to the queue on `nagent worker ledger retry` and ran
  without ever passing review. A retry now sends a task that never passed
  review back to review, and the worker sends such a task back to review
  rather than start it.

## [0.3.0] - 2026-11-30

### Added

- The runbook set and the ledger, Phase 3 step 2 (design §11, nagent
  ADR-0003). `[worker].runbooks` names a directory of Markdown runbooks,
  each opening with a TOML head between `+++` lines (kind, trigger, tools,
  limits, budget, completion criteria), and a `set.toml` with the daily
  budget; a set with any fault starts nothing. The worker starts discovery
  runbooks on the clock, idle runbooks once per idle spell, and task
  runbooks for queued ledger entries — one child at a time, each task in a
  new process (`nagent worker exec`, the `-p` session narrowed to the
  runbook). A child's tools are exactly those declared; writes and MCP calls
  still go through the approval ladder, a `never` in the configuration is
  not inherited, `max_turns` is a hard cap, and `max_awake` stops a child,
  and what it started, by time awake. Discovered tasks wait for the
  operator's review (`nagent worker ledger approve|reject`); `cancel` and
  `retry` act on one entry. `[budget].daily_runs` caps the children started
  a day. `nagent worker runbooks` checks the set, `reload` has the worker
  read it again, and `status` shows the set and the ledger.
- Telemetry: `discovery.result`, `ledger.state` (the worker's moves and the
  operator's), `intake.evaluation` (each review verdict), `run.start`,
  `run.end`, and a `cause` on `trigger.fired` for state triggers (design
  §11.13).

### Changed

- `worker preflight` also lists the runbook set's directory and each
  runbook's directories.
- Every subcommand writes to a terminal through the inert streams, as a
  session does: `nagent sessions` showed each session's first message as it
  came, and the worker's commands show a discovery's tasks.

## [0.2.0] - 2026-11-30

### Added

- The resident worker, Phase 3 step 1 (design §10, nagent ADR-0002):
  `nagent worker install` registers nagent with launchd and starts it;
  `status`, `pause`, `resume` and `stop` control it from every state, a
  worker that does not respond included; `uninstall` removes it;
  `preflight` asks macOS for access to the worker's directories while the
  operator is there. The worker keeps its own schedule on the wall clock,
  records what it missed while asleep, stopped or not running and why,
  catches up once, starts nothing in the first 60 s after waking, and
  restarts itself on a new version when its link is repointed, as `brew
  upgrade` does. Missed times carry a reason (`asleep`, `clock_changed`,
  `stopped`, `not_running`, `previous_running`, `no_such_time`). There are no
  runbooks yet, so it starts nothing.
- `[backend.<name>].api_key_file`: a kind=openai profile's key from a 0600
  file under `~/.config/nagent/keys/`, which read-lane commands cannot read
  (for the worker, where `NAGENT_API_KEY` does not exist).
- `[worker.env]`: replaces the variables `install` copies from the login
  shell (`PATH`, `LANG`, `LC_ALL`, `GOOGLE_APPLICATION_CREDENTIALS`,
  `CLOUDSDK_CONFIG`, `NO_PROXY`); no other name.
- Telemetry: `worker.state`, `trigger.fired`, `trigger.missed`.
- `make workerprobe` builds `tools/workerprobe`, which measured launchd,
  sleep, the screen lock, TCC and the keychain on the machine.

## [0.1.4] - 2026-11-30

### Fixed

- The startup note for a built-in web tool left out on a kind=openai profile
  (`web_search` on main's, `web_fetch` on summary's) was English in a
  Japanese session, and was printed at every start even when the MCP server
  it names as the stand-in (brave-search, web-fetch) was connected, leaving
  nothing to do. It is now in the operator's language, says to connect the
  stand-in, and is not printed while the stand-in is connected.

## [0.1.3] - 2026-11-30

### Changed

- The working records — the coverage table, the settlement tables, the test
  reconciliation, the verification records, the upstream intake and the issue
  drafts — are now an English/Japanese pair in `docs/{en,ja}/work/`, like
  every other document, instead of Japanese only in `docs/work/`. The
  Japanese stays the record (the issue drafts: the English, as filed). The
  scripts that built the tables moved to `tools/work/`.

## [0.1.2] - 2026-11-30

### Fixed

From gem-agent v0.110.5 and lagent v0.34.4:

- A skill's description and argument hint fold to one line of printable
  runes in the skills catalog and the `/skills` usage line: a Unicode line
  separator, a bidi override or an `argument-hint: |` block no longer
  reaches them as written.
- The librarian's catalogue clips each MCP parameter name to 64 runes, as
  it clips the description.
- The model's text stays on one line where the runtime reports it: the
  round-limit evidence and question (each call, the loop's detail, the
  reviewer's reason, a review error), the call and purpose lines, the
  auto-approved notice, the one-shot denial lines and the approval
  prompt's reason. A newline in a command, a tool name or a reviewer's
  reason no longer adds a line shaped like the runtime's own.
- An OpenAI-compatible server's response is bounded by every byte of the
  stream, not by the text and arguments kept, so a server streaming
  reasoning or empty tool-call chunks without end is stopped at 64 MiB.
  The live thought tail keeps its last 8 KiB.

## [0.1.1] - 2026-11-30

### Fixed

- `agent_info` named the summary use by model only — and only when its name
  differed from main's — and did not name the librarian at all. It now names
  every use with a slot of its own with its model and thinking level, as
  `/settings` and the startup `uses` lines do; the librarian only under
  `[mcp].advertise = "on-request"`, where it runs.
- `config.example.toml` said `[model].context_window`, a key nagent does not
  have; it is `[model.main].context_window`.

### Changed

- The configuration samples (`config.example.toml`,
  `nagent.example.project.toml` and the one in the configuration reference)
  point at the manual's sections instead of gem-agent's ADRs and nagent's
  design, and no longer send the operator to a model-tier bench nagent does
  not ship. `[model.summary]` and `[model.librarian]` show their `thinking`
  key, and the samples and manual 15.3 say which work runs on which use: the
  file search's sub-agent, `web_search` and compaction run on main at main's
  level, `/thinking` included, and `/riskbook learn` on summary.

- The manual no longer reads as if nagent ran on Gemini alone: what the
  model is, where the conversation goes and what it costs, the requirements,
  the troubleshooting rows and the startup display cover both kinds of
  profile. Appendix H becomes the migration guide for gem-agent and lagent
  operators — `nagent import`, what follows the kind, what changes for each
  (what review loosens for a lagent operator included) and the variables to
  unset. Appendix A lists `nagent import`, and `none` is named for
  `--thinking` and `/thinking` in the manual and the references.

## [0.1.0] - 2026-11-30

### Added

- The project scaffold: the root command answers `--version`.
- gem-agent 97eb24f's `cmd/` and `internal/`, the manual and reference
  documents, the configuration samples and the development tools, with
  product names, environment variables and the project file renamed to
  `nagent`, `NAGENT_` and `.nagent.toml`. The write lane and the file tools
  keep protecting `.gem-agent.toml` and `.lagent.toml` too, since the older
  runtimes may open the same projects.
- Backend profiles: `[backend.<name>]` (kind `vertex` or `openai`) and the
  four uses `[model.main]`, `[model.risk]`, `[model.summary]` and
  `[model.librarian]`, replacing `[gcp]` and `[model]`. A use with nothing
  written is the same as main (the librarian: the same as risk); anything
  written gives it a slot of its own (gem-agent's rule). The banner lists
  what each use resolved to, `/settings` shows every profile and use with
  where its values came from, and startup notes an environment variable that
  did not apply and risk evaluation assigned to a kind=openai profile.
- kind=openai profiles reach any OpenAI-compatible server (LM Studio,
  mlx-serve, Ollama) through lagent 8c9ad65's standard-library client,
  given the thinking dial, the slots and the retry record the Vertex
  client has. The profile takes lagent's defaults and checks (provider
  `lmstudio`, base URL `http://localhost:1234/v1`, a written window for a
  plain `openai` provider), and `NAGENT_REASONING_EFFORT` sets main's
  level. On this kind `web_search`/`web_fetch` are left out with a note
  naming the MCP stand-ins, a PDF, audio or video is refused with the
  reason, an unreported context window stays unknown, a risk slot on
  mlx-serve with an unlisted model stops the start, the status line warns
  after 90 seconds of silence, and the system prompt does not tell the
  model it is Gemini.
- Words the model reads, from lagent (design §5.5, decision 3): every cut
  result names the way to the rest (`offset=N reads on`, a line window
  ending on a whole line with `start_line=K reads on`, a long line's byte
  window, "narrow the path or pattern" for a cut listing or search); a path
  refused outside every root names `request_directory` when the session has
  it, and so does the operator's refusal of such a write; a network client
  failing silently in the read lane (`curl -s`) gets the read lane's note;
  `file_info` and `read_file` say what they do with a credential file.
- An `@` reference that cannot be attached is told to the model as
  `[not attached: <path>]` with the reason quoted as data, not only to the
  operator; an image
  dropped on the terminal (an absolute or `~/` image path with no `@`)
  attaches; and `\ ` in a path is read as a space (design B-agent-18,
  B-mention-03, -04; from lagent).
- The round-limit question lists the turn's last eight calls beside the
  progress review's verdict; a failing model-tier judgment is said once a
  session, naming `[model.risk]`; a call the loop guard stopped is
  recorded as `tool_skipped` (design B-agent-11, -08, -02; from lagent).
- Compaction, from lagent, on every backend: a notice before the
  summariser call; the retained tail bounded by size and the summariser's
  input fitted to half the window; a compaction that cannot get under the
  threshold declined once with the reason; a summary cut by the output
  limit or naming the session's data tag refused; a shown image named in
  the summariser's input; and `/compact` clearing the TUI's context gauge.
  On kind=openai the trigger is the projected size of the request about
  to be sent, the first check waits for the window lookup, and an empty
  or blank response is asked again twice (design B-agent-19, -26 to -29,
  -32, -34, B-cmd-30).
- Under `[mcp].advertise = "on-request"` the server catalog carries the
  first sentence of what each server says about itself at start (its
  `instructions`, clipped), from lagent (design B-cmd-06).
- `/remember [global] <name> <fact>` and `/forget [global] <name>`, the
  operator's own memory writes without approval, and `/clear` re-reads the
  memories for the new conversation (design B-cmd-20; from lagent).
  `/help` and completion list them, and `/compact` is described as the
  older part, not half. A test pins that there is no `version`
  subcommand (design §5.2).
- A tool call whose arguments are not a JSON object is answered with the
  reason and not run, and the operator is told; a call the output limit
  cut is routed to split the work without dropping content (design §3.2,
  lagent d0660e7, 20d4bae, fc8d528 and f27c61f).
- `make lint` (and so `make check`) fails on a file gofmt would rewrite:
  `.golangci.yml` enables the gofmt formatter, as gem-agent and lagent do.
  golangci-lint v2 runs no formatter unless one is named.
- The RFP, architecture, detailed design and development plan (English and
  Japanese), and ADR-0001 (gem-agent and lagent are the starting points,
  pinned by commit).
- `nagent import gem-agent|lagent [--dry-run]` copies the older runtime's
  configuration (converted to profiles and uses), MCP servers, instruction
  files, skills, risk rules, approval policy, memories and persistent-file
  snapshots into nagent's places, listing every value it moved and every
  item it left. The older directories are only read, a file nagent has is
  never replaced, and the second import adds its profile beside the
  first's. `nagent import --project` copies a project's `.gem-agent.toml`
  or `.lagent.toml` to `.nagent.toml`, and the start names such a file
  when `.nagent.toml` is missing (design §4).
- The README, the attachments reference and the RFP name the roles the GCS
  relay of audio and video needs, measured with a service account holding
  only them: `roles/storage.objectCreator` and `roles/storage.objectViewer`
  on the bucket, `roles/serviceusage.serviceUsageConsumer` on the project.
  Vertex reads the object with its own service agent.
- Audit events go to up to three destinations at once, each in its own
  table (design §6): `[telemetry.local]`, on by default, writes one JSON line
  per event to `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl` (owner-only,
  a day's file capped, old days removed at startup, never waiting on the
  session — what it drops is counted in `/usage` and a `telemetry.dropped`
  event); `[telemetry.otlp]` and `[telemetry.cloud_logging]` replace
  gem-agent's one-destination `[telemetry]`, which is refused with the tables
  to write and converted by `nagent import gem-agent`. `session.start` names
  each use's profile, kind, model and thinking; `model.usage`, the
  transcript's `usage` records and its header name the use and profile;
  `import.done` records an import as counts.
- A test runs the coverage table's extraction (go/ast) on nagent's own
  tree and checks all 324 rows — every flag, subcommand, slash command,
  config key, environment variable, tool, hook contract, record and file
  gem-agent or lagent had — against how the design settled it (design
  §7.3).

### Security

- `golang.org/x/crypto` v0.59.0, with x/sys, x/term, x/text and x/sync
  moving with it (gem-agent 9ee0576): govulncheck no longer reports
  GO-2026-5932, reached through the Vertex AI SDK but not called.

### Fixed

- Operator text: the read-only lane's refusal says the same in English and
  Japanese, the declined-trust note says which line to delete to be asked
  again, the memory commands say "or after /clear", and the manual quotes
  the Japanese flush notice.
- `nagent import`: a config.toml whose project or model the older runtime
  took from its environment is converted with those values left for you
  to write or set, instead of skipped whole; a snapshot or directory that
  cannot be read is named in the list; a file is written where hard links
  are not supported, still never over an existing one; a project file
  that is a FIFO is refused at once; a state directory whose marker names
  no absolute path is not copied; a skill file that changes while
  importing leaves the skill out; and the notice for a project with both
  older files names a command that works. A second import of a gem-agent
  config that names no project gives the `[backend.gemini]` lines to add
  with the project, and the start no longer offers `NAGENT_PROJECT` for a
  profile that is not main's.
- `model.usage` reaches the audit stream for every model call the
  transcript records, not only the main loop's: risk and progress
  reviews, compaction and the side calls carry their use and profile.
  With the transcript off (its directory unusable, which the start warns
  about), only the main loop's rounds are events.
- An audit destination that cannot be built (an OTLP `headers_file` that
  others can read, Cloud Logging without credentials) is off for the
  session with one warning, and so is a local log that cannot open; the
  others carry on, and a /clear does not leak a half-built one. Two sessions on the
  same day share the local log's day cap.
- The model's notes on the write lane name every file it denies inside the
  project, `.gem-agent.toml`, `AGENT.md` and `GEMINI.md` included.
- Server and model text cannot add lines where the runtime writes one
  per item: a parameter name in the librarian catalogue, and a command
  with newlines in the round question's recent calls, are folded to one
  line.
- On a re-asking profile, the nudge after an empty response rides the
  re-send alone, not every later round of the turn.
- On a kind=openai main, the `/settings` thinking row cycles through
  `none`, and `--thinking`'s help and `/thinking`'s usage name it.
- A key of the other kind written empty (`bucket = ""` in a kind=openai
  profile) stops the start like any other such key.
- From an OpenAI-compatible server: a tool call whose arguments are
  `null` is refused like any other non-object instead of running on the
  tool's defaults; a response that passes 64 MiB without ending is
  stopped; and two profiles tracing into the same directory never write
  over each other's files.
- A slot on another profile than main's records its model retries in the
  transcript, as main and the slots on main's profile do.
- A resume checks a compaction record against the history it rebuilt: the
  record now names how many messages there were (`before`), and a
  different count refuses the resume, on top of the refusal when a line
  before the record could not be read (design B-session-04 decided both;
  only the second was in). Found by the coverage-table test.

- A call the runtime refuses before the tool runs (an unknown or unloaded
  name, a call that names no lane, the read-only ceiling) is no longer
  counted as a run: such a refusal between two identical failures of a
  remote tool reset the "same error N times" streak (gem-agent 34c7b8f and
  544949f, after the pinned 97eb24f).
- A `search_files` or `list_tree` result cut at the output cap keeps its
  footers — the match count, the stop at the line or entry cap, the files
  the walk refused to read, what it ignored — after the cut instead of
  losing them to it; a tree cancelled before any row no longer starts with
  a blank line (gem-agent#5; gem-agent e656823 and aefa73d).
- Automatic compaction switched off by two failures comes back on `/clear`
  and in a new session, with the failure count and its one-time notice
  cleared; one the operator switched off in `/settings` stays off, and
  switching it back on there starts the count over (gem-agent#6; gem-agent
  7ba4630, 42271c6, 83ff79d and d1333ef; design §5.4, revised).
- The list `mcp_load` returns folds each tool's description to one line
  before its first sentence is taken, so a description with a newline
  cannot add a line of its own, such as a tool the server does not have;
  and an over-long MCP tool description is cut on a rune boundary rather
  than inside a multi-byte character (gem-agent 09d0ee3 and 3d4819d, found
  with lagent#3).
- `/settings` names the session as the source of `agent.auto_compact` after
  the runtime switched it off: the row credited `config.toml` or the
  default with a `false` neither of them had (inherited from gem-agent
  97eb24f; found while reconciling lagent's tests).
- The `--allow` help and the `/tools` marker say that credential reads, like
  blocked commands, still ask (lagent 8c9ad65's wording).
- An MCP tool's description is folded to one line before it joins the
  risk reviewer's input, so a description with newlines cannot write a
  labelled section of its own, such as a forged operator instruction; the
  `find_tools` list, the librarian's note, the withheld reason `/mcp` shows
  and the librarian catalogue are folded the same way (gem-agent 0bf0901,
  ee154fb and bbe0af7).
- An error from an OpenAI-compatible server longer than 600 bytes is cut on
  a character boundary in the message you see (lagent 0664e9d).
- A response that ended on `stop` or `tool_calls`, the normal endings of an
  OpenAI-compatible server, is no longer reported as cut off; an empty
  response cut by `length` or stopped by `content_filter` explains itself.
- The risk-on-a-local-model note mentions changing `thinking = "none"` only
  when the slot is at `none`.
- The configuration reference and the manual listed three environment
  variables; the profile variables of step 3 are listed too.
