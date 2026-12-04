# Findings of the pre-release independent verification of v0.9.0 (development telemetry: the prompt's composition, why the cache missed, how long each call took) and how they were handled (2026-12-04)

> Target: the changes after v0.8.0. Design §19 (RFP addendum D, approved at 8ca76b0) and its implementation (bd53f78 to 1353b87)
> Checked against: the code, the approved design §19, RFP addendum D
> How: two independent verifications (ADR-029). The first read the whole diff with two reviewers (the code, and the reader-facing text); the second read the first round's fixes (e20991e to b2a0d75) with one. Findings were checked and triaged, not applied as they came

## Round 1 (8ca76b0 to 1353b87, two reviewers, one high)

### The code

`go vet` and `go test -race` passed on the packages touched. The prefix and conversation tracking, every recomposition path naming its cause, the times on every usage writer, the content rules of §19.9 and the harness's safety (nothing without `-yes`, only its own directory removed, the children's environment, no `worker` or launchd) were as designed, apart from the findings.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium | `/compact` then `/clear` before anything is sent: the next session's first call says `history_cause` `compaction`, because a clear kept a cause held from before it | Fixed (e20991e): a clear or a resume replaces the held cause. Test added; it fails without the fix |
| 2 | medium (tests) | The leak test scanned `model.usage` events the agent never emits, so that half checked nothing; §19.9 also names the local log line and the OTLP attributes. `TestFirstAndFollowingMainCalls` counted `model.usage` and discarded the count | Fixed (44eea8c): a real sink with a local log and an OTLP test receiver, fed through `OnUsage` as cmd does; the test asserts the markers reached the request and that each destination saw what it checked. Four leak mutants fail. The discarded count was removed |
| 3 | low to medium (tests) | No test that the main call's `model.usage` (the startup `OnUsage` closure) carries the new attributes, nor that the operator's `/mcp load` under on-request writes `mcp_load` with the prefix `same` | Fixed (ca1a929): the closure became `liveSession.mainUsage` and is tested, with a check that the agent is wired to it; the `/mcp load` test added. Five mutants fail |
| 4 | low | The bench killed a child over `-timeout` or at an interrupt (SIGKILL), so it could not remove its probe files or stop its MCP servers; after an interrupt agent-report ran on the cancelled context and failed; an empty usage file was made in the real state root even with nothing spent | Fixed (49619f7): SIGINT, killed five seconds later; the report runs with a bound of its own; the usage file is opened at the first record. Design §19.8 says so. Three mutants fail |
| 5 | low | The tally groups per binary and keys times by call source, where §19.8 says per version and per purpose; copied records carry their copy time | The design was brought to the code (155d212): two builds can carry the same version string, and `purpose` names the backend, not the call. The copy time is stated in §19.8 (49619f7) |

### The reader-facing text

The field names, the part list, which calls have no first chunk, and the `/mcp` sizes being on screen only matched the code; the en and ja texts matched each other.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | high | The manual said the records and the audit log hold no server names. As a general claim it is false (`tool.call` names MCP tools) | Fixed (b2a0d75): the sizes are written to neither |
| 2 | medium | The composition's timing was given as after a system prompt rebuild only; it also follows a declarations-only rebuild, `/clear` and resuming | Fixed (b2a0d75; manual, CHANGELOG) |
| 3 | medium | `history` read as "whether the conversation changed", which is always true; the READMEs compared with the previous model call, not the previous main call | Fixed (b2a0d75) |
| 4 | medium | The file-search agent's times: its summed record is in the session record only and has none; its calls are in the audit log only, with theirs | Fixed (b2a0d75; the manual's table and session-record paragraph, CHANGELOG) |
| 5 | medium | The bench's token estimate multiplied by `-max-calls` only, below the worst case the line above states, and did not say the uncounted calls are extra | Fixed (72716b9): both figures, and the extra spend said |
| 6 | low | `/mcp`'s "list line" did not say which list; "1 tools" | Fixed (e50d47a; the inventory lines and the settings panel after round 2, 6c9d2a2). The system prompt's server line keeps "(1 tools)": it is prefix text, and changing it changes what is sent |
| 7 | low | README.md left out the times | Fixed (b2a0d75) |
| 8 | low | The composition row did not name `prefix`, `system_bytes` or `other`, and "the how-to-call sentence" was not explained | Fixed (b2a0d75) |
| 9 | low | `since_prev_ms` is measured from the previous call's end | Fixed (b2a0d75) |
| 10 | low | The bench's run count had an unlabelled factor | Fixed (72716b9) |

## Round 2 (e20991e to b2a0d75, one reviewer, no high or medium)

`go vet ./...` and `go test ./...` passed. Each of round 1's fixes did what its commit says; reverting the `forget` fix made its test fail. The leak test covers the four places §19.9 names and cannot pass on nothing. The `mainUsage` refactor changes no behaviour. `cmd.Process` cannot be nil in the bench's `Cancel`. The en and ja texts agree and match the code.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | low | A terminal's Ctrl-C reaches the child (same process group) as well as the bench's SIGINT: two steps of nagent's interrupt ladder at once, and a second press ends it without closing its session | Fixed (2e6e270): the child runs in a process group of its own. Tested; the mutant fails |
| 2 | low | A second interrupt or SIGTERM to the bench is not acted on for up to five seconds plus a minute | Stated as a bound (2e6e270; design §19.8, the tool's doc). A second Ctrl-C at a terminal still ends agent-report, which shares the bench's group |
| 3 | low | The timeout test gave the fake child 300 ms, which a loaded machine could miss | Fixed (2e6e270): the fake is ready for SIGINT first, and the limit is one second |
| 4 | low | Design §19.8's estimate did not have the worst case added in round 1 | Fixed (2e6e270) |
| 5 | low | The manual gave `history_cause` as why the conversation was rewritten; it also names why it started anew | Fixed (cb67dfb) |
| 6 | nit | `since_prev_ms` is absent whenever the conversation starts anew, not only on the first call | Fixed (cb67dfb) |
| 7 | nit | A copied record can lag its call by `-timeout` and the five-second grace | Fixed (2e6e270) |
| 8 | nit | The leak test's comment named the old closure | Fixed (cb67dfb) |
| 9 | nit | The `/mcp` inventory line still said "(1 tools)" | Fixed (6c9d2a2), as round 1's text finding 6 records |

## Fixed after round 2 (not independently verified)

The fixes of round 2's findings (2e6e270, 6c9d2a2, cb67dfb) were checked by the one who made them, the process group by mutation; no third verification was run.

## On the real machine

The harness was run once on the development machine with a local model set (design §19.13's first check): 12 runs, none failed; v0.8.0 wrote none of the new records, the new build wrote 6 compositions, and the 25 usage records copied matched agent-report's count. Its second check was made after the release, on an ordinary interactive session of the released v0.9.0 (installed through the tap, a hosted model set, one exchange): the transcript holds one `prompt_composition` (`causes` `start`, `prefix` `first`) whose nine parts sum to its `system_bytes` (87,999 bytes, `other` 0); the main call's `usage` holds `prefix`, `history` and `history_cause` (`first`, `first`, `start`) and its times; the risk evaluation's holds its times and none of the main-call words. The local audit log holds the same values as `prompt.composition` and two `model.usage` events. With one exchange, `kept`, `same` and `since_prev_ms` were not seen there; the harness's runs and the tests cover them.
