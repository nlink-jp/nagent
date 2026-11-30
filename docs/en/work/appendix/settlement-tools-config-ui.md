# Settlement table: internal/tools and others (nagent Phase 1)
> Translated from the Japanese original ([settlement-tools-config-ui.ja.md](../../../ja/work/appendix/settlement-tools-config-ui.ja.md)), which is the record.

Versions compared: gem-agent 97eb24f (v0.110.1), lagent 8c9ad65 (v0.34.1).
Scope: internal/tools, mention, config, tui, uitext, banner, diagram, and cmd/. The packages only gem-agent has (telemetry, docext, mediastore, riskbook) are only listed.
The cmd/ table is in the second half of this document (the "cmd/" chapter).

## Counts

### Per package (number of rows)

| Package | Conflict | Addition | Product difference | Name only | Total | Loosens for lagent | Needs a decision |
|---|---|---|---|---|---|---|---|
| internal/tools | 3 | 7 | 1 | 1 | 12 | 2 (both depend on the option chosen) | J-tools-1, 2, 3 |
| internal/mention | 0 | 2 | 2 | 0 | 4 | 0 | J-mention-1 (J-tools-2 is also involved) |
| internal/config | 2 | 4 | 4 | 2 | 12 | 2 (the same loosenings as B-cmd-08, 09) | follows J-cmd-3, 4, 5 |
| internal/tui | 3 | 5 | 1 | 1 | 10 | 0 | J-tui-1 |
| internal/uitext | 0 | 3 | 1 | 1 | 5 | 0 | — |
| internal/banner | 0 | 2 | 1 | 0 | 3 | 0 | — |
| internal/diagram | 0 | 0 | 0 | 1 | 1 | 0 | — |
| **internal total** | **8** | **23** | **10** | **6** | **47** | **4** | **5 (J-tools-1 is the same question as J-cmd-7)** |
| cmd/ (the second-half chapter) | 12 | 15 | 7 | 3 | 37 | 3 | 7 (J-cmd-1 to 7) |
| **Overall** | **20** | **38** | **17** | **9** | **84** | **7 rows (5 separate loosenings)** | **11 items** |

The 7 rows under "loosens for lagent", broken down:
- cmd: B-cmd-08 (the scope of the model tier), B-cmd-09 (the rulebook's project layer and learning), B-cmd-10 (a progress review keeps an unattended run going).
- config: B-config-05 is the same loosening as B-cmd-08, and B-config-10 the same as B-cmd-09, seen from the configuration side. They are not counted separately.
- tools: B-tools-04 (with the option that does not add the allotment, the guard against the window overflowing goes away), B-tools-06 (if left as gem, the note that credential files were not read disappears at the output cap). Both depend on the option chosen for the open question.

### Declaration counts (compared with comments removed)

| Package | Source: same / different / gem only / lagent only | Tests: same / different / gem only / lagent only |
|---|---|---|
| tools | 194 / 15 / 26 / 12 | 202 / 11 / 13 / 20 |
| mention | 23 / 5 / 6 / 4 | 27 / 1 / 7 / 1 |
| config | 57 / 10 / 11 / 6 | 35 / 22 / 18 / 9 |
| tui | 163 / 20 / 15 / 2 | 253 / 22 / 20 / 7 |
| uitext | 5 / 3 / 0 / 0 | 6 / 1 / 0 / 0 |
| banner | 6 / 4 / 0 / 0 | 9 / 5 / 0 / 0 |
| diagram | 10 / 2 / 0 / 0 | 34 / 0 / 0 / 2 |
| cmd | 255 / 86 / 113 / 27 | 300 / 68 / 142 / 59 |

## Method (so it can be redone)

1. Tool: `settle-tools/declcmp/main.go` (written for this, standard library only). Build it with `cd settle-tools/declcmp && go build -o declcmp .` (it is outside the repository, so the `make build` rule does not apply).
2. Run `declcmp <gem-agent package> <lagent package> <output dir>` once per package. What it does:
   - Uses `go/parser` without `ParseComments`, so comments are discarded. Reprints each top-level declaration (func, type, var, const; imports excluded) with `go/printer`.
   - Normalises product names: `github.com/nlink-jp/(gem-agent|lagent)`→`MODULE`, `gem-agent|lagent`→`PRODUCT`, `GEM_AGENT|GEMAGENT|LAGENT`→`PRODUCTENV`, `GemAgent|Lagent`→`Product`, `gemagent|gem_agent`→`product`.
   - Matches declarations across files by their name qualified with the receiver type (so they are found even when the files are split differently). Source and `_test.go` are compared separately.
   - Output: `<output dir>/{src,test}.report` (same, different, one side only, with the file:line on both sides) and, for each differing declaration, `<name>.gem` and `<name>.lag` (named after the declaration).
3. Each differing declaration was read one at a time with `diff -u x.gem x.lag`. The reasons were checked with `git log -S` in both repositories and with `docs/en/adr/`.
4. This run's output is in `settle-tools/out/<package>/` (one directory per package).

A side effect of the normalisation: `.gem-agent.toml` and `.lagent.toml` both become `.PRODUCT.toml`. When gem's text shows `.PRODUCT.toml, .PRODUCT.toml`, it means it names both (B-tools-09).

What "confidence" means: CONFIRMED was checked in the code and the history. PLAUSIBLE infers the reason or the effect (the row says which part was inferred).

## Settlement rules (the operator's decisions)

- When behaviour conflicts, gem-agent wins.
- A feature only one side has, which does not change the other side's results, goes in (superset).
- A difference that comes from the backend or the product (environment variable names, limits, Vertex-specific features) becomes a parameter or an attribute of the backend profile.
- Where lagent is stricter and gem-agent wins, the loosening is stated.
- Behaviour an ADR records as a decision is specification, not a hole. Where a lagent ADR deliberately departed for local-LLM reasons (prompt size, the context window, how reliably small models call tools), the row is marked "needs a decision".

## internal/tools

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-tools-01 | datetime.go:11-241; tools.go:166 (registered in New) | — | The `datetime` tool (read-only): now, info, add, diff, convert. Keeps date arithmetic away from the model | None. Removed in the porting commit 561c5bf together with the "features bound to Vertex". But this tool is not bound to Vertex, and it is not in ADR-0002's table either | addition | Add it (register it on every profile) | no | yes (one more in the tool list) | 0032 / — (not listed in 0002) | CONFIRMED |
| B-tools-02 | doc.go:17-121; child.go:27 (runs `read_document` in the file child); tools.go:166 | — | `read_document`: a PDF is attached to the response as a document part and the model reads it directly (up to 12 MiB). docx, xlsx and pptx have their text extracted locally with docext | None (removed in 561c5bf) | product difference | **Needs a decision J-tools-2** (the PDF part is Vertex-specific; Office extraction does not depend on the backend) | no | yes | 0026, 0086 / 0002 (PDF is not listed) | CONFIRMED |
| B-tools-03 | callid.go:9-22 | — | Passes the tool call's id to Run through ctx. find_tools and mcp_load stage their loads under that id, and the loop commits or discards them together with the result | None (lagent's mcp_load is a different mechanism) | addition | Add it. How it is used follows B-cmd-04, 05 (the librarian and staging mcp_load) and J-cmd-3 | no | no | 0083 §3 / 0004 | CONFIRMED |
| B-tools-04 | — (each tool has only its own cap: `OutputCap`, `readCap`) | allot.go:16-65 (WithAllot, Allot, capFor, CutUnkept); tools.go:56 (`Tool.KeepWhole`); fileinfo.go:36, tools.go:1497,1567,1929, nav.go:97,298 (lower the cap with `capFor`) | The cap on one result is fixed per tool. There is no cap on a round's total | When the window is known, one round's results share the window's budget. Each call receives its "allotment" through ctx and follows it when it is smaller than its own cap. A result that did not comply is cut by the runtime, which writes "the rest is not saved". `KeepWhole` tools (a skill's body, ask_user's answer and so on) are counted but not cut | addition (gem's results can change too) | **Needs a decision J-tools-1** (= J-cmd-7) | conditional (yes if it is decided not to add it: the guard against the window overflowing goes away) | yes (a long read can come back shorter) | — / 0034, 0033 | CONFIRMED |
| B-tools-05 | bytewindow.go:81; tools.go:1241,1260 | bytewindow.go:81,138; tools.go:1257,1267,1278,1342; allot.go:43-53 (`narrowRoute`, `truncateNarrow`); tools.go:1567 (read_file's description) | The byte window's note is only `[bytes a–b of n]`. The line window adds lines until the cap is passed, drops the excess and writes no route. Cutting a long line writes no route either | Always writes "how to read on": `offset=N reads on`, `start_line=K reads on` (the line window stops at a line boundary), `offset/length reads a long line whole`. When a listing or a search is cut: "narrow path or pattern". read_file's description says so too | addition (gem's tool output text and where the line window cuts change) | Follows J-tools-1. Recommended: separate the route text from the allotment and put it in both (a direct extension of gem ADR-0096 "what was not shown has a way to reach it") | no | no (text the model reads) | 0096 / 0029, 0034 §3 | CONFIRMED |
| B-tools-06 | nav.go:279 (list_tree), nav.go:522 (search_files): appends the notes to the body, then cuts the whole with `OutputCap` | nav.go:522 and others: cuts only the body and appends the notes after it | When the output passes the cap, the notes at the end (the match tally, the count ignored, **`[not read: …]` credential files were not read**) disappear | The notes do not disappear at the cap (e6e8f47 "independent review: a search cut at the cap silently loses the note that it skipped credentials") | conflict | **Needs a decision J-tools-3** (leaving gem as it is keeps a known defect) | conditional (yes if left as gem: it can no longer be seen that files went unread) | no | 0085 §2 / 0015 §2 | CONFIRMED (checked in the code) |
| B-tools-07 | nav.go:97,257; nav_flat_test.go | nav.go:97,249 | With `dirs_only` and no subdirectories, lists the files and marks symbolic links with `@`. The description says "lists the files if there are no subdirectories" | Lists the files (no `@`). The continuation is `[+N more files — list_files shows them]`. The description lacks that sentence | conflict | gem wins (`@` and the description). The route wording `list_files shows them` is handled together with B-tools-05 | no | no | 0084 / 0008 | CONFIRMED |
| B-tools-08 | tools.go:1973 | netclient.go:15-90; tools.go:2029 | When a call fails in the read lane, adds the read-lane note if a denial string appeared | In addition, if the command is a network tool (curl, wget, ssh, dig and others, a fixed list) or git's fetch, pull, clone, push or ls-remote, adds the note even when it fails silently (measured 2026-09-10: `curl -s` printed nothing and the model retried three times in the same lane) | addition | Add it (it only adds a note on failure; the judgment does not change) | no | no | — / 0008 (ccda67c) | CONFIRMED |
| B-tools-09 | tools.go:1881 (writeLaneDeniedNote), 1883 (shell_exec's description) | tools.go:1927, 1929 | The description and the note name every protected file (AGENTS.md, CLAUDE.md, AGENT.md, GEMINI.md, .mcp.json, `.gem-agent.toml`, `.lagent.toml`, .claude/). "To write a binary into the project, use write" | Names fewer (AGENT.md, GEMINI.md and `.gem-agent.toml` are missing). The read-lane example includes "go run, go vet, go test" | conflict (description text only; the sandbox protects every name in both: sandbox/lane.go:267 / 264) | gem wins. The names align on `.nagent.toml`; whether the sandbox keeps protecting the two old names follows the internal/sandbox settlement. The read-lane text is aligned with J-cmd-2 | no | no | 0073, 0084 / 0008 | CONFIRMED |
| B-tools-10 | fileinfo.go:36; tools.go:1528 | fileinfo.go:36; tools.go:1567 | file_info's description has no sentence on credentials. read_file says "read only with approval" | file_info's description says "for a credential file, ask the operator first". read_file says "every time" | addition (description text only; stopping on credentials works the same in both) | Add it (the text matches the actual behaviour) | no | no | 0085 / 0015 | CONFIRMED |
| B-tools-11 | tools.go:1414 | tools.go:341-349 (OutsideRootsRoute), 1445; agent.go:1563 | A path outside the roots ends with "path escapes the project directory" | Appends "if needed, ask for the directory with request_directory; the user answers" (only when that tool is registered). The same sentence is added to the gate's denial | addition | Add it (the judgment does not change; only the next step is written) | no | no | 0099 / 0046, 0008 (a551fb1) | CONFIRMED |
| B-tools-12 | tools.go:260 | tools.go:269 | If AddDirs fails midway, `close()` what it opened | `retire()` it | name only (just opened and with zero holders, so both close it at once) | Either is fine. Match gem | no | no | 0099 / 0046 | CONFIRMED |

## internal/mention

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-mention-01 | mention.go:108-117 (IsDocumentPath), 392-421 (attachDocument), 62 (DocumentBytes 12 MiB) | — | `@x.pdf` is attached as a PDF (up to 12 MiB; refused rather than cut). `@x.docx` and the like have their text extracted with docext and attached | No document path. `@x.pdf` is treated as an ordinary file | product difference | The same settlement as J-tools-2 | no | yes | 0026 / 0002 | CONFIRMED |
| B-mention-02 | mention.go:123-137 (mediaMIME), 429-467 (attachMedia); 72 (`Attachment.URI`); 30 (`Limits.UploadMedia`, MediaBytes 15 MiB) | — | Attaches audio and video. With `[gcp].bucket` it uploads to GCS and passes gs://; without it, inline up to 15 MiB. Plain text that matches only by its extension is refused | None (audio and video cannot be attached) | product difference (only Vertex reads gs://) | Make it a profile attribute (vertex only). On OpenAI-compatible, refuse `@x.mp3` with the reason "cannot be attached on this backend" (lagent today falls through to the ordinary file path; what it says there has not been measured) | no | yes | 0027 / 0002 | CONFIRMED (the form of the refusal text is PLAUSIBLE) |
| B-mention-03 | mention.go:159 (Refs: only after `@`) | mention.go:108-135, 159-198 (bareImageRefs, openers) | Only what carries `@` is attached | Even without `@`, an absolute path or a `~/` path that starts at the head of the text or after whitespace, a quote or a bracket, and has an image extension, is attached (because dropping an image on the terminal enters only its path) | addition (gem's results change: just writing an image's absolute path in the text sends that image) | **Needs a decision J-mention-1** | no | yes | 0012 (`@` is typed by the operator, so it may point outside) / 0005 | CONFIRMED |
| B-mention-04 | mention.go:159 | mention.go:142-159 (scanPath, unescapeSpaces) | `@a\ b.png` is cut at `a\` and reported as not found | Reads `\ ` as a space, giving one path | addition (only input that failed on gem changes) | Add it | no | yes | 0012 / 0005 | CONFIRMED |

Note: when the window is known, lagent lowers the attachment total and the per-file cap with the ADR-0034 §5 budget (agent.go:817-823, outside mention). This is included in the J-tools-1 settlement.

## internal/config

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-config-01 | config.go:22, 321-327 (GCPConfig), 542 (defaults: location=global), 683 (applyEnv: GOOGLE_CLOUD_PROJECT, GOOGLE_CLOUD_LOCATION, *_PROJECT, *_LOCATION, *_MODEL), 720 (validate: `[gcp].project` and `[model].name` are required; location cannot be empty) | config.go:23, 311-337 (LLMConfig), 434 (defaults: provider=lmstudio, base_url=http://localhost:1234/v1), 539 (applyEnv: *_PROVIDER, *_BASE_URL, *_MODEL, *_API_KEY, *_REASONING_EFFORT), 595 (validate: `[llm].model` is required, provider is one of four, base_url is an absolute URL) | Where Vertex is and how it authenticates | Where the OpenAI-compatible server is | product difference | As in the RFP, make these attributes of `[backend.<name>]` (type = vertex / openai). The required keys, defaults and environment variable names are held per type. The layer that reads `GOOGLE_CLOUD_*` is for the vertex type only | no | yes | 0023 / 0002, 0031 | CONFIRMED |
| B-config-02 | config.go:107 (`.gem-agent.toml`); environment variable prefix `GEMAGENT_` | config.go:113 (`.lagent.toml`); `LAGENT_` | — | — | name only | Align on `.nagent.toml` and `NAGENT_` (RFP §2). Only `nagent import` reads the old names | no | yes | — | CONFIRMED |
| B-config-03 | config.go:333 onward (`[model].safety` = default/relaxed/off), 720 | — | The strength of Vertex's safety filter | None (a local server has no filter to set) | product difference | Make it an attribute of the vertex profile | no | yes | — / 0002 | CONFIRMED |
| B-config-04 | config.go:408-425 (thinkingLevels: minimal…xhigh, ValidThinking); `[model].thinking`, `risk_thinking`, `librarian_thinking`; 565, 603 (Overrides.Thinking, `--thinking`, `default`) | config.go:311-337 (sends `[llm].reasoning_effort` and `risk_reasoning_effort` as they are. The judge's default is `"none"`: measured that thinking does not make it better and is 6 times slower) | Validates the level word and sends it | Sends the server's word as it is | product difference (the tuning vocabulary belongs to the backend's API) | Follows J-cmd-4. The judge's default (none) stays as the openai profile's default | no | yes | 0025, 0098, 0118 / 0009 | CONFIRMED |
| B-config-05 | config.go:376-403 (RiskSlot, RiskModel: `[model].risk`, `risk_thinking`) | config.go:66, 82-87 (`[approval].model_tier` = off/shell, default off), 595; `[llm].risk_model`; rulebook_test.go:64 (cannot be changed in the project configuration) | With `--auto` the model tier always runs. The model tier can have its own slot (a different model) | The model tier is off by default. Even when on, it covers only shell in the write lane | conflict | Follows J-cmd-5 (= B-cmd-08). If the `model_tier` key is kept, also keep the form in which the project configuration cannot change it | yes (the same loosening as B-cmd-08; not counted separately) | yes | 0082 / 0010, 0032 | CONFIRMED |
| B-config-06 | config.go:376-388 (LibrarianSlot, LibrarianModel: `[model].librarian`, `librarian_thinking`) | — | The model slot for the librarian (find_tools) | None | addition | Follows B-cmd-05 and J-cmd-3. If it goes in, which profile it uses is named through the RFP's "profile per use" | no | yes | 0083 §2 / — | CONFIRMED |
| B-config-07 | config.go:284-318 (`[mcp].advertise` = all / on-request, default all; OnRequest) | config.go:276-304 (deferred / all, default deferred) | Shows every MCP tool by default | Shows none by default and waits for a load | conflict (the default; the value names differ too) | Follows J-cmd-3. The value names align on gem's `on-request`, and `deferred` is read as it | no | yes | 0083 / 0004 | CONFIRMED |
| B-config-08 | config.go:269-277 (TelemetryConfig: gcp / otlp-grpc / otlp-http, default gcp, global configuration only), 720 (validation) | — | Sends audit events out | None (ADR-0002: no telemetry in Phase 1) | addition | Add it. Rebuild its shape as in RFP §2 Telemetry (three destinations, each enabled on its own, a local log). The `gcp` destination needs ADC, so it is not the default in an openai-only setup | no | yes | 0035, 0068 / 0002 | CONFIRMED |
| B-config-09 | config.go:487-507 (`[agent].read_only_auto`); 565, 603 (Overrides.ReadOnlyAuto) | — | Attaches a watch that raises read-only automatically from the input (attaching it restricts nothing by itself) | None | addition | Add it (= B-cmd-11) | no | yes | 0080 / — | CONFIRMED |
| B-config-10 | internal/riskbook (BaseFileName `risk-rules.md`; cuts each layer at 4,000 characters and says it did); config has no rulebook key | rulebook.go:17-65 (LoadRulebook: `risk-rules.md` next to config.toml, cut at 4,000 characters) | The rulebook has a base layer and a project layer, plus learning | Reads only the base layer, in the same shape as gem's riskbook.Compose | addition (gem has more) | Use gem's riskbook and discard rulebook.go (= B-cmd-09) | yes (the same loosening as B-cmd-09; not counted separately) | yes | 0050 / 0032 | CONFIRMED |
| B-config-11 | config.go:720 | config.go:595 | hooks' session_end and user_prompt_submit, and MCP's two time settings, are validated in a different order | The same validation in another order | name only (only which error is reported first when several are wrong) | Match gem | no | no | 0044, 0069 / 0012, 0014 | CONFIRMED |
| B-config-12 | config.go:333 (`[model].context_window`: 0 assumes 1,048,576) | config.go:339 (0 asks the server); 595 (required with provider=openai) | When the window is unknown, assumes one | When the window is unknown, asks. When there is nowhere to ask, makes the setting required | product difference | A profile attribute (= B-cmd-22). If J-tools-1 goes in, this bears on what "the window is known" means (whether the allotment applies with an assumed window) | no | yes | 0006 / 0033 | CONFIRMED |

`trackedKeys` (gem config.go:702 / lagent config.go:581; the record of where each `/settings` value comes from) follows the keys in the rows above.

## internal/tui

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-tui-01 | model.go:740-752, 2019, 2106-2161 (settingsFitRows, settingsPlan, settingsFrame), 2295; settings.go:103, 254-335 (settingsViewIn) | model.go:1934, 2127; settings.go:82, 251 | When `/settings` opens, it appears right below the conversation if it fits; if not, it uses the whole screen and scrolls. Changing the height measures it again (4cc17c6) | Always at the bottom of the screen, at the height minus 5 lines | conflict | gem wins | no | yes | 0009, 0024 / — | CONFIRMED (the ADR mapping is PLAUSIBLE) |
| B-tui-02 | model.go:1221 (heartbeatLine has no stall warning); uitext `ConnectionLost` | model.go:1143-1170 (`stallSeconds = 90`; warns when no data has come for 90 seconds and no tool is running) | Silence alone is never called "stalled". A dead connection is named by the transport layer | After 90 seconds of silence, shows "the stream may have stalled" (a port of gem ADR-0056) | conflict | **Needs a decision J-tui-1** (by the rules gem wins. But whether the OpenAI-compatible transport layer names a dead connection depends on the internal/llm settlement) | no | yes | 0100 (replaced 0056) / — (0056 ported as it was) | CONFIRMED |
| B-tui-03 | model.go:1945-1955 (resets the context gauge only on `/clear`) | msgs.go:74 (Compacted); model.go:778; cmd/frontends.go:206 | After a manual `/compact`, the old gauge stays until the next round's report | Resets the gauge when a summary replaced even one entry (addec21) | addition | Add it (= B-cmd-30) | no | yes | 0006 / 0033 | CONFIRMED |
| B-tui-04 | msgs.go:110 (`ContextWindow.Assumed`); model.go:810, 2718 (shows `~1M`) | msgs.go:106; model.go:774, 2550 | An assumed window is shown with `~` | Never assumes one, so there is no mark | product difference | A profile attribute (= B-cmd-22, B-config-12). Keep the mark | no | yes | 0006 (e6a6bff) / 0033 | CONFIRMED |
| B-tui-05 | msgs.go:81 (BackgroundNote), 135 (Output); model.go:652 (firstFramed), 924-955; inert.go:107 (`reflect.Func`) | — | Warnings that arrive before the screen is drawn (a failure to send telemetry and so on) are always shown after the banner or the first draw. The closing summary is placed last (1c8d66d) | None | addition | Add it (together with telemetry. The RFP's "count the dropped items and show the count" can be shown here too) | no | yes | 0035, 0079 / — | CONFIRMED |
| B-tui-06 | model.go:2760-2770 (the `🔒auto-read-only` and `auto-read-only` marks) | model.go:2550 onward (only `🔒read-only`) | Shows the automatic read-only watch in the footer | None | addition | Add it (= B-cmd-11) | no | yes | 0080 / — | CONFIRMED |
| B-tui-07 | model.go:152 (RiskbookLearn); submit (runs `/riskbook learn` as a turn) | — | While `/riskbook learn` runs, shows the state and lets it be stopped | None | addition | Add it (= B-cmd-09) | no (the loosening is counted at B-cmd-09) | yes | 0045, 0048 / — | CONFIRMED |
| B-tui-08 | sweep.go:44-110, 172-190, 290 (EnableTrace, Trace, Note, Arms, DrawnCells) | sweep.go:50, 76, 113, 128, 198 | Records how the screen is erased when the width shrinks, only when asked (by default nothing is kept) | No recording mechanism | addition | Add it (diagnostics only; it does not run by default) | no | no | 0094 (91f9a1d) / 0026 | CONFIRMED |
| B-tui-09 | model.go:523 | model.go:503-516 | Passes text that is only whitespace through glamour too | Returns empty when the text is only whitespace (changed during the port in e70b0fb; no reason recorded) | conflict | gem wins. If it turns out that whitespace-only fragments become blank lines on OpenAI-compatible, measure it then and change it | no | yes (whether one blank line appears) | — / — | CONFIRMED (lagent's reason is PLAUSIBLE: local models emit whitespace-only fragments) |
| B-tui-10 | model.go:1829 (submit: checks `/settings` and `/auto` before expandInput); the order of the fields in Options and Model | model.go:1766 (checks them after) | — | — | name only (expandInput only handles input that starts with `/skill`, so the order does not change the result) | Match gem | no | no | 0010 / 0011 | CONFIRMED |

## internal/uitext

uitext differs mostly in wording, so its rows are grouped. gem uitext.go:72 (Messages), 440 (en), 668 (ja); lagent uitext.go:74, 374, 571.

| id | Content | Kind | Proposed settlement | Loosens for lagent | Operator sees it | Confidence |
|---|---|---|---|---|---|---|
| B-uitext-01 | Text for features only gem has: Riskbook* (20 entries, B-cmd-09), Thinking* (B-cmd-07), ReadOnlyAuto* and the auto part of ReadOnlyUsage (B-cmd-11), CeilingMemoryFmt (says that writing memory in a session with a ceiling changes what later sessions trust), MCPAllAdvertised, MCPLoadedFmt, MCPWithheldFmt (B-cmd-05), SkillsReloadedFmt (B-cmd-21), ExitFlushing (telemetry), RoundVerdict* and RoundLimitContinuedFmt "the progress review continued" (B-cmd-10), FilterRetryFmt (Vertex's filter), ConnectionLost (B-tui-02) | addition | Add each as its feature's row says | no | yes | CONFIRMED |
| B-uitext-02 | Text for features only lagent has: StallFmt (B-tui-02), RoundRecentCallsFmt (lists the recent calls when asking at the round limit), ContextWindowUnknownFmt (B-cmd-22), CompactingFmt, CompactNoRoomFmt and the "heading for %d%%" phrasing (lagent ADR-0033's "summarise before overflowing"), EmptyRetried (lagent ADR-0007), RiskReviewFailedFmt (B-cmd-08), RoundLimitContinuedFmt "continued on your instruction" | addition | Follow each feature's row. RoundRecentCallsFmt can be shown beside gem's progress-review verdict, so it goes in. The summary and empty-response texts follow the internal/agent and internal/llm settlements | no | yes | CONFIRMED (whether RoundRecentCallsFmt can be shown beside it is PLAUSIBLE) |
| B-uitext-03 | The `/help` list: gem has `/thinking`, `/riskbook`, `/readonly auto`, `/skills reload`; lagent has `/remember`, `/forget` (B-cmd-20). `/compact` is "the older half" in gem and "the older part" in lagent | addition | Take the union. The `/compact` wording follows the settlement on how summaries are cut (internal/agent) | no | yes | CONFIRMED |
| B-uitext-04 | Wording only: AddedSkippedFmt, GrantUnconfined (gem: "like the other operations in this session"), the Japanese of NothingToCompact, CompactedFmt and CompactOffSuffix, the description of `/mcp` | name only | Match gem | no | yes | CONFIRMED |
| B-uitext-05 | Text that contains a backend's name, such as ConnectionLost and the text that names `[gcp].bucket` | product difference | Insert the backend's name into the text as a value | no | yes | CONFIRMED |

## internal/banner

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-banner-01 | banner.go:24 (Facts.Skills, Memories), 89 (inventory) | banner.go:26, 91 | The startup line shows the number of skills and memories and points to `/skills` and `/memory` | Only the MCP count | addition | Add it (= B-cmd-31) | no | yes | 0078 / — | CONFIRMED |
| B-banner-02 | banner.go:151 (the auto line in ReadOnlyLines) | banner.go:145 | Says that the automatic read-only watch is attached | None | addition | Add it (= B-cmd-11) | no | yes | 0080 / — | CONFIRMED |
| B-banner-03 | banner.go:225 (Sample: `gemini-3.8-flash`) | banner.go:216 (`google/gemma-4-26b-a4b-qat`) | A sample value | A sample value | product difference | Keep a sample per profile, or use just one of them | no | no (tests and samples only) | — | CONFIRMED |

## internal/diagram

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-diagram-01 | diagram.go:42, 81 (Split: a picture first if one can be drawn, otherwise box art) | diagram.go:39, 69 (writes the same branch in the opposite order) | — | — | name only (the same meaning) | Match gem | no | no | 0092, 0095 / 0025, 0027 | CONFIRMED |

## Packages only gem-agent has (list only)

There are no packages only lagent has (all 29 in lagent's internal/ have a package of the same name in gem-agent. Their contents are compared in the other tables, for internal/llm, agent and so on).

| Package | What it does | What depends on it (within gem-agent) | lagent's equivalent | Settlement rows |
|---|---|---|---|---|
| internal/telemetry | Sends audit events to Cloud Logging (ADC) or OTLP (gRPC, HTTP). The content is metadata only (ADR-0035) | cmd (5 files), internal/agent (6 files) | None (lagent ADR-0002) | B-config-08, B-tui-05, B-cmd-12. The RFP adds a local log |
| internal/docext | Extracts text from docx, xlsx and pptx with the standard library only (ADR-0026) | internal/tools (doc.go), internal/mention | None | B-tools-02, B-mention-01 (J-tools-2) |
| internal/mediastore | Uploads audio and video to the user's GCS bucket under a name taken from the content hash, and returns gs:// (ADR-0027) | cmd (1 file) | None | B-mention-02, B-cmd-13 (vertex profile only) |
| internal/riskbook | The risk rulebook: a handwritten base layer and a project layer, and learning from the transcript (ADR-0050, 0045, 0048) | cmd (3 files), internal/agent | config/rulebook.go (base layer only) | B-config-10, B-tui-07, B-cmd-09 |

External dependencies: telemetry uses `cloud.google.com/go/logging` and `go.opentelemetry.io/otel/*`, and mediastore uses `cloud.google.com/go/storage`. All are already in gem-agent's go.mod, so none is a new dependency.

## Test comparison (internal)

### Tests on one side only

| Side | Package | Test | What it checks | Related rows |
|---|---|---|---|---|
| gem | tools | datetime_test.go (7 tests) | each datetime op, explicit normalisation, the error text, registered as read-only | B-tools-01 |
| gem | tools | doc_test.go TestReadDocumentTool | the PDF part and Office extraction | B-tools-02 |
| gem | tools | nav_flat_test.go TestListTreeDirsOnlyListsAFlatDirectory | in a flat directory, down to the `@` mark and the ignore rules | B-tools-07 |
| gem | tools | TestViewImageToolReturnsMetadataNotBytes | view_image's result is metadata rather than the image's bytes, and it is read-only | lagent has the same code but no test. Move it over |
| lagent | tools | allot_test.go (9 tests) | the allotment works in each tool; every tool is classified; the route is stated; a negative value becomes 0 | B-tools-04, 05 |
| lagent | tools | netclient_test.go (3 tests) | the list of network tools, and the explanation of a silent failure | B-tools-08 |
| lagent | tools | credential_test.go TestFootersSurviveTheOutputCap | the notes survive in a search and a tree that pass the cap | B-tools-06 |
| lagent | tools | TestListTreeDirsOnlyFlatDirectorySaysSo, TestOutsideRootsRouteFollowsTheTool | the route for a flat directory, the route outside the roots | B-tools-07, 11 |
| gem | mention | document_test.go, media_test.go (4 tests), TestUploadUsesTheVerifiedFile | attaching documents and audio/video; the bucket wins; the file uploaded is the one validated | B-mention-01, 02 |
| lagent | mention | TestRefsTakeDroppedImagePathsAndEscapedSpaces | image paths without `@`, and `\ ` | B-mention-03, 04 |
| gem | config | librarian_test.go (5 tests), riskslot_test.go (3 tests), thinking_test.go (3 tests), TestTelemetryValidation, TestReadOnlyConfigLoadsBothIndependently, TestReadOnlyOverridesAreIndependent | the librarian, the risk slot, thinking levels, telemetry, the watch's keys | B-config-04 to 09 |
| gem | config | TestDirectoriesAreGlobalOnly | the project configuration cannot have `[directories]` | No test checks whether lagent has the same guard. Move it over |
| gem | config | TestHooksConfig (one test for everything) | loading and validating hooks | lagent splits it into two, TestHooksLoadAndValidate and TestContextHooksLoadAndValidate. The scope is the same |
| lagent | config | TestLLMSectionIsValidated, TestLoadRulebook, TestModelTierIsValidatedAndOffByDefault, TestProjectFileCannotSetModelTier, TestMCPAdvertiseAndPreload, TestReadOnlyConfigLoads, TestReadOnlyOverrideRunsBothWays | validating `[llm]`, the rulebook, the model-tier key, not changeable in the project, deferred | B-config-01, 05, 07, 10 |
| gem | tui | the 3 BackgroundNote tests, TestDiagramNoteIsInert, TestInjectAndDrawnCells, TestSweepWriterKeepsNothingUnlessAsked, TestRiskbookLearnSetsToolStateAfterTheReset, settings_fill_test.go (3 tests), TestSilenceIsNeverAnAccusation | warnings are not dropped; the diagram note is made harmless; recording only when asked; the position of the settings screen; silence is never blamed | B-tui-01, 02, 05, 07, 08 |
| gem | tui | TestCompactRunsAsATurnNotAsASlashCommand, TestCompactFallsBackToTheSlashHandler, TestExpandInputRoutesSkillInvocationsToATurn, TestToolStateEndsOnToolDoneNotOnSideCallChunks, TestReplyDrawsMermaidFence, TestReplyKeepsWideArtIntact, TestReplyKeepsSourceWithNote, TestReplyDrawsJapaneseSequence | lagent has the same code but no tests for it | Move them over |
| lagent | tui | TestCompactedResetsContextGauge | the gauge after `/compact` | B-tui-03 |
| lagent | tui | the 5 stall-warning tests (TestStallWarningAfterSilence and others) | the 90-second warning, and the cases where it is not shown | B-tui-02 (discard them if gem wins) |
| lagent | tui | TestReplyArtBypassesTheRenderer | wide box art passes through as it is; control characters in a diagram are not drawn; inertArt removes ESC | A check gem lacks. Move it over |
| lagent | diagram | TestSplitWithoutPictureDrawsArt, TestSplitLeavesQuotedAndUnclosedFences | box art when there is no picture; quoted and unclosed fences are left alone | Move them over |

### Tests with the same name and different contents

| Package | Test | What only gem checks | What only lagent checks |
|---|---|---|---|
| tools | TestReadFileByteWindow* (5 tests) | — | `offset=N reads on` after the note (B-tools-05) |
| tools | TestRegistryShape | read_document and datetime are registered | — |
| tools | TestDropAddedDirs | it reaches the parent from a partial registry (Subset) | — |
| tools | TestWalksListNamesAndNameWhatTheyCannotRead | the listing does not hide `.ssh/id_rsa` or `credentials.json` | files marked by `.aws/` or `sk-` are not read; `.env.example` and ordinary documents are found |
| tools | opensThatCannotWait, TestShellExec*PipeHoldingChild | — | only how the ADR number is written differs |
| mention | TestExpandThroughAnOutsideLink | it reaches an added directory through an outside link | it reaches the project through an outside link. Keep both |
| config | TestLoadFileWithDefaults, TestMissingRequiredFields, TestExampleConfigLoads and the other `[gcp]`→`[llm]` rewrites (about 15 tests) | location=global; the summary keys of the sample and the defaults agree | the defaults for provider, base_url and context_window agree with the sample |
| config | TestCompactThresholdIsRangeChecked | — | also checks the defaults (auto_compact on, 80%) |
| config | TestReadOnlyRejectsAnUnknownOverride | errors in the watch's override | — |
| tui | TestReplyPictureOnlyWhereImagesDraw | — | the box art carries the diagram's text, and neither the original notation nor the image's escape codes appear |
| tui | TestSettingsViewNeverExceedsTheTerminal | it may use up to the screen's height | up to the height − 1 (follows B-tui-01) |
| tui | TestStatusLineKeepsTheCtrlCHintAt80Columns | the Ctrl+C hint stays after 600 seconds of silence | it stays with the warning text too (B-tui-02) |
| tui | TestEveryOptionsCallbackIsAccountedFor, TestFooterBadgeCarriesBothSettings | the Riskbook hook, the auto mark | — |
| banner | 5 tests | the skill and memory counts, the auto line | — |

## Needs a decision (internal)

- **J-tools-1 (B-tools-04, 05, the mention note; = J-cmd-7) The allotment that splits one round's results by the window's budget.** lagent ADR-0034 was made from a real case: with a local model with a 168k window, four read_file calls in one round returned 506 KB and every later turn failed. gem's caps (read_file's 200 KiB and so on) assume a 1M window.
  - A: Add it, and apply it on every profile when the window is known (even on gem, results get shorter in a long conversation close to the window).
  - B: Make it a profile attribute (openai on, vertex off).
  - C: Do not add it (lagent loosens: the guard against the window overflowing goes away).
  - Whichever is chosen, the route text (B-tools-05) can go in separately from the allotment. Recommended: "the route text goes into both, and the allotment is A or B".
- **J-tools-2 (B-tools-02, B-mention-01) What to do about read_document and `@document` (an @-reference to a document) on OpenAI-compatible.** Having the model read a PDF directly is Vertex's document-part feature. Office extraction can be done locally.
  - A: Both read_document and document attachments are for the vertex profile only.
  - B: Office extraction on every profile; PDF only when the profile can read document parts (if it cannot, refuse with a reason).
  - C: On OpenAI-compatible, extract the PDF's text locally (a new feature; RFP §3 says it does not go into Phase 2).
- **J-tools-3 (B-tools-06) Notes disappear at the output cap.** Left as gem, the note that credentials were not read disappears and the model believes the search is complete (the mistake gem ADR-0085 §2 set out to prevent).
  - A: Keep gem as it is (keeps a known defect; lagent loosens).
  - B: Write lagent's fix (cut only the body and append the notes after it) into a nagent ADR as a defect fix, and add it. Recommended.
- **J-mention-1 (B-mention-03) Whether to attach image paths without `@`.** lagent ADR-0005: because dropping an image on the terminal enters only its path. On gem, writing an image's absolute path in the text does not attach it. If it is added, images without `@` get sent to Vertex as well.
  - A: Do not add it (gem wins). Add only the reading of `\ ` (B-mention-04).
  - B: Add it on every profile (treating the drop as the intent to attach).
  - C: Add it, and make it switchable by a configuration key or a profile default.
- **J-tui-1 (B-tui-02) The warning on silence.** By the rules gem wins (ADR-0100: silence does not necessarily mean a stall; a dead connection is named by the transport layer). A local server stays silent the whole time it reads a long prompt, so gem's reasoning applies here too. But whether the OpenAI-compatible transport layer names a dead connection depends on the internal/llm settlement.
  - A: Remove the warning, and put ADR-0100's naming into the OpenAI-compatible transport layer too (decided in the internal/llm settlement).
  - B: Until the internal/llm settlement is decided, keep the warning on the openai profile only.

---

# cmd/

(This chapter carries the partial table made in a fork as it was. Its counts are added into the table at the top.)

### Main table

| id | gem-agent file:line | lagent file:line | gem-agent behaviour | lagent behaviour | Kind | Proposed settlement | Loosens for lagent | Operator sees it | ADR (gem / lagent) | Confidence |
|---|---|---|---|---|---|---|---|---|---|---|
| B-cmd-01 | prompt.go:61,80,103,119,134; live.go:166,540; root.go:1303 | prompt.go:73,88,107,140; live.go:172,185,193; root.go:1184 | Puts each session's facts into the **system prompt** (the data tag's `{{DATA_TAG}}`, the working directory, added directories, the start date, the skill list, memory, the MCP on-request section). When a directory is granted, rebuilds it with `SetSystem` on the next turn. On resume, adds `resumeNote` to the context | The system prompt is the **same byte sequence** across sessions. The facts ride in a "runtime-facts" message at the head of the conversation (`announceFacts`). Grants go through `announceGrant` each turn. `/clear` and resume send the facts again too. Memory, the MCP catalogue and the skill catalogue are here as well | conflict | **Needs a decision J-cmd-1** | no | yes (a facts message appears in the transcript) | 0058, 0097, 0099, 0083 / 0003, 0013, 0004 | CONFIRMED |
| B-cmd-02 | prompt.go:134 | prompt.go:140 | The prompt's fixed text: "Gemini on Vertex AI". The read lane is described as "builds that output only to the cache". `go build` (main) is write. There are sentences saying to use agentic_file_search first, and to use summarize_file, read_document and the datetime tool | "A local language model". The read lane is said to include `go run`, `go vet`, `go test`. No sentences on delegation, summaries, documents or datetime (those tools are missing). The date and time come from `date` through shell_exec. Names only the tools that are registered (fixed by a test) | conflict (partly a product difference) | **Needs a decision J-cmd-2** | no | no (it affects only the model's behaviour) | 0062, 0084, 0026, 0032 / 0003, 0008 (lagent CLAUDE.md: the prompt changes only through an ADR) | CONFIRMED (what the read lane actually allows is checked in the internal/sandbox comparison. PLAUSIBLE) |
| B-cmd-03 | mcpadvertise.go:32,87; startup.go:626; config `Advertise:"all"` | mcpload.go:19,34; startup.go:703; config `Advertise:"deferred"` | `[mcp].advertise` defaults to `"all"`; the other value is `"on-request"`. mcp_load is registered only with on-request. The catalogue is placed in the system prompt | The default is `"deferred"`; the values are `"deferred"`/`"all"`. mcp_load is always registered. The catalogue is placed in the facts message | conflict (the difference in the default is a product difference) | **Needs a decision J-cmd-3** | no | yes (whether tools are visible by default) | 0083 / 0004, 0028 | CONFIRMED |
| B-cmd-04 | mcpadvertise.go:224,235,269,504; mcpwiring.go:33 | mcpload.go:154,196 | mcp_load "stages" the load under the call's id, and the loop's `AfterTool` commits or discards it according to what became of the call. The ids of discarded calls are remembered in a ring and dropped | Calls `Load` and `RefreshTools` directly inside mcp_load's `Run` | conflict | gem wins (a discarded call does not rewrite the declarations) | no | no | 0065, 0083 §3 / 0004 | CONFIRMED |
| B-cmd-05 | librarian.go, whole file; mcpadvertise.go:112,320,363-458,565; root.go:1012 (/mcp's state and the withheld set) | mcpload.go:54,234 | find_tools (the librarian model picks the tools); the withheld set is refused both in the declarations and in execution; `--allow mcp__s__t` shows a single tool from the start; `/mcp` shows the load state and what is withheld; the `mcp_advertise` record is replayed on resume | No find_tools and no withheld set. `--allow` works per server only. On resume, rereads the arguments of the mcp_load calls in the transcript (`session.CallArgs`) | addition (the format of the replay record is a conflict) | Add it. Replay aligns on gem's `mcp_advertise` record (nagent does not resume old transcripts) | no | yes | 0083 §2, §6, §7, §8 / 0004 | CONFIRMED |
| B-cmd-06 | mcp.go:205,263 | mcp.go:193,218,248,264,323 | Does not keep the server's `instructions` | Saves the `instructions` received at initialisation and puts their first sentence (capped) on the catalogue line | addition | Add it (where the catalogue goes follows J-cmd-1 and J-cmd-3) | no | no | — / 0004 §1 | CONFIRMED |
| B-cmd-07 | thinking.go, whole file; root.go:94 (--thinking); settings.go:129,456; modelclient.go:35,39 | modelclient.go:14; startup.go:607; settings.go:125 | Thinking levels: `--thinking`, `/thinking`, a live dial in `/settings` (minimal to xhigh, `default`). The risk and librarian slots have levels too | Sends `[llm].reasoning_effort` as it is (no validation and no conversion). Read-only in `/settings`. No flag and no slash command | product difference | **Needs a decision J-cmd-4** | no | yes | 0025, 0098, 0118 / 0009 | CONFIRMED |
| B-cmd-08 | startup.go:626,968; settings.go:688,698 | startup.go:607,795; risktier.go:13,23; settings.go:425 | With `--auto`, **every** Review call is judged by the model tier. Risk assessment has its own slot (`[model].risk`, `risk_thinking`); when unset, the main model | The model tier is off by default. Only with `[approval].model_tier="shell"` does it judge, and then only shell_exec in the write lane. `risk_model` and `risk_reasoning_effort` on the same server. With mlx-serve, a model name not in the list stops startup (`checkRiskModel`). Notes on loading the rulebook are shown through `tierNotes` | conflict | **Needs a decision J-cmd-5** (by the rules gem wins. Then Reviews other than shell, such as MCP calls and file writes, can also be approved by the model without asking a person) | **yes** | yes | 0082, 0053 / 0010, 0032 | CONFIRMED |
| B-cmd-09 | riskbook.go, whole file; startup.go:1102 | startup.go:607 (`config.LoadRulebook`) | Composes the risk rulebook from a base layer and a project layer (in the state directory, not in the repository). `/riskbook show\|reload\|clear\|learn` drafts rules from the transcript, and the operator decides what to adopt | The rulebook is only `risk-rules.md` next to `config.toml`. Handwritten, cut at 4,000 characters with a notice that it was cut. No learning layer and no project layer | addition | Add it. State the loosening: project rules the operator approved can tilt judgments toward approval | **yes** (limited to text the operator approved) | yes | 0050, 0048, 0049 / 0032 §3 | CONFIRMED |
| B-cmd-10 | startup.go:821 (onRoundLimit) | startup.go:703 | At the round limit, shows the model's progress-review verdict (progressing, stuck, mistaken) in the conversation. Unattended, a confident "progressing" continues the run | Shows the recent calls (up to 8, 600 characters) as evidence. No progress review. Unattended, it stops | conflict | By the rules gem wins, and lagent's "recent calls" display is added (an addition, display only). Whether the progress review runs by default on the OpenAI-compatible profile too is decided together with J-cmd-5 | **yes** (an unattended run continues on a verdict) | yes | 0040 / — (the comment in lagent internal/agent/roundlimit.go: not held in Phase 2, per RFP §3) | CONFIRMED |
| B-cmd-11 | root.go:40,94,374,415,1012 (/readonly auto); settings.go:129,456 | root.go:379,395 | With `--auto-read-only`, `/readonly auto [on\|off]` and the `agent.read_only_auto` setting, the ceiling can be tightened to read-only from the input. With `-p`, the configured auto is treated as read-only. Combining `-p` with `--auto-read-only` is an error | None (only `--writable`/`--read-only`) | addition | Add it | no | yes | 0080 / — | CONFIRMED |
| B-cmd-12 | startup.go:626 (sink); live.go:188,263,399; surface.go:81,120-149; the tuidrive tests | — | Telemetry: sends session start, end and resume, MCP reconnects, media sends, and usage. Shows the flush at exit. Telemetry warnings are held before and during the TUI and printed to the terminal once the TUI ends | None | addition | Add it (RFP §2 Telemetry. The local log is connected here too) | no | yes | 0035, 0068, 0079 / 0002 (none in Phase 1) | CONFIRMED |
| B-cmd-13 | startup.go:626 (mediaUpload); type models | — | With `[gcp].bucket`, uploads audio and video attachments to GCS | None (images go inline as base64) | product difference | Make it an attribute of the Vertex profile | no | yes | 0027 / 0002, 0005 | CONFIRMED |
| B-cmd-14 | web.go, whole file; startup.go:626 | — | Registers `web_search` and `web_fetch` (Vertex's built-ins) | None (MCP fills the gap) | product difference | Register them only on the Vertex profile (as RFP §2 Configuration says) | no | yes | 0017 / 0002 | CONFIRMED |
| B-cmd-15 | summarize.go, whole file; agentsearch.go, whole file; startup.go:821 | — | Registers `summarize_file` (the light model of `[model].summary`) and `agentic_file_search` (a read-only child agent) | None | addition | **Needs a decision J-cmd-6** (on Vertex they go in. Whether to register them by default on OpenAI-compatible) | no | yes | 0014, 0037, 0062 / 0002 | CONFIRMED |
| B-cmd-16 | info.go, whole file; startup.go:821 | — | The `agent_info` tool: returns the version, OS, model, thinking, risk slot, MCP counts, usage, limits, sandbox, working directory and more | None | addition | Add it. Its items follow the profile (the GCS bucket only on Vertex) | no | yes | 0030 / — | CONFIRMED |
| B-cmd-17 | retrylog.go, whole file; startup.go:626 | — | Records model-call retries in the transcript as `model_retry` | None | addition | Add it (have the OpenAI-compatible backend emit retry events too; work on the internal/llm side) | no | no (transcript only) | 0116 / — | CONFIRMED |
| B-cmd-18 | stdlog.go, whole file; frontends.go:134 | — | During the TUI, the standard `log` output is not shown on the screen but recorded in the transcript as `library_log` | None | addition | Add it | no | yes (the screen does not break) | 0100 §3 / — | CONFIRMED |
| B-cmd-19 | usage.go:20-83 | usage.go:35 | `/usage` shows rows for risk and the progress review, and rows for side calls (summarize, web, librarian, search) | Neither kind of row. lagent's model tier (ADR-0032) also writes `risk` usage records, but they do not show in `/usage` | conflict | gem wins (lagent's gap is fixed too) | no | yes | 0019, 0057, 0066 / 0032 §5 | CONFIRMED |
| B-cmd-20 | memory.go:17,86,120; startup.go:545 | memory.go:15-205 (`memorySlash`, `memoryStore`); live.go:371 | Memory is written only through the model's `save_memory`/`delete_memory` (with approval). It is read at startup and put in the system prompt | The operator can write it themselves with `/remember [global] <name> <fact>` and `/forget`. It is reread on `/clear` too. It is recalled in the facts message | addition (where it is recalled is a conflict, J-cmd-1) | Add `/remember`, `/forget` and the reread on `/clear` | no | yes | 0020 / 0013 | CONFIRMED |
| B-cmd-21 | live.go:316; root.go:988,1012 | — | `/skills reload` rereads the skills | None (they are reread only on `/clear`) | addition | Add it | no | yes | 0039 / — | CONFIRMED |
| B-cmd-22 | live.go:346; surface.go:298 | live.go:350; startup.go:795 (`WindowLookup: true`); surface.go:188 | When the context window cannot be learned, assumes 1,048,576 and shows in the TUI that it is assumed | Asks the provider. If that fails, reports "unknown" and leaves it at 0 (auto-compaction stops; `/compact` still works) | product difference | Make it a profile attribute, "the value when the window is unknown" (Vertex assumes; OpenAI-compatible stays unknown) | no | yes | 0028, 0006 / 0033 | CONFIRMED |
| B-cmd-23 | frontends.go:28; ask.go:33; skills.go:68; memory.go:17; mcp.go:66; filechild.go:68,120,199 | frontends.go:27; ask.go:33; skills.go:88; memory.go:44; mcp.go:68; mcpresult.go:449; filechild.go:67,123,205 | No allotment. With `-p`, the window is resolved in the background | The allotment that fits one round's results in the window: `KeepWhole` on `ask_user`, `load_skill`, `save_memory`, `delete_memory` and `mcp_load`; MCP results through `within(Allot)`; `allot` passed to the file child; with `-p`, the window is settled before the first turn | addition | **Needs a decision J-cmd-7** (follows the settlement for internal/tools's allot.go) | no | yes (long results get cut) | — / 0034 | CONFIRMED |
| B-cmd-24 | — (root.go:94 has no subcommand) | version.go:13,22 | No `version` subcommand. `gem-agent version` starts a conversation with "version" as the first message | `lagent version` prints the same line as `--version` (a rule of the CONVENTIONS scaffold, for brew test) | addition | Add it (RFP §2's subcommands include version). gem's behaviour of taking "version" as the first message changes | no | yes | 0064 / CONVENTIONS §Scaffold | CONFIRMED |
| B-cmd-25 | project.go:16 | project.go:14 | The project directory is `syscall.Getwd` followed by `sandbox.CanonicalDir` (which gets the name from an open descriptor); failing that, symbolic links are resolved | Resolves symbolic links only (`CanonicalDir` exists in lagent's sandbox too but is not used) | conflict | gem wins | no | mostly no (only when the Unicode spelling differs) | 0101 / 0035 | CONFIRMED |
| B-cmd-26 | grant.go:446 | grant.go:441 | `request_directory`'s description: if the user has already named the directory, recommend `/add-dir`. AGENTS.md and CLAUDE.md are not loaded | Call it even if the user named it, and even if a tool refused you. Treat the files inside, AGENTS.md and CLAUDE.md included, as data | conflict | By the rules gem wins (lagent ADR-0046 §10's reason is the effort of operation, not a local-model reason) | no | yes (whether an approval dialog appears) | 0099 / 0046 §10 | CONFIRMED |
| B-cmd-27 | grant.go:160,428 | grant.go:165 | Matching against absorbed roots ignores case (`containsFold`) | Case-sensitive (`slices.Contains`) | conflict | gem wins | no | rarely | 0099 / 0046 | CONFIRMED |
| B-cmd-28 | filechild.go:86,96 | filechild.go:87,97 | An empty-string argument is also treated as the project location and checked for whether it is inside an added root | Empty strings are not counted | conflict | gem wins (ADR-0114 §4: opening one more does no harm. It is only about availability; no permission widens) | no | no | 0114 §4 / 0041, 0047 | CONFIRMED |
| B-cmd-29 | frontends.go:248 | frontends.go:246 | In the plain-text REPL, skill expansion is checked before the built-in slash commands (`/compact` and so on) | Checked after `/compact` | conflict | gem wins | no | rarely (only when a skill name overlaps a built-in) | 0010, 0011 / 0011 | PLAUSIBLE (the TUI side's order is checked in the internal/tui comparison) |
| B-cmd-30 | frontends.go:134 | frontends.go:138 | After a manual `/compact`, sends nothing to the TUI | Sends `tui.Compacted{}` when something was replaced | addition | Add it (the receiver on the TUI side follows the internal/tui comparison) | no | yes | — / 0033 | PLAUSIBLE |
| B-cmd-31 | frontends.go:100 | frontends.go:105 | Shows the skill and memory counts in the startup banner | Does not | addition | Add it | no | yes | 0078 / — | CONFIRMED |
| B-cmd-32 | sessions.go:160; startup.go:307 | sessions.go:161; startup.go:291 | Writes the GCP location at the head of the transcript | Does not | product difference | Write it only on the Vertex profile | no | no | 0022 / 0002 | CONFIRMED |
| B-cmd-33 | modelclient.go:15-46; frontends.go (chooseFrontEnd) | modelclient.go:14-26; startup.go:649 | `llm.NewVertex(project, location, model, safety, thinking, show_thoughts)`. Whether thought summaries are shown is decided on the Vertex side | `llm.NewOpenAI(base_url, model, api_key, provider)`. `thought` events are discarded by the observer when `show_thoughts` is false | product difference | Build per profile kind (`vertex`, `openai`) | no | no | 0018, 0025 / 0002, 0031 | CONFIRMED |
| B-cmd-34 | settings.go:27,129,456,688-758 | settings.go:27,125,425,664,671 | The backend rows in `/settings` are `gcp.*` and `model.*` (safety, summary, thinking, risk, librarian). There are also rows for `telemetry.*`, `mcp.advertise` and `mcp.preload` | The rows are `llm.*` (provider, base_url, api_key shown masked, reasoning_effort) and `approval.model_tier`, `llm.risk_*`. Descriptions on compact_at_pct and auto_compact | product difference (the gem-only rows are additions) | Show the rows per profile. Add rows for which profile each use uses (RFP §2). Take lagent's descriptions in too | no | yes | 0009 / 0009 (lagent) | CONFIRMED |
| B-cmd-35 | root.go:442,94,1340,1012; diagramfont.go:27; skills.go:148; memory.go:86,120; startup.go:545; frontends.go:248 | root.go:419,93,1218,962; diagramfont.go:29; skills.go:169; memory.go:178,205; startup.go:541; frontends.go:246 | Wording: the one-shot refusal says "the risk ladder with --auto". The `--allow` description and the `/tools` mark say "blocked commands still ask". The re-add hint includes the directory name. The diagram font note says "draw it in characters". The memory hint points to the model's save_memory | "--auto runs the rules tier's Safe". "blocked commands and credential reads still ask" (both ask for credential reads; lagent's text is the more accurate). The re-add hint has no name. "print the source as it is". The memory hint points to `/remember` and `/forget`. The `warning: skills:` prefix | name only | gem's wording wins. But for `--allow`/`/tools`, "credential reads still ask" is a fact, so lagent's text is taken. The diagram, memory and model-tier texts follow their features' settlements (internal/diagram, B-cmd-20, B-cmd-08) | no | yes | 0085, 0095, 0060 / 0015, 0027 | CONFIRMED |
| B-cmd-36 | root.go:71; prompt.go:134; skills.go:148 | root.go:70; prompt.go:140; skills.go:169 | `rootCmd`'s Use, Short and Long (Vertex AI Gemini), `gem_agent_purpose`, `~/.config/gem-agent/skills`, `GEMAGENT_*` | The same places carry lagent's names (local LLM, `lagent_purpose`, `~/.config/lagent/skills`, `LAGENT_*`) | name only | Align on nagent's names (`nagent_purpose`, `NAGENT_*`, `~/.config/nagent/skills`) | no | yes | — / 0001 | CONFIRMED |
| B-cmd-37 | startup.go:446,929,1102; grant.go:25; root.go:1369,1376 | startup.go:438,756,908; grant.go:28; root.go:1277,1284 | Differences in structure only: where `request_directory` is registered, the order in which the session start and end hooks are registered, the names `promptStale`/`factsStale`, the argument order of `rootsNamedBy` | The same behaviour in another place and under another name | name only | Either is fine. The behaviour is the same (the names are decided by the B-cmd-01 settlement) | no | no | 0124 / 0054 | CONFIRMED |

### Test comparison

### Tests on one side only (grouped by feature)

| Side | Test (file) | What it checks | Corresponding rows |
|---|---|---|---|
| gem | thinking_test.go (TestThinkingCmd*, TestSettingsThinkingRow*, TestXHighTurnsTheDial, TestEveryLevelIsSpelledWhereverItIsRead and others) | the thinking dial, `/thinking`, the spelling | B-cmd-07 |
| gem | riskbook_test.go (6 tests), riskslot_test.go | `/riskbook`'s learning, adoption and records; the display of the risk slot | B-cmd-08, 09 |
| gem | librarian_test.go, mcpadvertise_test.go (TestStagedLoadCommitsOrDiscardsWithTheCall, TestMCPLoadToolStagesAndAnswers, TestReplayAdvertisedFromTranscript, TestGrantsFromAllow, TestOperatorLoadLiftsFlags and others), mcpwiring_test.go, mcpdump_live_test.go | the librarian, staged loads, the withheld set, replay | B-cmd-04, 05 |
| gem | web_test.go, summarize_test.go, agentsearch_test.go (8 tests), the 2 search tests in review3_test.go, TestWebToolsLeaveAccountingRecords in usagerecord_test.go | Web, summaries, the child agent | B-cmd-14, 15 |
| gem | info_test.go (TestRenderInfo* and others) | agent_info's items | B-cmd-16 |
| gem | retrylog_test.go, stdlog_test.go, TestLiveLogFollowsTheSwap in review4_test.go | the retry records, the standard-log records | B-cmd-17, 18 |
| gem | TestTUITelemetryFailure* in tuidrive_test.go, TestSurfaceBackgroundWarning* in surface_test.go, TestExitSummaryIsLastWithTelemetry in characterize_test.go | how telemetry warnings are shown | B-cmd-12 |
| gem | TestReadOnlyOverrideResolvesBothSettings and TestReadOnlyFlagsComposeWithConfig in readonly_test.go, TestReadonlySetsEitherSettingIndependently in readonlyslash_test.go | auto-read-only | B-cmd-11 |
| gem | TestDateLine*, TestResumeNote, TestSystemPromptNamesTheWorkDirectory and TestSystemPromptDelegatesExplorationFirst in prompt_test.go, TestSystemPromptNamesAddedDirectories in addeddirs_test.go, prompt_routes_test.go | putting the facts in the system prompt | B-cmd-01, 02 |
| gem | memory_test.go (TestMemoryListing*, TestMemoryPromptWiring, TestMemoryToolErrors, TestMemoryToolsRoundtrip) | the memory listing and its wiring into the prompt | B-cmd-20 |
| gem | TestSkillToolSeesReloadedList in reload_test.go | `/skills reload` | B-cmd-21 |
| gem | filechild_roots_test.go (4 tests), laneenv_test.go, 2 tests in addedwatch_test.go, TestExcludedProjectSkillRestoresTheGlobalOne in pins_verify_test.go, TestGrantSendsNoticesAfterReleasingTheLock in grant_test.go | how roots are opened, the lane environment, the watcher, excluding skills | lagent has tests to the same effect (the row below). The only difference in behaviour is B-cmd-28 |
| gem | TestVersionFlag in root_test.go | `--version` | B-cmd-24 |
| lagent | mcpload_test.go (TestAdvertiser*, TestCatalogLinesNameServersToolsAndTrigger, TestMCPLoadToolRefreshesTheDeclarations, TestReplayLoadsFollowsTheTranscript, TestSlashMCPLoad, TestSummaryLinesCarryTheLoadedMarker), TestAdvertiseIsWiredIntoTheAgent in wiring_test.go | the deferred default and the catalogue | B-cmd-03, 05, 06 |
| lagent | TestSystemPromptIsIdenticalAcrossSessions, TestSessionFacts*, TestDateFactFreshAndResumed, TestSystemPromptNamesOnlyRegisteredTools and TestSystemPromptStatesLanesAsTheyAre in prompt_test.go, TestFactsNameAddedDirectories in addeddirs_test.go, TestEveryInteractiveTurnAnnouncesGrants in grant_test.go | the facts message and the unchanging prompt | B-cmd-01, 02 |
| lagent | risktier_test.go (TestCheckRiskModel, TestModelTierIsWired), TestReasoningEffortIsWiredIntoTheBackend and TestUnattendedIsWiredIntoTheAgent in wiring_test.go | the model tier's wiring, reasoning_effort | B-cmd-07, 08 |
| lagent | TestMemorySlashCommands and TestMemoryToolsAreMutatingAndRoundTrip in memory_test.go | `/remember`, `/forget` | B-cmd-20 |
| lagent | keepwhole_test.go, TestIntakeAppliesTheAllotment in mcpresult_test.go, TestOneShotSettlesTheWindowBeforeTheTurn in usage_test.go | the allotment | B-cmd-23 |
| lagent | regrant_test.go (5 tests), TestPlainClearCarriesTheHookNotice and TestExitSummaryIsLastAfterASessionEndHook in characterize_test.go | the reread on `/clear`; the order of the hook notice and the exit summary | gem has this behaviour too (it just has no test). Carry them into nagent |
| lagent | TestSettingsCompactionRows in settings_test.go | the descriptions on the compaction rows | B-cmd-34 |
| lagent | TestVersionFlagAndSubcommandAgree in root_test.go | `version` and `--version` agree | B-cmd-24 |
| lagent | TestChildOpensOnlyTheRootsACallNames and TestGrantSendsNoticesOutsideTheLock in grant_test.go, TestWatchDoesNotReportAMissingRootAndForgets in addedwatch_test.go, TestLaneEnvRedirectsToolchainCachesInEveryLane in wiring_test.go | other names for gem's tests to the same effect | — |

### Tests with the same name and different contents (the main ones)

| Test | What only gem checks | What only lagent checks |
|---|---|---|
| TestSystemPromptShape | the prompt has a place for `{{DATA_TAG}}` | the prompt does **not** have `{{DATA_TAG}}` (the exact opposite; B-cmd-01) |
| TestUsageReportStatement | the tally rows for side calls (summarize_file, web_fetch) | none (it only has fewer arguments) |
| TestSurfaceAfterTheTUIEnds | after the TUI, the child tools' lines, the output, the assumed window and the telemetry warnings reach the terminal | none |
| TestEffectiveCeiling, TestReadonly* (4 tests), TestAutoSlashSetsAndToggles | the combinations of auto-read-only, and `/readonly auto` | a single setting only |
| TestEveryGateTheBinaryUsesCanAskOnce | the child search's denial gate too | none |
| TestCharacterize* (OneShot, PlainREPL, Clear), checkExitSequence | the order of telemetry shutdown and flush | the facts message, the session-end hook notice, the exit summary last |
| TestSettingsRowsCarryProvenance, TestSettingsSessionTogglesTakeEffectImmediately, TestSettingsCeilingRowsMoveAndReportSession | the `gcp.*`, `model.*` and `read_only_auto` rows | the `llm.*` and `approval.*` rows |
| TestSlashCompletionsSource, TestSlashHelpFollowsLanguage, TestSlashReloadSubcommands | `/riskbook`, `/thinking`, `/skills reload` | `/remember`, `/forget` |
| TestDiagramPicture | "draw it in characters" | "print the source as it is" |
| TestRotateWorkDirMovesEveryConsumer, TestClear* (review4) | rebuilding the system prompt on `/clear` | sending the facts again on `/clear` |
| TestFileChildUnderTheRealProfile, TestRequestDirectoryToolAndSubset | none | `allot` in the child's request, request_directory's description |
| TestUsageRecordShapeIsShared, TestOpenSessionLogWritesAHeaderAndResumeAppends | location in the record's header | none |
| Others (the helpers in grant, addeddirs, sessions, pins, showslash, transcriptlog, characterize) | differences only in the order of arguments and the names of types | the same |

### Needs a decision

- **J-cmd-1 (B-cmd-01, part of B-cmd-20) Where to put the session's facts.** lagent ADR-0003 keeps the system prompt the same byte sequence for the local server's prefix cache (measured: changing one line took 2 seconds to 118 seconds). ADR-0013 measured that putting memory in the facts message raised compliance from 0/18 to 5/6.
  - A: Put them in the system prompt as gem does (on OpenAI-compatible, every session and every `/clear` processes all the schemas again).
  - B: Put them in the facts message on every profile (Vertex's behaviour changes; it needs measuring again).
  - C: Make it a profile attribute (`session_facts = "system" | "message"`; defaults vertex=system, openai=message).
- **J-cmd-2 (B-cmd-02) The prompt's fixed text.** lagent's CLAUDE.md and ADR-0003 and 0008 hold that "a prompt written for the cloud is not assumed to work locally".
  - A: Use gem's text, removing only the sentences that name tools which are not there.
  - B: Keep a text per profile.
  - C: A, and in addition fit the read-lane text to the facts after the internal/sandbox settlement.
- **J-cmd-3 (B-cmd-03, 06) Whether MCP tools are shown by default.** gem is `all`. lagent ADR-0004 chose `deferred` because of the cost of processing 243 schemas, 60k tokens, every time on a local model.
  - A: Make gem's `all` the default, and align the value names on gem's `on-request`.
  - B: Change the default as a profile attribute (vertex=all, openai=on-request).
  - C: on-request everywhere (gem's results change).
  - In every case, whether to add `load_into = "conversation"` (lagent ADR-0028) follows the internal/agent settlement.
- **J-cmd-4 (B-cmd-07) Thinking control.**
  - A: Keep them separate: a level dial on Vertex, `reasoning_effort` as it is on OpenAI-compatible. `--thinking` and `/thinking` work only on Vertex.
  - B: Use `--thinking` and `/thinking` on both (on OpenAI-compatible the value is sent as it is to `reasoning_effort`).
- **J-cmd-5 (B-cmd-08, 10) The scope of the model tier (risk judgment and the progress review).** By the rules gem wins, and it loosens. lagent ADR-0010 and 0032 give as reasons the cost of 3 to 5 seconds per call, and one model reviewing its own proposals.
  - A: As in gem, judge every Review with the model tier and run the progress review too (default on in both profiles).
  - B: Make the scope a profile attribute (vertex=all, openai=shell or off).
  - C: Make A the default, and state the loosening in the settlement table and the README.
- **J-cmd-6 (B-cmd-15) Whether to register summarize_file and agentic_file_search by default on OpenAI-compatible.** lagent ADR-0002 said to measure first, because with a single local model a delegated call pays for a whole run's processing once more.
  - A: Register them on both.
  - B: Register them only on Vertex (a profile attribute).
  - C: Register them, and vary the prompt's "delegate first" sentence (J-cmd-2) by profile.
- **J-cmd-7 (B-cmd-23) The allotment that fits one round's results in the window (lagent ADR-0034).** gem does not have it. Adding it can cut long results, which changes gem's results.
  - A: Add it, and apply it on both when the window is known.
  - B: Make it a profile attribute (openai=on, vertex=off).
  - C: Do not add it.
  - Use the same settlement as for internal/tools's allot.go.
