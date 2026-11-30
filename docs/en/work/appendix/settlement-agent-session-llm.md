# Material for the settlement table: internal/agent, internal/session, internal/llm

> Translated from the Japanese original ([settlement-agent-session-llm.ja.md](../../../ja/work/appendix/settlement-agent-session-llm.ja.md)), which is the record.

> Subject: gem-agent 97eb24f (v0.110.1) and lagent 8c9ad65 (v0.34.1)
> Written: 2026-11-30. Built by reading only (no changes to either repository)
> The operator's rules: where behaviour differs, gem-agent wins. A feature only one side has, which does not change the other side's results, goes in. A difference that comes from the backend or the product (environment variable names, limits, backend-specific features) becomes a parameter or a property of the backend's profile. Where lagent is stricter and gem-agent wins, say explicitly that it loosens.

## 1. Counts

### By package and kind (number of rows)

| Package | Conflict | Addition | Product difference | Name only | Total | Of which lagent loosens | Of which needs a decision |
|---|---|---|---|---|---|---|---|
| agent | 10 | 16 | 11 | 1 | 38 | 3 | 7 rows (decisions 1–5) |
| session | 1 | 1 | 3 | 1 | 6 | 0 | 1 row (decision 5) |
| llm | 0 | 3 | 13 | 1 | 17 | 0 | 1 row (decision 6) |
| Total | 11 | 20 | 27 | 3 | 61 | 3 | 6 questions |

- **Rows where lagent loosens**: B-agent-03 (the range the model judges under auto-approval), B-agent-04 (MCP calls in a read-only session), B-agent-10 (the progress judgment at the round limit). All three were sent to "needs a decision" (§5).
- What the kinds mean: a **conflict** is something both sides have, with different content. An **addition** is something only one side has. A **product difference** comes from the backend (Vertex AI Gemini or an OpenAI-compatible local LLM) or from a tool only one side has. **Name only** means only the product name, identifiers or location differ, and the behaviour is the same.

### Size of the code difference (excluding comments and blank lines, after aligning product names)

| File | gem-agent lines | lagent lines | Differing lines |
|---|---|---|---|
| agent/agent.go | 1212 | 1101 | 513 |
| agent/autoapprove.go (lagent splits it into riskreview.go) | 177 | 42 (+147) | 143 |
| agent/compact.go | 176 | 387 | 281 |
| agent/decision.go | 213 | 193 | 42 |
| agent/roundlimit.go | 135 | 64 | 83 |
| agent/purpose.go, prompthook.go, remotefault.go, saved.go | — | — | **0 (identical)** |
| agent/autoceiling.go (gem-agent only) | 60 | — | — |
| agent/riskreview.go, roundbudget.go (lagent only) | — | 147, 45 | — |
| session/session.go | 581 | 613 | 76 |
| llm/types.go | 111 | 82 | 41 |
| llm backends | vertex.go 426, web.go 134, transport.go 41 | openai.go 658 | different code |

### Tests (matched by function name)

| Package | gem-agent's Tests | lagent's Tests | Common names | Of which the bodies differ | gem-agent only (of which live) | lagent only (of which live) |
|---|---|---|---|---|---|---|
| agent | 243 | 215 | 162 | 54 | 81 (5) | 53 (1) |
| session | 41 | 43 | 40 | 2 | 1 | 3 |
| llm | 60 | 20 | 2 | 1 | 58 (14) | 18 (1) |

## 2. Method (in a form that can be rerun)

1. **Normalisation**: `settle-agent/tool/main.go` (reads with `go/parser` without `ParseComments`, prints each declaration with `go/printer`, drops blank lines, and replaces `gem-agent|lagent`, `GEMAGENT|GEM_AGENT|LAGENT` and `gemagent|gem_agent` with `PRODUCT`/`PRODUCTENV`). Each top-level declaration becomes one file (`<file>__<Recv.Name>.go`), so declarations can be compared with each other regardless of their order or of files being moved.
2. **Batch run**: `bash settle-agent/tool/tests.sh <空の新しいディレクトリ>` (the argument is a new, empty directory). It outputs the differences between non-test declarations (DIFF/GEM/LAG), tests with the same name and different bodies, and tests on one side only. The run on 2026-11-30 matched the counts in §1 (`settle-agent/rerun-check/out.txt`).
3. **Reading**: every declaration with a difference was read in the original source (with comments), and the ADRs its comments cite were checked in both repositories' `docs/en/adr/` before it was classified. Behaviour written as a decision in an ADR is treated as specification and is not called a defect. Something is called a defect only where the code contradicts its own comment (its contract).
4. **Confidence**: CONFIRMED means the behaviour was checked by reading the code. PLAUSIBLE means it was inferred from the code but not checked by running it (mainly the estimate that "gem-agent's results do not change").
5. Differences only in the order of a struct's fields are not counted (the sets of fields were compared).

## 3. Settlement table

Columns: id / location (G=gem-agent, L=lagent, `internal/<pkg>/` omitted) / gem-agent's behaviour / lagent's behaviour / kind / proposed settlement / whether lagent loosens / whether the operator sees it / ADR (G / L) / confidence

### 3.1 agent

| id | Location | gem-agent | lagent | Kind | Proposed settlement | Loosens | Visible | ADR (G / L) | Confidence |
|---|---|---|---|---|---|---|---|---|---|
| B-agent-01 | G agent.go:724,839,1073,1392,1443,1495,1509,1550,1631,1664,1838,1869,2173, compact.go:96 ／ L none | Emits audit events (turn.end, tool.call's duration and outcome, where an approval came from, mode.change, tool.late_return, compaction). Does nothing if `Options.Telemetry` is nil | No audit events | Addition | Put in. Nothing is emitted unless it is configured, so lagent's results do not change | no | yes (only when `[telemetry]` is configured) | G 0035・0068 / L 0002 (Phase 1 does not emit) | CONFIRMED |
| B-agent-02 | G agent.go:1073 ／ L agent.go:1020 | A call stopped by loop detection is left only in the telemetry tool.call (outcome=skipped) | Leaves it in the session record `tool_skipped` | Addition (both sides) | Put both in (the record and the event have different readers) | no | no (record only) | G 0040・0035 / L 0002 | CONFIRMED |
| B-agent-03 | G autoapprove.go:162–223 ／ L autoapprove.go:47–72, riskreview.go:91–97 | Under auto-approval, the model judges twice **every** call the rules made Review, except memory writes and OperatorOnly (MCP too, and the shell write path too) | Model judgment is off by default (on with `[approval].model_tier="shell"`). Even when on, it covers only shell_exec's write path with the sandbox in effect, where the rules made the call Review. Every other Review asks the operator | Conflict | **Decision 1** | **yes** (if gem-agent wins, MCP and the other Reviews pass on the local model's judgment) | yes | G 0004・0081・0082 / L 0010・0032 | CONFIRMED |
| B-agent-04 | G agent.go:1561–1580, autoapprove.go:113–123, decision.go:55–62 ／ L decision.go:55–58 | An MCP call in a read-only session (a call the ceiling cannot bind) is, under auto-approval, judged by the model with a "read-only" line attached, and is not asked if the model approves | Always asks the operator (the model does not judge MCP) | Conflict | **Decision 1** (decided together with B-agent-03) | **yes** | yes | G 0080 §5 / L 0032 §1 | CONFIRMED |
| B-agent-05 | G autoapprove.go:68–123,128–133 ／ L riskreview.go:47–62 | Adds to what the judgment is given the MCP self-description (cut at 600 characters) and the read-only line. A sentence in the rulebook names "the base layer and the project layer" | Adds neither (MCP and read-only writes do not come to the judgment). Removes the phrase about layers from the rulebook sentence | Conflict | gem-agent wins (once B-agent-03 decides the judgment's range, it applies within that range) | no (on its own) | no | G 0046・0050・0080 §5 / L 0032 §2–3 | CONFIRMED |
| B-agent-06 | G agent.go:603 (SetRulebook/Rulebook) ／ L agent.go:261,409 (Options.Rulebook) | The rulebook can be swapped while running (the base layer + the project layer; learned rules are adopted after the operator looks at them) | Only the base layer, read at startup. lagent does not write it | Addition | Put in (a gem-agent feature. The project layer is kept in the state directory, not in the repository) | no | yes (the `/riskbook` operations are added) | G 0050 / L 0032 §3 | CONFIRMED |
| B-agent-07 | G autoapprove.go:158,189–191 | Memory writes (save_memory, delete_memory) are not given to the model to judge, even under auto-approval | Not applicable (lagent's model judges only shell. Memory writes stay Review and ask the operator) | Addition | Put in (required if B-agent-03 widens the range) | no | no | G 0020 §4 / L 0013 §3 | CONFIRMED |
| B-agent-08 | L riskreview.go:126–139, agent.go:502 | When the judgment fails, it is silently passed to the operator | Tells the session once that the judgment failed. An operator's cancel is not counted as a failure and is not reported | Addition | Put in (only a notice appears; the approval's result does not change) | no | yes | — / L 0032 §4 | CONFIRMED |
| B-agent-09 | G agent.go:35– (UsageStats's RiskCalls etc.), autoapprove.go:348, autoceiling.go:86, roundlimit.go:122 | Counts the calls for the judgment, the read-only inference and the progress judgment in the `/usage` totals | Does not count them (writes them to the record's usage lines) | Addition | Put in | no | yes (lagent's `/usage` gains rows) | G 0019・0057 / L 0032 §5 | CONFIRMED |
| B-agent-10 | G roundlimit.go:97–198 ／ L roundlimit.go:76–96 | At the round limit and in loop detection, the model judges progress. In a non-interactive run the judgment alone decides whether to go on or stop, and under auto-approval, when the model is confident it is "progressing", it goes on without asking the operator | No judgment. A non-interactive run stops. Under auto-approval it still asks the operator | Conflict | **Decision 2** | **yes** (if gem-agent wins, unattended runs and auto-approval are extended on the model's judgment alone. The absolute cap on extension, 3×max_turns, exists on both) | yes | G 0040 / L 0010 (RFP §3 Phase 2) | CONFIRMED |
| B-agent-11 | G roundlimit.go:58–75 ／ L roundlimit.go:50–63 | Puts the judgment's result (Progressing, Confidence, Reason, ReviewErr) in what the operator is shown | Puts in the list of recent calls (RecentCalls) | Addition (both sides) | Put both in (the on-screen wording is aligned on the uitext side) | no | yes | G 0040 §2 / L 0010 | CONFIRMED |
| B-agent-12 | G roundlimit.go:174–191 ／ L roundlimit.go:88–92 | When the operator answers "continue", no notice is shown (it is shown only when the judgment continued) | Shows the notice also when the operator continued | Conflict | gem-agent wins | no | yes (one line fewer in lagent) | G 0040 / L 0010 | CONFIRMED |
| B-agent-13 | G autoceiling.go (whole file), agent.go:684, agent.go:1488, logModeStart | In the "auto" state, the model infers read-only from the text the operator typed and tightens the ceiling (it only tightens, never loosens). Writes read_only_auto and auto to the record | None | Addition | Put in (it works only when that state is chosen, and it only tightens) | no | yes (`--auto-read-only` and others are added) | G 0080 §2 / — | CONFIRMED |
| B-agent-14 | G agent.go:1313,1332–1348 ／ L agent.go:1232,1245 | In an unattended run, the refusal with a reason and the ceiling refusal also get the sentence "go on with what runs without approval, or finish and state what remains". The unattended refusal's text says "the read-only file tools" | The refusal with a reason and the ceiling refusal use the same text as in an interactive run ("/readonly off", "ask the user"). The unattended refusal's text says "the read-only file tools **on ordinary files**" | Conflict | gem-agent wins (the unattended route in all 3 places). "On ordinary files" fits the fact (true on both sides) that credential reads are refused when unattended, so whether to take in just that wording is left to the wording settlement | no | no (text the model reads) | G 0084 §2・0065 / L 0008 §2・0015 | CONFIRMED |
| B-agent-15 | G agent.go:2167–2190 ／ L agent.go:1993–2012 | When a re-asked credential read is refused, if there is a reason the text is "the user refused for this reason: …". Puts the call's id in the execution context | The text is "Tool execution denied by the user. … The reason given: …". Does not put in the id | Conflict | gem-agent wins (the id is used by B-agent-35's mechanism) | no | no | G 0060・0086 §2 / L 0016 §2 | CONFIRMED |
| B-agent-16 | G agent.go:1724, risk/risk.go:209–219 ／ L agent.go:1580, tools/child.go:27–33 | When the kernel refuses a credential read, the tools that re-ask are read_file, view_image, show_image, read_document, file_info, summarize_file | read_file, view_image, show_image, file_info, **search_files** | Conflict | gem-agent wins (search_files does not judge by name; it is the side that names what it could not read. No route that returns ErrCredentialRead was found) | no | no | G 0085・0086 §3・0105 §2 / L 0015・0016・0039 §2 | PLAUSIBLE (not run to confirm that search_files does not return ErrCredentialRead) |
| B-agent-17 | L agent.go:1561–1564, tools/tools.go:344–349 | Refusing a path outside the roots gives the refusal text only | In a session that has request_directory, adds "if you need it, ask for that directory with request_directory" | Addition | **Decision 3** (the text gem-agent's model reads changes) | no | no | G 0084 / L 0008・0046 | CONFIRMED |
| B-agent-18 | L agent.go:703–706,839–841,1192 | An @ reference that could not be attached is reported to the operator only | Also gives the model "not attached: reference — reason" (measured: without it the model answered as if it had read it) | Addition | **Decision 3** | no | no | — / L 0005 | CONFIRMED |
| B-agent-19 | G agent.go:972–989,2072–2075 ／ L agent.go:925–939,1093,1099 | An empty response is resent once, only when a content filter stopped it (BlockReason). Otherwise it is an immediate error. A whitespace-only text is recorded as having content | An empty response is asked again up to 2 times, adding the line "answer or call a tool" only to what is sent (it is not kept in history). Whitespace only is also treated as empty | Product difference | Make it a property of the backend profile (how many times to ask again, the line, how whitespace is treated). Vertex takes gem-agent's values (1 for the filter, 0 otherwise), local takes lagent's values | no | yes (the local notice) | G 0021 / L 0007・0031 | CONFIRMED |
| B-agent-20 | G agent.go:995–1001,1156–1180 ／ L agent.go:945–947,1105–1115 | The truncation notice is shown if the finish is anything other than STOP or there is a BlockReason. The explanation of an empty response differs for MAX_TOKENS, SAFETY, RECITATION and the filter, and says how to fix it, such as "/thinking low" | The truncation notice is shown only for `length`. The explanation covers length, empty/stop, and the rest | Product difference | The backend owns the judgment and the explanation (B-llm-05). gem-agent's "report everything that is not normal" wins; OpenAI-compatible reports anything other than stop and tool_calls | no | yes (lagent also reports content_filter and the like) | G 0021 §8 / L CLAUDE.md's length rule | CONFIRMED |
| B-agent-21 | G agent.go:933–936,1148–1154 | When the connection dies (ErrConnectionLost), says so in the operator's words and writes connection_lost to the record | None | Addition | Put in (it works only when the backend returns that error) | no | no (it is not returned locally) | G 0100 §3 / — | CONFIRMED |
| B-agent-22 | G agent.go:872,882,937–946,520–529, wrapToolMessages | Carries audio and video uploaded to the bucket (gs:// URIs) as attachments. On a 400, says "if it is gone, /clear". Splits the noun used when wrapping into document and media | None (images only, carried as bytes) | Product difference | Make it a feature of the Vertex profile (it works only when there is an attachment with a URI) | no | no | G 0026・0027 / L 0002 | CONFIRMED |
| B-agent-23 | G agent.go:1114–1125 | Sends read_document's PDF in the tool result | None (there is no read_document. The OpenAI-compatible client refuses bytes other than images) | Product difference | Make it a feature of the Vertex profile (decided by whether the backend can carry a PDF) | no | no | G 0026 / L 0002 | CONFIRMED |
| B-agent-24 | G agent.go:1003–1014 | Keeps the response's thought signatures in history and sends them back on the next request | Keeps only the call ids | Product difference | The type has both fields (B-llm-01), and the backend decides what is sent back | no | no | G 0005・CLAUDE.md / L 0002 | CONFIRMED |
| B-agent-25 | L roundbudget.go (whole file), agent.go:819–823,965–1077 | The size of one round's results is set only by each tool's cap | Allots one round's results from a budget measured from the window (passes each tool its share, and cuts what goes over with a mark). The attachment cap is bound by the same budget. If it cannot compact and there is no room, it stops with errWindowFull | Addition | Put in. With a 1M-token window the share is larger than each tool's cap, so gem-agent's results do not change until the window fills | no | yes (only when the window fills) | — / L 0034 | PLAUSIBLE (that the share has no effect with gem-agent's window comes from calculation; not run) |
| B-agent-26 | L agent.go:310–315,442–450, compact.go:524–533, SetContextWindow | The window is known from the configuration | While it asks the server for the window, the first round waits up to 15 seconds | Product difference | Make it a property of the profile (only backends that ask wait; Vertex does not wait) | no | no | — / L 0034 §7 | CONFIRMED |
| B-agent-27 | G compact.go:225–237, agent.go:500–512,531–548,949–951 ／ L compact.go:443–520,563–577 | Auto-compaction runs between rounds when the input size **measured** for the previous request goes over the threshold. Before any measurement (except right after resuming) it does not run. The estimate on resume is bytes÷4 (attachment bytes are counted too) | **Predicts** the size of the request about to be sent, from the last measurement plus an estimate of the change since (bytes÷3, 2000 per image), and judges on that. If the measurement is under half the estimate, the measurement is not used | Product difference | Make it a property of the profile ("judge by measurement" or "judge by prediction"). Vertex takes gem-agent's measurement, local takes lagent's prediction. A small window overflows in one round, so prediction is needed | no | yes (when compaction happens) | G 0006 / L 0033 §2–3 | CONFIRMED |
| B-agent-28 | L compact.go:250–303,349–381,580–598 | The cut is at the first position before the last 6 entries that is not a tool result. The text passed to the summary gets one kind of truncation | Also bounds the kept tail by size. Shrinks the text passed to the summary in 3 steps until it fits in half the window, and if it still does not fit, moves the cut back. If compaction would not bring it below the threshold, says so once and skips it | Addition | Put in (with a large window the first step is the same as gem-agent's truncation, so gem-agent's results do not change) | no | yes (the notice of skipping) | G 0006 / L 0033 §4・0034 §4 | PLAUSIBLE (as above) |
| B-agent-29 | L compact.go:150–157,330–335 | Refuses an empty summary | Also refuses a summary cut at the output cap and a summary that copied the session's marker names, and leaves the history as it is | Addition | Put in (gem-agent's results change only where it replaced the history with a truncated summary, and there the history was being lost) | no | yes (the failure notice) | G 0006 / L 0033 §5 | CONFIRMED |
| B-agent-30 | L compact.go:139–149,183–247,357–371 | Not applicable (the session facts are in the system prompt) | If the part being cut has the session facts message, carries it unchanged at the head of the summary message and does not pass it to the summary | Product difference | Follow B-agent-31 | no | no | — / L 0003・0033 | CONFIRMED |
| B-agent-31 | L agent.go:718–733, session.go:101 | The marker names, the working directory and the date go into the system prompt | Puts them in the conversation's first user message ("Runtime facts for this session:"), keeping the system prompt the same bytes across sessions (for the local server's prefix cache) | Product difference | Make it a property of the profile (where the facts go). Vertex takes gem-agent's, local takes lagent's | no | no | G 0018 / L 0003・0013 | CONFIRMED |
| B-agent-32 | G compact.go:96,262 ／ L compact.go:604–624 | Reports once compaction has finished (the percentage, how many were replaced, what remains). Also emits it to telemetry | Reports "compacting" before it starts, and reports again once it has finished (no percentage) | Addition | Put in the notice before starting. For the content of the finishing notice, gem-agent wins (include the percentage) | no | yes (one line more in gem-agent) | G 0006 / L 0033 §6 | CONFIRMED |
| B-agent-33 | G agent.go:447–498 ／ L agent.go:459–515 | /clear only clears compactedAt and the measurement. The failure count, the one-time notice and an auto-compaction switched off by failures stay as they are. A new session (Restart) clears the failure count and the notice, but does not turn the switched-off auto-compaction back on | Both /clear and a new session clear the failure count and the notice, and set auto-compaction back to the configured value | Conflict | **Decision 4** | no | yes | G 0072 (review round 4) / L 0033 | CONFIRMED |
| B-agent-34 | L compact.go:422–429 | In the text passed to the summary, an image the user attached is written as "image (N bytes)" | An image in a tool result (view_image) is also written, as "image shown (N bytes)" | Addition | Put in (neither side passes the bytes) | no | no | G 0012 / L 0005 | CONFIRMED |
| B-agent-35 | G agent.go:280–286,1427–1434,1716,1738–1740 ／ L agent.go:336–341,1311–1317 | A call to an undeclared tool is refused with the same text as a nonexistent tool. The tool stages a load under the call's id, and the loop rebuilds the declarations afterwards (AfterTool) | A call to an undeclared tool is told the way: "the MCP server is not loaded. Call mcp_load" | Product difference | **Decision 5** (the mechanism for loading MCP on demand: the librarian or mcp_load) | no | no | G 0083 / L 0004・0028 | CONFIRMED |
| B-agent-36 | G decision.go:80,219–222,237–238 | When the read-only ceiling refuses a memory write, it says so in a dedicated text: "it changes what later sessions believe" | Refuses with the general text "changes state outside the ceiling" (the refusal itself is the same) | Conflict | gem-agent wins | no | yes (the text on the confirmation screen) | G 0080・0020 / L 0013 | CONFIRMED |
| B-agent-37 | G decision.go:274–278 ／ L decision.go:246–249 | The tools whose paths are rewritten to their real location include read_document and summarize_file | Does not include them (those tools do not exist) | Product difference | Follow the tool list (gem-agent's list wins) | no | no | G 0108 / L 0041 | CONFIRMED |
| B-agent-38 | Various | riskBackend, tierBackend(), tierModel(), withRealPaths (copies only when something changed), toSet (nil when empty), JudgesPath, deniedWithReason as a method, AutoCompact and contextWindow in agent.go | riskBE, riskBackend(), riskModelName(), realPathArgs (always copies), an inline map, PathJudged, deniedWithReason as a function, and those in compact.go. The order of operatorWrite's conditions, the shape of EscalationReason's switch, the order of the fields | Name only | Use gem-agent's names | no | no | — | CONFIRMED |

### 3.2 session

| id | Location | gem-agent | lagent | Kind | Proposed settlement | Loosens | Visible | ADR (G / L) | Confidence |
|---|---|---|---|---|---|---|---|---|---|
| B-session-01 | G session.go:60–71 ／ L session.go:61–65 | The usage sources include summarize_file, web_search, web_fetch, agentic_file_search, riskbook_learn, librarian | Only main, risk, progress_review, compact | Addition | Put in (the record names of gem-agent's features) | no | no | G 0057・0066・0083 / L 0002 | CONFIRMED |
| B-session-02 | G session.go:118–120 | Writes the Vertex region (Location) in the header | Does not write it | Product difference | The Vertex profile writes it (it is omitempty, so it is empty for the others) | no | no | G 0057 §4 / L 0002 | CONFIRMED |
| B-session-03 | G session.go:99–102,790–793 ／ L session.go:93–101,798–814,840–843 | Does not use the resume notice text ("…was resumed on") as the heading in the list | Does not use the session facts message as the heading in the list, and treats a session that has only that message as having "no conversation" | Product difference | Know both prefixes. "Only the facts message means no conversation" applies only when B-agent-31 uses the facts message | no | yes (which sessions appear in the list) | G 0097 §4 / L 0003・0030 | CONFIRMED |
| B-session-04 | G session.go:123–129,466–476 ／ L session.go:119–131,472–484 | Refuses to resume if there is even one unreadable line before the compaction record | Writes in the compaction record "how many history entries there were at that point" (Before), and judges by whether the number read back matches. If it matches, it resumes even when there are unreadable lines (a broken usage line and the like). An old record without Before is judged the same way as in gem-agent | Conflict | Apply both checks (refuse if there is an unreadable line, and also check the count when there is a Before). gem-agent's records (no Before) give the same result as in gem-agent. lagent will be refused when resuming a record that has a broken usage line (this is the stricter direction, not a loosening) | no | yes (more cases where lagent is refused a resume) | G 0006・0021 / L 0033 | CONFIRMED |
| B-session-05 | L session.go:497–532 | None | Picks out of the record the arguments of the calls to a given tool since the last clear (to reload on resume the servers that were loaded with mcp_load; it also picks up calls removed by compaction) | Product difference | Follow **Decision 5** | no | no | — / L 0004・0033 | CONFIRMED |
| B-session-06 | G session.go:154,324,454 ／ L session.go:157,327,457 | `GEMAGENT_SESSION_ID`, "another gem-agent process" and so on | `LAGENT_SESSION_ID`, "another lagent process" and so on. A heading comment that names the source commit it was ported from | Name only | Align on `NAGENT_*` and nagent | no | yes (the environment variable names) | G 0069・0071 / L 0001 | CONFIRMED |

### 3.3 llm (all of types.go; for the backends, only what the rest of the runtime relies on)

| id | Location | gem-agent | lagent | Kind | Proposed settlement | Loosens | Visible | ADR (G / L) | Confidence |
|---|---|---|---|---|---|---|---|---|---|
| B-llm-01 | G types.go:29–33,65–69,142–143, vertex.go:507–541,589–627 | ToolCall.ThoughtSignature, Message.ThoughtPartSigs and TextPartSig, and the fields of the same names in Response. Kept in the record and sent back on the next request | None | Product difference | The type has both sets of fields. Only the Vertex backend reads and writes them | no | no | G CLAUDE.md・0005 / L 0002 | CONFIRMED |
| B-llm-02 | L types.go:34–39, openai.go:632–637 | None (the SDK hands over the arguments already parsed) | ToolCall.ArgsError: when the model's arguments are not a JSON object, sets Args to nil and puts in the reason. The comment says "the executor returns this to the model and does not run the tool" | Addition | Put in. **But lagent's agent has nothing that reads it** (only the llm and session tests refer to `ArgsError`). The tool runs with Args still nil. **Decision 6** | no | no | — / L (the contract in a comment only, no ADR) | CONFIRMED (that nothing reads it) |
| B-llm-03 | G types.go:49–53 | Attachment.URI (gs://) | None | Product difference | The type has it. Vertex uses it (B-agent-22) | no | no | G 0027 / L 0002 | CONFIRMED |
| B-llm-04 | G types.go:149–153, vertex.go:480–481 | Response.BlockReason (why a content filter stopped the input) | None | Product difference | The type has it. OpenAI-compatible leaves it empty | no | no | G 0021 / L 0002 | CONFIRMED |
| B-llm-05 | G types.go:149–152, vertex.go:486–487 ／ L types.go:136–140,160–161 | FinishReason uses Gemini's words (STOP, MAX_TOKENS, SAFETY, RECITATION). The judgment of whether it was cut off is on the agent side | FinishReason uses OpenAI's words (stop, tool_calls, length, content_filter). `Response.Truncated()` is true for length | Product difference | Give each backend its own `Truncated()` (and the explanation of an empty response). Vertex takes gem-agent's judgment (anything other than STOP, or a BlockReason), OpenAI-compatible anything other than stop and tool_calls (matching gem-agent's "report what is not normal"). The same settlement as B-agent-20 | no | yes (lagent also reports content_filter) | G 0021 §8 / L CLAUDE.md | CONFIRMED |
| B-llm-06 | G types.go:182–231, vertex.go:58–92 | RetryEvent and SetRetryRecorder: retries that waited are left in the session record. WithSource carries the kind of call (main, risk, compact…), with the outer name taking precedence. SourceWebSearch, SourceWebFetch | A retry is a StreamEvent (display only) and is not left in the record. There is no WithSource | Addition | Put in. Give the OpenAI-compatible backend a SetRetryRecorder too | no | yes (lagent's record gains retry lines) | G 0116 / — | CONFIRMED |
| B-llm-07 | G transport.go (whole file), vertex.go:371 | Checks a connection that has been silent for 31 seconds with a ping, and stops with ErrConnectionLost if it is dead | None | Product difference | A property of the Vertex transport. The handling on the agent side (B-agent-21) does not depend on the backend | no | no | G 0100 / — | CONFIRMED |
| B-llm-08 | G vertex.go:309–330,423–443 ／ L openai.go:403,445–469,665–682 | Retries 429, 500, 502, 503 and 504, only while nothing has been received yet (5 times, 0.5–15 seconds) | On top of the same status codes, also retries network errors and an EOF partway through, if nothing has been used yet (the same count and waits) | Product difference | Each backend has its own (a local server restarting shows up as a network error) | no | no | G 0033・0116 / L — | CONFIRMED |
| B-llm-09 | G vertex.go:158–201,252–279,461–465 ／ L openai.go:58,553–557 | The thinking level (low to xhigh) can be switched while running, and side calls can be given a different level. The explanation text says "which setting it came from" | Only sends reasoning_effort as the configured value. reasoning_content is display only | Product difference | Make it a property of the profile | no | no | G 0025・0098・0118 / L 0009 | CONFIRMED |
| B-llm-10 | G vertex.go:231–250 ／ L a separate client on the cmd side, openai.go:773 | WithModel makes slots for other models (summary, judgment, librarian) from the same client | The judgment model is built as a separate client. With mlx-serve, a model not in the list stops startup with ErrModelNotListed | Product difference | Each backend has its own | no | no | G 0082 / L 0031・0032 §4 | CONFIRMED |
| B-llm-11 | G vertex.go:279 ／ L openai.go:76–92,709–772 | ContextWindow is decided on the Vertex side | ContextWindow is asked of the server, per server kind (lmstudio, mlxserve, ollama, openai). Provider() | Product difference | Each backend has its own (paired with B-agent-26's wait) | no | no | G 0006 / L 0031・0033 | CONFIRMED |
| B-llm-12 | G web.go (whole file) | SearchWeb, FetchURL, WebSource, and the side calls' usage (the tool_prompt slot) | None | Product difference | Make it a feature of the Vertex profile | no | no | G 0017・0066 / L 0002 | CONFIRMED |
| B-llm-13 | L openai.go:60–61,116–142 | None | With `LAGENT_LLM_TRACE` set, writes the requests and the raw responses to a 0600 file | Addition | Put in (`NAGENT_LLM_TRACE`). Writes nothing unless it is set | no | no | — / L (tests only) | CONFIRMED |
| B-llm-14 | G vertex.go:423–443 (genai.APIError) ／ L openai.go:161–170 | Reads the status code from the SDK's error type | Its own APIError | Product difference | Kept inside the backend | no | no | — | CONFIRMED |
| B-llm-15 | G vertex.go:201–224 | SafetySettings (`[model].safety`) | None | Product difference | A setting of the Vertex profile | no | no | G 0021 / L 0002 | CONFIRMED |
| B-llm-16 | G vertex.go:410–421 | Stops the SDK from fetching continuations on its own, keeping one call to one request | Not applicable (one request over the stdlib's HTTP) | Product difference | Inside the Vertex backend | no | no | G 0117 / — | CONFIRMED |
| B-llm-17 | comments in types.go | The meaning of Usage's Cached and ToolPrompt, and where StreamEvent's thought comes from (Gemini's thought summary) | The same type; only the explanation of the meaning differs (Cached if the server reports it, ToolPrompt always 0, thought is reasoning_content) | Name only | Rewrite the comments as per-backend explanations | no | no | G 0057・0066 / L 0002 | CONFIRMED |

## 4. Differences in the tests

### 4.1 Tests with the same name and different bodies (57)

| Test | Package | What gem-agent checks and lagent does not | What lagent checks and gem-agent does not |
|---|---|---|---|
| TestUnattendedDenialNamesTheRoute | agent | That the refusal with a reason and the ceiling refusal also carry the unattended route (B-agent-14). Checked with a shell call | That a refusal that is not unattended is deniedResult itself. Checked with write_file |
| TestCeilingRefusesWhatNeedsAHigherLane, TestCeilingReasonNamesTheRightThing | agent | That save_memory is refused by the ceiling, with the dedicated text. That it is not refused before "auto" tightens | — |
| TestCeilingUnboundedUnderAuto | agent | That it asks if the model refuses, and does not ask if the model approves (B-agent-04) | That it asks even with an approving model answer prepared, and does not consult the judgment |
| TestCeilingUnboundedReasonSurvivesTheLadder | agent | That the model's reason remains on the confirmation screen | That the judgment-less "auto-approve escalated" remains |
| TestCeilingChangesAreRecorded | agent | That switching read_only_auto is recorded | That turning read_only off is recorded |
| TestKernelRefusalBecomesTheOperatorsQuestion | agent | Through Run, the result the model sees, and that path=.env appears in the confirmation | Calling execCall directly, that the denied flag is set and the content does not appear |
| TestAutoCompactFiresAtTheThresholdAndIsRecorded | agent | The telemetry compaction event | The two notices, before starting and at the end, and CompactCalls being 1 |
| TestAutoCompactGivesUpAfterRepeatedFailures | agent | Makes the failures with BlockReason | That a new session sets auto-compaction back to the configured value (B-agent-33) |
| TestAutoCompactDoesNotSpin, TestCompactCut* (3), TestCompactLeavesHistoryIntactWhenTheSummariserFails | agent | That exactly keepRecent entries remain at the tail (StableUnderGrowth). That a summary stopped by the filter is refused | That a truncated summary is refused. Built with large-window numbers |
| TestCompactReplacesHeadWithASummaryQuotedAsData | agent | That the text sent contains "quoted as data" | That the text sent is wrapped in the session's markers |
| TestSummaryMessageFramesTheSummaryAsAPastRecord | agent | — | That the sentence "re-read a file before editing" is there |
| TestRenderTranscriptKeepsShapeAndClipsBulk | agent | That the whole does not exceed twice the truncation | That an image in a tool result becomes "image shown" and its bytes are not passed |
| TestEmptyResponseDoesNotPoisonHistory | agent | That one empty response gives an error | That three empty responses give an error (B-agent-19) |
| TestEmptyResponseErrorNamesTheCause | agent | PROHIBITED_CONTENT, "--thinking low", SAFETY | length, content_filter |
| TestTruncatedResponseIsReported, TestCompleteResponseNotReported | agent | MAX_TOKENS, STOP | length, stop |
| TestPlainAnswer | agent | 12 built-in tools | 10 |
| TestLoopEvidenceAuditAndToolDone | agent | That 3 list_files calls reach the progress judgment, and the telemetry skipped | 3 list_files calls in the RecentCalls passed to the operator, and the record's tool_skipped (B-agent-02) |
| TestRoundLimitOperatorDecides | agent | That Progressing is shown on the screen | That RecentCalls is shown on the screen (B-agent-11) |
| TestRoundCapIsCeiling | agent | That the cap is hit with no operator | That it stops at the cap even when the operator continues |
| TestInterventionSkipsWhenCancelled | agent | That the progress judgment does not run in a cancelled round | — |
| TestAbandonedMutatingCallIsAnnouncedNextTurn, TestLateReturnAfterRestartStaysWithTheOldSession | agent | The telemetry tool.late_return, and that its origin_session_id is the old session | The record's tool_late_return |
| TestFloor* (4) | agent | Reads the outcome classification from telemetry | Reads the outcome classification from the record (the same classification) |
| TestPreToolHookDenyIsAFloor | agent | — | That the hook's text is wrapped in markers, and that the hook_denied record has the reason |
| TestPromptHookContextRidesAsData, TestPromptHookBlockErasesThePrompt | agent | That the typed text is at the head of the history | Looks for the typed text on the assumption that the facts message comes first (B-agent-31) |
| TestRiskEvaluatorIsToldTheAddedDirectories | agent | Calls decideAuto directly | Passes a write-path shell call through Run (because the judgment's range differs) |
| TestTheRewrittenCallDoesNotFollowASwappedLink | agent | Swaps the link between two added write roots | Swaps it between the project and the working directory, and the rewritten call's judgment is Safe |
| TestALinkToTheProjectsInstructionsIsTheOperators | agent | That the confirmation text contains "the operator decides" | — |
| TestRestartDropsTheOldSessionsNotes | agent | That Restart clears the failure count and the notice | — |
| TestRestartDropsPendingAttachments | agent | Checks with a hook's attachment | Checks with an attachment from standard input |
| TestRequestDirectoryStaysOperatorOnly, TestApprovalDetailLeadsWithTheCut, TestGateReceivesTheFullCall | agent | Prepares an answer in which the auto-approval model approves | Does not prepare one (because the model does not judge) |
| TestTheSavedNoteIsCountedAsSent | agent | The estimate is bytes÷4 | bytes÷3 (B-agent-27) |
| TestNoCatalogMeansEnglish, TestToolResultsNonceWrapped, TestWrapExemptsDenialByProvenanceOnly, TestExcludedTool* (2), the 5 purpose tests | agent | Only helper functions and wording differ | Same as the left |
| TestLoadRestoresFullFidelityHistory | session | That the 3 kinds of thought signature make the round trip | That call ids and ArgsError make the round trip |
| TestUsageRecordAlwaysWritesToolPrompt | session | Checked with the web_fetch source | Checked with the main source |
| TestTheOnlyBackoffIsRetryBackoff | llm | That the users of retryBackoff are ChatStream and generateWithRetry | That retryBackoff is used somewhere |

### 4.2 Tests on one side only (the main ones; all of them are in `rerun-check/out.txt`)

- **Pairs that were only renamed** (the intent of the content is the same): TestPreToolHookDoesNotSeeThePurpose ↔ TestPreToolHookSeesNoPurpose, TestToolCallLoopPreservesSignatures ↔ TestToolCallLoopPreservesIDs, TestInstructionToolResultsAreNotWrapped ↔ TestInstructionToolsAreSentUnwrapped, TestUnadvertisedToolIsNeitherDeclaredNorCallable ↔ TestAdvertiseHidesRegisteredToolsUntilRefreshed, TestExcludedToolReachesNoHookAndNoGate ↔ TestExcludedToolReachesNoGate (gem-agent also checks that it reaches no hook), TestWriteThroughAnOutsideLinkLandsInTheRoot ↔ …InTheProject, TestIntoRootsRewritesOnlyFileToolPaths ↔ TestIntoRootsLeavesEverythingElse, TestRenderTranscriptKeepsThePriorSummaryWhole ↔ TestASecondCompactionReadsTheFirstSummary, TestResumeNoteIsNeverThePreview ↔ TestFactsMessageIsNotAConversation, TestAutoReviewApprovedByModel ↔ TestModelTierApprovesWriteLaneShellInTwoRounds, TestCancelDuringRiskReviewSkipsTheGate ↔ TestModelTierCancelIsNotAFailureNotice.
- **Tests one side loses under the settlement** (they need rewriting depending on how the open questions are decided): gem-agent's TestRoundLimitAutoContinues, TestRoundLimitExtendsOnProgress, TestNonInteractiveContinueNotifies ↔ lagent's TestRoundLimitAutoStillAsks, TestRoundLimitNonInteractiveStops, TestNonInteractiveCheckpointStops (decision 2). gem-agent's TestAutoReviewLowConfidenceEscalates and about 30 others on the judgment and its input ↔ lagent's TestModelTierScope, TestModelTierOffAsksTheOperator, TestAutoReviewGoesToTheGateWithoutAModelCall (decision 1). gem-agent's TestContentFilterBlockRetriesOnce ↔ lagent's TestEmptyResponseIsAskedAgain, TestWhitespaceOnlyResponseIsAskedAgain (B-agent-19. Both are kept, per profile).
- **Tests of features only gem-agent has**: telemetry (TestTelemetryAuditEvents and others), the read-only auto state (the 5 autoceiling tests, TestCeilingAndWatcherAreIndependent and others), what the judgment is given (the riskcontext, riskdesc, rulebook, readonlyeval and composition tests), the judgment's slot (the 3 riskslot tests), the dead connection (the 2 connlost tests), not judging memory writes (TestMemoryWritesNeverAutoApproved, TestRulebookDoesNotReachMemoryWrites), AfterTool (TestAfterToolHookRebuildsDeclarationsForTheNextRound). In llm, the tests of Vertex request building, thinking levels, retry recording, the ping and web (58, of which 14 live).
- **Tests of features only lagent has**: the per-round budget (the 13 roundbudget tests), compaction's prediction, fitting and carrying over of facts (the 14 compact tests), the judgment's range and the failure notice (the 9 riskreview tests), asking again on an empty response (2), telling the model about a reference that could not be attached (TestUnattachedReferenceIsToldToTheModel), the facts message (TestAnnounceSessionOpensTheConversation), session's CallArgs and Before (2). In llm, the tests of OpenAI-compatible request building, retries, asking for the window and trace (18).

## 5. Needs a decision (what the rules alone do not decide)

### Decision 1: The range the model judges under auto-approval (B-agent-03, 04, 05, 07)

Both sides record their reasons as decisions. gem-agent passes every Review call through the model's two judgments, and leaves MCP in a read-only session to the judgment too (ADR-0004, 0080 §5, 0081). lagent narrowed the range after measuring with a local model (ADR-0032: the model approved an MCP write with 0.90–0.95 confidence, a call that creates a file in an Obsidian vault. It is the same failure for which gem-agent rejected Gemini 3.5 Flash-Lite). Since what decides the result is the backend's model, both rules apply: "a conflict goes to gem-agent" and "a difference that comes from the backend becomes a property of the profile".

- (a) gem-agent wins. For a lagent operator, MCP and the other Reviews pass on the local model's judgment (**loosens**).
- (b) **Make the judgment's range a property of the profile** (all / shell / off). Vertex's default is all (gem-agent unchanged), local's default is off (lagent's default unchanged), and shell corresponds to lagent's `[approval].model_tier="shell"`. Neither operator's results change.
- (c) Make it a configuration key, with gem-agent's all as the default regardless of backend. lagent's default loosens.

Recommendation: (b).

### Decision 2: The progress judgment at the round limit (B-agent-10)

gem-agent's ADR-0040 sets up the judgment, and in unattended runs and under auto-approval it goes on by that judgment. lagent put the judgment outside Phase 2's scope (RFP §3, ADR-0010: locally one judgment takes 3–5 seconds and pushes the conversation out of the cache); it stops when unattended, and asks even under auto-approval.

- (a) gem-agent wins. lagent's unattended runs and auto-approval are extended on the model's judgment alone (**loosens**). The absolute cap (3×max_turns) exists on both.
- (b) Make whether there is a judgment a property of the profile (on for Vertex, off for local).
- (c) Make it a configuration key, defaulting to gem-agent.

Recommendation: (b). lagent ADR-0032 measured 2.9 seconds on mlx-serve with the cache kept, so whether to turn it on locally is decided after measuring.

### Decision 3: lagent's additions that change the text gem-agent's model reads (B-agent-17, 18)

Adding the request_directory route to the refusal of a path outside the roots, and also telling the model about a reference that could not be attached. lagent put both in on the strength of measurement (ADR-0008, 0005), and both fit gem-agent's principle of "pointing the way" (ADR-0084). But the text gem-agent's model sees changes, so they are not "additions that do not change the other side's results".

- (a) Put them in on every backend (a superset. gem-agent's results change only in those situations).
- (b) Make it a property of the profile (local only).
- (c) Do not put them in (gem-agent wins). The situations lagent fixed on the strength of measurement go back to how they were.

Recommendation: (a). gem-agent operators' results change, so the operator decides.

### Decision 4: The auto-compaction state on /clear and in a new session (B-agent-33)

gem-agent does not turn an auto-compaction switched off by failures back on, either on /clear or in a new session, and /clear does not clear the failure count either. gem-agent's own Restart comment (review round 4) says "the failure count and the one-time notice belong to the session that is ending", and carrying over only the auto-compaction switch contradicts that idea. lagent makes them consistent (the end of the test TestAutoCompactGivesUpAfterRepeatedFailures).

- (a) gem-agent wins (as the rules say).
- (b) Use lagent's handling. Treat it as a latent defect in gem-agent, and leave the fix on gem-agent's side to that repository.

Recommendation: (b). Whether it is a defect needs the operator's judgment.

### Decision 5: The mechanism for loading MCP tools on demand (B-agent-35, B-session-05)

gem-agent has the "librarian" (a side call from find_tools chooses the declarations. An undeclared tool is refused with the same text as a nonexistent tool. The tool stages a load under the call's id, and AfterTool rebuilds the declarations. ADR-0083). lagent has mcp_load (the model loads a server by its name. An undeclared tool is told the mcp_load route. On resume it reloads from the record's CallArgs. ADR-0004, 0028). Both come from the backend's costs (locally one side call weighs as much as one request). It cannot be decided from agent and session alone; it is decided together with the settlement tables for tools and mcp.

- (a) Make it a property of the profile (the librarian for Vertex, mcp_load for local). The text for an undeclared tool also follows the mechanism.
- (b) The librarian only. Locally, the cost of side calls is paid.
- (c) Have both, and the operator chooses.

Recommendation: (a).

### Decision 6: Nothing reads lagent's ArgsError (B-llm-02)

When the arguments are not a JSON object, lagent's backend sets Args to nil and puts the reason in ArgsError, and the type's comment promises "the executor returns this to the model and does not run the tool". But there is no code on the agent side that reads it, and the tool runs with Args still nil (CONFIRMED: only the llm and session tests refer to `ArgsError`). This is not a question of merging but a defect that was found.

- (a) nagent's executor reads ArgsError and returns the reason without running the tool (as lagent's written contract says). The fix on lagent's side is that repository's work.
- (b) Move it over as it is (the defect remains).

Recommendation: (a). It does not fall under Phase 2's "no new features" (it fixes a missing implementation of a contract).
