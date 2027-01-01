# Built-in tools

Every tool the model can call, what it returns, and the design decision
behind it. All file tools are confined to the project directory, the
session work directory and the directories you added, symlink escapes included. `/tools` lists them with each one's live
approval gate.

Every approval-gated tool — the built-in mutating ones below and every
MCP tool — takes one extra argument nagent adds to its schema:
`nagent_purpose`, the model's one-sentence statement of why the
call is needed, shown to the operator on the approval prompt (gem-agent ADR-0047). It is
removed again before the tool runs, so no MCP server receives an
argument its own schema never declared, and it is evidence for nothing
— see [approval](approval.md).

The name is namespaced so that a server's own argument names cannot
collide with it. If one ever does, nagent adds nothing to that tool, passes the argument through
untouched, and shows it among the arguments on the prompt like any
other — the approval prompt never drops an argument to make room for
an annotation.

## Orientation: `list_files`, `list_tree`, `search_files`

`list_tree` shows the project as a tree; `search_files` is a fast
dependency-free grep (regex or literal, binaries and `.git` skipped,
caps reported) — so orientation costs one call, not one round per
directory.

Both walks are ignore-aware (gem-agent ADR-0052): well-known dependency and
build directories (`node_modules`, `vendor`, `dist`, `target`, …) and
`.gitignore`'d entries — full gitignore semantics, implemented
in-repo and cross-checked against `git check-ignore` — are skipped
during enumeration. Measured on a real 19k-file Tauri project, that
is 99.3% of what the old walk scanned, and it was the noise: matches
inside dependency READMEs, a tree cap eaten 86% by `node_modules`.
Ignoring filters discovery only. Ignored directories still appear,
marked `[ignored]` (in `list_files` too); every skip is reported with
the escape hatch (`include_ignored=true`); a walk explicitly rooted
inside an ignored area shows everything and says so; and explicitly
named paths (`read_file` and friends) never consult the filter.

The result shapes answer "where", not "first 200 lines" (gem-agent ADR-0052):
`search_files` shows at most 5 match lines per file and counts the
rest, takes `include` (a gitignore-syntax file pattern such as
`*.go` or `src/**`) and `mode="files"` for per-file counts only;
`list_tree` elides big directories at a reported per-directory cap
instead of letting one directory starve the rest, and takes
`dirs_only=true` for a file-count-annotated directory skeleton (a
directory with no subdirectories lists its files instead, gem-agent ADR-0084).

The walks list every entry, credential-named or not (gem-agent ADR-0086 §3): the
kernel refuses the content and lists the name, so a name was never the
secret and hiding it was a second rule over the same unbounded spelling
domain. `search_files` runs inside the sandboxed child, so a file it
may not read is skipped by the kernel and **named** in the result —
`[not read: sub/.env — reading one needs the operator's approval]`,
the shape `grep -r` has; past five names the rest are counted
(`… and 3 more`).

Every other file `search_files` did not search is counted too
(gem-agent ADR-0096 §4): over 2 MB (named, up to five — the ones worth reading by
`offset` or with a shell command), binary (UTF-16 logs and gzip
archives included), images, unreadable files, and directories that
could not be listed — `[not searched: 2 over 2 MB (logs/a.log,
dump.json), 3 binary; 1 directory could not be listed]`. A "no matches"
always comes with what was not looked at.

Where that cage could not be installed on this machine, the walk
refuses the same list itself and prints the same line (gem-agent ADR-0086 §5, as
amended): the enforcer changes, the behaviour does not.

Both walks stop on Ctrl+C (gem-agent ADR-0065): they consult the turn's context
before every directory and file read (and every 1024 lines inside a
file), so an interrupt on a slow filesystem costs one syscall, not
the remaining project. What was found stays a result, labelled —
`[interrupted after N files scanned — results above are partial]`,
`[interrupted — the tree above is partial]` — and is kept in the
transcript for a resume.

## Reading: `read_file`, `summarize_file` (gem-agent ADR-0014)

`read_file` takes `start_line`/`end_line` to read a window instead of
the whole file — annotated, never masquerading as the full text, and
with no line-number prefixes, which would poison `edit_file`'s
exact-match contract. Everything the model reads is replayed on every
later round, so windows are the default working style.

`offset`/`length` read by bytes instead (gem-agent ADR-0096 §2): a negative
`offset` counts from the end, `length` defaults to 20,000 bytes and is
capped at 200 KB, and the note names the bytes actually returned —
`[bytes 251839–252639 of 252639]` — moved to rune boundaries, so a
Japanese text never shows a broken character at either edge. This is
the route to the tail of one long line, which a line window cannot
reach: a tool result saved to the work directory is typically a single
line of JSON. A plain read cut at 200 KB names it (`offset=N reads on`).
The two windows are exclusive.

Every cut names the way to the rest (design B-tools-05, from lagent): a
byte window that stops short of the end ends `— offset=N reads on`; a
line window past the cap stops on a whole line and adds
`[start_line=K reads on]`; a line too long for the cap is cut with
`offset/length reads a long line whole`; and a listing or a search cut
at the output cap (`list_tree`, `search_files`, a `file_info` batch)
says `narrow the path or pattern to see the rest`.

A credential-named file is read only with the operator's yes
(gem-agent ADR-0085): `read_file`, `summarize_file`, `view_image`, `show_image`,
`read_document` and `file_info` on a path matching the sandbox's credential list —
judged on the real path, so a link to `.env` is a `.env` read — prompt
in every mode, are never answered by a session `a`, a `"never"` policy
or `--allow`, never go to the model tier, and are denied in `-p`. Those
reads run in a child process under a sandbox profile that denies the
credential list at the kernel (gem-agent ADR-0086), so the list is a prompt and
the kernel is the boundary: a path the list does not recognise is still
refused at the open, and that refusal reaches you as the same question.
The committed templates (`.env.example` and friends) are ordinary files.
See [approval](approval.md).

`summarize_file` returns a short summary instead of the bytes, produced
by `[model.summary]` — a lightweight model sharing the main model's
client — or the main model when unset. File content reaches the
summariser nonce-wrapped with no tools, exactly like compaction; a
blocked summary is a reported error, never a silent empty one.

## Delegated search: `agentic_file_search` (gem-agent ADR-0037, routing gem-agent ADR-0062)

gem-agent ADR-0014's principle generalised from one file to one question: a
child agent loop (on the main model) explores the project in its own
isolated context and returns only a compact report — the exploration,
dead ends included, never enters the conversation. `search_files`
finds strings you already know; this answers "where/how is X done" —
and since gem-agent ADR-0062 the system prompt routes exploration here *first*
(self-navigation is the known-target path), after measurement showed
the tool had never fired spontaneously while the prompt prescribed
the manual loop.
The child gets a positive allowlist of read-only tools (orientation,
windowed reads, summaries — never shell, edits, web, MCP, or itself:
recursion is structurally impossible), 10 rounds, and a deny-all
approval gate as fail-closed insurance. The report contract names its
negative space — what was *not* found is stated explicitly — and
evidence comes as `path:line-range` with verbatim quotes, flagged
lossy: the report is to be trusted for answers, and re-read only for
the lines the caller will edit or quote (gem-agent ADR-0062). Child tool calls render
live as `↳ tool` lines, and every child audit event carries
`agent="agentic_file_search"` in telemetry; token spend shows in
`/usage` as its own category.

## Editing: `edit_file`, `write_file` (gem-agent ADR-0015)

`edit_file` keeps its exact-unique-string contract — line numbers write
to the wrong place *silently* when stale; a string anchor fails loudly
or works — and has what makes it cheap: an `edits` array applied in
order and **atomically** (any failure writes nothing and names the
failing edit), `replace_all` for renames, **diagnosed misses** (a
whitespace near-match is quoted with the file's real text and line, so
the fix is a copy-paste, not a re-read), and **evidence on success** —
the changed region with its line span, so verification needs no
read-back. The intended loop: windowed read → one batched edit → verify
from the result.

`write_file` is for new files — and for *deliberate* whole-file
replacement, which is where large documents used to die (gem-agent ADR-0051): a
model revising a big file it holds only partially or post-compaction
regenerates the whole thing from memory, and everything it does not
reproduce verbatim is silently destroyed, reported as success.
Overwriting an existing file of 2KB or more with content under 70% of
its current size is therefore **refused** unless the call declares
`allow_shrink: true`; the refusal names both sizes and both remedies
(targeted `edit_file`, or re-read then declare). The declaration is an
argument, so it is visible on the approval dialog and recorded in the
transcript — a shrinking rewrite is possible, just never silent. The
dialog also annotates any overwrite with what it replaces
(`replaces existing file: 42KB → 8KB`).

`write_file` also copies: `from` instead of `content` names an existing
file whose bytes become the new file (gem-agent ADR-0105). It is how a saved tool
result — every MCP result is saved in the work directory — is kept as
evidence without re-typing it: the copy is byte for byte, read back and
checked, and its result reports the sha256 (`copied <n> bytes from <from>
to <path> (sha256 <hex>)`). The destination is judged exactly as a write
of content (in the project it needs no approval), the shrink guard
compares the source's size, and the source must be one regular file in
the project, the work directory or an added directory, at most 32 MiB —
above that the copy is refused, never cut. Credential material is never
copied and never asked about. The call's detail names the source and
its size (`copies <from> (31KB)`), so a copy that needs approval (into
`AGENTS.md`, say) is not approved blind; no bytes of the source are
shown. A subset of rows or another format is a derivation: a shell
command, whose command line the transcript keeps.

## `file_info` (gem-agent ADR-0016)

What a file *is* without reading it into context — content-judged type
(`file`-command style: Mach-O/ELF/PE, archives, scripts; the extension
is shown but never trusted), size, mode, modified and **created** times
(macOS-only by design, so the Darwin field is free), and the
MD5/SHA1/SHA256 trio that hash-lookup tools consume — the IR opening
moves in one read-only call. Batch via `paths`; symlinks reported,
never silently followed.

## `view_image`, `read_document`

`view_image` lets the model look at an image file in the project
mid-loop (MCP servers produce them: urlscan screenshots, pcap
extraction) — confined like `read_file`, MIME sniffed from
bytes. `read_document` reads PDFs natively (layout, tables, scans) and
extracts Word/Excel/PowerPoint text locally with the standard library.
Operator-side attachment routes for both live in
[attachments](attachments.md). With main on a kind=openai profile, which
takes text and images only, `read_document` refuses a PDF with the
reason (design J-tools-2); Office files are extracted as everywhere.

## `shell_exec`

Runs a shell command wrapped in macOS sandbox-exec in the lane the
model declares with `access` (gem-agent ADR-0073): `read` (default — writes only
its private scratch, no network, no IPC, no preference writes, no
credential or `~/Library` reads — the project and the work directory are
read even when they lie there, as in cloud storage, gem-agent ADR-0102; runs without a prompt where the lane
was verified at startup; the Go build cache is pointed into that
scratch in every lane, so `go build`, `go vet` and `go test` run here
unasked — gem-agent ADR-0084 — while a build that writes its binary into the
project needs `write`), `write` (the project, the work directory and
the added write directories writable, network allowed, the instruction/configuration files and
`.git` itself, hooks and config denied, credential reads denied;
approval-gated; verified at startup too — where its denials cannot be
confirmed the session runs unconfined and every command asks you) or `operator` (the full gem-agent ADR-0001 profile; you always
decide). Every lane detaches the command from your terminal. `ps` and
`top` run under no Seatbelt profile. Enforcement is covered by a real
Seatbelt test over the three profiles. Timeout and output cap, exit
status surfaced, and a refusal comes back with the lane to ask for. The `!command` input route
runs in the operator lane without the prompt because you typed it (see
[interface](interface.md)). See [approval](approval.md) for what each
lane denies.

Output past 20,000 bytes keeps its first 15,000 and last 5,000 bytes —
a script's closing totals come last — and the whole stream is saved to
the session work directory (up to 32 MiB) once it outgrows the cap, so
nothing it printed is lost (gem-agent ADR-0096 §3). The note names the bytes shown
and the file: `[output: 1204331 bytes; shown: bytes 0–15000 and
1199331–1204331; the whole output is saved: <path>]`, which `read_file`
reads by `offset`. nagent writes that file, not the command: it holds
the pipe, so the read lane still writes nothing but its own scratch.
The operator lane is not saved — it may read credentials, and a copy in
the work directory would be readable without approval — and neither is
any lane when the shell runs without the sandbox; the note says the
middle was not saved. The saved file is private (`0600`). Output that
fits leaves no file.

## `datetime` (gem-agent ADR-0032)

A clock and a deterministic calendar — LLMs guess confidently at
exactly this arithmetic. Five ops: `now` (local/UTC/unix/weekday/ISO
week), `info` (weekday, day of year, ISO week, days in month, leap
year), `add` (signed calendar shifts — Go's month-end normalization is
disclosed in the output when it fires), `diff` (calendar breakdown +
total days/hours/minutes), `convert` (IANA timezone conversion).
Business-day counts are refused by design: weekday arithmetic without a
holiday calendar is wrong exactly where it would be used. The
session-start date also rides the system prompt (cache-stable, captured
once per session), pointing the model here for the live moment; a
resumed session states the resume day and the day its conversation
began instead (gem-agent ADR-0097).

## `request_directory` (gem-agent ADR-0099 §4)

The model asks for a directory outside the project — `path`, `access`
(`read` or `write`) and a one-sentence `reason` for you. It is
operator-only in every mode: the session allowlist, the model tier, a
`never` policy and `--allow` never answer it, and it is not registered
under `-p`. You approve or deny; to give it read-only, deny and type
`/read-dir`. After approval it goes through the same grant as
`/add-dir`: the rule, the real path read back, the probes, and nothing
changed if any of them fails. A path that resolves through a link is
refused with its real path. The roots appear in the system prompt from
the next turn; the tool result says so at once.

## `ask_user` (gem-agent ADR-0036)

A structured mid-turn choice: the model presents a question and 2–8
options, the operator picks one (arrows/Tab, the option's digit in one press,
Enter; Esc declines), and the result names the choice — no
end-the-turn round-trip. Read-only and never approval-gated (a gate
on a question would be a dialog to permit a dialog). Esc returns a
distinct "declined" result — information, not an error. One-shot `-p`
mode refuses informatively (nobody to ask); the plain REPL prompts
with numbers on stderr. No free-text option by design: ending the
turn and asking IS the free-text channel.

## `agent_info` (gem-agent ADR-0030)

The model's view of its own runtime — version, platform, the model it
runs as and its thinking level — and the model and level of each use
with a slot of its own (summary, risk, and the librarian under
on-request; a use without one rides another's) — context occupancy, cumulative token usage
(the `/usage` numbers — one accounting source), limits,
approval/sandbox state, project trust, and connected MCP servers (as
last connected — startup or the most recent `/mcp reload`) and skills.
Read-only, no approval. GCP identifiers and hostname deliberately
excluded.

There is no diagram tool (gem-agent ADR-0063): a ```` ```mermaid ```` fence in a
reply is rendered in place by the TUI when the terminal can draw it
faithfully, and shown as source otherwise. The model is told nothing
about diagrams — rendering is a view-layer concern, like everything
else the Markdown renderer does to a reply.

## Web access: `web_search`, `web_fetch` (gem-agent ADR-0017)

Both are Gemini's (search grounding, URL context): `web_search` is
registered only when main's profile is kind=vertex, `web_fetch` only
when summary's is, and startup names each one left out with the MCP
server that can stand in — unless that server is connected this session,
when nothing is printed (design §3.3).

Two egress tools, both **approval-gated by default** — the query or URL
itself is a channel where injected instructions could exfiltrate what
the model can read — and both relaxable per tool with the
[approval policy](approval.md) (`"web_search" = "never"`), which also
makes them usable in `-p` one-shot mode.

- **`web_search(query)`** — Grounding with Google Search on the main
  model: a grounded answer **with its sources** (title, domain, URI),
  so claims can be checked rather than believed. First-party and
  ToS-clean — the reason plain search APIs were not used.
- **`web_fetch(url, focus?)`** — the URL Context tool on the
  `[model.summary]` model, or the main model when that is unset: the page is fetched by the provider's
  infrastructure and read in the digest model's own context; only an
  **organized extraction** (key points with exact
  names/numbers/dates, caveats) enters this conversation. Server-side
  fetching kills the SSRF class by construction — localhost and your
  LAN are structurally unreachable — at the mirror cost that
  intranet/authenticated pages cannot be fetched (failures are
  reported with their retrieval status).

Web content is untrusted: digests return as ordinarily nonce-wrapped
tool results, and the fetch prompt carries the defensive framing for
the layer that cannot be wrapped.

## On-request MCP: `find_tools`, `mcp_load`, `mcp_call` (gem-agent ADR-0083; design §18)

Present only under `[mcp].advertise = "on-request"`. Every MCP tool is
registered, gated and recorded exactly as under `"all"`, but none is
declared to the model: the declarations are the built-ins, these three
tools among them, and they do not change during a session. The system
prompt lists the connected servers with their tool counts, then the
**forms** of the tools shown from the start (the `preload` servers and
what `--allow` names) inside a per-session nonce tag its lead sentence
names as untrusted data, then how to load. A form is three lines:
`- server <server> / tool <tool>`, the server's description folded to
one line and cut at 2000 characters, and `input:` with the input schema
as one line of JSON. The tool's name is the one the server gave when it
is a safe name (`[A-Za-z0-9_./-]`, 1–128), the registered name
otherwise.

- **`find_tools(task)`** — the model describes the task in its own
  words; a one-shot side call, the librarian, reads the whole
  catalogue (every registered MCP tool's name, description and
  parameter names, nonce-wrapped as untrusted data) and names the
  tools to load. They become callable from the next call; the result
  gives up to 16 of their forms, each with the librarian's reason, and
  names the rest. Tools whose descriptions address the assistant
  rather than describe a tool are **withheld** — no form, and a call
  to one is answered as for a tool that does not exist — and shown on
  `/mcp`; `/mcp load <server>` overrides. Names the librarian invents
  are ignored and said so. The call bills the librarian's slot
  (`[model.librarian]`, unset = the model tier's backend) and fails
  closed: on any error nothing loads.
- **`mcp_load(server, tools?)`** — when the model already knows the
  server (mcp-tactics names them). With `server` only, it loads the
  whole server without a librarian round and lists its tools one line
  each. With `tools` (at most 16), it returns those tools' forms, names
  the ones the server does not have, and — when the server is not
  loaded — loads only those. An unknown server is refused with the
  servers that exist.
- **`mcp_call(server, tool, arguments)`** — calls an MCP tool. Before
  anything shows, judges, runs or records the call, the loop resolves
  it to the real tool: `server` must be a connected server's exact
  configured name and `tool` one of its tools by the name the form
  gives (or the registered name); `arguments` must be an object. The
  routed call keeps the call id and is shown, approved, risk-evaluated,
  hooked, run and recorded under the real name; `mcp_call`'s
  `nagent_purpose` goes to the approval prompt and never to the
  server. A call that does not resolve (no such server, no such tool,
  arguments not an object) is answered in the loop with what to do and
  runs nothing; a tool that is not loaded is refused with how to load
  it. The answer message keeps `mcp_call` as its name and records the
  real one as `routed_to`; telemetry's `tool.call` carries the real
  name and `via_mcp_call`.

Loading changes what the model can call and nothing else: a loaded tool
is approved, risk-evaluated and policed exactly as before. `--allow
mcp__<server>__*` preloads a server and `--allow mcp__<server>__<tool>`
one tool, so a pipeline never depends on the model remembering to
load; a session allowlist entry or a grant for a tool the librarian
withheld stays recorded and is unreachable until `/mcp load` lifts
the flag. A worker's child runs under `"all"`, so a runbook cannot name
`mcp_call` (nor `find_tools` or `mcp_load`).

## `alarm` (design §20.7)

Set, list or cancel an alarm, for work that finishes after the turn — an
MCP server's asynchronous job, say. `set` takes `after_sec` (10 to 86,400)
and a `memo` (at most 200 characters) and answers with the id and a word
to end the turn rather than wait; `list` gives the alarms not yet fired;
`cancel` takes the `id`. At most `[background].max_alarms` (default 32) at
once. Not mutating and never approval-gated: it changes nothing outside
nagent. When an alarm fires, a
notice reaches the model ([interface](interface.md#notices-design-20-nagent-adr-0004)).
Registered only in the TUI: `-p`, the plain REPL and the worker's runs do
not have it.

## Background jobs (design §20.8–§20.9)

In the TUI, with `[background].max_jobs` above 0, `shell_exec` declares two
more arguments. `background: true` starts the command as a background job
and answers at once with its id (`j1`), its lane and its time limit, and a
word to end the turn rather than wait. `timeout_sec` (only with
`background: true`) shortens the time limit, `[background].job_timeout_sec`
by default, counted while the Mac is awake. The command goes through the
same lane, sandbox, approval and policy as in the foreground; the approval
says it runs in the background. Refused in the `operator` lane, without the
sandbox, without a work directory, and past `max_jobs` running at once.
Elsewhere neither argument is declared, and passing one is refused.

The output goes to `background-<id>-<time>-<random>.txt` (0600) in the work
directory, up to shell_exec's save cap (32 MiB). Cancelling the turn does
not stop the job. When it ends, what it left running in its group or seen
under it is stopped, and a notice carries how it ended, the command, the
end of the output (4 KB) and the file's path
([interface](interface.md#notices-design-20-nagent-adr-0004)).

`background_job` manages this session's jobs: `list` (the start of the
command, lane, time run, state — `running`, `exited`, `stopped`,
`timed_out`, `failed` — and for an ended job its exit and output file; the
last 20 ended jobs are kept), `output` (`id`, optional `tail_bytes` up to
`OutputCap`, default 4,000: the end of the output so far) and `stop` (`id`:
stops the process tree and says how it ended; no notice follows). Not
mutating and never approval-gated.

## The rest

`load_skill` (skills — see [integration](integration.md)),
`save_memory` / `delete_memory` (agent memory — see
[sessions](sessions.md)), and MCP tools as `mcp__<server>__<tool>`
(see [integration](integration.md)). A failed MCP call says whose words
the error is (gem-agent ADR-0075): `error: MCP server "x" answered <tool> with an
error:` for a result the server marked `isError`, `error: MCP server
"x" rejected the call to <tool>: …` for the server's JSON-RPC error, and
`error: nagent could not complete <tool> on MCP server "x": …` when
the call itself failed (timeout, exit, transport).
