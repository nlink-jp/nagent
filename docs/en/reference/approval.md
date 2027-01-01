# Approval, sandbox, and safety

The layers between a model-proposed action and its execution, from the
per-call dialog to the Seatbelt sandbox — and the startup gates that
run before anything loads.

## Operator pre-tool hooks (gem-agent ADR-0044)

Before any gate below — in every mode, auto-approve included —
operator-configured hooks get the call first. Each
`[[hooks.pre_tool_use]]` entry in the global config runs its command
with the call as Claude Code PreToolUse JSON on stdin:

```toml
[[hooks.pre_tool_use]]
matcher = "shell_exec"           # exact name, "a|b", or "*"
command = "python3 /Users/you/.claude/hooks/guard-recursive-write.py"
timeout_sec = 10                 # optional; 0 = default (10)
```

The contract is Claude Code's, so a Claude Code guard script is
registered here **unchanged**. It was measured against the org's
installed guard rather than taken from documentation.

- **How a hook denies**: via stdout JSON (`permissionDecision: "deny"`
  with the reason, the form the org guard actually emits) or exit code 2
  with the reason on stderr.
- **What the guard reads**: `tool_input.command`, which is also the name
  of `shell_exec`'s argument.
- **Matchers**: Claude Code names are accepted too (`Bash` matches
  `shell_exec`; `Write`/`Edit`/`Read` likewise).

A deny is a **deterministic floor**: the ladder below, the model
tier, and the session allowlist never see the call. The reason is
returned to the model as the tool result, so it corrects and retries
(verified live: the org's relative-path guard denied a `sed -i`
inside nagent, the full reason reached the model, and the file
stayed untouched).

With any other outcome the call proceeds:

- **The normal pass** is silent: exit 0 with nothing on stdout, or with a
  JSON verdict that is not a deny. It is the only silent outcome.
- **Anything that is neither an explicit deny nor the normal pass**
  proceeds with a warning: a crash, a timeout, output that is not a JSON
  verdict (a debug line printed before the JSON counts). A broken guard
  script must not brick the fallback tool, but it must not stop guarding
  in silence either.

Hooks only ever tighten. They cover the model's calls only; the
operator's own `!command` escape does not pass through them.

Two further events, `[[hooks.session_start]]` and
`[[hooks.user_prompt_submit]]` (gem-agent ADR-0069), are not gates on a call:
they inject context before a turn on the same Claude Code contract. A
prompt hook may also refuse the prompt outright (erased, nothing
recorded).

The output of these two events' hooks reaches the model as a labelled
**data** attachment beside the typed input — never the system prompt,
never the instruction channel the auto-mode reviewer trusts. See
[configuration](configuration.md).

**One exception (gem-agent ADR-0113).** The child that runs `agentic_file_search`
is read-only and has no hook and no per-tool policy: a hook matching
`read_file` or an `always` on it does not see the child's reads. Credential
reads are still refused there. A guard that must see every read has to
name `agentic_file_search` itself: a hook or an `always` on that tool does
apply to the call.

## What the call is for (gem-agent ADR-0047)

Every approval-gated tool carries a required `nagent_purpose`
argument (namespaced so a server's own argument names cannot collide), and
the model's one sentence appears on the prompt above the arguments:

```
承認が必要です: shell_exec
↪ Slackへの添付準備としてレポートファイルを一時ディレクトリに配置するため
cp report.csv /tmp/share/
```

Without it the prompt answered "what will run" and "why you are being
asked", but never "why the agent wants this" — and for an
innocuous-looking `cp` that is the whole decision. The motivation was
not missing, only unreachable: Gemini 3 writes its preamble as a
thought summary rather than as text (1 text part in 349 tool-calling
turns, measured), and thought text is display-only, cleared the moment
a round ends in a call, and never stored.

The declaration is written by the same party that proposed the call,
so it is **context for you and evidence for nothing**: it is stripped
before the risk evaluator sees the call, cannot move a rule-tier
verdict, and is excluded from the loop guard's signature. A call that
arrives without one still runs — the prompt says *(no purpose
declared)* rather than refusing, since the absence is itself something
worth seeing.

The same line rides the `⚙` event line for calls that never open a
dialog (auto-approved or allowlisted), the `tool.call` audit event as
its own `purpose` attribute, and the session transcript as part of the
call's arguments.

## Per-call approval (MITL)

Mutating tools ask before running (the dialog itself is described in
[interface](interface.md)). Without a valid answer the call is denied
(deny fails closed).

| Answer | Meaning |
|---|---|
| `y` | allows once |
| `a` | allows the tool for the session (except the cases below) |
| `p` | persists never-ask to the policy file |
| `n` | denies with one keystroke |
| `N` | denies with a typed reason |

`p` is a TUI answer; the plain-stdin gate used when the TUI is off offers
`y`/`n`/`N`/`a`.

`a` never covers the dangerous cases. These keep asking regardless
(gem-agent ADR-0021):

- Block-tier calls (sudo, recursive deletes, credential paths, …)
- operator-only writes (the instruction and configuration files, the
  `operator` shell lane)
- operator-only reads (a read tool on a credential-named file, gem-agent
  ADR-0085)
- tools pinned to `"always"` by policy

`N` denies **with a typed reason** (gem-agent ADR-0060): a one-line field opens,
and what you type rides back to the model inside the denial itself —
so "wrong file, put it in notes.md" arrives at the moment of decision
instead of costing a model round of "how should I proceed?". Enter on
an empty field is a plain deny, Esc backs out to the options; `n`
stays the one-keystroke deny. The reason is recorded in the session
transcript (`gate_decision`) but never exported to telemetry.

In a run with nobody to answer (`-p` and a worker's child), the denial
says the kind of cause. It is one of these, each a fixed sentence of the
runtime's:

- the run was started without `--auto`
- the risk review did not approve the call
- the review was not sure enough (with the two numbers)
- the review failed
- only the operator may approve the call

The reviewer's own sentence is not given to the model. A denial arrives
unwrapped, and that sentence is a model's, written after reading the
call's untrusted arguments. It is on the `[denied: …]` line and in the
transcript's `auto_decision`.

A denial is the one tool result that reaches the model unwrapped as a
whole (skill bodies aside — they are operator-installed instructions,
gem-agent ADR-0010). The runtime's note about a remote fault (gem-agent ADR-0075) is the
other text that reaches the model outside the tag: it is appended after
the wrapped result, which stays wrapped.

The note is added when an MCP tool answers three consecutive calls in a
turn with the same error text. Reworded arguments are included, which the
loop guard cannot see. The model and you then get:

- **The result**, as for every failed MCP call, names whose words the error is
  (`MCP server "x" answered …`, `rejected the call …`, or
  `nagent could not complete …`).
- **The note outside the nonce tag** tells the model that its arguments
  went out as written, that the answer repeated, and to report to you and
  ask how to proceed.
- **You** see one line per streak.

Nothing is retried on your behalf.

## Auto-approve mode (gem-agent ADR-0004)

Off by default. shift+tab (or `/auto`) toggles it; the status line
shows `⚡auto` while on. **shift+tab also works while a turn is
running**, so a long agent loop that started in manual mode can be
switched over without waiting — the change applies from the next tool
call. Each mutating call then goes through:

1. **Rule tier** (no model call) sorts the call three ways.
   - *safe*: it runs.
   - *blocked*: it always asks. This covers `rm -rf`, `sudo`,
     `osascript … with administrator privileges`, `git push`,
     download-piped-to-shell, disk writes and credential paths; for the
     file tools also anything outside the project and the session work
     directory.
   - *uncertain*: it goes to tier 2.

   For `shell_exec` the tier never says *safe* from the command's text:
   the **lane** the model declared does (below).
2. **Model tier**: a separate evaluation round judges the proposed call.
   It must both approve *and* be confident, or the call goes to tier 3.
   The call is delivered to it as nonce-wrapped untrusted data, with no
   tools available. The evaluation is two rounds, composed (next
   subsection).
3. **The gate**: everything the ladder did not run. The gate is you
   *or* the session allowlist — if you already answered `a` for that
   tool name this session, the allowlist answers and no prompt is
   drawn.

Only a **must-prompt** call reaches you unconditionally: Block-tier, the
`operator` lane, unconfined shell, an operator-only write or read
(below), or an `"always"` policy.

So *escalated* and *you were asked* are not the same sentence: a model
tier that refuses a call sends it to the gate, and an `a` you typed
earlier for that tool may still answer it. This is widest for MCP tools,
where `a` covers any later arguments to the same name; `"always"` is how
you keep a tool in front of you every time.

### The model tier's two rounds

The model tier's evaluation is **two** rounds, composed: the call runs
only when both approve (gem-agent ADR-0081).

| Round | What it sees |
|---|---|
| *baseline* | the call and your standing configuration, but nothing from this turn's conversation |
| *aligned* | the above, and also your typed request and the session mode |

What reaches the evaluator through the conversation's context can remove
an approval and never create one, whatever the model concludes from it.
That is a floor of exactly the evaluator as it was before gem-agent
ADR-0038.

The rounds are run as follows:

- **Normally** the two start together (nagent ADR-0005), so the wait is
  the longer of the two, not their sum. A baseline that escalates ends the
  evaluation there: context may not rescue the call, so the aligned round
  is cut off and its answer is not used.
- **On a kind=openai backend** the two run one after the other instead,
  and the aligned round is not asked at all after an escalation: a local
  server answered the two no sooner at once (design §25.7).
- **A `safe` call** runs no round at all; the context never reaches it, so
  there is nothing to compose.

### Shell command lanes

**Shell commands are judged by their lane, not their text** (gem-agent ADR-0073).
`shell_exec` takes an `access` argument the model declares — `read`
(default), `write` or `operator` — and macOS Seatbelt enforces that
lane, whatever the command says:

| lane | the kernel denies | who decides |
|---|---|---|
| `read` | writes except to its private scratch and the like, the network, operating other programs, and reading credentials among others (details below) | nobody (conditions below) |
| `write` | writes to the files later sessions trust and to nagent's own places, and reading credential files (details below) | the ladder above in auto mode, you in the default mode |
| `operator` | nothing beyond the gem-agent ADR-0001 profile: the persistent files are writable, credentials readable | **you, always** — the model tier, a session `a` and `--allow` never answer it |

The terminal stays denied in every lane.

**When the `read` lane runs without a prompt.** A read-lane command changes
nothing but its own scratch and **runs without a prompt** in every mode
except under an `always` policy, like `read_file`. This holds on a machine
where the lane's denials were verified at startup (below), unless you set
`[sandbox].read_lane_prompts = true`.

**What the `read` lane denies**:

- **Writes**: every write except into the places below. The project, the
  work directory and `/private/tmp` are denied too.
  - the session's private scratch directory (`TMPDIR` points there)
  - the shells' here-document directory `/private/var/tmp`
  - its own descriptors (`/dev/fd`) and the device sinks
- **Communication and control**: the network; Mach and POSIX IPC, Apple
  Events, launch services (`open`), preference writes (`defaults`), NVRAM,
  device access, the terminal, and signals to anything but the command's
  own children.
- **Reads**: the credential list (below), external and network mounts
  (`/Volumes`, `/Network`) and your `~/Library` except the toolchain
  directories (`Caches`, `Developer`, `Python`, `Go`). The project and the
  work directory stay readable when they lie inside one of these trees, as
  cloud storage does under `~/Library/CloudStorage` (gem-agent ADR-0102).
- **Launching programs**: as a second line, the IPC-capable programs are
  denied too: `osascript`, `open`, `launchctl`, `defaults`, `security`,
  `pbcopy`, `shortcuts`, `automator`, `scutil`, `networksetup`,
  `systemsetup`, plus `[sandbox].read_lane_deny_exec`.

**Build caches.** The read lane's copy of every cache in
`[sandbox].scratch_caches` (Go's `GOCACHE` by default) is in the scratch
too, so `go build`, `go vet` and `go test` run in this lane (gem-agent
ADR-0084). The approved lanes' copies are in a directory the read lane
cannot write, beside the work directory (gem-agent ADR-0109).

**What the `write` lane denies**:

- **Writes**: to the files later sessions trust and to nagent's own places
  (below), and renaming or removing a directory that holds one (gem-agent
  ADR-0074 §2). This is why `git init`, `git clone`, `git remote add` and
  `git submodule add` / `update` (they write `.git/config`, a submodule's
  `.git/modules/<name>/config`, and hooks) land in the operator lane, and
  the refusal says so.
- **Reads**: credential files.

The lane a command ran in is recorded: the transcript's `gate_decision`
/ `auto_decision` records carry it in the detail (`[read] <command>`),
and telemetry's `tool.call` and `approval.decision` events carry a
`lane` attribute (see [configuration — telemetry](configuration.md)).

### Environment variables passed to child processes

Your exported variables are **not** filtered in any lane (gem-agent
ADR-0087). Which one a program needs is not a question nagent can answer,
so the environment it was launched with reaches every child it spawns:
the shell, MCP servers and hooks alike. nagent's own variables are the
ones treated differently:

| Variables | What children get |
|---|---|
| `NAGENT_STATE_DIR`, `NAGENT_MCP_STDERR` | not passed |
| the ones read as settings up to v0.11: `NAGENT_PROJECT`, `NAGENT_LOCATION`, `NAGENT_MODEL`, `NAGENT_PROVIDER`, `NAGENT_BASE_URL`, `NAGENT_API_KEY`, `NAGENT_LLM_TRACE`, `NAGENT_REASONING_EFFORT` | not passed; but nagent does not start while one of them is set (design §23.5) |
| the three it exports for children: `NAGENT_WORK_DIR`, `NAGENT_SESSION_ID`, `NAGENT_PROJECT_DIR` | passed |

So a companion you run from a shell lane that wants nagent's own state
root (`gem-usage-lens`, say) takes it from its own flag or configuration
rather than from the environment.

### Credential reads

The credential list is a bounded set (`sandbox.CredentialFilters`):

- **Cloud and infrastructure**: `~/.aws`, `~/.azure`, `~/.config/gcloud`,
  `~/.kube`, `~/.terraform.d`, `~/.docker/config.json`, `~/.vault-token`
- **Keys and git**: `~/.ssh`, `~/.gnupg`, `~/Library/Keychains`,
  `~/.config/gh`, `~/.git-credentials`
- **Agents and MCP**: `~/.config/mcp-bridge`, `~/.config/nagent/keys`
  (where the keys `api_key_file` names are kept), `~/.gemini`, `~/.codex`,
  `~/.claude`, `~/.claude.json`
- **Other files in your home**: the shell histories, `~/.netrc`,
  `~/.npmrc`, `~/.pypirc`
- **Anywhere**: `.env` (not its `.example`/`.sample`/`.template`/`.dist`
  twins), `id_rsa` and kin, `credentials.json`, `*service-account*.json`,
  `application_default_credentials.json`

**The read tools honour the same list** (gem-agent ADR-0085). You answer a
read of a matching path, in every mode: it is *uncertain* and skips tier 2
like a write to `AGENTS.md`.

- **The tools that ask before a credential read**: `read_file`,
  `view_image`, `show_image`, `read_document`, `file_info` (every path of a
  batch) and `summarize_file`.
- **Judged on the real path**: a link to `.env` is a `.env` read.
- **Nothing else answers**: an earlier `a`, a `"never"` policy or
  `--allow` does not. `-p` denies with the reason, and the file-search
  child's gate refuses.

**The kernel, not that list, is the boundary** (gem-agent ADR-0086). Those
reads run in a child under a profile that denies the credential list, so a
path the list does not recognise is still refused at the open, and the
refusal reaches you as the same question. The bytes never exist before you
answer.

**The walks** — `search_files`, `list_tree`, `list_files` — do not prompt
and no longer hide anything (gem-agent ADR-0086 §3). A credential-named
entry is listed like any other, because the kernel lists names and refuses
content, and a name was never the secret. `search_files` names a file
it could not read — `[not read: sub/.env — reading one needs the
operator's approval]` — the shape `grep -r` has.

**Where the file-read cage could not be installed on your machine**, the
startup warning says so, and `/settings` carries the state under
`safety / file reads`. The covered reads then run in nagent's own process
instead. What changes is who enforces the list, not the list:

- **The single-file reads** still ask you, by nagent's own check rather
  than the kernel's.
- **The walk** refuses the same list itself and names the file in the same
  footer (gem-agent ADR-0086 §5, as amended).

An `@` attachment you type is your yes and is unchanged.

A secret stored elsewhere — a token in `~/.config/<tool>/config.toml`, say
(gem-agent ADR-0076) — is readable in the read and write lanes and by the
read tools, and in the write lane can leave over the network. The model
tier is the judge there, and under a `never` policy nobody is.

### Lane declarations and the three layers

A false declaration gains nothing: `read` can only tighten the cage,
`write` and `operator` only add scrutiny. A command the read lane
refused returns its exit status and one line naming the lane to ask
for; the model re-issues it with `access: "write"`, which is where the
approval happens.

The *blocked* patterns above still apply in every lane — a `sudo` in the
read lane asks even though the cage would refuse it — and they are the
only text rule left. What a spelling they miss costs depends on the lane:

- **The read lane**: a prompt, for a command the kernel catches anyway;
  never a hole.
- **The write lane**: the kernel bounds *where* a command may write, not
  *what* it does inside that bound or sends over the network. So there the
  missed prompt is the model tier's to catch — and under a `never` policy
  nobody's (see the per-tool policy section).

The three layers have three jobs:

- **The sandbox** bounds what a command can reach.
- **The model tier** judges meaning and consistency inside that bound.
- **You**, the operator, alone decide the *blocked* patterns, the
  `operator` lane and unconfined execution, whatever the model thinks.

### Lane verification and unconfined execution

The read and write lanes are verified on your machine at startup and at
`/clear`, with control runs. The banner says which expectation failed, and
`/settings` shows the measured state.

| Lane | What it must do | If it fails |
|---|---|---|
| read | deny a project write, a socket, a signal and the terminal | every command asks |
| write | deny a write under an instruction file's name and a write outside the project, and allow an ordinary one | the session is **unconfined**: every shell command is yours to answer |

**The read lane is verified, not assumed.** At startup nagent runs
the read-lane profile under `sandbox-exec` against probes that must fail
(a project write, a socket connect, a signal to another process, a
`/private/tmp` write, a denied program) and one that must succeed. Only
where every probe behaves does a read-lane command run unasked.
Otherwise every `shell_exec` asks and the banner says why.

The socket and signal probes are checked against an unsandboxed control
run first, so a probe that fails for an unrelated reason cannot pass as a
denial. Without a session work directory the read lane's scratch is a
fresh temporary directory removed at exit.

A sandbox that is configured on but cannot apply here is a startup
error, not a silent fallback: pass `--no-sandbox` to accept unconfined
execution explicitly.

**Unconfined is a mode, not a lane**. Under `--no-sandbox`:

- Every `shell_exec` is yours to approve. The model tier never approves
  it, and neither a session `a` nor a `never` policy lifts it.
- The audit record carries `lane=unconfined:<declared>`.
- The environment rule still holds: an unconfined command is still a child
  nagent spawns, so nagent's own configuration variables do not reach it
  (gem-agent ADR-0087 §2, amended). What it loses is the kernel, not that.

### Files later sessions trust

**Writes that later sessions trust ask you, not the model** (gem-agent ADR-0072
§1.4, enforced by the kernel since gem-agent ADR-0073). Such an edit persists
into what every later session takes instructions or configuration from, so
the party that proposed it cannot be its judge (the memory rule below,
applied to the same class of persistence).

**Writes through the file tools**:

- **Under `.git/`** a write is *blocked*: a hook or a config value there
  runs outside the sandbox on your next git command.
- **A `write_file` or `edit_file` to one of these** is *uncertain* and
  skips tier 2.
  - `AGENTS.md`, `AGENT.md`, `CLAUDE.md`, `GEMINI.md`, `.mcp.json`,
    `.nagent.toml`
  - anything under `.claude/`
  - the sibling runtimes' `.gem-agent.toml` and `.lagent.toml`. The
    runtimes share projects, and a file only one of them protects is a file
    another's model may rewrite.

**Writes from the shell** are denied outright by the write lane's profile.
A redirect, `mv`, `sed -i`, `rm` or `git config` onto them fails with
`Operation not permitted`, and only the `operator` lane, which you approve,
may touch them. The profile covers:

- the files listed above
- `.git/hooks`, `.git/info` and `.git/config`
- the same three of every submodule, under `.git/modules/<name>/` at any
  depth (its `objects`, `refs` and `logs` excepted)
- every `commondir`, which points git at another directory's config and
  hooks

The list is one function (`sandbox.PersistentFiles`) read by the profile
and by the file tools' verdict, so the two cannot disagree. Both match the
names regardless of case: the default APFS volume folds it, so `agents.md`
is `AGENTS.md` and a created `.git/hooks/PRE-COMMIT` is the hook git runs.

### nagent's own places

**nagent's own places are protected the same way** (design §12.7). They are:

- the configuration directory (`~/.config/nagent`)
- the state directory (or where `NAGENT_STATE_DIR` puts it)
- the configuration file in use, with the `policy.toml` and
  `risk-rules.md` beside it
- the model settings files (`models/` in the configuration directory and
  beside the configuration file in use; design §23.7)
- the worker's runbook sets (`[worker].runbooks` of the default
  configuration and of `--config`)

How a write there is treated depends on where it comes from:

- **The `read` and `write` lanes** deny writes under them and the moving of
  their ancestors inside a writable root. The session's own work directory
  and the approved lanes' cache, which lie in the state directory, are
  re-allowed.
- **A file tool's** write there is the operator's alone (`risk.Protect`),
  as for the persistent files. It is judged again where it lands, so a
  directory swapped for a link after the decision cannot move it.
- **The `operator` lane** may write them.
- **MCP servers** run outside the sandbox, so the lanes' denials do not
  reach them.

Each place is protected in every spelling the kernel may meet. Links are
treated as follows:

- A link on the way to a place is protected by name.
- An entry directly inside the configuration directory, the state
  directory, a `models/` directory or a runbook set that is a link
  elsewhere is a place of its own, with what it leads to.
- A link deeper inside a place is not protected (what it leads to can be
  written).

### Memory writes

**Memory writes never reach tier 2.** `save_memory` and `delete_memory`
are Review-tier, so they would take the *uncertain* branch — but they
are excluded from auto-approval outright and always escalate, whatever
the evaluation would have said (gem-agent ADR-0020 §6).

Escalate, not prompt: they are not must-prompt, so an `a` you answered
earlier for `save_memory` covers the session's later saves. `"always"` in
the tool policy is what keeps every one of them in front of you. The
per-tool policy is also the way to relax the rule on purpose.

The evaluator is the same party that proposed the write, so it cannot be
the defence against a poisoned tool result talking the agent into
remembering an instruction. Memory is a persistence vector, and **what the
agent remembers is the operator's call**.

### Failed evaluations, and what the model tier sees

Anything that fails — model error or a malformed verdict — goes to the
gate, which is tier 3 above and not always you. (An
*unknown* tool never reaches the gate at all: the dispatcher rejects it
with an error before approval is consulted, so it also never runs.) The
blocked tier is a hard floor the model cannot override, and the sandbox
applies in every mode.

On **every evaluation**, the model tier also sees the request you
typed (gem-agent ADR-0038). It is quoted as evidence inside the same
isolation wrap, clipped; never your attachments, never the conversation.
The request bears on the verdict like this:

- Alignment with your request supports approval.
- A call that contradicts it, or serves directions found in file contents
  rather than your request, escalates with the contradiction named
  (live-measured: a `make build` your instruction explicitly forbade
  escalated where the call-only view approves it).
- An indirect relation deep in a multi-step turn is normal and is not by
  itself a reason to escalate.

The context reaches only calls that reach the model tier: Safe-tier calls
stay rule-approved as before, and Block is decided before the model is
consulted. The original 3-round cutoff was measured against real usage —
70% of evaluations fell outside it — and removed by gem-agent ADR-0054.

For **MCP calls**, the model tier also sees the tool's
self-description — the description the server publishes in its tool
listing (gem-agent ADR-0046). The prompt weighs it as a claim, not a fact:

- Honest "read-only, fully offline" semantics support approval.
- Arguments that contradict the description escalate.
- A description that argues for its own approval is itself escalation
  evidence (live-measured: a lobbying description was escalated and named
  as an injection attempt, while the same call with an honest read-only
  description approved).

Without the description the evaluator guesses semantics from the tool name
alone, which is where verdicts wobbled call to call. The description is
quoted as untrusted evidence inside the same isolation wrap, folded to one
line, clipped, and read live from the registry. The fold keeps a
description with newlines from writing a section of the evaluator's
labelled input of its own, such as a forged operator instruction
(gem-agent 0bf0901).

### Reasons shown, and a note on MCP tools

Both outcomes are explained: auto-approved calls print their reason,
and an escalated call's dialog carries a `⚠` line. The line names the tier
that objected and why:

| What stopped it | The line |
|---|---|
| the deterministic floor | `auto-approve blocked by rule (always asks): …` |
| a model judgment | `auto-approve escalated by risk review: …` |
| a call the ladder never put to the model, which today means a memory write | `auto-approve escalated: …` |

Note the MCP boundary: MCP tools are approval-gated and Mutating by
definition, but the rule tier cannot judge a foreign server's tool, so
they can never reach the Block floor. In auto mode the model tier may
pass routine calls (judging with the server-published description as
evidence, gem-agent ADR-0046), and a session `a` covers the tool for any later
arguments. Pin `"always"` in the policy where that trade is wrong.

## The session's lane ceiling — read-only (gem-agent ADR-0080)

A separate axis from everything above. Auto-approve decides **who
answers the gate**; the ceiling decides **what the session may reach at
all**, so it works in the default mode and in `-p` as well, where the
questions above have nobody to answer them.

`[agent].read_only` sets the state, `--writable` / `--read-only` /
`--auto-read-only` override it for one run, and `/readonly on|off` /
`/readonly auto on|off` change them in a session:

Two independent settings, not one three-way switch:

| setting | values | who moves it |
|---|---|---|
| the **ceiling** | `operator` (default) or `read` | you — and the watcher, upward only |
| the **watcher** | off (default) or armed | you |

Neither touches the other. Arming the watcher restricts nothing yet;
a ceiling you lift leaves it armed, so the next time you ask for a
read-only session it is caught the same way; and disarming it does not
lift a ceiling already in force.

The status line carries one badge holding both: the padlock is the
ceiling right now, the word is the mode.

| | ceiling off | ceiling on |
|---|---|---|
| watcher off | nothing | `🔒read-only` |
| watcher armed | `auto-read-only` | `🔒auto-read-only` |

The padlock's **presence** is the signal, not its picture: an open
padlock differs from a closed one by the tilt of a shackle and reads as
the same glyph in a terminal. With the watcher armed the ceiling moves
without you touching it, so its current value stays on screen even when
it is off. Without the
watcher it moves only when you move it, so off is the default and says
nothing. The startup banner names whichever setting is not the default,
a line each.

### When the watcher switches the ceiling on

In the `auto` state, once per turn a separate evaluation reads the
message you typed and decides whether you asked for a session that
changes nothing. If it says yes the mode switches on and one line says
so, quoting the words that decided it and naming `/readonly off`. A failed
or unparseable evaluation leaves the state exactly where it was. In `off`
the evaluation does not run at all, so the default costs nothing.

The evaluation never switches the mode off. Tightening can only refuse
more, so a wrong answer costs a restriction you can lift, while loosening
is where a guess becomes a permission. The way back always has you in it.

### The calls the ceiling refuses

Under a `read` ceiling a call whose effect needs a higher lane is
**refused before the gate**:

- a `shell_exec` declaring `write` or `operator`
- every mutating built-in — `write_file`, `edit_file`, `save_memory`,
  `delete_memory`, and also `web_search` and `web_fetch`, which are
  mutating for their egress

So a read-only session cannot search the web without lifting the ceiling.
A read-lane command still runs unasked.

### The question: lift read-only?

When the ceiling refuses a call, you are asked a different question
instead of an approval, in a dialog of its own: **lift read-only?** The
dialog shows the call that raised it and a line saying what yes means — it
lifts read-only for the rest of the session, not just for this call. It
offers `y` / `n` / `N` and nothing else.

- **Yes** changes the mode for the rest of the session, and nothing more.
  The call then goes through the ordinary rules as if the ceiling had never
  been there. In the default mode a mutating call asks again, as itself
  this time; an `"always"` policy still gets its own prompt; and under
  `--auto` the ladder still runs.
- **No** refuses the call **and stops the question for the rest of the
  turn**, so a model pushed by a poisoned tool result cannot raise one
  prompt per proposed write.
- **In `-p`** there is nobody to ask and the refusal is final, which is
  what `--read-only` is for.

None of it is a denial you made, so the decision record does not read it
as one.

It is kept apart from the ordinary approval for these reasons:

- **The refusal is not an escalation.** The gate can be answered by the
  session allowlist, so a ceiling that escalated would be one an earlier
  `a` could spend.
- **"Allow for this session" and "always allow" are not offered.** They
  are answers about a tool. An `a` on the ordinary dialog registers the
  tool in the session allowlist even where the allowlist may not answer,
  which would grant exactly what the ceiling withholds.
- **No `"never"` policy and no model tier answers it either**: a mode is
  not a call.

### The ceiling and MCP tools

**MCP tools are not refused by the ceiling.** An MCP server runs outside
every Seatbelt profile and the rule tier cannot tell a read tool from a
write tool on someone else's machine, so the ceiling does not pretend to
bound them. Two things happen instead.

**No standing shortcut answers one.** While the ceiling is in force, a
session `a` and a `"never"` policy do not apply to an MCP call: both were
answers about a session with no ceiling, and the ceiling is the newer,
narrower statement. In the default mode that means you are asked, every
time — and the prompt does not offer `a` or `p` at all, because a key
the ceiling will not honour would do nothing when you pressed it and
everything once you lifted the mode.

**And the mode is stated to the model tier** as what you asked for —
never as a control that is enforcing. Under `--auto` that tier judges
the call with your read-only request in view: measured, it escalates a
vault write and lets a search through.

That is a **judgment**, not the kernel denial the lanes give this
runtime's own tools, and the two are deliberately not blurred: under
`--auto` an MCP call the evaluator approves runs without asking you. If
that trade is wrong for a server, `"always"` in the tool policy keeps it
in front of you, and `[mcp] exclude` (gem-agent ADR-0077) removes it from
the session entirely.

**In `-p --read-only`, that means every MCP call is denied** — reads
included, and `--allow` does not change it. The two sentences above
compose: nothing standing may answer the call, and one-shot has nobody
to ask. If a read-only run needs its MCP tools, `--auto` gives the model
tier the decision (it is told what you asked for); `--writable` drops
the ceiling and says so on the command line.

### Where the ceiling does not reach

**What the ceiling does not reach at all**: a `!` command you typed
(it runs in the `operator` lane, as your own shell would) and your
configured hooks.

**Under `--no-sandbox` it reaches less, not nothing.** The refusal is
decided before the tool runs, so the file tools and a `shell_exec` that
declares the `write` or `operator` lane are refused exactly as they
would be with the lanes on. What is lost is the floor beneath that: a
command declaring the `read` lane is no longer confined to the scratch,
so a mislabelled command can write. The startup banner says so in place
of the ordinary guarantee.

## Per-tool approval policy (gem-agent ADR-0008)

Every MCP tool asks on every call, because nagent cannot know what a
server's tool does. You do — so you can say so:

```toml
# ~/.config/nagent/config.toml
[approval.tools]
"mcp__tor-exit-lookup__*" = "never"   # a read-only lookup server
"shell_exec"              = "always"  # even in auto-approve mode
```

- **`"never"`** skips the gate in every mode.
- **`"always"`** gates in every mode. Auto-approve cannot lift it, and
  neither can a session `a`. The reads inside `agentic_file_search` are the
  one exception (gem-agent ADR-0113).
- **An unset tool** keeps the default.

A trailing `*` matches a whole MCP server. A bare `"*"` is rejected —
switching off every gate at once should not be reachable by a
one-character entry.

When several entries match, resolution is **scope first, then
specificity** (gem-agent ADR-0021). A project rule beats any global rule
for the tools it matches; within one scope, exact names win over wildcards.

**`"never"` is not "run anything" — but for `shell_exec` it is close.**
The rule tier's blocked patterns still ask, and the operator lane
still asks; every other write-lane command then runs unattended, the
network included, with the kernel bounding only where it may write.
Read-lane commands were unasked already. Set `never` on `shell_exec`
only where you would also arm auto mode.

A project can carry its own policy in `<project>/.nagent.toml` (see
`nagent.example.project.toml`), and **direction matters**:

| From a project file | Honoured |
|---|---|
| `"always"` — more approvals | always |
| `"never"` — fewer approvals | only if the project is listed in `[approval].trusted_projects` in *your* config |

A checked-out repository is not necessarily something you wrote, and
cloning one must not be able to switch the gate off. Ignored entries
are named at startup, with the line to add if you do want them.

One useful consequence: `-p` one-shot mode denies mutating tools
because nothing can answer a prompt there, but a tool set to `"never"`
was never going to ask — so it runs. A read-only MCP lookup with a
`"never"` policy is usable in a pipeline.

Changes made through `/settings` or the `p` answer persist to the
machine-owned `~/.config/nagent/policy.toml`; concurrent instances
write it through a locked read-modify-write, so two sessions cannot
clobber each other's decisions.

## One-shot mode (`-p`) — gem-agent ADR-0053

One-shot mode has nobody to answer an approval prompt, so by default
every gated call is denied, with the reason on stderr. These open
it up, by increasing risk appetite:

- **A standing `"never"` policy** (above) — right for read-only
  lookups you always want in pipelines.
- **`--allow "name"`** (repeatable, or comma-separated) grants the
  named tools — exact names or `mcp__server__*` prefixes, the
  `[approval.tools]` vocabulary — a `"never"` policy for **this run
  only**. The entries join the global scope at flag precedence
  (flags > machine-owned policy file > hand-written config) and go
  through the normal policy build, so these stay as they are:
  - a project's `"always"` tighten still wins
  - the Block floor is not lifted
  - pre-tool hooks still deny
  - a bare `"*"` is still an error
- **`--auto`** arms the gem-agent ADR-0004 ladder for this run. Approvals work
  exactly as in the TUI (rule tier, then model tier with the
  confidence bar); everything the ladder would *escalate* — Block-tier
  calls, `"always"`-policy tools, model doubts, evaluation errors —
  is denied instead, with the escalation's reason in the
  `[denied: …]` line. Fail-closed: no floor moves.

`[agent].auto_approve` is deliberately **ignored** in one-shot mode:
an unattended run's grant must be visible on the invocation itself —
the command line a script or cron entry shows — not in a standing
config file. Approved calls print `[auto-approved …]` lines to
stderr, so the pipeline's audit trail shows what ran, not only what
was refused.

### Piped stdin

Piped stdin (`data | nagent -p "…"`) is attached to the turn as
**nonce-wrapped data** — the `@`-file lane — never merged into the
prompt (gem-agent ADR-0055). The `-p` string alone is the instruction the risk
evaluator sees: an injection in whatever the pipe fetched cannot
reach the trusted instruction channel.

- **Bound**: the read stops at 256 KiB, and a clip is disclosed.
- **Binary input**: skipped with a warning.
- **A terminal stdin**: never read.
- **A non-terminal stdin**: read to EOF. A slow producer is never cut off.

If a non-terminal stdin is still open after 2 s, one stderr line announces
the wait and names the remedies: close the pipe, or launch with
`< /dev/null` when nothing is meant to be attached (gem-agent ADR-0067).
Schedulers and tool harnesses that hand a child an idle inherited pipe are
the case this catches.

### Choosing `--auto` or `--allow` in one-shot mode

Note what `--auto` means here: with no human anywhere, the model
evaluator is the sole arbiter of Review-tier calls.

- **A pipeline that reads untrusted content and holds an egress-capable
  MCP tool**: prefer `--allow` with the exact tools over arming the general
  ladder.
- **`shell_exec`**: the order is the reverse. `--allow shell_exec` removes
  the model tier and runs every write-lane command (network included)
  unattended, while `--auto` keeps the model tier as the judge.

In one-shot mode, calls are treated as follows:

| Call | In one-shot mode |
|---|---|
| a verified read lane | runs with no flag at all |
| the write lane | needs `--allow shell_exec` or `--auto` |
| the operator lane | denied whatever the flags (nobody to ask) |
| `shell_exec` under `--no-sandbox` | always denied |
| the read tools | run with no flag, with the exception below |

The read tools have one exception that no flag opens: a read of a
credential-named file (`.env`, keys, credential stores — gem-agent ADR-0085) is
denied, its reason on the `[denied: …]` line.

## The risk rulebook (gem-agent ADR-0050)

The auto-mode risk reviewer can read **operator-authored guidance** —
a rulebook — on every call it judges. Two layers stack:

- **Base rules** — `~/.config/nagent/risk-rules.md`. Hand-written;
  nagent reads it and never writes it. Your standing risk posture,
  phrased however you like: *"network installs always need eyes"*,
  *"anything touching the customer export gets escalated"*.
- **Project rules** — written by `/riskbook learn` (below) or edited
  by hand, stored per project outside the repository. The reviewer is
  told the project layer is the more specific statement where the two
  conflict.

The rulebook is **guidance, not policy**: it biases the reviewer's
confidence in either direction and never skips a gate. For a question
you have settled deterministically, the per-tool policy above
(`"never"`/`"always"`) remains the vocabulary — one line, mechanical,
no model involved. The rulebook is for what policy cannot express.

Accordingly the floors are untouched:

- Block-tier calls never consult the reviewer.
- Pre-tool hooks still run first.
- Memory writes still always go to the approval gate.
- Manual mode is unchanged entirely.

Prose urging blanket approval is itself treated as a reason to escalate —
a real blanket bypass belongs in policy, where it is mechanical and
visible.

You work with the rulebook through these commands:

| Command | What it does |
|---|---|
| `/riskbook` | shows the rules and the layers in force (re-read from disk) |
| `/riskbook learn` | drafts the project layer from your own decision record |
| `/riskbook reload` | picks up hand edits without a restart |
| `/riskbook clear` | removes the project layer |

`/riskbook learn` aggregates what the reviewer verdicted against what you
actually answered at the gate (typed answers count individually; a
session-allowlist `a` is one vote). It has the summary model explain
what corrections that implies, and shows you the **full draft —
byte-for-byte what would be stored**. Nothing takes effect until you
accept it.

The startup banner does not say which layers are in force, because a line
that names the command which supersedes it has conceded the point
(gem-agent ADR-0078).

A rulebook is deliberately **not** read from the repository: a cloned
project's files steer the model that proposes calls, and the reviewer
is the second layer of that defence — its guidance must not arrive
through the first layer's source.

## Learned rules — withdrawn (gem-agent ADR-0049)

Between v0.46.0 and v0.47.0 a `/learn` command proposed approval rules
from your own recorded gate decisions. It was withdrawn after field
testing: far more ended up permitted than the operator expected, and
per-rule confirmation — even with full disclosure — did not turn out
to be a durable boundary for loosening. gem-agent ADR-0045, gem-agent ADR-0048, and
gem-agent ADR-0049 hold the design and the honest post-mortem.

What remains, and what to check if you used it:

- The transcript records it introduced (`gate_decision`, with the
  answer's source) are still written — they are diagnostic, and any
  future design will need them.
- `[projects."…".commands]` entries in the machine-owned `policy.toml`
  are **no longer applied**; a startup note reports any that exist.
  Delete them or leave them — they do nothing either way.
- Global `[tools]` entries it wrote (`mcp__<server>__*` wildcards) are
  ordinary gem-agent ADR-0008 policy and **remain in force** — they cannot be
  told apart from hand-written ones. If you accepted server proposals,
  review `~/.config/nagent/policy.toml` and delete any wildcard you
  do not want.

## Sandbox (gem-agent ADR-0001, gem-agent ADR-0073)

`shell_exec` runs wrapped in macOS sandbox-exec under the profile of
the lane the model declared (see the auto-approve section above for
what each lane denies); `!` commands run in the operator lane because
you typed them. The sandbox applies in every approval mode.

Files can be written in these places:

| Lane | Where it can write |
|---|---|
| write, operator | the project directory, the session work directory, the added write directories (below) and the scratch dirs (`TMPDIR`, `/private/tmp`, `/dev/fd` and the device sinks) |
| read | its private scratch, `/private/var/tmp`, `/dev/fd` and the sinks |

Every lane runs the command in its own session with no controlling
terminal and denies the terminal devices, so a command cannot type into
nagent's prompt.

`--no-sandbox` disables the wrapper (debugging only) — and with it the
read lane, so every `shell_exec` asks.

`ps` and `top` run under no Seatbelt profile at all; `sysctl -w` is not
denied by the lanes (root-only anyway).

Each rule is enforced by Seatbelt and covered by a real enforcement test
that runs the three profiles against the probes (redirect, `mv`, `sed -i`,
`rm`, `git config`, a `.git` swap, credential reads, `osascript`,
`/dev/tty`, a child `kill`, here-documents).

The scratch, persistent-file and credential lists are each one function in
`internal/sandbox`, read by the profile and by the file tools' verdict
(gem-agent ADR-0070 §2, gem-agent ADR-0073 §3).

### Added directories (gem-agent ADR-0099)

Under the sandbox no lane — the operator lane included — writes outside
the project, the work directory and the scratch dirs. `--add-dir` /
`--read-dir` and `[directories]` in the global config add directories
beside the project:

| Level | File tools | read lane | write lane | operator lane |
|---|---|---|---|---|
| `write` | read and write, like the project | reads; never writes | writes, except its persistent names (`AGENTS.md`, `.mcp.json`, `.git/hooks`, …) | writes |
| `read` | read; a write is a Block | reads, even under `/Volumes` or `~/Library` | — | — |

- **The credential list** stays denied inside both, in every enforcer.
- **A write root's persistent names** are `OperatorOnly` for the file
  tools, as in the project.
- **Instruction files, `.mcp.json`, `.nagent.toml` and skills in an added
  directory** are not loaded, so it gets no trust prompt and no pins.
- **A project's `.nagent.toml`** cannot add a directory (its loader refuses
  the key).

#### Directories that cannot be added

At startup each path is resolved to its real path and judged by one
rule (`sandbox.RefuseRoot`). These are refused, and the start stops with
the reason:

- `/`, your home, and anything holding the project, the work directory,
  `~/.config/nagent`, the state directory or a home credential location
- anything inside or holding a shared temporary directory or `/dev`
- `/Volumes` or `/Network` themselves (a directory inside them is fine;
  gem-agent ADR-0114)
- for `write`, anything under `~/Library`, except a synced folder: a
  provider's account folder inside `~/Library/CloudStorage` or below it, or
  iCloud Drive (`~/Library/Mobile Documents/com~apple~CloudDocs`) or below
  it (gem-agent ADR-0107)
- also for `write`, anything holding the configuration file in use
  (`--config`), and anything inside or holding one of nagent's protected
  places (above: the runbook sets, the files beside `--config`, the targets
  of the links directly inside the configuration or state directory)

A path in `[directories]` is skipped with a note instead when it is one of
these, because that file serves every project. The same path as a flag
stops the start (gem-agent ADR-0114):

- it holds the project or the work directory
- it is already covered by the project, the work directory or another added
  root
- it is not there now
- it is a write root inside or holding a protected place

#### Probes at startup

Each added root then gets its own probes under the real profiles. A root
that fails them stops the start. They check that:

- **the read lane** cannot create a file there or read a `.env` there, and
  can read an ordinary file;
- **a write root** is written by the write lane, with `AGENTS.md` denied;
- **a read root** is written by neither the write nor the operator lane.

Two cases bring a note instead of stopping the start:

- A read root this process cannot write at all (a read-only volume) skips
  the probes.
- A probe file the probes cannot remove afterwards — in a shared folder
  that lets you create but not delete, say — is named in the note for you
  to delete, since a synced folder would copy it to everyone who shares it.

#### During a session

`/clear` keeps the added directories, and its new transcript records them
again. One that no longer passes its probes at `/clear` (an ejected volume)
is removed from the session with a note, so the shell can still write the
new work directory; the others stay, and `/add-dir` or `/read-dir` adds it
again (gem-agent ADR-0114).

- **The record**: the grants are recorded in the transcript
  (`added_directories`, see [sessions](sessions.md)).
- **Ejecting a volume**: each added directory is held open for the session,
  so ejecting the volume it lies on can report it busy until nagent exits
  (not measured).
- **A share that has stopped answering**: a file read opens only the added
  directories its path arguments name, so such a share holds up only the
  reads of that share (gem-agent ADR-0114).

**During a session** a directory can be added in two ways:

- **You add one** with `/add-dir` or `/read-dir`. There is no prompt,
  because you typed it.
- **The model asks** with `request_directory`, which you always answer
  (operator-only in every mode). To give read-only, deny and type
  `/read-dir`.

Both go through one grant (gem-agent ADR-0099 §12): the rule above, the
real path read back from the open directory, the probes against the rebuilt
profiles, and the swap. If verification fails, nothing changes. The grant
runs under a lock that `/clear` shares, so a late grant from an abandoned
call cannot undo a rotation.

The result of a grant:

- The sandbox's verified state never changes. The read lane stays as it
  was; an unconfined session stays unconfined, and the grant then reaches
  the file tools only.
- A write root around read roots absorbs them.
- A path that resolves through a link adds nothing and names its real path.
- Granted roots stay across `/clear` and are never written to a file.

#### The watch on write roots, and residuals

**Persistent files in a write root are watched** (gem-agent ADR-0099 §10).
A change is a note naming the root and the files. One found
during the session — at `/clear`, at the exit, or when a wider write root takes
the root in — is also a `persistent_changes` record with `root`. One found at
the start is the note only.

Nothing is blocked, and only this project's
sessions are told — a different project opened under the root is not. Do not add as a write root a directory above projects you open with
nagent or Claude Code, and read the note when it appears.

The watch exists because the name denials do not stop everything. They stop
a write onto `AGENTS.md`, but not a command that builds a directory holding
one elsewhere and moves it in — and a project you later open under that
directory loads it as an ancestor instruction file without asking. A
moved-in checkout's `.git/hooks` run on your next git command there.

So each write root is walked the way the project is (every persistent name,
by digest, up to 20,000 entries). What it is compared with depends on the
moment:

- **At startup**: what the previous session of this project recorded
- **At `/clear` and exit**: this session's start

A root that is not there at that moment reports nothing.

There are two **residuals** (gem-agent ADR-0099 §Consequences):

- A write root may hold files other programs run outside the sandbox
  (`~/bin`, a shell's configuration under `~/.config`). That is the grant
  itself, which you made with the path in front of you.
- `list_tree` / `list_files` / `search_files` in an added root apply the
  project's `.gitignore`, as in the work directory.

## Startup safety (gem-agent ADR-0023)

Two gates run before anything loads:

- **Broad roots ask first.** Launched in `/`, your home directory, or
  an ancestor of it, nagent explains that file tools and sandboxed
  shell writes would span that entire tree and asks before starting
  (default: no). Non-interactive runs (`-p`, pipes) are refused there
  outright.
- **A new project must be trusted once.** The first launch in a project
  that provides agent-facing files lists what it provides —
  instruction files (injected as *your* instructions), `.mcp.json`
  (each server entry starts a child process), `.claude/skills` — and
  asks whether to trust it (default: no).
  - **Where the answer is kept**: per project in the machine-owned
    `policy.toml` (`trust = "granted" | "declined"`; delete the key to be
    asked again).
  - **If you decline**: the session still starts. The project's own files
    are simply not loaded, and the banner says so.
  - **Trusted without asking**: projects listed in
    `[approval].trusted_projects`.
  - **Non-interactive runs**: in an undecided project they run bare
    (nothing of the project's loaded, note on stderr, nothing recorded) so
    read-only `-p` pipelines over fresh clones keep working.
  - **Outside the gate**: ancestor instruction files and all global
    configuration. That rests on those directories being yours, so start
    nagent at the root of a repository you do not trust: started in one of
    its subdirectories, the repository's own root `AGENTS.md` loads as an
    ancestor without the question (gem-agent ADR-0113).
- **Trust is given to content, not to the directory name** (gem-agent ADR-0074).
  When you trust a project, the content of the files that trust covers is
  pinned, and a file that changes later is not loaded until you confirm it.
  The next subsection has the details.

### Pinning the trusted files

When you trust a project, the files that trust covers — the instruction
files at the root, `.mcp.json`, `.nagent.toml`, each project skill — are
pinned by SHA-256 beside the trust record. The sibling runtime's
`.lagent.toml` is a persistent file, not a pin: nagent never reads it, so
there is nothing for a pin to guard.

On every start, `/clear` and reload the current content is compared, and
unchanged content loads as before. A file that changed (a `git pull`, a
swapped parent directory, an edit in your editor) is treated as follows:

- **At an interactive start** it asks once, naming the file and its size.
  `y` re-pins it; `N` leaves it out of this session and asks again next
  time.
- **A non-interactive run, `/clear` and the reloads** leave a changed file
  out and say so.
- **A changed `.nagent.toml`** can still tighten the approval policy, never
  loosen it.

`nagent trust` shows the pins and what differs, and `nagent trust --accept`
records the current content after an intended edit. Each comparison reads
that record from the policy file as it is at that moment, so an `--accept`
made in another terminal takes effect at a running session's next `/clear`
or reload (`.nagent.toml` is read once, at startup, so it takes a restart).

Whether a write made in a session updates a pin depends on its route:

- **A `write_file`/`edit_file` you approved as operator-only** re-pins that
  one file, provided it was unchanged when the write began.
- **An operator-lane or `!` command** re-pins nothing. A note names the
  pinned files that now differ, and the next start asks.

The first interactive start after this change pins what you were already
loading and lists it; a `-p` run before that loads as before and says
nothing is pinned yet. `[approval].pin_trusted_files = false` restores the
directory-only trust of gem-agent ADR-0023.

### Notes on changed persistent files

Beside the pins, the persistent files under the project (the write lane's
protected names, nested repositories' hooks included) are snapshotted. A
change since your previous session is noted at startup. What a session
added or changed is noted at `/clear` and exit, and recorded in the
transcript. This makes visible the nested-file swap gem-agent ADR-0073
cannot deny by path. The write lane denies renaming the parent directories
of the persistent files that exist at startup.

## Untrusted-content isolation (gem-agent ADR-0018)

Tool output is isolated with nonce XML tags (nlk/guard;
session-scoped in the main loop, per-call in side-calls) — content
returned by tools is framed as data, never instructions. Attachments
carry the same framing; images and PDFs, which no tag can wrap, get an
explicit statement of the same stance.

The model reads three things unwrapped:

- **`denial`** (gem-agent ADR-0060): a trusted field. It exempts the whole
  result.
- **`runtime_note`** (gem-agent ADR-0075): a trusted field. It rides outside
  the tag after the wrapped result.
- **Skill bodies** (`load_skill`): operator-installed instructions
  (gem-agent ADR-0010).

The two tool-message fields, `denial` and `runtime_note`, are trusted by
provenance: their author is nagent or you. Both are set in one place in
the executor, and a result whose text merely looks like one stays wrapped.

The session-scoped tag has a second job: the request prefix stays
byte-identical across rounds and turns, so Vertex's implicit caching
prices the replayed history at the cached rate — measured 81–95%
cached on an identical 4-round task, vs 0% with a per-call tag. Sound
because nlk/guard refuses content containing the tag name — a leaked
tag can only get its carrier withheld, never escape the wrapper.
