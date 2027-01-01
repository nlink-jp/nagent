# The interactive interface

The TUI, the plain REPL, one-shot mode, keys, slash commands, and
completion. What each surface shows and why it behaves the way it does.

## TUI

Bubble Tea in inline mode — native scrollback and copy/paste keep
working. Streaming output with a spinner/status line, an input box with
↑↓ history and multi-line editing, styled tool events, an approval
dialog, and glamour-rendered Markdown responses (wrapped at your
terminal's width, so copied lines are not broken by an artificial cap).

A line that runs is echoed into the scrollback before its answer — a
blank line, then `> ` and what you typed (`! ` for a shell escape); a
line queued during a turn is echoed when it runs. The input box clears
on submit, so without it a slash command's output would begin flush
against the previous one, naming nothing. `/settings` is the exception:
its answer is the panel, not the scrollback.

The input box and its status line pin to the window bottom (like Claude
Code), while the conversation scrolls above with native terminal
scrollback intact (gem-agent ADR-0003; the screen is cleared once at startup). The
status line shows `⚡auto` when auto-approve is on, the model, current
context occupancy against the model's window (auto-detected from model
metadata, or `[model.main].context_window`), cumulative token consumption,
the live cache hit share (`cache NN%`), and the project directory.

### Arguments, pipes and one-shot mode

**A positional argument** is the first interactive turn (gem-agent ADR-0064).
`nagent "run the tests"` submits it once the banner has printed; after
that the session is ordinary interactive nagent.

- **How it is handled** — through the exact typed path, so `!` shell
  escape, slash commands, `/skill` expansion and `@` mentions all work,
  and it lands in the input history.
- **With other flags** — it composes with `--continue`/`--resume`/`--auto`
  unchanged. Combining it with `-p` is an error, since the two select
  different session shapes.
- **In the piped fallback** — the argument runs before the first stdin
  line.

**A pipe on stdin without `-p`** is **your own input**, as if you had typed
it (gem-agent ADR-0055 §3, gem-agent ADR-0110): `!` commands and slash commands in it run,
and its text is your instruction. Do not pipe third-party content this
way. Input is read with the paste-safe reader, so lines already
buffered together become one input.

**To hand a pipe to the model as data**, use `-p`:
`data | nagent -p "…"` attaches it and never treats it as prompt text
(gem-agent ADR-0055).

**The plain REPL**, which reads one line at a time, takes over
automatically in piped/scripted use. It answers the same slash commands,
`/mcp reload`, `/skills reload`, `/auto`, `/clear` and `/compact` included — only
`/settings` is read-only there, since editing needs the panel.

**One-shot mode** (`-p "<prompt>"`) runs a single turn, answers on stdout,
and denies mutating tools (pipe-friendly; a tool set to `"never"` in the
approval policy never asks, so it still runs — see
[approval](approval.md)).

### Mermaid diagrams

In the TUI, a ```` ```mermaid ```` fence in a reply is drawn where it stands,
as a picture or as box art.

| Where | Shown as |
|---|---|
| the TUI on iTerm2, kitty and Ghostty (`[tui].images`) | a picture |
| the TUI with no image protocol | Unicode box art |
| `-p` and the plain REPL | the source, as the model wrote it |

Rendering happens at display time; it is a view-layer concern like
everything else the Markdown renderer does. The transcript keeps the
model's source verbatim, and the model is told nothing about diagrams —
no tool, no format preference, no prohibition. Files the model writes are
untouched.

**Box art** (gem-agent ADR-0042, gem-agent ADR-0063)

- **What it draws** — flowchart/graph (any direction, subgraphs; node
  shapes are drawn as boxes), sequenceDiagram with ASCII labels, and
  erDiagram.
- **Size** — there is no width or height gate: art wider than the
  terminal wraps there, taller art scrolls. Overflow loses no
  information, and readability is the operator's call.
- **A wrong diagram is never shown** — every label in the source must
  appear in the art and every edge must draw exactly one arrowhead, or
  the source is shown instead, with a one-line note saying why.
- **Types it does not know** — gantt, classDiagram and the like pass
  through as source, note-free.

**Pictures** (gem-agent ADR-0092)

mermaid-render draws the fence as the model wrote it.

- **What it draws** — flowchart / graph, sequenceDiagram, erDiagram, pie
  chart, state diagram, gantt and mind map, with any labels a font has.
- **Size** — one em of the picture's text is one line of the terminal's,
  and its width comes from the cell's own shape. A picture wider than the
  terminal shrinks. A taller one is not shrunk (on kitty it is drawn in
  bands of at most half the screen), and its top scrolls into the
  scrollback like a long reply's.
- **What the engine refuses** — shown as source with the note; it never
  falls back to box art. That covers a syntax error, a construct it does
  not draw (nested subgraphs, for now), a character no font has, a limit,
  a PNG over 2 MiB, and a layout that breaks its own checks.
- **Font** — `[tui.diagram]` (configuration.md).
- **When the window's width changes** — narrowing it keeps the pictures on
  the screen: only the rows the input frame gained by re-wrapping are
  erased. While the width is changing the frame is drawn short, then in
  full once it stops (gem-agent ADR-0094).

## What prints at startup (gem-agent ADR-0078)

A line earns a place at startup only if nothing else will say it. That
leaves five kinds, of which an ordinary session shows the first three:

```
nagent vX.Y.Z — gemini-3.8-flash
instructions: ~/.config/nagent/AGENTS.md, ../CLAUDE.md, AGENTS.md
mcp: 24 servers, 249 tools · skills: 5 · memory: 3 (/mcp /skills /memory)
```

The plain REPL adds `/help for commands, Ctrl+D to quit` after it; the
TUI has its own chrome for that.

- **the build and the model** — what this session is and what it spends.
  Not the GCP project or location: `/settings` shows those on request,
  and they do not belong in every screenshot.
- **`instructions:`** — files found on disk that change how the agent
  behaves. You did not type them and no command lists them.
- **one counts row** — with the commands that expand it. `/mcp` prints
  the servers one per line, `/skills` and `/memory` the same.
- **`resumed:`**, when a session was resumed.
- **`auto-approve: ON at start`**, when the session begins approving its
  own mutating tools. The TUI footer carries it afterwards; the plain
  REPL has no footer, and one-shot prints its own form naming `--auto`.

Everything abnormal also prints, and only when it applies: a disabled or
unverified sandbox, an untrusted project, an MCP server that would not
start, a policy entry that was ignored, a stale `[mcp] exclude` name,
session work directories that have grown. Each carries the command that
addresses it.

**What is not there** is deliberate. Each item can be read elsewhere:

| Information | Where to read it |
|---|---|
| the project directory and the model | the footer, continuously, in the TUI; `/settings` in the plain REPL, which has no footer |
| the approval policy | `/tools` |
| the risk rulebook | `/riskbook` |
| the session list | `nagent sessions` |
| the resume command | printed again at exit |

One-shot has neither a footer nor `/settings`: it prints the abnormal
lines and nothing else. The directory the file tools are confined to is
the symlink-resolved form of the one you launched in.

The ordinary-case sandbox summary is not relocated — it is dropped, and the
banner speaks only when the sandbox is not ordinary. Before this rule the
banner ran to 28 wrapped rows on a machine with a full server list, and
nobody had decided to print them.

## Watching a turn run (gem-agent ADR-0033)

While a turn runs, the status line is live, not a static spinner:

    ⠸ thinking… 1m07s · 34 chunks · last 0s  (Ctrl+C interrupts)

— elapsed time, chunks received from the stream, and seconds since the
last one (thought and metadata chunks count — liveness, not
visibility).

- **Backoff retry** — after a transient error (429/5xx) the line shows
  `retry 2/5 (429) — waiting 1s` instead of silence.
- **A long silence** — normal: a long context or a large file write can
  keep the model quiet for minutes, and the line never calls it a problem.
- **A connection that has really died** — the turn ends with an error
  saying so, about 46s after the connection last delivered anything. Send
  a message to continue from there; what you sent and the work done so far
  are kept.
- **Any other timeout** — there is none: a slow turn runs until it finishes
  or you press Ctrl+C.
- **Main on a kind=openai profile** — its transport does not name a dead
  connection this way, so the line switches to
  `no data for 95s — the stream may be stalled` after 90 seconds of
  silence while no tool runs (lagent's warning; design §3.3).

### Interrupting a turn

Ctrl+C cancels the running turn. What was running is handled according to
its kind:

- **A shell command** — its whole process GROUP dies with it, so a skill's
  python (or anything else the command spawned) cannot keep the call
  hanging by holding the output pipe (gem-agent ADR-0034).
- **A file walk** — stops within one syscall and returns what it found,
  labelled partial.
- **Any other tool call** — if it has not returned one second after the
  cancel, the agent abandons it. The turn ends, the call may finish in the
  background, and the exit receipt counts such calls while they run
  (gem-agent ADR-0065).
- **A tool that is waiting on you** (`ask_user`) — left alone: you decide
  when it returns.

If a turn still ignores cancellation, a second Ctrl+C warns
and a third quits nagent — the transcript is written per event, so
everything up to the wedged call is already on disk. The plain REPL
and `-p` climb the same ladder; that forced exit returns status 130,
while a plain interrupted `-p` run exits 1 as before.

### Thought summaries

With `[tui].show_thoughts = true` (the default) the model's thought
summaries also stream into the live area in the dim style, replaced as
the real answer starts — the model narrates its own progress. Thoughts
are display-only: never written to the transcript, never replayed.
`false` restores the quiet spinner; the heartbeat and retry visibility
stay either way.

### At the round limit

**The round limit is an intervention, not a guillotine** (gem-agent ADR-0040).
At `[agent].max_turns` a progress review runs and a
dialog asks whether to continue — the verdict shown as evidence, with the
turn's last eight calls under it (design B-agent-11, from lagent). It is
answered like any ask dialog (digits, Esc).

- **In auto-approve mode** — a confident "progressing" continues by itself
  with a visible notice.
- **On a suspected loop** — three identical calls in a row raise the same
  dialog immediately, without waiting for the limit.
- **The hard cap** — 3× `max_turns`.
- **When a turn does stop** — progress is saved; saying "continue" resumes
  where it left off.

## Keys

Enter sends, ↑/↓ navigate input history, Ctrl+C interrupts a running
turn — at the prompt it clears the input box, or quits when the box is
already empty — and Ctrl+D quits. All of this is also in
`/help`. With a background job running or an alarm set, a quitting Ctrl+C
or Ctrl+D only warns; a second within 3 seconds quits (design §20.12).

**You can keep typing while a turn runs.** The input box stays visible
and live; Enter queues the message instead of sending it — the agent
loop owns the conversation until it returns — and it goes out as the
next turn once that one finishes cleanly. If the turn errors or you
interrupt it, the queued text comes back to the input box **unsent**,
because a message written against a turn that then failed is rarely
still the message you want (gem-agent ADR-0007). `!` and `/` commands cannot be
queued — interrupt first.

**Multi-line input**:

| Route | Availability |
|---|---|
| `Ctrl+J` | always — the reliable one |
| trailing `\` then `Enter` | always (the shell convention) |
| `Option`/`Alt` + `Enter` | only if your terminal sends Meta for Option |

Modifier+Enter combinations are a terminal limitation, not an
application choice: unless the terminal is configured to send an escape
prefix, `Option+Enter` and `Shift+Enter` arrive as an ordinary carriage
return, indistinguishable from submit — so they send the message. To
enable `Option+Enter`:

- **Terminal.app** — Settings → Profiles → Keyboard → *Use Option as Meta key*
- **iTerm2** — Settings → Profiles → Keys → Left Option key → *Esc+*

Pasting multi-line text always works regardless: the whole paste lands
in the input box as one message, never one LLM call per line.

## Slash commands

| Command | Does |
|---|---|
| `/help` | commands, file references, shell escape, keys |
| `/tools` | available tools with each one's LIVE approval gate |
| `/mcp` | connected MCP servers with their scope; `/mcp reload` reconnects them (gem-agent ADR-0039), and `/mcp load <server>` makes a server's tools callable by the model ([below](#mcp)) |
| `/auto` | auto-approve: `on`, `off`, or no argument to toggle (shift+tab toggles too, and works mid-run) |
| `/readonly` | the session's lane ceiling (`on` / `off`) and its watcher (`auto on` / `auto off`); no argument shows both ([below](#readonly)) |
| `/thinking` | the thinking level for this session; no argument shows the level and where it came from ([below](#thinking)) |
| `/add-dir <path>` | add a directory outside the project for this process, written like the project ([below](#add-dir)) |
| `/read-dir <path>` | the same, read only: the file tools and the read lane read it, no lane writes it |
| `/dirs` | the project, the work directory and every added directory with its level and source (`flag`, `config`, `slash`, `request`); a bare `/add-dir` or `/read-dir` shows the same |
| `/compact` | summarise the older part of the conversation now |
| `/settings` | every setting with its provenance; edit policy, session toggles, and which MCP servers and functions this session has (gem-agent ADR-0077 — Enter opens a server, ←→ turns one on or off) |
| `/riskbook` | the risk rules the auto-mode reviewer reads; `learn` drafts them from your answers (gem-agent ADR-0050) |
| `/show <path>` | draw an image in the terminal: PNG or JPEG, up to 2 MiB; the path may hold spaces, be quoted, or be a file dragged into the window (gem-agent ADR-0091) |
| `/usage` | the session's token statement (gem-agent ADR-0019) |
| `/memory` | persisted memories, global + this project |
| `/remember [global] <name> <fact>` | save a memory yourself, no approval |
| `/forget [global] <name>` | remove a memory |
| `/skills` | installed skills; `/skills reload` re-discovers them (gem-agent ADR-0039) |
| `/skill <name> [args]` | invoke a skill directly, no extra model round |
| `/version` | this build's version and platform, one line |
| `/jobs` | the alarms the model set and its background jobs; the TUI only, and it runs mid-turn ([below](#jobs)) |
| `/clear` | reset the conversation history; with a background job running, an alarm set or a notice held, it asks first ([below](#clear)) |
| `/title` | the session's title, and when automatic titling failed in this run, why; `/title <text>` sets it — at most 80 characters, refused past that, tidied as below (design §26.4) |
| `/quit` | exit (`/exit` is an alias; Ctrl+D also works) |

### `/mcp`

Under `[mcp].advertise = "on-request"` the listing also says which tools
the model can call (gem-agent ADR-0083; design §18.10):

- **At the top** — how many tools are declared to the model, and how many
  MCP tools are callable through `mcp_call` (how many of them shown from
  the start).
- **On each line** — what of the server the model can call (shown from the
  start, loaded, withheld).
- **Withheld tools** — the tools the librarian withheld are listed with its
  reason.

`/mcp load <server>` makes a server's tools callable by hand. It is also
the override for a withheld tool.

### `/readonly`

It changes two independent settings (gem-agent ADR-0080):

- **The lane ceiling** (`on` / `off`) — `on` caps the session at the `read`
  lane, so nothing outside its scratch changes. With the sandbox off, or
  its read lane unverified, the line says which part of that it cannot
  promise.
- **The watcher** (`auto on` / `auto off`) — bare `auto` arms it.

This is a separate axis from `/auto`: `/auto` decides who answers the gate,
`/readonly` what the session may reach.

### `/thinking`

The levels are `minimal`, `low`, `medium`, `high`, `xhigh` (and `none` or
`max` on a kind=openai main), or `default` (the model's own)
(gem-agent ADR-0098, gem-agent ADR-0118).

- **How long it lasts** — it applies from the next request and is never
  written to a file. A new process or `--resume` starts from config and
  `--thinking` again.
- **What it reaches** — everything that rides the main model. A slot of its
  own keeps its own level, and any key written in `[model.risk]`,
  `[model.summary]` or `[model.librarian]` makes one.
- **An unsupported level** — which levels a model accepts is
  model-dependent. An unsupported one fails the next request with a hint
  naming `/thinking`.

### `/add-dir`

The rule and the probes are those of `--add-dir`. There is no approval
prompt, since you typed it (gem-agent ADR-0099 §11).

- **Writing the path** — the rest of the line is the path. Spaces need no
  quoting, `~` is the home, and a relative path is relative to the project.
- **A path that resolves through a link** — adds nothing and names its real
  path; type that to add it.
- **With read roots** — on a read root it raises it to write. A write root
  around read roots absorbs them.
- **How long it lasts** — it stays across `/clear` and is never written to
  a file. The note shown when you add it says how to keep it.

### `/jobs`

Alarms are shown with the time left and the memo, background jobs with how
long they ran or how they ended (design §20.10).

- **`/jobs output <id>`** — shows the last lines of a job's output.
- **`/jobs stop <id>`** — cancels an alarm (`a…`) or stops a job (`j…`).

It is the one command that runs mid-turn. It works in the TUI only;
elsewhere it says so.

### `/clear`

With a background job running, an alarm set or a notice held, the choices
come in this order (design §20.11):

1. cancel the reset (Enter)
2. keep them and go on (the jobs' output files move to the new work
   directory)
3. stop them

### The summary at exit

Every interactive exit — `/quit`, Ctrl+C, Ctrl+D — ends with a
two-line summary: the session id with the resume command, and the
session's round/token totals. The last thing in the scrollback answers
"how do I get back to this?". A third line gives the number of
abandoned tool calls still running, when there are any.

With audit logging enabled the exit first says
`sending audit events… (up to 3s)` and flushes, instead of pausing
silently (gem-agent ADR-0065). It then prints the summary, which stays last.

### `/usage`

`/usage` breaks the session's tokens down into these lines:

- **The main loop** — rounds with the cache hit rate, and
  `cache written N` when the destination reports what it wrote to its
  prompt cache (design §21.4).
- **Risk-check and compaction** side-calls.
- **Per tool** (summaries, web, the file-search agent) — naming the model
  that spent the tokens. A web line adds `tool results N`: the page or
  search results the provider fed back to the model, billed as input and
  usually most of the call.

## Completion

**Tab completes three things**, all with the same behaviour — a unique
match completes in place, multiple matches advance to the common prefix,
and when Tab cannot advance the candidates are listed:

- `@<path>` project file references (see [attachments](attachments.md))
- slash commands
- skill names after `/skill `

## Shell escape

`!<command>` runs a shell command directly. The command and its output are
added to the model's context, so `!git status` followed by "fix that" just
works.

- **Where it runs** — in the operator lane of `shell_exec`
  (gem-agent ADR-0073 — the full gem-agent ADR-0001 profile, same timeout and
  output cap).
- **Approval** — none is asked for, since you typed the command yourself.
- **How the model receives it** — the command is your words; the output is
  marked as data, like a file you attach (gem-agent ADR-0111).
- **Pins** — it re-pins nothing. If the command changed a pinned file
  (`AGENTS.md`, `.mcp.json`, a project skill), the output ends with a note
  and the next interactive start asks (gem-agent ADR-0074).

## The approval dialog

Mutating tool calls show a dialog before running. Answer it either by
selection — ←→ or Tab to move, Enter to confirm — or with the
`y` / `n` / `N` / `a` / `p` shortcuts; Esc denies. The selection route
exists because those letters cannot be typed with a Japanese IME
switched on.

The dialog shows the whole call: the full command, or every argument
with the path first and long values indented under their names. Each
row of the call starts with `┊`. When it is longer than the box, a
marker gives the position and ↑↓, PgUp, PgDn, Home and End scroll it
(gem-agent ADR-0112); in macOS Terminal all but ↑↓ may need Shift. Short arguments
come before long ones. A call over 64 KiB keeps the start
and end of what it cuts and says at the top how much is left out.

- `y` — allow this call
- `n` — deny (fails closed; the model is told to ask you, not retry)
- `N` — deny with a typed reason (gem-agent ADR-0060): a one-line field opens,
  and the reason rides back to the model inside the denial — guidance
  at the moment of decision instead of a model round of "how should I
  proceed?". Enter on an empty field is a plain deny; Esc backs out to
  the options
- `a` — allow this tool for the rest of the session. Never covers the
  dangerous cases: Block-tier calls and always-policy tools keep asking
  (gem-agent ADR-0021)
- `p` — allow, and never ask about this tool again: writes the policy
  file and says so. Deliberately separate from `a` — one is a session
  convenience, the other edits a file on disk

**The mode dialog is the same box with three answers.** When read-only
refuses a call, what you are asked is whether to lift the mode, not
whether to run the call — so `a` and `p` are absent from it in every
route, including the letter shortcuts: there is no standing grant to
give for a question about a session setting (gem-agent ADR-0080 §4). Answering
`y` turns read-only off; the call then goes through the ordinary
approval above, which is a second question.

An MCP call made while read-only is on gets the ordinary dialog with the
same two answers removed, for the neighbouring reason: the ceiling
refuses to let `a` or `p` settle a call it cannot bound, so pressing one
would take effect only later, once the mode was lifted (gem-agent ADR-0080 §5).
The `⚠` line says so, and the key help drops the two letters.

The highlight starts on *allow*, except for a call auto-approve
escalated, where it starts on *deny* so a reflexive Enter cannot approve
it. A `write_file` that overwrites an existing file
says what it replaces — `replaces existing file: 42KB → 8KB` — so a
shrinking rewrite is visible at the moment of consent (gem-agent ADR-0051). A dialog arriving after you pressed Ctrl+C is denied
automatically: the turn is already dead.

## The ask dialog (gem-agent ADR-0036)

When the model calls `ask_user` mid-turn, a question dialog opens on
the approval dialog's grammar: ←→/Tab move, Enter confirms, **digits
1–9 select and confirm in one press**, Esc declines.

- **Declining** — information, not an error. The model is told you chose
  not to pick, and to ask in prose or proceed with stated judgment.
- **Approval** — the tool is read-only and never approval-gated (a gate on
  a question would be a dialog to permit a dialog).
- **A question arriving after Ctrl+C** — declined automatically, exactly
  like an approval.
- **Long questions** — wrap to the box, and a too-tall one discloses how
  many lines are hidden, so you never answer what you could not read.
- **The plain REPL** — the question becomes a numbered stderr prompt.
- **One-shot `-p` mode** — the tool refuses informatively: there is nobody
  to ask, and a pipeline must not hang.

## A waiting dialog rings the terminal (gem-agent ADR-0104)

A dialog that has gone six seconds without a keystroke is told to the
terminal once. This covers an approval, the read-only ceiling's approval or
question, `ask_user`, the round-limit question, and the `/riskbook learn`
confirmation.

A setting chooses how; the default is `[tui].notify = "bell"`:

| Value | What it does | What the terminal shows |
|---|---|---|
| `"bell"` (the default) | writes a BEL | a terminal in the background marks it (iTerm2 puts 🔔 in the window title), and tmux passes it on |
| `"osc9"` | also writes an OSC 9 desktop notification, "nagent needs your answer" | iTerm2 shows it from a window in the background; Terminal.app and tmux drop it |
| `"off"` | writes nothing | — |

- **When it rings** — the dialog is looked at every six seconds from the
  moment it opens, and a keystroke in the six seconds before a look puts
  the notice off to the next one. Reading without pressing a key does not
  put it off, so a dialog you are still reading after six seconds rings,
  as Claude Code's does.
- **How often** — a dialog gets one notice, never a second, and an answer
  cancels it.
- **Effect on the run** — nothing stops and nothing is recorded.
- **Never** — the plain REPL and `-p` do not notify.

## Notices (design §20, nagent ADR-0004)

A notice tells both you and the model about an alarm the model set
([tools](tools.md#alarm-design-207)) or a background job it started
([tools](tools.md#background-jobs-design-208209)).

- **On the screen** — a line of `◇` and the runtime's fixed text, with the
  memo — or the command and the end of the output — under it on at most
  three `│` rows. Both are made inert.
- **To the model** — a message starting `note from nagent:`, with that
  material attached.

How a job's notice is handled depends on how the job ended:

| How the job ended | Its notice |
|---|---|
| it ended by itself, timed out or failed | starts a turn, as below |
| you stopped it with `/jobs`, or the read-only ceiling stopped it | is held for your next message |
| the model, `/clear` or the session's end stopped it | is not sent |

### When a notice starts a turn

A notice starts a turn of its own only when all of these hold:

- The session is waiting for input (no turn, dialog or panel).
- The input box is empty and no key has been pressed for six seconds (the
  dialog bell's measured threshold).
- The last turn was neither interrupted nor failed.
- Fewer than `[background].notice_turns` turns have been started by
  notices since your last message.

Otherwise it is held. While only time or the box stands in the way, it is
rechecked every second. When another condition does, it is sent ahead of
your next message. Your next message also resets the count of turns that
notices started.

### A turn a notice started

The status line reads `answering a notice…` during such a turn.

- **Dialogs** — the approval dialog opens on deny and takes no letter
  answers, and the ask dialog takes no digit: what you type may have been
  meant for the input box.
- **The auto-mode review** — reads your last typed request labelled as an
  earlier turn's. The notice and the memo authorise nothing.

### The footer, `/clear` and exit with alarms or jobs

- **The footer** — shows `⏱ N · ⚙ M` while alarms are set or jobs run.
- **`/clear`** — with a job running, an alarm set or a notice held, it runs
  off the TUI's loop. It first asks a strict question (cancel first), and
  the TUI applies the answer to the held notices. Kept ones are marked as
  from the previous conversation, with the paths of moved output files
  rewritten; stopped ones are dropped.
- **A closed terminal** (SIGHUP) — quits like `/quit`, stopping the jobs.
- **At start** — the TUI stops the jobs a killed nagent left running and
  prints one line saying how many (design §20.12).

## Session titles (design §26, nagent ADR-0006)

An interactive session can carry a title.

- **By hand** — `/title <text>` and `--title <text>` set it (`--title` is
  refused with `-p`). A title set by hand is never overwritten by an
  automatic one.
- **Automatically** — a session without a title is titled from its first
  exchange, after the first operator turn that ends without an error, by
  one call on the summary use (`[session].auto_title`, default true; usage
  source `session_title`).
- **Clearing it** — there is no way to. `/clear` starts a new session
  without a title, and an automatic call still in flight across `/clear`
  titles nothing.

Every title — by hand, automatic, from `--title` or read back from a
transcript — passes one function, `session.NormalizeTitle`: the characters
gem-agent ADR-0093 removes are removed, tabs, newlines and runs of spaces
become one space, and the ends are trimmed. The limit is 80 characters (an
automatic title is cut at 40). Print sites do not inert it again.

### Where the title shows

**The TUI footer** shows the title after the marks (`⚡auto`, the read-only
badge, background work) and ahead of the model name, in the ordinary
foreground, cut with `…` past 32 cells. With no title the footer is as
before.

**The window title** is written by the TUI with `[tui].window_title = true`
(default false). The plain REPL and `-p` write no window title.

- **Writing it** — `OSC 0 ; <title> BEL`, preceded the first time by
  `CSI 22;0 t` (save).
- **Restoring it** — when the title goes away (after `/clear`) and when the
  program returns, whatever ended it, an empty `OSC 0` and `CSI 23;0 t`
  (restore) are written — only if something was saved.
- **What it returns to** — iTerm2 and tmux return to the title before;
  Terminal.app returns to its default.
- **When it is not restored** — a panic on nagent's own goroutines and
  SIGKILL leave the title.

## `/settings`

`/settings` opens a panel showing every setting **with where its value
came from** — `flag`, `env:VAR`, `config.toml`, `policy.toml`, the
project file (or the project file marked `ignored: untrusted`),
`pattern` for a tool matched by a wildcard policy rule, `session`
(changed in this panel), or `default`. Four
precedence layers with nothing on screen is a design that assumes you
remember them.

↑↓ moves, ←→/Enter changes a value, `s` switches whether a policy change
is saved globally or for this project only, Esc closes. Settings that
cannot change mid-session (the model, the GCP project, the sandbox
switch, theme, language) are shown read-only and say why.

Persisted changes go to `~/.config/nagent/policy.toml`, a file
nagent owns and rewrites. Your hand-written `config.toml` is never
touched, so its comments survive; entries in `policy.toml` win a
collision, and the panel shows which file decided each one. In a pipe or
the plain REPL, `/settings` prints the same rows read-only. See
gem-agent ADR-0009.

## Appearance and language

TUI accent colors use the ANSI-16 palette (they follow your terminal
theme); secondary text uses a mid-gray chosen for the detected
background. `[tui].theme = "auto"` detects dark/light at startup; set
`dark`/`light` if detection picks wrong, or `plain` to disable all
styling (errors keep their `✗` marker, so nothing depends on color
alone).

`[tui].language` selects the language of the interactive chrome —
`/help`, hints, prompts, and the approval dialog (gem-agent ADR-0029). `auto`
follows `LC_ALL`/`LC_MESSAGES`/`LANG` (a `ja` prefix means Japanese,
anything else English); `ja`/`en` force it. Resolved once at startup.
Log-shaped lines (banner labels, `warning:`), `--help`, and
model-facing text stay English by design.
