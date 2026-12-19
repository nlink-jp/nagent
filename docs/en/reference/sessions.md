# Sessions, compaction, usage, and memory

Everything that persists across a conversation or between them: the
transcript, resume, context compaction, the token statement, and agent
memory.

## Transcripts and resume (gem-agent ADR-0005)

```sh
nagent sessions        # ids, age, size, model, and the title or the opening question
nagent sessions --all  # every project, not just this one
nagent -c              # the most recent interactive session in this directory
nagent --resume 2acb328c            # a full id, or any unambiguous prefix
```

A resumed session continues its own transcript — one file is one
conversation however many processes it took — and comes back exactly as
it was, tool results included. One refusal is deliberate: a session
resumes only in the directory it was recorded in — however its path is
spelled this time, gem-agent ADR-0101 — and the message names what to do
instead. A session may resume on another model settings file (nagent
ADR-0009): the destinations it has not been sent to are asked about at the
terminal first, and refused where nobody can be asked (see "Model switches
in the transcript" below). A session that was compacted
resumes compacted, rather than re-inflating to the size it was shrunk
from. The `compaction` record says how many messages it replaced and how
many there were (`before`); resume is refused, rather than replaying the
wrong messages, when the history it rebuilt has another length, and when
any line before the record could not be read (design B-session-04: both
checks hold; gem-agent's records, which have no `before`, get the second
alone).

A resumed session is told when it was resumed and when its conversation
began — `Resumed: 2026-10-05 (Monday, JST); the conversation above began
on 2026-10-02.` — rather than a "session started" day that contradicts the
conversation it is reading — in the system prompt, and again as the
runtime's own message at the resume point, where it is read: with the
system prompt alone, resumed runs dated new work with the conversation's
date (gem-agent ADR-0097).

**The conversation comes back; the session's modes do not.** Auto-approve
and the read-only ceiling and its watcher are resolved from config and
the flags on the resuming command line, exactly as they are for a fresh
session — a stored `read-only: on` would otherwise arrive without a
command line that says so, which is the opposite of gem-agent ADR-0053's rule that
a grant, or a restriction, is visible where the run is launched. The
transcript records what the modes started as (`mode_start`) and every
change after it, so what was in force at any point is readable; it is
not replayed. A resumed session appends its own `mode_start` to the same
file, so the baseline for any point is the last one before it.

The JSONL transcript is both the log and the resume source, recorded in
full fidelity (Gemini reasoning tokens included, which the API requires
on replay). It therefore holds the full text of every file the agent
read.

## Where state lives (gem-agent ADR-0022)

Transcripts live under
`~/.local/state/nagent/sessions/projects/<escaped path>/`, mode
`0600` — one subdirectory per project, the same convention as memory,
so a listing reads one directory and a cleanup in one project's
directory cannot touch another's. A `.project` marker records the
owner, so two projects whose paths escape to the same name refuse
loudly instead of mixing. Transcripts recorded by older versions in
the flat `sessions/` directory keep working in place: listed and
resumed where they are, never moved.

**Where a session came from** (design §13). The header's `origin` is
absent for an interactive session, `"one-shot"` for a `-p` start and
`"worker"` for a child the worker started; it belongs to the run that
began the transcript, and a resume keeps it (the `resumed` record names
the resuming run's origin instead). `-c` resumes the newest transcript
with a conversation and no origin; `--resume` opens any. A worker child's
transcript is written in the project's `worker/` subdirectory — out of
`-c` and of the listing's cap, found by `--resume`, listed by `nagent
sessions` with `[worker]` — and removed 90 days after it was last
written, swept by the next worker child in that project. Existing
transcripts are never moved: gem-usage-lens keys usage records by path,
and a moved file would be counted twice. A `gate_decision` that the
one-shot or worker gate made for nobody records `source: "unattended"`,
and `/learn` reads neither those nor any transcript with an origin.

Parallel launches are safe: session ids are UUIDs (gem-agent ADR-0071) and the
transcript is created with `O_EXCL`, so two sessions can never share a
file, and each transcript is held under an exclusive lock — a second
`--resume` of the same session says "in use" instead of interleaving
writes.

The `NAGENT_STATE_DIR` environment variable relocates the whole
state root (sessions and memory) — its purpose is isolation for tests
and drills.

In the project's own state directory —
`~/.local/state/nagent/<escaped path>/`, beside the work directories
rather than beside the transcripts — sits `persistent.json` (gem-agent ADR-0074
§3/§4): the digests of the persistent files under the project — the write
lane's protected names at any depth, nested repositories' hooks
included — as the last session left them. The next start compares and
notes what changed since ("changed since your previous session: …"),
advisory only; it is rewritten at startup, `/clear` and exit.

## Context compaction (gem-agent ADR-0006)

At `[agent].compact_at_pct` of the model's window (80% by default), the
older part of the conversation is replaced by a summary of it and the
recent part is kept verbatim; `/compact` does the same on demand. The
notice says how many messages were summarised, because detail from that
half is second-hand afterwards and a model that has forgotten something
must not look like one that never knew it.

The stand-in message also warns the model that file contents read
before the compaction are no longer verbatim in context: re-read
before editing or quoting exactly, never rewrite a file from the
summary alone (gem-agent ADR-0051). The warning is nagent's own framing —
deterministic, not dependent on the summariser — and it lands at
exactly the moment a mid-task compaction would otherwise turn a later
whole-file write into a write-from-summary.

If the summarisation call fails — an error, a content filter — the
history is left exactly as it was and the turn continues on a full
context. `auto_compact = false` turns the automatic path off;
`/compact` still works.

From lagent (design B-agent-28, -29, -32, -34), on every backend:

- A notice goes out before the summariser call — `context is heading
  for N% of the window — summarising…` — because the call and the cold
  request after it are a silent wait; the result is said after it.
- The retained tail is bounded by size as well as by count, so the round
  that filled the window is summarised rather than kept, and the
  summariser's input is fitted to half the window, tightening the clips
  first and then summarising a smaller head.
- A compaction that could not bring the request under the threshold —
  the system prompt and tool definitions take most of the window — is
  declined once with the share they take, instead of running every few
  rounds.
- A summary cut by the output limit, or one that copied the session's
  data-tag name, is refused and the history kept: the first has lost
  its end, the second would be withheld on every later request.
- An image the assistant was shown (`view_image`) is named in the
  summariser's input, never sent as bytes.

The trigger is the profile's (design B-agent-26, -27). On kind=vertex it
is gem-agent's: the last request's measured size. On kind=openai it is
lagent's: the size of the request about to be sent, projected from the
last measurement and the bytes added since (a small window overflows in
one round), and the first check waits up to 15 seconds for the window
the server is being asked for. On kind=openai an empty response, or one
of blank lines, is also sent again twice with a one-line nudge that is
never stored (B-agent-19; lagent ADR-0007).

`/compact` in the TUI clears the context gauge when it replaced
anything, as `/clear` does, until the next round reports.

## The token statement: `/usage` (gem-agent ADR-0019)

Main-loop rounds with the cache hit rate, risk-check and compaction
side-calls, and per-tool lines (summaries, web, the file-search agent)
naming the model that spent the tokens. The footer carries the live numbers (context
occupancy, cumulative consumption, `cache NN%`); the model can read
the same figures through `agent_info`.

One reading note: the cache percentage is a **cost and latency**
saving — cached prompt tokens are billed less and stream faster. It
does not free context-window space; the window is what compaction
manages.

## Accounting records in the transcript (gem-agent ADR-0057)

The API reports tokens, never money, so a session's cost is token
counts × catalog price — and the counts have to be written down as they
happen. `/usage` lives in memory and leaves with the process.

Every model call therefore writes one `usage` record:

    {"kind":"usage","data":{"source":"risk","purpose":"risk","backend":"gemini",
     "backend_kind":"vertex","model":"gemini-…",
     "prompt":4183,"output":42,"thoughts":81,"cached":0,"cache_write":0,
     "tool_prompt":0,"total":4306}}

`source` is one of `main`, `risk`, `progress_review`, `compact`,
`summarize_file`, `web_search`, `web_fetch`, `agentic_file_search`,
`riskbook_learn`, `librarian`, `session_title` — sum by source, price by `model`, check against
`total`. `purpose` is the use the call ran on (`main`, `risk`, `summary`,
`librarian`) and `backend` / `backend_kind` that use's profile (design
§6.3): the record names its purpose and the transcript writer adds the
profile from the session's assignment, so the two cannot disagree.
`compact`, `web_search` and `agentic_file_search` run on main;
`progress_review` on risk; `summarize_file`, `web_fetch`,
`riskbook_learn` and `session_title` on summary. Records written before nagent have none of
the three. The session header records the region alongside the model,
because prices are resolved per SKU per region, and `uses`: each use's
`purpose`, `backend`, `backend_kind`, `model` and `dest` as the session
started, with `set`, the model settings file's name. A Vertex call's record
carries its own `location` too (design §30.9): a switch can move a session
to another region, and a record without one is priced at the header's.

Three facts the arithmetic depends on: thinking tokens are a
**separate bucket** from output (and bill as output), `cached` is a
discounted **share of** `prompt`, not an addition to it, and
`tool_prompt` is the results of the provider's built-in tools (search
grounding, URL context) fed back to the model as input — billed as
input, never cached, and non-zero only on `web_search` and `web_fetch`
(gem-agent ADR-0066). `total` is the API's own count, so
`prompt + output + thoughts + tool_prompt == total` catches a sum that
forgot any of them, instead of undercounting quietly.

`cache_write` is what the call wrote to the destination's prompt cache:
the count a `kind = "openai"` server returns as
`prompt_tokens_details.cache_write_tokens`, recorded as it came (design
§21.4). It is not an addend of the checksum, and nagent computes nothing
from it. On the one destination measured (Amazon Bedrock, 22 answers,
2026-12-07) it was a share of `prompt` that did not overlap `cached`.
That is a measured fact about that destination, not a definition: its
documents do not define the field for Chat Completions. `0` means the
destination returned 0 or did not return the count. Records from Vertex
AI, and from a server that does not return the count, always say 0.

Transcripts written before this keep their older `usage` records — no
`source`, main loop only — and their risk-evaluation and compaction
spend was never written at all. An aggregator should count them and
report those files as partial. A record without the `tool_prompt` key
predates gem-agent ADR-0066: derive the bucket as the non-negative remainder of
the checksum, rather than treating the record as broken. A record
without the `cache_write` key was written by v0.10.0 or earlier: what
that call wrote to a cache is unknown, not zero. Those versions wrote to
Amazon Bedrock's cache and kept no count. The key is written always,
zero included, so that its absence means only this.

## Auto-mode decisions in the transcript (gem-agent ADR-0045 §7)

With auto mode armed, every gated call writes one `auto_decision`
record — the ladder's own answer, whether or not the operator ever saw
the call:

    {"kind":"auto_decision","data":{"name":"shell_exec","lane":"write",
     "approved":false,"tier":"review","model":true,
     "evaluator_model":"gemini-…","confidence":0.42,"min_confidence":0.8,
     "reason":"…","key":"make build"}}

`model` is the boolean "the model tier ran"; `evaluator_model` names the
model that ran it. `confidence` is the number that model returned, and
`min_confidence` the bar it was measured against — the bar is a
constant that can change between versions, so it travels with the
record instead of being looked up afterwards. Read `confidence` as the
model's own claim about itself, never as a measured rate.

All three model keys are absent when the rule tier settled the call
alone, and `confidence` alone is absent when the tier ran but returned
nothing usable (transport error, unparseable verdict, a value outside
0–1). An absent key is not a zero.

A record here says what the **ladder** decided. A call it escalated is
answered at the gate, which may be the session allowlist rather than
the operator — `gate_decision` is the record that says which.

The model tier's two rounds start together (nagent ADR-0005). When the
baseline does not approve, the aligned round is cut off; it writes no
`usage` record, since a call that did not finish reports no amount, and
the ladder writes one `risk_cut` instead:

    {"kind":"risk_cut","data":{"model":"gemini-…","call_ms":412}}

`call_ms` is from the aligned round's start until it returned after the
cut. An aligned round that had already answered writes no `risk_cut`:
one that finished writes its `usage` record as any call does, even when
its answer could not be read, and one that failed on its own writes
neither. Nor does your own cancel, which stops both rounds: nothing was
cut off. So the `risk` usage records
before an `auto_decision` no longer count the rounds that decided it,
and come in no fixed order. On a kind=openai backend the rounds run one
after the other, and nothing is cut.

When the model tier fails to judge (the judge's server or model
rejects the request), the call is escalated and the session says so
once — `risk evaluation failed, so the calls it would have judged are
asked about` — naming `[model.risk]`; a new session says it again. A
cancel is not a failure and says nothing (design B-agent-08, from
lagent). A call the loop guard stopped before it ran is recorded as
`tool_skipped` with its name, detail and purpose (B-agent-02).

## Remote faults in the transcript (gem-agent ADR-0075)

When one MCP tool answers three consecutive calls with byte-identical
error text within a turn — whatever the arguments — the executor writes
an `mcp_fault` record and appends a note for the model:

    {"kind":"mcp_fault","data":{"server":"bigquery",
     "tool":"mcp__bigquery__execute_sql_readonly","kind":"result","sent":true,
     "count":3,"round":7,"error":"Required parameter is missing: query"}}

`kind` is the failure's provenance — `result` (the server marked its
answer an error), `rejected` (the server's JSON-RPC error object) or
`incomplete` (nagent could not complete the call: transport, timeout,
exit) — `sent` says whether the call's arguments were written to the
server at all (false when the server would not start or could not be
written to), and the record repeats on every further identical answer
with the count updated. The tool's `message` record carries the note in
`runtime_note`, a field the send-time wrap appends outside the nonce tag
because its author is nagent (the same trust as `denial`). An older
build resuming such a transcript ignores the field and replays the
result without the note.

## Retries in the transcript (gem-agent ADR-0116)

A model call that the endpoint answers with a 429 or a 5xx waits and
tries again, up to five attempts. Each such retry writes a `model_retry`
record, whichever model call made it — the main loop, the risk, summary
and librarian slots, compaction, the web tools:

    {"kind":"model_retry","data":{"model":"gemini-4-carbon","source":"main",
     "attempt":2,"max":5,"cause":"429","status":"RESOURCE_EXHAUSTED",
     "delay_ms":613}}

`source` is the kind of call, in the words of the `usage` record above;
a call made inside `agentic_file_search` carries that tool's name.
`attempt` is the attempt about to start (2 is the first retry) out of
`max`. `cause` is the HTTP status that failed the attempt before it, and
`status` is the endpoint's own status token for it, empty when it sent
none. The endpoint's message is not kept. `delay_ms` is the backoff
before the next attempt: 500 ms doubled at each step, give or take
250 ms. Every field is always written.

The record's time is when the failed attempt came back, and the sum of a
call's `delay_ms` is how much of it was waiting between attempts — what
separates a call that waited on a rate limit from one the endpoint was
slow to answer. How long the refused attempt itself took is the time
since the call started, and the transcript does not mark that moment:
for a main-loop call it is the last `message` record before it unless a
compaction or a round-limit review came between, and for the other
sources it is not recorded. A call that fails on its last attempt leaves
its retries here and no `usage` record.

The record is diagnostic: resume skips it and nothing in it reaches the
model. Builds before v0.102.0 wrote none, so in a transcript from one of
them an absence means "not recorded", not "no retries". A resumed session
keeps the header of the build that started it; the build that wrote what
follows a `resumed` record is the `version` in that record.

## Model switches in the transcript (design §30, nagent ADR-0009)

The header's uses and every switch record say where each use sends the
conversation:

    "dest":{"kind":"vertex","project":"…","location":"global","bucket":"…"}
    "dest":{"kind":"openai","origin":"http://localhost:1234"}

`bucket` is main's only; `origin` is scheme, host and port, never a user
name, path or query. When the assignment changes — `/model`, or a resume on
another model or destination — a `model_switch` record is written:

    {"kind":"model_switch","data":{"cause":"switch","set":"local",
     "uses":[{"purpose":"main","backend":"local","backend_kind":"openai",
     "model":"…","dest":{…}}, …],"version":"…"}}

`cause` is `switch` or `resume`. A destination the header or a switch
record names counts as one the conversation has been sent to; nothing else
does — a line that cannot be read makes the switch records count for
nothing, so a damaged file asks again. A header from v0.18.1 or earlier
has no `dest`: a resume with the same uses (and, with main on Vertex, the
same location) asks nothing, as those versions did. Load skips the record:
the conversation rebuilt is the same with or without it. `nagent sessions`
shows the latest switch's main model, marked `*`.

## Added directories in the transcript (gem-agent ADR-0099)

A session started with added directories (`--add-dir`, `--read-dir`,
`[directories]`) records the grants once, after they passed
`sandbox.RefuseRoot` and before any call runs:

    {"kind":"added_directories","data":{"roots":[
      {"dir":"/Users/op/notes","access":"write","source":"config"},
      {"dir":"/Volumes/Archive/reference","access":"read","source":"flag"}]}}

`dir` is the real path the profiles and the file tools use, `access`
the level and `source` where it came from (`flag`, `config`, `slash` for
`/add-dir` / `/read-dir`, `request` for an approved `request_directory`).
A grant during the session writes the record again with every root in
force plus `granted` (`dir`, `access`, `source`), `absorbed` when a write
root took in roots inside it, and for a request the model's `reason` and
`answer`; an absorbed write root's changes not yet reported are written
as `persistent_changes` with `"reason":"absorbed"`. `/clear` writes the
full list into the new transcript, and writes it again without any root
that no longer passes its probes there. A session with none writes no record.
An older build resuming such a transcript skips the record. Resuming
reads none of it back: `--resume` starts from the flags and
`[directories]`, so a directory added during the earlier session is added
again with `/add-dir` or `/read-dir` — `/dirs` shows what is in force.

## Alarms, background jobs and notices in the transcript (design §20, nagent ADR-0004)

An alarm the model sets, fires or cancels — or you cancel with `/jobs stop`,
or `/clear` or the session's end stops — writes one record:

    {"kind":"background","data":{"op":"alarm_fired","id":"a1","by":"model",
     "late_ms":4200}}

`op` is `alarm_set`, `alarm_fired` or `alarm_cancelled`; `by` is `model`,
`operator`, `session_end` or `clear`; `late_ms` how late it fired, and
`origin_session` the session it was set in when `/clear` carried it over.

A background job writes the same kind of record when it starts, ends, is
stopped, times out, fails, or is swept by a later session after a killed
nagent left it:

    {"kind":"background","data":{"op":"job_ended","id":"j1","lane":"write",
     "exit_status":0,"duration_ms":252000}}

`op` is `job_started`, `job_ended`, `job_stopped`, `job_timed_out`,
`job_failed` or `swept`; `by` is `model`, `operator`, `session_end`,
`clear`, `timeout`, `ceiling` (the read-only ceiling stopped a `write`-lane
job) or `startup_sweep`, and absent when the job ended by itself;
`exit_status` is there when it exited; `duration_ms` how long it ran.

No record holds the memo or the command, nor any output: they are in the
tool call's `message` record, and the output in the job's file in the work
directory.

While jobs run, the session also keeps a file under the state directory's
`background/`, named by its own process id and start time, that lists
each job's processes with their start times. It is rewritten from a
temporary file, at most 64 KiB, and removed when the session ends. When a
nagent is killed, the next TUI session to start finds the file whose owner
is gone, stops each recorded process still the same one (pid and start
time), and removes it (design §20.12).

A notice reaches the model as a user-role `message` record marked
`"notice":true`, its text starting `note from nagent:` and the memo an
attachment of kind `notice`; the session list's preview skips it, as it
skips a resume note. Each time notices start a turn, or are held because
they reached `[background].notice_turns`, one record says so:

    {"kind":"notice_turn","data":{"outcome":"started","notices":1,"chain":1}}

A build without alarms skips both kinds on resume. Alarms and jobs do not
survive the session: a resumed session starts with none.

## Session titles in the transcript (design §26, nagent ADR-0006)

A title is a record; the last one in the file counts:

    {"kind":"title","data":{"title":"parser fix","source":"manual"}}

`source` is `manual` (`/title`), `flag` (`--title`) or `auto`. An automatic
titling that got no title writes

    {"kind":"title_failed","data":{"reason":"timeout"}}

with `reason` one of `error`, `empty`, `timeout`; a call cancelled by exit or
`/clear` writes nothing. The call's `usage` record has source
`session_title`, purpose `summary`, and is written for an empty answer too.
A title read back — by `nagent sessions` and on resume — is tidied again by
`session.NormalizeTitle`, since the file can be edited by hand. Only
`nagent sessions` reads each listed file whole for it (only the lines that
hold `"kind":"title"` are decoded); `--continue`, `--resume` and the
listing's other columns read as before. The conversation a resume rebuilds
is the same with or without these records. A session without a title is
titled again after the first operator turn of the run that resumes it.

## Agent memory (gem-agent ADR-0020)

The agent persists short facts across sessions: decisions, preferences,
environment quirks — things worth knowing next time that no project
file states. The prompt also says **when**: as a piece of work
finishes, the agent asks whether it learned something that would have
saved work had it known at the start, and proposes a memory then
without being asked (gem-agent ADR-0020 §5). Before that trigger existed the
model proposed a memory zero times in 39 sessions — the wording granted
a capability and spent its concrete sentences on prohibitions.

| Scope | Recalled in | Stored at |
|---|---|---|
| `global` | every project | `~/.local/state/nagent/memory/global/<name>.md` |
| `project` | that project only | `~/.local/state/nagent/memory/projects/<escaped path>/<name>.md` |

- One memory = one small markdown file; saving an existing name updates
  it. Everything is loaded into the system prompt at session start
  (global first, then project) under a fixed budget, with any clipping
  reported rather than silent.
- **Writes are approval-gated** (`save_memory` / `delete_memory`): a
  persisted memory reappears in every later session's prompt, so
  memory is a persistence vector for injected instructions — the human
  reviews each write. Auto-approve cannot stand in for that review:
  memory writes are excluded from the ladder and always escalate, since
  the model evaluating the write is the one that proposed it
  (gem-agent ADR-0020 §6). The [per-tool policy](approval.md) is the one way to
  relax it, deliberately and per tool.
- The injected section is framed as background knowledge the agent
  recorded — explicitly below the standing of your own instruction
  files, and possibly stale.
- Nothing is ever written into the repository, and `~/.claude` is
  never read. The files are plain markdown: audit, edit, or delete
  them by hand whenever you like.
- `/memory` lists what is stored right now, where the files live, and
  the ways to remove one — `/forget`, asking the agent to forget it, or
  deleting the file. It takes no arguments. `/remember [global] <name>
  <fact>` and `/forget [global] <name>` are the operator's own writes,
  with no approval (from lagent; design B-cmd-20). A new save takes
  effect from the next session, or from `/clear`, which re-reads the
  memories.

## Work directories: `nagent workdirs` (gem-agent ADR-0058, gem-agent ADR-0059)

Every session gets a work directory under the state root (exported
as `NAGENT_WORK_DIR`); oversized MCP results and scratch output land
there. At startup a note names the earlier sessions' directories once they
hold more than 10 MiB, or once the scan was cut short — below that
nothing has accumulated and the line would ask you to look at nothing
(gem-agent ADR-0078). It ends in the command that clears them; nothing is deleted
without you typing it. `nagent workdirs` lists them with age, file
count and size, and `nagent workdirs clean [id…]` deletes after a
typed confirmation (`--yes` without a terminal), never a running
session's. The scans are bounded: the listing stops at 10,000
sessions and says so, a directory's count stops at 50,000 files and
shows as `N+`, and the startup note shows `N+` / `12 MB+` when its
numbers are lower bounds. `workdirs clean <id>` finds a session the
cut listing did not reach. An id may also be given by its first four or
more characters, as for `--resume`; such a prefix must name one
directory, and on a cut listing the full id is asked for.

## Session ids and `/clear` (gem-agent ADR-0071)

A session id is a UUID v4, unique on the machine; the listing shows its
first eight characters beside the start time, and `--resume` accepts a
full id or any unambiguous prefix. Transcripts recorded with the older
timestamp ids still list and resume. `/clear` starts a new session: the
old transcript is closed where the conversation ended and stays
resumable by its id; a new id, transcript and work directory take over
and are exported to children; the session hooks see a `session_end`
(`clear`) then a `session_start` (`clear`). Everything that reads the
work directory follows the new one — the sandbox profile, the file
tools' second root, the MCP intake and the system prompt — and the
agent's own per-session state (queued attachments, the dead-transcript
mark) is dropped with the old session (gem-agent ADR-0072 §2). The MCP servers
are reconnected (the same report `/mcp reload` prints), so a server
that keeps per-session state sees the new id, and telemetry is
re-resourced with it: the old session's `session.end` and the new
one's `session.start` carry their own ids (gem-agent ADR-0071 addendum).
With a background job running, an alarm set or a notice held, the TUI
first asks whether to cancel, keep them (notices then say they were set or
started in the previous conversation, and the jobs' output files move into
the new work directory) or stop them (design §20.11). A `/clear` that
does not keep the jobs forgets the ended ones; their files stay in the old
work directory.

Before the old transcript closes — at `/clear` and at exit — the
persistent files under the project are compared with the set the
session started from; a difference is noted and written to the
transcript as a `persistent_changes` record (`reason` of `clear` or
`exit`, the `added`, `changed` and `removed` names, and `cut` — true
when the walk stopped at its 20,000-entry cap, which is also noted, and
then nothing is named removed: past the cut is unknown) — the nested
file a directory swap can plant, made visible (gem-agent ADR-0074 §3). Each
added write directory is compared the same way, and its record carries
`root` (the directory) beside the same fields; its last snapshot is kept
in `added-persistent.json` in the project's state directory, so the
next start also notes what changed there between sessions (gem-agent ADR-0099
§10). The new
session also re-checks the content pins (gem-agent ADR-0074): an instruction
file, `.mcp.json` or project skill that changed during the old session
is left out and named.
