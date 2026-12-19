# The independent pre-release verification of moving a conversation to another model (§30): findings and handling (2026-12-19)

> Subject: the commits a4c1c27..24bddac (the record shapes, the agent, the OpenAI-compatible attachment notes, the model choice, the bundle, the resume confirmation and `/model`, the docs)
> Checked against: design §30 (§30.17 and §30.18 included), nagent ADR-0009, RFP addendum L
> Method: one independent verifier. The verifier left the shared working copy unchanged and wrote one probe test in its own copy. The findings were checked in the code and triaged before they were applied; none was applied automatically

One medium, nine low. All ten were taken.

What the verifier checked and found right:

- No closure keeps the startup model (`titleRunFor`, `thinkingSlash`, `agent_info`, `/usage`, `settings.thinking`, `rbRunner`, the `agentic_file_search` child, `find_tools`, the web and summary tools).
- `switchModel`'s order (read → same → ask → build → fit → replace). Every refusal before the replacement leaves the conversation unchanged (apart from finding 9).
- `/clear` after `/model` writes the header with the new assignment, `set` and location.
- In the TUI and in the plain REPL, `/model` is routed before the generic `/` handling.
- The resume confirmation runs under `Reopen`'s lock, before anything is written. A decline and a refusal close the file with nothing appended.
- The length lookup's generation, the destination logic (`SentTo`, `NotSentTo`, unreadable lines, old headers), the worker's children.

## Findings and handling

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium | After `/model` to an OpenAI-compatible server whose length is unknown, the first round waits 15 seconds. `switchModel` has already done the lookup, but `SetModel` puts up a gate that nothing releases | Taken. `/model`'s agent waits for no lookup (`switchModelSpec`). 3f773c2 |
| 2 | low to medium | Ctrl+C during the length lookup still completes the switch. `checkRiskModel` runs on the session's context, which Ctrl+C does not reach | Taken. It stops after the clients are built and after the lookup; the risk check runs on the turn's context. 3f773c2 |
| 3 | low | A level given with `--thinking` is dropped with no notice | Taken. A `--thinking` source counts as a turned level. 3f773c2 |
| 4 | low | A destination confirmed for an old header without `dest` is not recorded, so every resume asks again | Taken. With a confirmed destination, the switch record is written even when the uses are the header's. 3f773c2 |
| 5 | low | The resume's switch record is written before the resume marker (the reverse of §30.4, step 6) | Taken. It is written after the marker (`resumeSwitch.record`). 3f773c2 |
| 6 | low | After a switch, the "follows as input" sentence and the "cannot be sent" note contradict each other about an earlier attachment | Taken. An attachment the model will not receive gets no sentence (`wrapToolMessagesFor`). 592f823 |
| 7 | low | `TestModelSwitchesTheConversation` does not check that the turn reached the new server (the two servers share one script) | Taken. It checks by each request's model name (`calledModel`). 3f773c2 |
| 8 | low | Tests §30.13 requires are missing | Taken. Added: the header after `/clear` and `config.toml`, the web tools on going back, the length refusal, Ctrl+C, the thinking notice, an old header's confirmation and the record order. That a resume's `model.switch` follows `session.start` is held by the code's order, with no end-to-end test (§30.18). In place of `internal/llm/modelswitch_live_test.go`, it was checked on the real machine (realcheck-addendumL-2026-12-19) |
| 9 | low | A failure to register the tools again would leave them half removed | Taken. They are registered on a trial copy first, and a failure refuses before anything is replaced (`trialRegister`). 3f773c2 |
| 10 | low | A resume that compaction cannot fit is told to `/compact` | Taken. It gets its own sentence. 3f773c2 |

## Notes

- In the test for finding 3, the harness's stand-in model started without its use's thinking level. It now starts at the use's level, as the production client does.

## Verification of the calibration (§30.19) (2026-12-19)

> Subject: a771457 (`Fit.FixedOver`) and 5838b2e (the calibration). Checked against: design §30.19 and the last bullet of §30.18. Method as above (the verifier wrote probe tests in its own copy)

Two medium, one low. All three were taken.

| # | Severity | Finding | Handling |
|---|---|---|---|
| 1 | medium | `FitWindow`, which decides whether to switch, gets no 0.1 margin: the mark is set in `SetModel`, so the judgment before it uses the earlier model's ratio as it is | Taken. `FitWindow` always applies the margin, as a judgment for the next model |
| 2 | medium | After a switch to a predicting profile, automatic compaction in the first round starts on the raw estimate (`SetModel` drops the measurement, and `projectedPrompt` returns the raw estimate) | Taken. Without a measurement, `projectedPrompt` returns the calibrated estimate too |
| 3 | low | `FixedOver` adds the summary allowance in other units than `compactionFits`, and names the wrong reason near the line | Taken. It is decided in the same units |

What the verifier checked and found right: how the ratio is taken, division by zero and overflow, no double correction, the gem-agent-style trigger staying on the measurement, the requests the ratio comes from (the empty-answer nudge, retries, the `agentic_file_search` child), how the ratio survives `/clear`, a resume and `SetModel`, data races.
