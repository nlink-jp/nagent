# ADR-0009: A conversation moves to another model once its new destinations are confirmed

| Field | Value |
|-------|-------|
| Status | **Proposed** |
| Date | 2026-12-19 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | RFP addendum L (carrying a conversation on with another model) and its design, §30 |

## Context

nagent took gem-agent ADR-0005's binding rules as they were: a session resumes only in the directory and on the model it was recorded with, and each is a refusal, not a warning. The reason for the model item was that a Gemini 3 thought signature is a value bound to its model, with no basis for sending it to another model; doing so would fail the first request after the resume with 400. ADR-0005 itself says this is the honest position "until cross-model replay is measured".

It was measured on 2026-12-19 ([the measurement record](../work/measurements-model-switch-2026-12-19.md)):

- Vertex AI's documentation says a request carrying another model's signatures still succeeds: incompatible thoughts are dropped, visible text and tool calls are kept. A 400 comes only when a required signature is missing on a tool call of the current turn.
- Fifteen runs through nagent's clients, by way of the transcript's JSON: Gemini to Gemini (including a different family), local to Gemini, Gemini to local, and a turn cut off after its tool result, resumed. All passed, and the model switched to stated the earlier model's tool results.
- In nagent the model changes where the operator sends a new message, so a switch is always followed by a new turn.

The technical reason is gone. But changing the model sends the whole conversation (including the contents of files read and tool results) to the destination switched to. A conversation handled only by a local model so far goes out too. What has to be decided is where a switch is allowed, and what happens when the destination changes.

## Decision

1. **A resume is not refused when the model differs from the one recorded**. It goes on with the model settings file this start's configuration names. ADR-0005's project binding stays.
2. **During an interactive session the operator can replace the whole model settings file** (`/model <name>`). The four uses change together. It happens between turns, on the operator's input only, and is not a tool the model can call. `config.toml` is not rewritten; the next start begins, as before, with the model settings file `config.toml` names.
3. **A switch that would send the conversation to a destination it has not been sent to does not happen until the operator confirms it**, on resume and mid-session alike. The default answer is "do not switch". Runs that cannot ask (`-p`, input that is not a terminal) refuse. Destinations are compared as the runbook fingerprint sees them (project and location for Vertex, scheme, host and port for OpenAI-compatible). A switch to a server on this machine is no exception: an address cannot reliably tell this machine from another machine of the LAN or something behind a tunnel.
4. **A switch is recorded in the transcript**, and the destinations already sent to are read from those records.

Decision 1 revises, for nagent, the model item of gem-agent ADR-0005's decision 5. gem-agent does not change (org ADR-025).

## Consequences

- A conversation goes on with another model with its history, the files read and the tool results. Starting a new session over is no longer needed.
- The turn right after a switch does not carry the earlier model's reasoning on: the provider drops incompatible thoughts, and only the visible conversation carries over. The first call after a switch also misses the cache.
- A conversation can go to a new destination — only when the operator has seen that destination and chosen it. This confirmation relies on the transcript's records. They are in nagent's state location, which is protected from the model's writes (design §12.7). §12.7's remaining hole — MCP servers running outside the sandbox can write there — applies here too.
- Changing the model within the same destination asks nothing, since where the data goes does not change.

## Alternatives considered

- **Keep refusing**: the measurement contradicted ADR-0005's premise, and the operator's only way is to drop the conversation and start a new session. Not taken.
- **Drop the signatures on a switch**: past turns go through without them, but compatible signatures would be lost too, which is worse than today's handling, where the provider drops only the incompatible ones. Not taken.
- **Carry over to another model on a summary** (the form ADR-0005 called the natural extension): the verbatim history is lost. Since it goes through verbatim, there is no need. Not taken.
- **Never ask (follow the configuration the operator chose)**: a conversation handled only locally goes out on one mistaken `--config`. Not taken (RFP L-Q3).
- **Ask at every model change**: asking within the same destination too tends to make confirming a formality. Not taken (RFP L-Q3).
- **Change main only**: destinations would mix within one conversation, and addendum F's rule — reading one model settings file tells the destinations — would break. Not taken (RFP L-Q2).

## References

- RFP addendum L (`docs/en/nagent-rfp.md`)
- [Detailed design §30](../design.md)
- [The model-switch measurement](../work/measurements-model-switch-2026-12-19.md)
- gem-agent ADR-0005 (`docs/en/adr/0005-session-resume.md`, in the gem-agent repository)
- [ADR-0001](0001-gem-agent-and-lagent-are-the-starting-points.md)
