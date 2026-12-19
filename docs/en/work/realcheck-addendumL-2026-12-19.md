# Moving a conversation to another model, checked on the real machine (design §30.15, 2026-12-19)

> Subject: the development build at e969c6a (`v0.18.1-20-ge969c6a`); the fix that followed the checks is a771457
> Endpoints: kind=vertex (main gemini-4-neon, thinking xhigh; in another file gemini-helium, thinking low) and kind=openai on LM Studio (google/gemma-4-26b-a4b, reloaded at context lengths 32768, 65536 and 36864)
> Method: on the development machine, the TUI ran inside tmux and conversed in a small work project. The operator's configuration was not changed: a copy was used with `--config` (the state directory stayed the default, so the cost shows in gem-usage-lens). Cost, with the operator's consent: about $0.86 (estimate $2–3, cap $3)

## Results

| What to check (§30.15) | Result |
|---|---|
| Gemini to Gemini mid-session (neon → helium) | The same destination, so it switched without asking, and the footer changed. helium answered from the earlier tool result |
| Gemini to local mid-session | The destination question appeared. "Do not switch" changed nothing; "Switch" moved it. The local model answered from the earlier tool result. `/usage` joined main's models as `gemini-4-neon → gemini-helium → google/gemma-4-26b-a4b` |
| Resuming from local onto Gemini | `-c` resumed without asking and said it goes on with gemini-4-neon (it was on google/gemma-4-26b-a4b). neon took the history, local turns without thought signatures included. `nagent sessions` showed the latest model with `*`. The records ran header → `model_switch` (switch) ×2 → `resumed` → `model_switch` (resume) |
| Resuming from Gemini onto local | `[y/N]` was asked at the terminal. Enter stopped with nothing sent, and the transcript was unchanged to the byte. `y` resumed it, and the local model answered from the earlier tool result |
| Going on locally with a conversation that read a PDF on Vertex (§30.10) | The request did not fail, and the answer came from the earlier one. In the request LM Studio received (`lms log stream`), the tool result's note had no name and only a MIME type, and there was no "follows as input" sentence (as 592f823 fixed) |
| A long conversation moved to a shorter model is compacted before the first round | With `--mcp off` at 36864, `/model` switched at 81%, and the next turn compacted first ("7 summarised, 6 kept") and then answered (down to 39%) |
| Refused where the fixed part alone is over the new length | Moving a session with many MCP declarations to the local model at 32768 was refused as "the fixed part alone takes 134%" |
| The signatures of text and thought parts | A conversation in which neon (xhigh) thought for 6,023 tokens and called a tool once was moved to helium and back to neon. No request failed, and there was no `model_retry` and no `remote_fault` |
| A `gs://` attachment moved to another project's Vertex (§30.16) | Not done: there is no second project to use |

## Notes

- **The refusal named the wrong reason (fixed)**. With `--mcp off` at 36864, a conversation of only six messages is rightly refused: too few older turns to summarise (the latest are kept as they are). The message put it down to the fixed part ("the fixed part alone takes 53%"). The agent now reports whether the fixed part alone is over (`Fit.FixedOver`), and otherwise the message names the latest turns (a771457).
- **The fit estimate runs about 1.35–1.41 times the measurement**. `bytesPerToken = 3` is the deliberately conservative estimate carried over from gem-agent for automatic compaction, where it only compacts a little early. In the switch's judgment it works toward refusing switches that would fit. With many MCP declarations the fixed part was estimated at 43.9k and measured at 32.4k (on Vertex and on LM Studio alike); with `--mcp off`, estimated 19.7k and measured 14.0k (LM Studio). A switch to the local model at 65536 was refused as "the fixed part alone takes 67%" by the estimate, while at the measured 50% compaction would have made it fit. On the operator's decision, the estimate is now corrected by the ratio of the last request's count to its estimate (design §30.19, 5838b2e). After that, moving a session with many MCP declarations to a local model at 40000 was refused at "108%" before any measurement and went through after one turn.
- The first attempt ran on a build from before the fixes (the `dist/nagent` that `make check` built before the last commits). It was stopped when noticed and redone after rebuilding; it is not in the results.
