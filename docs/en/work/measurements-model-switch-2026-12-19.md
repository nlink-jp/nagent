# Measuring whether a conversation can move to another model (2026-12-19)

> A record of checking whether the reason a resumed session is bound to the model it was recorded with (the "binding rules" of gem-agent ADR-0005, `resolveResume` in `cmd/sessions.go`) still holds. Done at the operator's request; the cost was estimated and stated before the run (under $0.1 for Gemini). No code changed. The measuring test is `internal/llm/modelswitch_live_test.go` (`-tags live`).

## 1. Conclusion

- **A conversation carried over to another model was refused in no combination.** The model switched to answered from the earlier model's tool results (all 15 runs in §4).
- The reason ADR-0005 gave for refusing — "sending another model's signatures fails with 400" — does not happen on Vertex AI today, and the documentation says so (§2).
- So there is no technical reason to refuse a resume on a different model. What remains is design: confirming the destination, what the switch covers, the context length, and the cache.

## 2. What the documentation says

From Vertex AI's "Thought signatures" page (fetched 2026-12-19):

- A request carrying signatures another model made still succeeds. Incompatible thoughts are dropped; visible text and tool calls are kept ("Thought signatures from other models").
- A 400 comes only when a required signature is missing on a `functionCall` of the **current turn**. A turn begins at the most recent user message that is not a `functionResponse`.
- `skip_thought_signature_validator` exists for history moved from a model that returns no signatures; it is called a last resort.
- Signatures on parts other than `functionCall` are not strictly validated.

In nagent the model changes where the operator sends a new message (on resume and mid-session alike), so a switch is always followed by a new turn.

## 3. Conditions

| | |
|---|---|
| Destinations | Vertex AI (`location = "global"`), LM Studio (`http://localhost:1234/v1`) |
| Models | `gemini-4-neon` (A), `gemini-helium` and `gemini-3.8-flash` (B), `thinkingmachines/inkling-2-mini` (local) |
| Thinking | Vertex at both `low` and `xhigh`; local at its default |
| Path | `ChatStream` of nagent's `NewVertex` and `NewOpenAI`; the history grows as in `agent.go` (signatures included) |
| Resume | At every model change the history goes through the transcript's JSON and is read back |
| Question | A later turn must state fixed values the `lookup_code` tool returned (`ALPHA-7341` and so on); it cannot without reading the earlier turn |
| Runs | One per combination; the A–B pair twice (`low` and `xhigh`), A with `gemini-3.8-flash` once at `low` |

## 4. Results

| Combination | What it does | Result |
|---|---|---|
| `vertex_A_B_A` | A calls the tool and answers → B calls its own tool and states both values → back on A, both values without a tool | Passed (B as helium and as 3.8-flash; at `low` and `xhigh`) |
| `interrupted_A_then_<A>` | A turn cut off after A's tool result, resumed on the same A (the control) | Passed |
| `interrupted_A_then_<B>` | The same cut-off turn resumed on B | Passed (helium, 3.8-flash) |
| `local_then_vertex` | The local model (no signatures) calls the tool and answers → A calls its own tool and states both | Passed (`low`, `xhigh`) |
| `interrupted_local_then_vertex` | A local turn cut off after its unsigned call, resumed on A | Passed (`low`, `xhigh`) |
| `vertex_then_local` | A (signed calls, `vc-` ids) → the local model calls its own tool and states both | Passed (`low`, `xhigh`) |

- Both paths supply a tool-call id when there is none (`vc-…` on Vertex, `call_N` on OpenAI-compatible). Calls and results stayed paired in carried-over history.
- The OpenAI-compatible path sends no signatures, so a history still holding Gemini's signatures goes through as is.
- Cost: about 10k Gemini tokens in all (about 7,500 input, about 2,000 output and thinking). The test writes no transcript, so gem-usage-lens does not see it.

## 5. Not checked

- **Carrying over signatures on text and thought parts.** With these questions, at both `low` and `xhigh`, signatures arrived only on tool calls (`thoughtSigs=0 textSig=0`). The documentation says these signatures are not validated and are dropped when incompatible.
- Long conversations, conversations after compaction, conversations with images or attachments.
- A switch through nagent's real interactive path (untrusted-data wrapping, MCP, reading a resumed transcript). Only the client layer was measured.
- Only `inkling-2-mini` as the local model. One or two runs per combination, so variance was not measured.
- Any difference in answer quality after a switch. Because incompatible thoughts are dropped, the turn right after a switch does not carry the earlier reasoning forward.

## 6. For the design

- The reason to refuse a resume on a different model (the model item of ADR-0005's binding rules) is gone on the technical side. Changing it means a nagent ADR that partly revises ADR-0005.
- What has to be decided is not technical:
  - When the destination changes (above all from a local model to an outside one), the whole conversation so far goes to the new destination. Should the operator be shown the destination and asked?
  - Does the switch cover main only, or the whole model settings file (risk, summary and librarian too)?
  - What happens when the new model's context is shorter than the conversation.
  - The first call after a switch misses the cache.
