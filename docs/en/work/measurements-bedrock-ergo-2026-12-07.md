# Measurement: Amazon Ergo on Amazon Bedrock as an OpenAI-compatible destination (2026-12-07)

> A record of pointing `kind = "openai"` of nagent v0.10.0 (the release installed with Homebrew) at Amazon Bedrock's OpenAI-compatible Chat Completions, to see whether it runs on Amazon Ergo 1.0, published on 2026-12-01. Done at the operator's request, with the cost estimated and told before the run (estimate about $0.70, ceiling $3). No code was changed.

## 1. Conclusion

- It connects with configuration alone, and conversation, tool round trips and MCP work. nagent needs no change.
- There were four mismatches (§5). None of them stops it from working.
- The operator did the check in the TUI, and none of its six steps showed a problem (H in §3).

## 2. Conditions

| | |
|---|---|
| Destination | `https://bedrock-runtime.ap-northeast-1.amazonaws.com/openai/v1` |
| Model | `global.amazon.ergo-1.0` (the cross-Region inference profile) |
| Authentication | a short-term Bedrock API key, given with `api_key_file` |
| Run | A to G: `nagent --config <test config> -p "..."`, with `--mcp off` on the runs that do not use MCP. H: the TUI on the same configuration |
| Project | an empty directory made for the test |
| State | A to G: kept apart with `NAGENT_STATE_DIR`. H: left in the operator's usual state |
| How it was read | from the requests and raw replies that `[backend.<name>].trace` keeps |

The configuration:

```toml
[backend.bedrock]
kind = "openai"
provider = "openai"
base_url = "https://bedrock-runtime.ap-northeast-1.amazonaws.com/openai/v1"
api_key_file = "~/.config/nagent/keys/bedrock.key"

[model.main]
name = "global.amazon.ergo-1.0"
context_window = 1000000
```

- `provider = "openai"` and `context_window` are needed together. bedrock-runtime does not implement `GET /models`, so there is nowhere to ask the context length.
- A short-term API key works only in the Region it was made in.
- Before calling Bedrock, nagent was made to send one request each to a stand-in on this machine, to measure the size of the request: 38,584 bytes without MCP, and 114,965 bytes with MCP and the operator's 18 preloaded servers.

## 3. Results

| # | What was looked at | Result |
|---|---|---|
| A | It connects, the answer streams, usage comes back | passed |
| B | Thinking levels | low, medium, high and xhigh passed; minimal and none are a 400 |
| C | Tool round trip (reading only) | passed; one answer carried three calls |
| D | Tool round trip (writing and the shell) | passed |
| E | A long answer | not cut (8,288 output tokens, finish reason `stop`) |
| F | With MCP | passed |
| G | How errors come back | all three are a 400 with a readable message |
| H | The TUI | checked by the operator; no problem in any of the six steps |

### A. It connects

- A 200 came back and the text arrived in deltas.
- The last chunk carried `usage`, with `prompt_tokens`, `completion_tokens`, `completion_tokens_details.reasoning_tokens` and `prompt_tokens_details.cached_tokens`. It also carries `prompt_tokens_details.cache_write_tokens`, a field nagent does not read (§5.3).
- The delta's fields were only `role`, `content`, `refusal` and `tool_calls`. The reasoning text arrives neither as `reasoning_content` nor as `reasoning` (§5.2).
- nagent's own usage record agreed with the trace (input, output, thoughts, cached).

### B. Thinking levels

The same mental-arithmetic question, once per level. Every answer was correct.

| Level | Result | Reasoning tokens |
|---|---|---|
| low | passed | 94 |
| medium | passed | 123 |
| high | passed | 84 |
| xhigh | passed | 169 |
| minimal | 400 | — |
| none | 400 | — |

- With one run each, nothing can be said about how the level relates to the amount of reasoning.
- The 400's message names the values it accepts (low, medium, high, xhigh, max). nagent shows it to the operator as it is.
- With no thinking level given, `reasoning_effort` is not sent and the model runs on its own default. Which level that default is cannot be told from this measurement.

### C and D. Tool round trips

- The calls were assembled from their deltas, and every argument was valid JSON.
- The tool results paired by id, and the next request passed.
- In C, after the listing, one answer carried three `read_file` calls. The request that returned the three results passed too.
- In D, `nagent_purpose` was filled in on `write_file` and `shell_exec`. The shell call declared the read lane.

### E. A long answer

- An essay of about 12,000 Japanese characters was asked for. The output was 8,288 tokens (1,416 of them reasoning), the text was 10,672 characters, and it reached the last line that was asked for.
- nagent sends no output limit. Bedrock's default limit is at least above 8,288 tokens. The `max_completion_tokens=8192` in the model card's sample is not the default value.

### F. With MCP

- The input was 26,128 tokens. The model did not go through `mcp_load`; it called a preloaded server's tool directly with `mcp_call`.
- On the second request, 26,124 tokens were read from the cache.

### G. How errors come back

| What was sent | What came back |
|---|---|
| Model name `amazon.ergo-1.0` | 400. It says the model cannot be invoked on demand, and to use the ID of an inference profile |
| Model name `us.amazon.ergo-1.0` (from Tokyo) | 400. It says only that the model identifier is invalid |
| One image attached | 400. It says the model does not take images |

The `us.` profile can be called only from the US Regions. That message does not say the Region is the cause.

### H. The TUI

The operator opened the TUI on the same configuration and checked it. These were the six steps, and the operator reported no problem in any of them.

1. Ask a short question, and see the text stream.
2. Change to `/thinking high` and ask one more.
3. Open `/usage`, and see that the tokens are not 0.
4. Ask for a longer answer and stop it partway with Esc.
5. Have it write one file, and see the approval prompt appear and the file written on approval.
6. In `/settings`, see that each use's model is Ergo.

What the trace showed:

- Six requests in two sessions. All were answered, and there was no 429.
- A TUI request was 121,143 bytes with 28 tool declarations, and its input was about 27,500 tokens: a little larger than the `-p` run with MCP (22 declarations, about 26,100 tokens).
- The requests after `/thinking high` carried `high` in `reasoning_effort`.
- The reasoning text was not in the deltas on the TUI runs either (§5.2).

## 4. Usage and cost

| | |
|---|---|
| Requests | 33 (27 in A to G, 6 in H) |
| of which answered | 22 |
| of which 429 | 6 |
| of which 400 (as expected) | 5 |
| Input | 342,235 tokens (189,670 read from the cache, 152,477 written to the cache) |
| Output | 12,255 tokens (4,224 of them reasoning) |
| Cost | about $0.23 |

- The rates, per million tokens, are input $1.00, output $3.00, cache read $0.03 and cache write $1.25 (the model card's Global figures).
- The tokens written to the cache were counted at $1.25. Whether that rate applies to a cache write nobody asked for cannot be read from the model card. At $1.00 it comes to about $0.20. This was not checked against a bill.

## 5. Mismatches

### 5.1 The thinking level `max` cannot be chosen

Ergo takes low, medium, high, xhigh and max. nagent takes none, minimal, low, medium, high and xhigh, and `--thinking max` is refused as a configuration error before anything is sent. The other way round, the none and minimal that nagent offers are refused by Ergo with a 400. Versions after v0.10.0 take `max` on kind=openai (design §21.3). That such a version sends `max` and is answered was checked on 2026-12-08 (design §21.13).

### 5.2 The reasoning text does not arrive

The reasoning tokens are counted, and show in `/usage` (not in the footer; the first version said "in the footer and in `/usage`", which was wrong, and was corrected on 2026-12-07). The reasoning text did not come in the Chat Completions deltas, on the `-p` runs or on the TUI runs. There is no text for the thinking display to show. The model card lists "summarized reasoning" among the supported features. Whether there is a way to receive it over Chat Completions was not looked into.

### 5.3 Tokens written to the cache are not recorded

The reply's `usage` has `prompt_tokens_details.cache_write_tokens`. nagent's usage record has no such field.

- The first request of a session wrote almost all of its input to the cache (about 8,600 tokens without MCP, about 26,100 with it).
- From the second request of the same session on, that was read from the cache.
- Between `-p` runs started separately, it was never read. Even in B, which sent the same question four times, the input token count differed from run to run, 8,607 to 8,621.

If a cache write is charged at a higher rate, a cost worked out from nagent's record comes out lower by that much.

The caching conditions the documents give (Bedrock's prompt-caching page, read on 2026-12-07) are these. They agree with what was observed: nothing was read across separately started runs.

- The minimum is 1,024 tokens. An entry is kept for 30 minutes.
- The cache entry is stored on the server that processed the request, and only a request the same server receives can read it.

Versions after v0.10.0 record this field as `cache_write` (design §21.4). The records of this measurement do not have it. That the record agrees with the trace on such a version was checked on 2026-12-08 (design §21.13).

### 5.4 The startup note treats the destination as a local model

When the risk evaluation runs on a `kind = "openai"` destination, the startup note says that local models have been measured approving MCP writes they should not have. A model on Bedrock is not local, and it was not a subject of that measurement. The command's description also names only LM Studio, mlx-serve and Ollama as OpenAI-compatible destinations.

That `web_search` and `web_fetch` are registered only on `kind = "vertex"` is as designed. With MCP, brave-search and web-fetch stood in for them and the note did not appear.

## 6. What could not be told, and what was not measured

- **Why the 429s**: 6 of the 33 requests came back as a 429 (`rate_limit_exceeded`). Each was a first attempt on the `-p` runs sent one after another, and each passed when nagent sent it again 0.4 to 0.8 seconds later. The only quota Service Quotas lists for this model is 10 million tokens per minute, and less than 2% of that was used. Which limit was hit is not known. That nagent's retry gets past a 429 was confirmed by this.
- **The quality of the risk evaluation**: whether Ergo refuses the writes it should refuse. What was seen here is only that the tool round trip works.
- **The resident worker**.
- **Compaction in a long conversation**.
- **The `us.` profile, and other Regions**.
