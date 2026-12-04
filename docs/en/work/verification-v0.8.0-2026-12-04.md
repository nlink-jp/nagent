# Findings of the pre-release independent verification of v0.8.0 (on-request MCP tools called through `mcp_call`) and how they were handled (2026-12-04)

> Target: the changes after v0.7.3. Design §18 (RFP addendum C, approved at c97aa4a) and its implementation (646425e to 51cc976)
> Checked against: the code, the approved design §18, RFP addendum C
> How: two independent verifications (ADR-029). The first read the whole diff with two reviewers (conformance to the design, and an adversarial reading); the second read the first round's fixes (877dec8) with one. Findings were checked and triaged, not applied as they came

## Round 1 (c97aa4a to 51cc976, two reviewers, no high)

### Conformance to the design

`go vet ./...` and `go test ./...` passed. Separating declaration from what can be called, routing `mcp_call`, the answers to unresolved calls, stripping the purpose argument, the answer message, the forms, `mcp_load` and `find_tools`, the counts on display, and the docs were as designed, apart from the findings.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium (tests) | No test checks that the forms shown from the start reach the system prompt, nor that a load leaves it unchanged, a reconnect rebuilds it, and a tool withheld mid-session keeps its form until then | Tests added (877dec8) |
| 2 | low | `/mcp` says a server whose forms were left out is shown from the start | Fixed (877dec8): it says `its forms not shown from the start` |
| 3 | low | Under `"all"`, `session.start` gains `mcp_preloaded_tools=0` | Fixed (877dec8): written under on-request only |
| 4 | low | `mcp_load` on a loaded server drops the sentence telling the model to get a form first | Fixed (877dec8) |
| 5 | low (docs) | The CHANGELOG overstates what `/tools` and `agent_info` show | Fixed (877dec8) |
| 6 | low (pre-existing) | The server list's sentence (the first sentence of `instructions`) does not defuse `{{DATA_TAG}}` | Fixed (877dec8; the same as the adversarial reading's finding 1) |
| 7 | nit | `mcp_call` trims spaces around the server name (the design says an exact match) | Settled as implemented (design §18.19) |
| 8 | nit | `mcp_load`'s limit of 16 is counted after duplicates are removed | Settled as implemented (design §18.19) |

The tests design §18.13 asks for that were missing (names agreeing in the Vertex conversion, `mcp_call`'s own `Run`, the read-only ceiling, rules and risk evaluation meeting the real name, comparing declarations byte for byte, and others) were added in 877dec8.

### Adversarial reading

Routing happens once, at one place, and display, loop detection, hooks, the ceiling, approval, risk evaluation, execution, records and telemetry all run on the real name; no way round that was found. Forged forms or lines, server or model text slipping in, withheld tools' text leaking, what `mcp_call` can reach, smuggling the purpose argument, ordering, resume and the worker's child held.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium (pre-existing) | A server's `instructions` sentence can name the tool-result tag in the system prompt | Fixed (877dec8): made `{{DATA-TAG}}`, as in the forms |
| 2 | low | Two tools of one server can be shown under one name, and `mcp_call` reaches only one | Fixed (877dec8): shown names are settled per server at registration (`settleShownNames`) |
| 3 | nit (pre-existing) | With two servers whose names sanitise alike, a tool can be filed under the other server | Fixed (877dec8): a tool is filed under a server only when the registered tool is that server's own |

`cmd`'s tests failed once and passed when run again. The second reviewer did not reproduce it with `-count=3` or `-race`.

### Automated security review (877dec8)

The replacement defusing `{{DATA_TAG}}` ran before the sentence was folded (`tools.OneLine`). Folding drops control and format characters, so a tag split by one of them passed the replacement and came back whole. Fixed (196a43e): the replacement runs on the folded sentence.

## Round 2 (877dec8, one reviewer, no high)

Reverting each of round 1's fixes in turn made its new test fail. `go test ./cmd -count=3`, `go test ./...`, `-race` and 200 runs of the new MCP tests passed. No regression under `"all"` was found.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium | The `{{DATA_TAG}}` defusing can be bypassed by splitting it with a control or zero-width character (the same as the automated security review) | Already fixed (196a43e); the reviewer's `\x01` was added to the test (0bf648e) |
| 2 | medium (pre-existing) | Reconnecting one server from the settings panel removes the live tool of another server whose name sanitises alike; attaching notes that tool's name as excluded; the whole-server exclusion note can be forgotten | Fixed (810a649): only the tools the server registered and the excluded names no other server recorded are removed, and the whole-server note stays while an alike-named server is excluded. Three tests added; all five mutants fail |
| 3 | nit | `TestPreloadedFormsUnderAll` is weak (with the fix reverted it fails on a nil, never reaching its assertion) | Fixed (0bf648e): it compares `"all"` and on-request with real parts |
| 4 | nit | Design §18.19 says settling shown names handles two tools whose names sanitise alike (the registry refuses the second) | Fixed (810a649) |

## Fixed after round 2 (not independently verified)

The fixes of round 2's findings 1 to 4 (810a649, 0bf648e) were checked by mutation by the one who made them; no third verification was run (it would need the user's consent).

## On the real machine

The checks the development machine can make (the first call's input, and the cache after a mid-session load) are recorded in `measurements-addendumC-2026-12-04` §3. The field's p10 and the per-workspace Slack rule are checked on the field machine after release.
