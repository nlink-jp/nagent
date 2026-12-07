# Findings of the independent verification before release, and what was done with them: the implementation of design §21, a kind=openai destination that is not on this machine (2026-12-07)

> Subject: the implementation of design §21 (3fad2c9 to 4cce1c6) and its fixes (d65198a to 76505ed)
> Held against: the code, the approved design §21, the measurement record (`measurements-bedrock-ergo-2026-12-07`), the record of the design's verification (`verification-openai-hosted-design-2026-12-07`)
> How: two independent verification passes (ADR-029). The first, one verifier over the whole diff; the second, one verifier over the first pass's fixes (d65198a, 4999244, 588d525). A verifier only reads, and applied mutations to a copy outside the repository. Each finding was checked against the code and sorted; none was applied as it came
> The check on a real destination (design §21.8): done after the verification, on 2026-12-08. All three points held (design §21.13)

## First pass (3fad2c9 to 4cce1c6, one verifier, high 0, medium 3, low 7)

`go vet` and `go test` passed. No path was found where a token count is dropped, changed, counted twice or written under another key. Every place that takes a thinking word (`[model.*]`, model sets, `--thinking`, `/thinking`, the /settings row, `NAGENT_REASONING_EFFORT`, `nagent import`) was as designed on each kind. The note's sentences matched design §21.2 character for character. Every statement of §21.12 matched the code.

| # | Weight | Finding | What was done |
|---|---|---|---|
| 1 | medium (test) | The test that reads the source (`TestTokenCountsAreCopiedInOnePlaceEach`) sees only a keyed literal and `+=` between fields of the same name. The verifier wrote three of the seven places back as copies by hand (main's running total in the shape it had before) and no test failed | Fixed (4999244): it sees every assignment to a field that has a token field's name, a literal by position, an alias, the package level and `main.go`. `TestHandCopiesSeesEveryShape` checks each shape. Putting the three shapes back fails |
| 2 | medium | Manual 15.17 says that without `context_window` "the window stays unknown". The code refuses to start (and 15.2 says so) | Fixed (588d525) |
| 3 | medium to low | Two rows of the manual's appendix (`--thinking`, `/thinking`) name only `none` as the kind=openai word | Fixed (588d525): `max` added |
| 4 | low | The documents and comments say outright that the servers on this machine do not return the count. Only Bedrock was measured | Fixed (588d525): "a server that does not return the count", as design §21.4 says |
| 5 | low | `AGENTS.md`: it says "three functions" and names four. `sideUsage` is missing. It says the readers of a thinking word read `config.ThinkingLevels()` (they read `backend.ThinkingWords(kind)`) | Fixed (588d525; the bullet on counts in 4999244) |
| 6 | low | The remark "change thinking too" appears when nothing is written in the risk use. That evaluation runs at main's level, but a `[model.risk]` written to point at Vertex does not take the level over. It was there from `none` | Fixed (d65198a): it appears only when the word is written in the risk use. A test holds that the settings written as the note advises start. Removing the condition fails |
| 7 | low (test) | Design §21.7 asks for each of the four places to be checked from a stand-in that returns a non-zero count. The side call was given counts put together by hand | Fixed (4999244): `summarize_file` is checked from an answer with a non-zero count to the record. Dropping the count from the copy fails |
| 8 | low (test) | `TestResponseUsageCarriesEveryTokenCount` checks that a count arrives, not which field it arrives in | Fixed (4999244): it checks the field of the matching name. All 21 swaps of two counts fail (applied by the second pass) |
| 9 | low | Two tools under `tools/work` (`mcpgroup-pick`, `intakemeasure`) put records together by hand, and so write a `"cache_write":0` they did not measure into the real usage record | Unchanged: design §21.4 leaves them as tools whose tables are finished. `tool_prompt` is treated the same way. The operator is told |
| 10 | low | The sample configuration says thought tokens show in the footer. The footer has input, output and cached only (an older error) | Fixed (588d525) |

## Second pass (d65198a to 588d525, one verifier, low 5)

`go vet` and `go test` passed. The three fixes did what their commit messages and design §21.12 say. The ten findings of the first pass were all fixed, 9 excepted. For the remark, no configuration was found where pointing at Vertex fails the start and the remark is missing, nor one where it appears with nothing to change.

| # | Weight | Finding | What was done |
|---|---|---|---|
| 1 | low | The test's comment and design §21.12 say the first pass put three places back into "their old shapes". Only main's running total was in its old shape; the other two were assignments (an error the fixes brought in) | Fixed (76505ed) |
| 2 | low | There are shapes the source-reading test still does not see (a `llm.Response` put together again, an alias made on the spot, two levels left out, a write through a pointer and others). None is in the code today. The design says "a string" where the code exempts a string literal only | No shape added: this is the limit of a test that reads syntax only, and none is in the code. Design §21.12 lists what it does not see (76505ed), and says "a string literal" and "one level deep" |
| 3 | low (test) | Three branches are held by no case of `TestHandCopiesSeesEveryShape` (the guard for a tuple assigned from one call, counting an element that names its type once, the comparison of the import path) | Fixed (76505ed): three cases added. Removing each branch fails |
| 4 | low | "Vertex AI does not return it" rests on the code and the SDK's type, not on a measurement | Sentence unchanged: the usage type of the pinned SDK has no such field. The ground is written in design §21.12 (76505ed) |
| 5 | low | Under a model set (a worker's child), the table the word is written in is `[models.<set>.risk]`, and the note says `[model.risk]`. The note's sentence said so before this change | Unchanged: design §21.2 fixes the note's sentence character by character. Changing it is a design change, so the operator decides |

## What remains

- **The check on a real destination** (design §21.8): done on 2026-12-08, and all three points held (that `--thinking max` is accepted, that over two requests of one session `cache_write`, `cached` and the `/usage` line agree with the trace, and the startup note's sentence). The result is design §21.13. Nothing remains of it.
- **For the operator to decide**: finding 5 of the second pass (the table's name under a model set).
