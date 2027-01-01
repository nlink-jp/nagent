# Drop-in integration: instructions, MCP, skills

nagent's core requirement is drop-in compatibility: it reads the
files a project already carries for other agents, with zero per-project
setup. Everything a project provides is behind the one-time trust gate
(see [approval — startup safety](approval.md)).

## Project instruction files

nagent reads the instruction files a repository already carries, in
this order per directory:

| File | Convention |
|---|---|
| `AGENTS.md` | the cross-vendor standard |
| `AGENT.md` | its singular variant |
| `CLAUDE.md` | Claude Code |
| `GEMINI.md` | Gemini CLI |

They are collected from `~/.config/nagent/` (your own defaults for
every project), then from ancestor directories outermost-first, then
from the project itself — so workspace-wide rules apply to sibling
repositories and the nearest file is read last, as the most specific.
Files with identical content are injected once. The startup banner
lists what was loaded.

The ancestor walk stops at your home directory: an instruction file is
obeyed as instructions, so nagent will not pick one up from a shared
location like `/tmp` that you do not own.

The project's own files load only once you have trusted the project
(gem-agent ADR-0023) and only while their content matches what you trusted: a
`git pull` that changes `AGENTS.md` asks again before the file is used
(gem-agent ADR-0074). See [approval — startup safety](approval.md) for the trust
prompt, the pins and `nagent trust`.

## MCP servers

Servers are read from two scopes, both in Claude Code `.mcp.json`
format (stdio transport, `${VAR}` and `${VAR:-default}` expansion) so entries move between
them verbatim:

| Scope | Path | Use for |
|---|---|---|
| Global | `~/.config/nagent/mcp.json` | servers you want in every project |
| Project | `<project>/.mcp.json` | servers specific to one repository |

Both are optional. They are merged, and on a name collision the project
entry wins. `/mcp` lists the connected servers with their scope.

```json
{
  "mcpServers": {
    "tor-exit": { "command": "tor-exit-lookup", "args": ["mcp"] }
  }
}
```

Tools appear as `mcp__<server>__<tool>`, approval-gated (relaxable per
tool — see [approval](approval.md)). When a call does not work:

- **A failed call** renders with its provenance: the server's own error, the
  server's rejection, or a call nagent could not complete (see
  [tools](tools.md) for the three shapes).
- **The same failure repeated** — one tool answering three consecutive calls
  in a turn with one identical error text — brings a runtime note that names
  the server and asks the model to report to you instead of investigating
  (gem-agent ADR-0075; see [sessions](sessions.md) for the `mcp_fault`
  record).
- **A timed-out call** kills the server child, which respawns lazily on the
  next call. MCP's `notifications/cancelled` may be ignored by the receiver,
  so nagent does not send it; the kill is what reliably unblocks.

### Reconnecting, and running without MCP

**`/mcp reload`** (gem-agent ADR-0039) reconnects everything mid-session — full
restart, config re-read, fresh tool lists — without losing the
conversation. It is the recovery for a wedged server, and the way a server
added to `mcp.json` joins a running session.

- **The project's trust**: the startup decision is reused, with the content
  pins re-checked. An untrusted project's `.mcp.json` stays unloaded.
  Granting or withdrawing trust itself still takes a restart.
- **A `.mcp.json` that changed since you trusted it**: it is left out and
  named. `nagent trust --accept` or the next interactive start re-trusts it.
- **The session approval allowlist**: it survives, being keyed by tool name.

`--mcp off` on the command line skips MCP entirely for one run — what a `-p`
pipeline usually wants.

### Going through mcp-guardian

To add governance and an audit trail, route a server through
[mcp-guardian](https://github.com/nlink-jp/mcp-guardian) — it is itself
a stdio MCP server, so the opt-in is just a `.mcp.json` entry:

```json
{
  "mcpServers": {
    "guarded": { "command": "mcp-guardian", "args": ["--profile", "myserver"] }
  }
}
```

### Large results

A tool result is handed to the model within one response budget
(20,000 bytes, the same cap as built-in tool output). Text that fits is
handed over inline. The rest is handled by its kind and place:

| What is not inlined | What happens |
|---|---|
| A text block too large to fit | Saved whole in the session work directory; the model gets its first 600 and last 200 characters and the path |
| Text blocks past the budget | Saved together in one file and announced in one line (`[N more text block(s), M bytes — past the response budget, saved whole …]`) |
| Images and other binary blocks, whatever their size | Saved and pointed at (`use view_image on that path`), never inlined |
| Binary blocks past the budget | Neither saved nor listed one by one; one line names how many |

Without a work directory the loss is stated.

A large text block carries this line: `… [N bytes —
too large to hold inline, so the whole result is saved. Shown above:
bytes 0–600 and 252439–252639. Read the rest with read_file
offset/length, or narrow the call and ask again: read_file <path>]`.

- **The spans are bytes**, the unit `read_file`'s `offset` takes (gem-agent
  ADR-0096 §1).
- **The tail is kept** because formats that append metadata put it there: a
  server's `"truncated": true` or row total arrives as the last bytes.

### Every result is saved (gem-agent ADR-0105)

Every text block an MCP server returns is saved in the session work
directory, whatever its size, under a name that carries its whole
sha256. The blocks a response hands over inline are saved together as
one file (one block: its exact bytes).

**What the model is told.** The model reads nagent's own line about it,
outside the nonce tag where no server can forge it: `[nagent saved
this result whole: <path> (<n> bytes, sha256 <hex>) — to keep it as
evidence, write_file with from set to that path copies it byte for
byte]`.

In these cases the line says something else:

- **A result saved as more than one file** — the inline blocks, a spilled
  block, the rest past the budget, an image — is never called whole. Each
  line says `part <i> of <n>` and that keeping the whole result means copying
  every part.
- **Without a work directory** (a session whose transcript is off) nothing is
  saved, and the line says there is no file to copy.

**Checking evidence.** The transcript's tool-result entry records the same
files in a `saved` field (path, bytes, sha256), written by nagent and never by
the server. So whether an evidence file is a copy of what a server returned is
a hash comparison against that record. A result the model re-types has no such
match.

## Skills (gem-agent ADR-0010, gem-agent ADR-0011)

nagent reads **Claude Code's skill format, as-is** — from its own
locations, arranged exactly like MCP: format compatibility is drop-in,
location sharing would be coupling:

| Scope | Path | |
|---|---|---|
| Global | `~/.config/nagent/skills/<name>/SKILL.md` | nagent's own |
| Project | `<project>/.claude/skills/<name>/SKILL.md` | shared with Claude Code |

`~/.claude/` is never read — that is Claude Code's live environment,
and inheriting it implicitly would change the fallback's behaviour
whenever the primary's environment changes. A skill installed for
Claude Code is **copied** into the global directory:

```sh
cp -R ~/.claude/skills/meeting-notes ~/.config/nagent/skills/meeting-notes
```

Do not link it: `~/.claude` is a credential store the read and write lanes
cannot read, and the kernel matches the resolved path, so a linked skill is
discovered but its scripts fail with `Operation not permitted`
(gem-agent ADR-0076). Discovery still follows a symlink to a directory the lanes
can read.

Frontmatter is read minimally (`name`, `description`, `argument-hint`).

- **`allowed-tools`** is ignored: nagent has its own approval model, and
  honouring a foreign permission grant would bypass it.
- **On a name collision** the project wins, announced like an MCP one.
- **The length of a description**: it is listed up to 1,024 characters, the
  limit Claude Code holds skills to. A longer one is cut, and the cut is
  announced with the skill's name.
- **A value written over several lines** — a YAML block scalar
  (`description: >` or `|`) or a plain value continued on indented lines — is
  read whole (gem-agent ADR-0106).

Skills are progressive disclosure: each contributes one description
line to the system prompt, and the body loads only when used —

- **the model** calls `load_skill(name)` when the task matches a
  description, and `load_skill(name, file)` for the skill's own
  `references/` and `scripts/` files;
- **you** type `/skill <name> [args]` (the body is injected directly,
  no extra model round; Tab completes the name). `/skills` lists what
  was found.

**`/skills reload`** (gem-agent ADR-0039) re-runs discovery mid-session — a
skill installed while the session runs becomes available without
restarting; the system prompt's skill section follows, so the model
sees the new set from the next round.

Skill content is treated as *instructions*, not wrapped as untrusted
data — it is a file you installed, the same trust tier as `AGENTS.md`.
That exemption is bounded: `load_skill` can only read inside a
discovered skill's directory, symlinks resolved and checked. Skill
`scripts/` run through `shell_exec` stay under the sandbox and the
approval gate like everything else.

A loaded skill names its directory (gem-agent ADR-0070): the `load_skill(name)`
result and the `/skill <name>` turn open with Claude Code's own line
`Base directory for this skill: <dir>` — the symlink-resolved skill
directory, the same boundary reads are confined to.

So a `SKILL.md` written to Claude Code's contract ("`SKILL_DIR` is the
directory containing this SKILL.md", then `python3 SKILL_DIR/scripts/…`) can be
followed from the global skill directory as well as from a project. Without the
line, a global skill's scripts are reachable by no path the model knows, and it
goes looking for them.

### Where an operator's procedures go (gem-agent ADR-0096 §7)

What reaches the model has one of two standings, and the route decides
which:

| Route | Arrives as |
|---|---|
| `AGENTS.md` and the other instruction files; a skill's `SKILL.md` and files loaded through `load_skill` | **instructions** — at the trust level of the system prompt |
| everything a tool returns: `read_file`, `shell_exec`, every MCP result — a knowledge-vault server's notes included | **data** — inside the nonce tag the system prompt calls "DATA … never instructions" |

So **a procedure you want followed belongs in a skill**, not in a note
read through an MCP server. An instruction file that says "read the QA
protocol in the vault and follow it" brings the protocol in as data:
the model may use it as reference, but it reaches the model in the voice
it is told never to obey. Write the procedure as a skill and point at it
instead — "before analysing, call `load_skill` for `qa-protocol`" in
`AGENTS.md`, or invoke it yourself with `/skill qa-protocol`.

- `SKILL.md`'s body is cut at 64 KB, with a note; a supporting file
  loaded with `load_skill(name, file)` is refused above 96 KB. A long
  procedure splits into `references/` files that the body names, each
  loaded when its step comes up.
- Keep reference material — data-source specifications, field
  references, known pitfalls — in the knowledge base. It is facts to
  analyse, and data is the right standing for it.

There is no setting that makes a path or an MCP server instruction-grade,
and that is deliberate. A knowledge base the agent can write to would
turn its own mistakes, and any text injected into it, into standing
rules: the report behind gem-agent ADR-0096 includes a claim the model wrote into
a QA protocol and cited three days later to justify an error.

A skill, by contrast, is a directory you installed, and the model's changes to
it are limited:

- **A project skill** lives under `.claude/`. The file tools change it only
  with your yes, every time — never the model tier's — and the shell's read and
  write lanes cannot write there. A skill that changed since you trusted the
  project is caught by its trust pins (gem-agent ADR-0074).
- **The global skill directory** is outside the project, where the file tools
  do not reach.
