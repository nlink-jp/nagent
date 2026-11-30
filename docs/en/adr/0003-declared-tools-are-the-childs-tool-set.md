# ADR-0003: A runbook's declared tools are the child's tool set itself, and the approval ladder is not skipped

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-11-30 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | The design of Phase 3 step 2 (the runbook set and the ledger; design §11, decision Q5). Design §9 had said "the tools a runbook allows enter the same policy layer as `--allow`" |

## Context

RFP §2 asks for two things. The runtime enforces a runbook's head declaration, and a tool not declared cannot be used. Every call during a run is evaluated one by one by the inherited approval ladder (the rule tier and the model tier), and a high-risk one is denied (with nobody there, denied; gem-agent ADR-0053).

Design §9 had put the declaration into the `--allow` layer. Reading the code (2026-11-30):

- `--allow` enters the approval policy as `never` (do not ask) (`applyAllowFlag` in `cmd/root.go`).
- A call to a `never` tool does not go through the approval gate, and the ladder does not run, unless it hits the floor (Block, OperatorOnly) (`gated` in `internal/agent/agent.go`).
- `--allow` means "this tool may be used without asking", not "nothing else may be used". Undeclared tools stay in the child.

So in §9's form, undeclared tools cannot be removed and declared tools skip the ladder — both the opposite of the RFP.

The verification ([record](../work/verification-phase3-step2-design-2026-11-30.md) F2) also found that the `-p` path builds its policy from the config's `[approval.tools]` and the machine policy file, so a `never` written for interactive use, entering a child, skips the ladder in the same way.

## Decision

- A runbook's `tools` are the child process's tool set itself.
  - Built-in tools: those not declared are removed from the child's registry. They appear neither in the declarations to the model nor in call dispatch.
  - MCP: a server with no declared name is not started. A started server's undeclared functions are removed.
  - The mechanisms that add tools on request (`[mcp].on_request`, `find_tools`) are not used in a child.
- A child does not use `--allow`, and does not inherit the `never` entries of the config and the policy file (it inherits `always`). Every call subject to approval (every MCP call, and built-in tools that change state) is evaluated one by one by the `--auto` ladder, and one that escalates is denied because nobody is there.
- A child is started with the hidden subcommand `nagent worker exec --spec <file>`. It calls the same path as `-p` (startup, sandbox, ladder, unattended-deny gate, stdin wrapped as data) through an options struct. No way to narrow the tool set is added to `-p`'s public flags.

## Consequences

- An undeclared tool does not exist for the child. Ingested text cannot have it call one.
- Even declared tools go through the model tier's judgment on every write and every MCP call, which adds a side call to the model per call (the cost is counted by step 4's budget).
- The ladder is a judgment, not a guarantee (gem-agent ADR-0080 §5). MCP calls run outside the sandbox, so a discovery runbook names MCP functions one by one, and what they can do is narrowed by the credentials given to MCP (RFP §5; design §11.3).
- The `-p` path gains options used only by the worker (the tool set, dropping `never`, turning off turn extension, not using `[directories]`, `report_result` and `submit_task`). No public flag is added.

## Alternatives considered

- **Keep §9 and use `--allow`**: declared tools would run faster without the ladder, but undeclared tools remain, against the RFP's "one by one". Not taken.
- **Use `--allow` and also remove undeclared tools**: satisfies the removal, but declared tools still skip the ladder. Not taken.
- **Add a flag like `--tools` to the public `-p`**: might be useful to operators too, but adds an interface for the worker to the public surface and a compatibility burden. To be decided separately if it is ever needed.
