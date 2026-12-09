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

**Mermaid fences render in place** (gem-agent ADR-0042, gem-agent ADR-0063): a ```` ```mermaid ````
fence in a reply is drawn as Unicode box art where it stands, at
display time. The transcript keeps the model's source
verbatim, and the model is told nothing about diagrams — no tool, no
format preference, no prohibition; rendering is a view-layer concern
like everything else the Markdown renderer does. The renderer draws
flowchart/graph (any direction, subgraphs; node shapes are drawn as
boxes), sequenceDiagram with ASCII labels, and erDiagram. There is no
width or height gate: art wider than the terminal wraps there, taller
art scrolls — overflow loses no information, and readability is the
operator's call. What IS guarded is wrongness: every label in the
source must appear in the art and every edge must draw exactly one
arrowhead, or the source is shown instead, with a one-line note saying
why. Diagram types the renderer does not know (gantt, classDiagram, …)
pass through as source, note-free. Files the model writes are
untouched.

**Where the terminal draws images, a fence is a picture** (gem-agent ADR-0092):
on iTerm2, kitty and Ghostty (`[tui].images`), mermaid-render draws the fence as
the model wrote it — flowchart / graph, sequenceDiagram and erDiagram,
any labels a font has — and the picture is shown with one em of its text
as one line of the terminal's, its width from the cell's own shape. A
picture wider than the terminal shrinks; a taller one is not shrunk (on
kitty it is drawn in bands of at most half the screen), and its top scrolls
into the scrollback like a long reply's. Anything the
engine refuses — a syntax error, a construct it does not draw (nested
subgraphs, for now), a character no font has, a limit, a PNG over 2 MiB,
a layout that breaks its own checks — is shown as source with the note;
it never falls back to box art. The font is `[tui.diagram]`
(configuration.md). Elsewhere — no image protocol, `-p`, the plain REPL —
nothing changes. Narrowing the window keeps the pictures on the screen: only
the rows the input frame gained by re-wrapping are erased, and while the
window's width is changing the frame is drawn short, then in full once it
stops (gem-agent ADR-0094).

A positional argument is the first interactive turn (gem-agent ADR-0064):
`nagent "run the tests"` submits it once the banner has printed —
through the exact typed path, so `!` shell escape, slash commands,
`/skill` expansion and `@` mentions all work, and it lands in the
input history — then the session is ordinary interactive nagent.
It composes with `--continue`/`--resume`/`--auto` unchanged; combining
it with `-p` is an error, since the two select different session
shapes. In the piped fallback the argument runs before the first
stdin line.

A pipe on stdin without `-p` is **your own input**, as if you had typed
it (gem-agent ADR-0055 §3, gem-agent ADR-0110): `!` commands and slash commands in it run,
and its text is your instruction. Do not pipe third-party content this
way. To hand a pipe to the model as data, use `-p`:
`data | nagent -p "…"` attaches it and never treats it as prompt text
(gem-agent ADR-0055). Input is read with the paste-safe reader, so lines already
buffered together become one input.

Piped/scripted use falls back to a plain line REPL automatically; the
plain REPL answers the same slash commands, `/mcp reload`,
`/skills reload`, `/auto`, `/clear` and `/compact` included — only
`/settings` is read-only there, since editing needs the panel. One-shot mode
(`-p "<prompt>"`) runs a single turn, answers on stdout, and denies
mutating tools (pipe-friendly; a tool set to `"never"` in the approval
policy never asks, so it still runs — see
[approval](approval.md)).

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

What is *not* there is deliberate. In the TUI the project directory and
the model are in the footer continuously; the plain REPL has no footer
and `/settings` names both there. One-shot has neither: it prints the
abnormal lines and nothing else, and the directory it confines the file
tools to is the symlink-resolved form of the one you launched in. The approval policy is
`/tools`, the risk rulebook `/riskbook`, the session list `nagent
sessions`, and the resume command is printed again at exit. The
ordinary-case sandbox summary is not relocated — it is dropped, and the
banner speaks only when the sandbox is not ordinary. Before this rule the
banner ran to 28 wrapped rows on a machine with a full server list, and
nobody had decided to print them.

## Watching a turn run (gem-agent ADR-0033)

While a turn runs, the status line is live, not a static spinner:

    ⠸ thinking… 1m07s · 34 chunks · last 0s  (Ctrl+C interrupts)

— elapsed time, chunks received from the stream, and seconds since the
last one (thought and metadata chunks count — liveness, not
visibility). A **backoff retry** after a transient error (429/5xx)
shows `retry 2/5 (429) — waiting 1s` instead of silence. A long
silence is normal — a long context or a large file write can keep the
model quiet for minutes — and the line never calls it a problem. A
connection that has really died ends the turn with an error saying
so, about 46s after it last delivered anything; send a message to
continue from there — what you sent and the work done so far are
kept. There is no other timeout: a slow turn runs until it finishes
or you press Ctrl+C. With main on a kind=openai profile, whose transport
does not name a dead connection this way, the line switches to
`no data for 95s — the stream may be stalled` after 90 seconds of
silence while no tool runs (lagent's warning; design §3.3).

Ctrl+C cancels the running turn — and the whole process GROUP of a
shell command dies with it, so a skill's python (or anything else the
command spawned) cannot keep the call hanging by holding the output
pipe (gem-agent ADR-0034). The file walks stop within one syscall and return
what they found, labelled partial; any other tool call that has not
returned one second after the cancel is abandoned by the agent — the
turn ends, the call may finish in the background, and the exit
receipt counts such calls while they run (gem-agent ADR-0065). A tool that is
waiting on you (`ask_user`) is left alone: you decide when it
returns. If a turn still ignores cancellation, a second Ctrl+C warns
and a third quits nagent — the transcript is written per event, so
everything up to the wedged call is already on disk. The plain REPL
and `-p` climb the same ladder; that forced exit returns status 130,
while a plain interrupted `-p` run exits 1 as before.

With `[tui].show_thoughts = true` (the default) the model's thought
summaries also stream into the live area in the dim style, replaced as
the real answer starts — the model narrates its own progress. Thoughts
are display-only: never written to the transcript, never replayed.
`false` restores the quiet spinner; the heartbeat and retry visibility
stay either way.

**The round limit is an intervention, not a guillotine** (gem-agent ADR-0040).
At `[agent].max_turns` a progress review runs and a dialog asks
whether to continue — the verdict shown as evidence, with the turn's
last eight calls under it (design B-agent-11, from lagent), answered
like any ask dialog (digits, Esc). In auto-approve mode a confident
"progressing" continues by itself with a visible notice; a suspected
loop (three identical calls) raises the same dialog immediately. The
hard cap is 3× `max_turns`, and when a turn does stop, progress is
saved — saying "continue" resumes where it left off.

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
| `/mcp` | connected MCP servers with their scope; `/mcp reload` reconnects them (gem-agent ADR-0039). Under `[mcp].advertise = "on-request"` the listing begins with how many tools are declared to the model and how many MCP tools are callable through `mcp_call` (how many of them shown from the start), each line also says what of the server the model can call (shown from the start, loaded, withheld), the tools the librarian withheld are listed with its reason, and `/mcp load <server>` makes a server's tools callable by hand — the override for a withheld tool (gem-agent ADR-0083; design §18.10) |
| `/auto` | auto-approve: `on`, `off`, or no argument to toggle (shift+tab toggles too, and works mid-run) |
| `/readonly` | the session's lane ceiling and its watcher, two independent settings: `on` / `off` move the ceiling, `auto on` / `auto off` arm the watcher (bare `auto` arms it), and no argument shows both. `on` caps the session at the `read` lane, so nothing outside its scratch changes (with the sandbox off, or its read lane unverified, the line says which part of that it cannot promise) — a separate axis from `/auto`, which decides who answers the gate rather than what the session may reach (gem-agent ADR-0080) |
| `/thinking` | the thinking level for this session: `minimal`, `low`, `medium`, `high`, `xhigh` (and `none` or `max` on a kind=openai main), or `default` (the model's own); no argument shows the level and where it came from. Applies from the next request and is never written to a file — a new process or `--resume` starts from config and `--thinking` again. Reaches everything that rides the main model; a slot of its own keeps its own level — any key written in `[model.risk]`, `[model.summary]` or `[model.librarian]` makes one. Which levels a model accepts is model-dependent: an unsupported one fails the next request with a hint naming `/thinking` (gem-agent ADR-0098, gem-agent ADR-0118) |
| `/add-dir <path>` | add a directory outside the project for this process, written like the project — the same rule and probes as `--add-dir`, no approval prompt (you typed it). The rest of the line is the path (spaces need no quoting; `~` is the home; a relative path is relative to the project). A path that resolves through a link adds nothing and names its real path — type that to add it. On a read root it raises it to write; a write root around read roots absorbs them. Stays across `/clear`, never written to a file: the note says how to keep it (gem-agent ADR-0099 §11) |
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
| `/jobs` | the alarms the model set, with the time left and the memo, and its background jobs, with how long they ran or how they ended; `/jobs output <id>` shows the last lines of a job's output; `/jobs stop <id>` cancels an alarm (`a…`) or stops a job (`j…`). The one command that runs mid-turn. The TUI only — elsewhere it says so (design §20.10) |
| `/clear` | reset the conversation history; with a background job running, an alarm set or a notice held, it asks first — cancel (Enter), keep them (the jobs' output files move to the new work directory), or stop them (design §20.11) |
| `/title` | the session's title, and when automatic titling failed in this run, why; `/title <text>` sets it — at most 80 characters, refused past that, tidied as below (design §26.4) |
| `/quit` | exit (`/exit` is an alias; Ctrl+D also works) |

Every interactive exit — `/quit`, Ctrl+C, Ctrl+D — ends with a
two-line summary: the session id with the resume command, and the
session's round/token totals. The last thing in the scrollback answers
"how do I get back to this?". A third line names abandoned tool calls
still running, when there are any. With audit logging enabled the
exit first says `sending audit events… (up to 3s)` and flushes, instead
of pausing silently (gem-agent ADR-0065), and then prints the summary, which
stays last.

`/usage` breaks the session down: main-loop rounds with the cache hit
rate (and `cache written N` when the destination reports what it wrote
to its prompt cache — design §21.4), risk-check and compaction side-calls, and per-tool lines
(summaries, web, the file-search agent) naming the model that spent
the tokens. A web line adds `tool results N` — the page or search
results the provider fed back to the model, billed as input and
usually most of the call.

## Completion

**Tab completes three things**, all with the same behaviour — a unique
match completes in place, multiple matches advance to the common prefix,
and when Tab cannot advance the candidates are listed:

- `@<path>` project file references (see [attachments](attachments.md))
- slash commands
- skill names after `/skill `

## Shell escape

`!<command>` runs a shell command directly in the operator lane of
`shell_exec` (gem-agent ADR-0073 — the full gem-agent ADR-0001 profile, same timeout and
output cap) without an approval prompt, since you typed it yourself. It
re-pins nothing: if the command changed a pinned file (`AGENTS.md`,
`.mcp.json`, a project skill), the output ends with a note and the next
interactive start asks (gem-agent ADR-0074). The command and its output are added to the model's
context, so `!git status` followed by "fix that" just works. The command
is your words; the output is marked as data, like a file you attach
(gem-agent ADR-0111).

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
1–9 select and confirm in one press**, Esc declines. Declining is
information, not an error — the model is told you chose not to pick,
and to ask in prose or proceed with stated judgment. The tool is
read-only and never approval-gated (a gate on a question would be a
dialog to permit a dialog), and a dialog arriving after Ctrl+C is
declined automatically, exactly like an approval. Long questions wrap
to the box and a too-tall one discloses its hidden lines — you never
answer what you could not read. In the plain REPL
the question becomes a numbered stderr prompt; in one-shot `-p` mode
the tool refuses informatively — there is nobody to ask, and a
pipeline must not hang.

## A waiting dialog rings the terminal (gem-agent ADR-0104)

Any of these dialogs — an approval, the read-only ceiling's approval or
question, `ask_user`, the round-limit intervention, the `/riskbook learn`
confirmation — that has gone six seconds without a keystroke is told to
the terminal once. `[tui].notify = "bell"` (the default) writes a BEL: a
terminal in the background marks it (iTerm2 puts 🔔 in the window title),
and tmux passes it on. `"osc9"` also writes an OSC 9 desktop notification,
"nagent needs your answer", which iTerm2 shows from a window in the
background and Terminal.app and tmux drop. `"off"` writes nothing. The
dialog is looked at every six seconds from the moment it opens, and a
keystroke in the six seconds before a look puts the notice off to the next
one. Reading without pressing a key does not put it off, so a dialog you are
still reading after six seconds rings, as Claude Code's does. A dialog gets
one notice, never a second, and an answer cancels it. Nothing stops and
nothing is recorded. The plain REPL and `-p` never notify.

## Notices (design §20, nagent ADR-0004)

An alarm the model set ([tools](tools.md#alarm-design-207)) or a
background job it started ([tools](tools.md#background-jobs-design-208209))
reaches the screen as a notice line, `◇` and the runtime's fixed text, with
the memo — or the command and the end of the output — under it on at most
three `│` rows; both are made inert. It reaches the model as a message
starting `note from nagent:`, with that material attached. A job that ended
by itself, timed out or failed starts a turn as below; one you stopped with
`/jobs` or the read-only ceiling stopped is held for your next message; one
the model, `/clear` or the session's end stopped sends no notice.

A notice starts a turn of its own only from the input phase (no turn,
dialog or panel), with an empty box and no key for six seconds (the
dialog bell's measured threshold), not after a turn you interrupted or
that failed, and while fewer than `[background].notice_turns` turns have
been started by notices since your last message. Otherwise it is held:
rechecked every second while only time or the box stands in the way, and
otherwise sent ahead of your next message, which also resets the count.
The status line reads `answering a notice…` during such a turn.

In a turn a notice started, the approval dialog opens on deny and takes
no letter answers, and the ask dialog takes no digit: what you type may
have been meant for the input box. The auto-mode review reads your last
typed request labelled as an earlier turn's, with the notice and memo
authorising nothing.

The footer shows `⏱ N · ⚙ M` while alarms are set or jobs run. `/clear`
with a job running, an alarm set or a notice held runs off the TUI's loop:
a strict question (cancel first) whose answer the TUI applies to the held
notices — kept ones are marked as from the previous conversation, with the
paths of moved output files rewritten; stopped ones dropped. A closed
terminal (SIGHUP) quits like `/quit`, stopping the jobs. At start, the TUI
stops the jobs a killed nagent left running and prints one line saying how
many (design §20.12).

## Session titles (design §26, nagent ADR-0006)

An interactive session can carry a title: `/title <text>` and `--title
<text>` set it (`--title` is refused with `-p`), and a session without one is
titled from its first exchange after the first operator turn that ends
without an error, by one call on the summary use (`[session].auto_title`,
default true; usage source `session_title`). A title set by hand is never
overwritten by an automatic one. There is no way to clear a title; `/clear`
starts a new session without one, and an automatic call still in flight
across `/clear` titles nothing.

Every title — by hand, automatic, from `--title` or read back from a
transcript — passes one function, `session.NormalizeTitle`: the characters
gem-agent ADR-0093 removes are removed, tabs, newlines and runs of spaces
become one space, and the ends are trimmed. The limit is 80 characters (an
automatic title is cut at 40). Print sites do not inert it again.

The TUI footer shows the title after the marks (`⚡auto`, the read-only
badge, background work) and ahead of the model name, in the ordinary
foreground, cut with `…` past 32 cells; with no title the footer is as
before. With `[tui].window_title = true` (default false) the TUI also writes
it to the window title with `OSC 0 ; <title> BEL`, preceded the first time by
`CSI 22;0 t` (save). When the title goes away (after `/clear`) and when the
program returns, whatever ended it, an empty `OSC 0` and `CSI 23;0 t`
(restore) are written — only if something was saved. iTerm2 and tmux return
to the title before; Terminal.app returns to its default. A panic on
nagent's own goroutines and SIGKILL leave the title. The plain REPL and `-p`
write no window title.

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
