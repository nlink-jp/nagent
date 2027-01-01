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

Both walks are ignore-aware: they skip dependencies and build output
during enumeration (gem-agent ADR-0052). Ignoring filters discovery only.

- **What is skipped:** well-known dependency and build directories
  (`node_modules`, `vendor`, `dist`, `target`, …) and `.gitignore`'d
  entries. Full gitignore semantics are implemented in-repo and
  cross-checked against `git check-ignore`.
- **How a skip shows:** ignored directories still appear, marked
  `[ignored]` (in `list_files` too), and every skip is reported with the
  escape hatch (`include_ignored=true`).
- **A walk explicitly rooted inside an ignored area** shows everything and
  says so.
- **Explicitly named paths** (`read_file` and friends) never consult the
  filter.

Measured on a real 19k-file Tauri project, what is skipped is 99.3% of what
the old walk scanned, and it was the noise: matches inside dependency READMEs, a
tree cap eaten 86% by `node_modules`.

The result shapes answer "where", not "first 200 lines" (gem-agent ADR-0052).

- **`search_files`** shows at most 5 match lines per file and counts the
  rest. It takes `include` (a gitignore-syntax file pattern such as
  `*.go` or `src/**`) and `mode="files"` for per-file counts only.
- **`list_tree`** elides big directories at a reported per-directory cap
  instead of letting one directory starve the rest. It takes
  `dirs_only=true` for a file-count-annotated directory skeleton (a
  directory with no subdirectories lists its files instead, gem-agent ADR-0084).

### Files not read and files not searched

The walks list every entry, credential-named or not (gem-agent ADR-0086 §3). The
kernel refuses the content and lists the name, so a name was never the
secret, and hiding it was a second rule over the same unbounded spelling
domain.

`search_files` runs inside the sandboxed child, so a file it may not read
is skipped by the kernel and **named** in the result —
`[not read: sub/.env — reading one needs the operator's approval]`,
the shape `grep -r` has. Past five names the rest are counted
(`… and 3 more`).

Every other file `search_files` did not search is counted too
(gem-agent ADR-0096 §4), so a "no matches" always comes with what was not
looked at. What is counted:

- files over 2 MB (named, up to five — the ones worth reading by `offset`
  or with a shell command)
- binary files (UTF-16 logs and gzip archives included)
- images
- unreadable files
- directories that could not be listed

It reads like this: `[not searched: 2 over 2 MB (logs/a.log, dump.json), 3
binary; 1 directory could not be listed]`.

Where that cage could not be installed on this machine, the walk
refuses the same list itself and prints the same line (gem-agent ADR-0086 §5, as
amended): the enforcer changes, the behaviour does not.

Both walks stop on Ctrl+C (gem-agent ADR-0065). They consult the turn's context
before every directory and file read (and every 1024 lines inside a
file), so an interrupt on a slow filesystem costs one syscall, not
the remaining project.

What was found stays a result, labelled as partial, and is kept in the
transcript for a resume. The label is
`[interrupted after N files scanned — results above are partial]` or
`[interrupted — the tree above is partial]`.

## Reading: `read_file`, `summarize_file` (gem-agent ADR-0014)

### Reading a window

`read_file` takes `start_line`/`end_line` to read a window instead of
the whole file — annotated, never masquerading as the full text, and
with no line-number prefixes, which would poison `edit_file`'s
exact-match contract. Everything the model reads is replayed on every
later round, so windows are the default working style.

`offset`/`length` read by bytes instead (gem-agent ADR-0096 §2). The line window
and the byte window are exclusive.

- **Arguments:** a negative `offset` counts from the end; `length`
  defaults to 20,000 bytes and is capped at 200 KB.
- **What comes back:** the note names the bytes actually returned —
  `[bytes 251839–252639 of 252639]`. The window is moved to rune
  boundaries, so a Japanese text never shows a broken character at either
  edge.
- **When to use it:** this is the route to the tail of one long line, which
  a line window cannot reach. A tool result saved to the work directory is
  typically a single line of JSON. A plain read cut at 200 KB names this
  route (`offset=N reads on`).

Every cut names the way to the rest (design B-tools-05, from lagent).

| The cut | What it says |
|---|---|
| A byte window stops short of the end | ends `— offset=N reads on` |
| A line window goes past the cap (it stops on a whole line) | adds `[start_line=K reads on]` |
| A line is too long for the cap (the line is cut) | `offset/length reads a long line whole` |
| A listing or a search (`list_tree`, `search_files`, a `file_info` batch) is cut at the output cap | `narrow the path or pattern to see the rest` |

### Credential files

A credential-named file is read only with the operator's yes
(gem-agent ADR-0085). See [approval](approval.md) for the details.

- **Which tools ask before a credential read** (gem-agent ADR-0085): `read_file`, `summarize_file`, `view_image`,
  `show_image`, `read_document` and `file_info` on a path matching the
  sandbox's credential list.
- **Which path is judged:** the real path, so a link to `.env` is a `.env`
  read. The committed templates (`.env.example` and friends) are ordinary
  files.
- **The prompt cannot be skipped:** these reads prompt in every mode, are
  never answered by a session `a`, a `"never"` policy or `--allow`, never
  go to the model tier, and are denied in `-p`.

Those reads run in a child process under a sandbox profile that denies the
credential list at the kernel (gem-agent ADR-0086), so the list is a prompt and
the kernel is the boundary. A path the list does not recognise is still
refused at the open, and that refusal reaches you as the same question.

### Reading a summary

`summarize_file` returns a short summary instead of the bytes, produced
by `[model.summary]` — a lightweight model sharing the main model's
client — or the main model when unset. File content reaches the
summariser nonce-wrapped with no tools, exactly like compaction; a
blocked summary is a reported error, never a silent empty one.

## Delegated search: `agentic_file_search` (gem-agent ADR-0037, routing gem-agent ADR-0062)

Given one question about the project, a child agent loop (on the main
model) explores it in its own isolated context and returns only a compact
report. The exploration, dead ends included, never enters the
conversation. It is gem-agent ADR-0014's principle generalised from one file to
one question.

- **When to use which:** `search_files` finds strings you already know;
  this answers "where/how is X done".
- **The child's tools:** a positive allowlist of read-only tools
  (orientation, windowed reads, summaries) — never shell, edits, web, MCP,
  or itself, so recursion is structurally impossible.
- **The child's limits:** 10 rounds, and a deny-all approval gate as
  fail-closed insurance.
- **What the report says:** what was *not* found is stated explicitly.
  Evidence comes as `path:line-range` with verbatim quotes, flagged lossy.
- **How the report is used:** it is to be trusted for answers, and re-read
  only for the lines the caller will edit or quote (gem-agent ADR-0062).
- **Display and records:** child tool calls render live as `↳ tool` lines,
  and every child audit event carries `agent="agentic_file_search"` in
  telemetry. Token spend shows in `/usage` as its own category.

Since gem-agent ADR-0062 the system prompt routes exploration here *first*
(self-navigation is the known-target path). Measurement had shown that the
tool never fired spontaneously while the prompt prescribed the manual
loop.

## Editing: `edit_file`, `write_file` (gem-agent ADR-0015)

### Changing a part: `edit_file`

`edit_file` keeps its exact-unique-string contract. Line numbers write
to the wrong place *silently* when stale; a string anchor fails loudly
or works.

On top of that it has what makes it cheap:

- **Several edits:** an `edits` array is applied in order and
  **atomically** — any failure writes nothing and names the failing edit
  and why it failed.
- **Renames:** `replace_all`.
- **Diagnosed misses:** a whitespace near-match is quoted with the file's
  real text and line, so the fix is a copy-paste, not a re-read.
- **Evidence on success:** the changed region comes back with its line
  span, so verification needs no read-back.

The intended loop: windowed read → one batched edit → verify from the
result.

### Writing a whole file: `write_file`

`write_file` is for new files — and for *deliberate* whole-file
replacement.

Overwriting an existing file of 2KB or more with content under 70% of
its current size is **refused** unless the call declares
`allow_shrink: true`.

- **The refusal** names both sizes and both remedies (targeted
  `edit_file`, or re-read then declare).
- **The declaration is recorded:** it is an argument, so it is visible on
  the approval dialog and recorded in the transcript. A shrinking rewrite
  is possible, just never silent.
- **The overwrite note:** the dialog also annotates any overwrite with what
  it replaces (`replaces existing file: 42KB → 8KB`).

Whole-file replacement is where large documents used to die (gem-agent ADR-0051).
A model revising a big file it holds only partially or post-compaction
regenerates the whole thing from memory. Everything it does not reproduce
verbatim is silently destroyed, and it was reported as success.

### Copying: `write_file` with `from`

`write_file` also copies: `from` instead of `content` names an existing
file whose bytes become the new file (gem-agent ADR-0105). It is how a saved tool
result — every MCP result is saved in the work directory — is kept as
evidence without the model re-typing it.

- **Check:** the copy is byte for byte, read back and checked, and its
  result reports the sha256 (`copied <n> bytes from <from> to <path>
  (sha256 <hex>)`).
- **Destination:** judged exactly as a write of content (in the project it
  needs no approval). The shrink guard compares the source's size.
- **Source:** one regular file in the project, the work directory or an
  added directory, at most 32 MiB. Above that the copy is refused, never
  cut.
- **Credential material** is never copied and never asked about.
- **On the approval:** the call's detail names the source and its size
  (`copies <from> (31KB)`), so a copy that needs approval (into
  `AGENTS.md`, say) is not approved blind. No bytes of the source are
  shown.

A subset of rows or another format is a derivation, not a copy: use a
shell command, whose command line the transcript keeps.

## `file_info` (gem-agent ADR-0016)

What a file *is* without reading it into context — the IR opening moves in
one read-only call. It returns:

- **Type**, judged from the content (`file`-command style: Mach-O/ELF/PE,
  archives, scripts). The extension is shown but never trusted.
- **Size, mode, modified and created times.** nagent is macOS-only by
  design, so the Darwin field for the **created** time is free.
- **Hashes:** the MD5/SHA1/SHA256 trio that hash-lookup tools consume.

Batch via `paths`. Symlinks are reported, never silently followed.

## `view_image`, `read_document`

`view_image` lets the model look at an image file in the project
mid-loop (MCP servers produce them: urlscan screenshots, pcap
extraction) — confined like `read_file`, MIME sniffed from
bytes.

`read_document` reads documents.

- **PDF:** read natively (layout, tables, scans). With main on a
  kind=openai profile, which takes text and images only, a PDF is refused
  with the reason (design J-tools-2).
- **Word/Excel/PowerPoint:** the text is extracted locally with the
  standard library, on every profile alike.

Operator-side attachment routes for both live in
[attachments](attachments.md).

## `shell_exec`

Runs a shell command wrapped in macOS sandbox-exec in the lane the
model declares with `access` (gem-agent ADR-0073). Every lane detaches the
command from your terminal. See [approval](approval.md) for what each
lane denies.

### The three lanes

| Lane | What it can do | Approval |
|---|---|---|
| `read` (default) | writes only its private scratch; no network | runs without a prompt where the lane was verified at startup |
| `write` | writes the project, the work directory and the added write directories; network allowed | approval-gated |
| `operator` | the full gem-agent ADR-0001 profile | you always decide |

**The `read` lane**

- **What it cannot do:** no network, no IPC, no preference writes, and no
  credential or `~/Library` reads. The project and the work directory are
  read even when they lie in `~/Library`, as in cloud storage (gem-agent ADR-0102).
- **Go builds:** the Go build cache is pointed into the private scratch in
  every lane, so `go build`, `go vet` and `go test` run here unasked
  (gem-agent ADR-0084). A build that writes its binary into the project needs
  `write`.

**The `write` lane**

- **What it denies:** writes to the instruction/configuration files and to
  `.git` itself, hooks and config; credential reads too.
- **Verified at startup too:** where its denials cannot be confirmed, the
  session runs unconfined and every command asks you.

What holds for every lane:

- `ps` and `top` run under no Seatbelt profile.
- There is a timeout and an output cap, and the exit status is surfaced. A
  refusal comes back with the lane to ask for.
- Enforcement is covered by a real Seatbelt test over the three profiles.

The `!command` input route runs in the operator lane without the prompt
because you typed it (see [interface](interface.md)).

### Long output

Output past 20,000 bytes keeps its first 15,000 and last 5,000 bytes —
a script's closing totals come last. The whole stream is saved to
the session work directory (up to 32 MiB) once it outgrows the cap, so
nothing it printed is lost (gem-agent ADR-0096 §3). Output that fits leaves no
file.

- **The note** names the bytes shown and the file: `[output: 1204331 bytes;
  shown: bytes 0–15000 and 1199331–1204331; the whole output is saved:
  <path>]`. `read_file` reads it by `offset`.
- **nagent writes that file,** not the command: it holds the pipe, so the
  read lane still writes nothing but its own scratch.
- **The saved file is private** (`0600`).
- **When nothing is saved:** the operator lane is not saved — it may read
  credentials, and a copy in the work directory would be readable without
  approval. Neither is any lane when the shell runs without the sandbox. In
  both cases the note says the middle was not saved.

## `datetime` (gem-agent ADR-0032)

A clock and a deterministic calendar — LLMs guess confidently at
exactly this arithmetic. Five ops:

| Op | What it returns |
|---|---|
| `now` | local/UTC/unix/weekday/ISO week |
| `info` | weekday, day of year, ISO week, days in month, leap year |
| `add` | signed calendar shifts; Go's month-end normalization is disclosed in the output when it fires |
| `diff` | calendar breakdown + total days/hours/minutes |
| `convert` | IANA timezone conversion |

Business-day counts are refused by design: weekday arithmetic without a
holiday calendar is wrong exactly where it would be used.

The session-start date also rides the system prompt (cache-stable,
captured once per session), pointing the model here for the live moment. A
resumed session states the resume day and the day its conversation
began instead (gem-agent ADR-0097).

## `request_directory` (gem-agent ADR-0099 §4)

The model asks you for the use of a directory outside the project. The
arguments are `path`, `access` (`read` or `write`) and a one-sentence
`reason` for you.

- **Only the operator answers:** in every mode, the session allowlist, the
  model tier, a `never` policy and `--allow` never answer it. It is not
  registered under `-p`.
- **How to answer:** you approve or deny. To give it read-only, deny and
  type `/read-dir`.
- **After approval** it goes through the same grant as `/add-dir`: the
  rule, the real path read back, the probes (which really try the access),
  and nothing changed if any of them fails. A path that resolves through a
  link is refused with its real path.
- **How the model learns of it:** the roots appear in the system prompt
  from the next turn; the tool result says so at once.

## `ask_user` (gem-agent ADR-0036)

A structured mid-turn choice: the model presents a question and 2–8
options, and the operator picks one. The result names the choice, so there
is no end-the-turn round-trip.

- **Picking:** arrows/Tab to move and Enter to confirm, or the option's
  digit in one press.
- **Esc declines:** it returns a distinct "declined" result — information,
  not an error.
- **No approval:** read-only and never approval-gated (a gate on a question
  would be a dialog to permit a dialog).
- **Outside the TUI:** one-shot `-p` mode refuses informatively (nobody to
  ask); the plain REPL prompts with numbers on stderr.
- **No free-text option** by design: ending the turn and asking IS the
  free-text channel.

## `agent_info` (gem-agent ADR-0030)

The model's view of its own runtime. Read-only, no approval. It returns:

- version, platform, the model it runs as and its thinking level
- the model and level of each use with a slot of its own (summary, risk,
  and the librarian under on-request; a use without one rides another's)
- context occupancy, cumulative token usage (the `/usage` numbers — one
  accounting source) and limits
- approval/sandbox state and project trust
- connected MCP servers (as last connected — startup or the most recent
  `/mcp reload`) and skills

GCP identifiers and hostname are deliberately excluded.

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
  `[model.summary]` model, or the main model when that is unset. The page
  is fetched by the provider's infrastructure and read in the digest
  model's own context; only an **organized extraction** (key points with
  exact names/numbers/dates, caveats) enters this conversation.

`web_fetch` fetches server-side, which kills the SSRF class by
construction: localhost and your LAN are structurally unreachable. The
mirror cost is that intranet/authenticated pages cannot be fetched
(failures are reported with their retrieval status).

Web content is untrusted: digests return as ordinarily nonce-wrapped
tool results, and the fetch prompt carries the defensive framing for
the layer that cannot be wrapped.

## On-request MCP: `find_tools`, `mcp_load`, `mcp_call` (gem-agent ADR-0083; design §18)

Present only under `[mcp].advertise = "on-request"`. Every MCP tool is
registered, gated and recorded exactly as under `"all"`, but none is
declared to the model: the declarations are the built-ins, these three
tools among them, and they do not change during a session.

The system prompt carries, in this order:

1. The connected servers with their tool counts.
2. The **forms** of the tools shown from the start (the `preload` servers
   and what `--allow` names), inside a per-session nonce tag. The sentence
   before the tag names its content as untrusted data.
3. How to load the other tools.

A form is three lines:

1. `- server <server> / tool <tool>`. The tool's name is the one the server
   gave when it is a safe name (`[A-Za-z0-9_./-]`, 1–128 characters), the
   registered name otherwise.
2. The server's description, folded to one line and cut at 2000 characters.
3. `input:` with the input schema as one line of JSON.

### The three tools

| Tool | When |
|---|---|
| `find_tools(task)` | to find and load the tools that fit the task |
| `mcp_load(server, tools?)` | when the server is already known |
| `mcp_call(server, tool, arguments)` | to call an MCP tool |

**`find_tools(task)`** — the model describes the task in its own words. A
one-shot side call, the librarian, reads the whole catalogue (every
registered MCP tool's name, description and parameter names, nonce-wrapped
as untrusted data) and names the tools to load. They become callable from
the next call.

- **The result** gives up to 16 of their forms, each with the librarian's
  reason, and names the rest.
- **Withheld tools:** tools whose descriptions address the assistant rather
  than describe a tool are **withheld**. A withheld tool gets no form, a
  call to it is answered as for a tool that does not exist, and it is shown
  on `/mcp`. `/mcp load <server>` overrides.
- **Names the librarian invents** are ignored and said so.
- **Cost:** the call bills the librarian's slot (`[model.librarian]`,
  unset = the model tier's backend).
- **Errors:** it fails closed — on any error nothing loads.

**`mcp_load(server, tools?)`** — when the model already knows the server
(mcp-tactics names them).

- **With `server` only,** it loads the whole server without a librarian
  round and lists its tools one line each.
- **With `tools` too (at most 16),** it returns those tools' forms, names
  the ones the server does not have, and — when the server is not loaded —
  loads only those.
- **An unknown server** is refused with the servers that exist.

**`mcp_call(server, tool, arguments)`** — calls an MCP tool. Before
anything shows, judges, runs or records the call, the loop resolves it to
the real tool.

- **Arguments:** `server` must be a connected server's exact configured
  name. `tool` must be one of its tools, by the name the form gives (or the
  registered name). `arguments` must be an object.
- **The routed call** keeps the call id and is shown, approved,
  risk-evaluated, hooked, run and recorded under the real name. `mcp_call`'s
  `nagent_purpose` goes to the approval prompt and never to the server.
- **A call that does not resolve** (no such server, no such tool, arguments
  not an object) is answered in the loop with what to do and runs nothing.
- **A tool that is not loaded** is refused with how to load it.
- **Records:** the answer message keeps `mcp_call` as its name and records
  the real one as `routed_to`; telemetry's `tool.call` carries the real
  name and `via_mcp_call`.

### Loading and approval

Loading changes what the model can call and nothing else: a loaded tool
is approved, risk-evaluated and policed exactly as before.

- **Loading from the start:** `--allow mcp__<server>__*` preloads a server
  and `--allow mcp__<server>__<tool>` one tool, so a pipeline never depends
  on the model remembering to load.
- **Withheld tools:** a session allowlist entry or a grant for a tool the
  librarian withheld stays recorded and is unreachable until `/mcp load`
  lifts the flag.
- **The worker:** a worker's child runs under `"all"`, so a runbook cannot
  name `mcp_call` (nor `find_tools` or `mcp_load`).

## `alarm` (design §20.7)

Set, list or cancel an alarm, for work that finishes after the turn — an
MCP server's asynchronous job, say. When an alarm fires, a
notice reaches the model ([interface](interface.md#notices-design-20-nagent-adr-0004)).

- **`set`** takes `after_sec` (10 to 86,400) and a `memo` (at most 200
  characters) and answers with the id and a word to end the turn rather
  than wait.
- **`list`** gives the alarms not yet fired.
- **`cancel`** takes the `id`.

At most `[background].max_alarms` (default 32) can be set at once. Not
mutating and never approval-gated: it changes nothing outside nagent.
Registered only in the TUI: `-p`, the plain REPL and the worker's runs do
not have it.

## Background jobs (design §20.8–§20.9)

In the TUI, with `[background].max_jobs` above 0, `shell_exec` declares two
more arguments. Elsewhere neither is declared, and passing one is refused.

- **`background: true`** starts the command as a background job and answers
  at once with its id (`j1`), its lane and its time limit, and a word to
  end the turn rather than wait.
- **`timeout_sec`** (only with `background: true`) shortens the time limit,
  `[background].job_timeout_sec` by default, counted while the Mac is awake.

The command goes through the same lane, sandbox, approval and policy as in
the foreground; the approval says it runs in the background. It is refused
in the `operator` lane, without the sandbox, without a work directory, and
when `max_jobs` are already running.

The output goes to `background-<id>-<time>-<random>.txt` (0600) in the work
directory, up to shell_exec's save cap (32 MiB). Cancelling the turn does
not stop the job. When it ends, what it left running in its group or seen
under it is stopped, and a notice carries how it ended, the command, the
end of the output (4 KB) and the file's path
([interface](interface.md#notices-design-20-nagent-adr-0004)).

`background_job` manages this session's jobs. Not mutating and never
approval-gated.

- **`list`** gives the start of the command, the lane, the time run and the
  state (`running`, `exited`, `stopped`, `timed_out`, `failed`), and for an
  ended job its exit and output file (the last 20 ended jobs are kept).
- **`output`** takes the `id` and an optional `tail_bytes` (default
  4,000, up to `OutputCap`), and gives the end of the output so far.
- **`stop`** takes the `id`, stops the process tree and says how it ended
  (no notice follows).

## The rest

- `load_skill` — skills ([integration](integration.md))
- `save_memory` / `delete_memory` — agent memory ([sessions](sessions.md))
- `mcp__<server>__<tool>` — MCP tools ([integration](integration.md))

A failed MCP call says whose words the error is (gem-agent ADR-0075).

| Failure | What it shows |
|---|---|
| A result the server marked `isError` | `error: MCP server "x" answered <tool> with an error:` |
| The server's JSON-RPC error | `error: MCP server "x" rejected the call to <tool>: …` |
| The call itself failed (timeout, exit, transport) | `error: nagent could not complete <tool> on MCP server "x": …` |
