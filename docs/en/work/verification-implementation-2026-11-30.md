# Findings and handling of the independent verification of nagent's implementation (2026-11-30, development plan step 11)

> Translated from the Japanese original ([verification-implementation-2026-11-30.ja.md](../../ja/work/verification-implementation-2026-11-30.ja.md)), which is the record.

> Scope: nagent's diff from the point gem-agent 97eb24f was moved over (2e89134) to f950897 (about 6,300 lines of product code)
> Checked against: the detailed design, the architecture, the RFP and the settlement tables (docs/ja/work/appendix/settlement-*.ja.md; English in docs/en/work/appendix/). For the wording, the standards from recorded lessons (runtime text says only facts and the next command to type, shows no design references, says the same thing in English and Japanese, reads naturally with the sample values, and calls itself nagent)
> How it was run: the first pass was split into four areas, with one independent verifier for each (A backends, B the agent loop, C import and telemetry, D operator-facing text). The second pass had one verifier over the diff of the fixes only (from f950897). Each stops after one pass (CONVENTIONS §Verify with an independent pass, ADR-029)
> Handling: 34 findings. 33 fixed, and 1 added to the design by the operator's decision (A7). There were no high findings

## First pass

| # | Severity | Finding | Handling |
|---|---|---|---|
| A1 | medium | Retries of the slots placed on a profile other than main's (risk, summary, librarian) are not recorded in the transcript | Fixed (dedbbae). Recording is attached each time a slot on another profile is made |
| A2, C3 | medium | For a configuration in which the old runtime took project or the model name from environment variables, import copies none of config.toml | Fixed (5994c43). If only that value is missing, the file is copied without it, and a list says what to write and which variable to set. Written in the configuration reference |
| A3 | low | A call whose arguments are `null` does not become ArgsError, and the tool runs on its defaults (from lagent) | Fixed (2b1f12c). Issue draft for lagent |
| A4 | low | There is no cap on how much of an OpenAI-compatible server's response is buffered (from lagent) | Fixed (2b1f12c). It stops at 64 MiB. Issue draft for lagent |
| A5 | low | Writing an item of the other kind with an empty value passes | Fixed (7c0846a). It is judged by whether the item was written, not by its value |
| A6 | low | In /settings's thinking line, `none` cannot be chosen for a kind=openai main. `--thinking`'s help does not have it either | Fixed (d2b46eb) |
| A7 | low | The identity sentence of the system prompt changes with kind, but the design does not say so | Kept by the operator's decision, and written into detailed design §3.3 (ca508c2) |
| A8 | low (PLAUSIBLE) | Two kind=openai profiles writing to the same trace directory can overwrite each other's files | Fixed (2b1f12c). One sequence number for the whole process, and existing files are never written. lagent derives its clients and shares the number, so it is not affected |
| B1 | low | The one-line nudge after an empty response rides every remaining round of the turn (from lagent) | Fixed (540791a). Issue draft for lagent |
| B2 | low | In the librarian's catalogue, MCP tool parameter names are not folded onto one line (gem-agent has it too) | Fixed (ce394fe). Issue draft for gem-agent |
| B3 | low | In "recent calls" on the round-limit confirmation screen, a command containing newlines can add lines (from lagent) | Fixed (ce394fe). Issue draft for lagent |
| B4 | low | MissingAttachmentKind's comment says the opposite of the code | Fixed (540791a) |
| C1 | medium | Failing to create a single outward telemetry destination stops even the local log | Fixed (bd309f1). Each destination is created on its own; only those that cannot be created are stopped, with one notice |
| C2 | medium | `model.usage` is emitted only for main's rounds | Fixed (1d3dec2). The transcript writer reports each time it writes a usage record, and the usage is emitted less the main and file-search shares already emitted per round |
| C4 | low | The local log's daily cap holds only per process | Fixed (bd309f1). The file's size is read before writing |
| C5 | low | A half-built destination is left behind on the failure path, not cleaned up | Gone with C1's rework (bd309f1) |
| C6 | low | Snapshots that cannot be read or are over the cap, and directories that cannot be read, are not copied and do not appear in the list | Fixed (5994c43) |
| C7 | low | `import --project` opens a file before checking its type, so it hangs on a FIFO | Fixed (5994c43) |
| C8 | low (PLAUSIBLE) | It cannot write on a file system without hard links | Fixed (5994c43). If it cannot link, it switches to exclusive creation. Neither way writes over an existing file |
| C9 | low | It does not check that the content of the old state directory's marker is an absolute path | Fixed (5994c43) |
| C10 | low | A skill file that became a link after the plan is written as an empty file | Fixed (5994c43). That skill is not copied |
| D1 | high (a premise of the verification) | `make labels` reads only cmd and internal/agent, so the text of import, configuration, uses and telemetry is not in the list | Fixed (d034552). It grew from 808 entries to 922 |
| D2 | medium | Lines of the `import --project` list carry ADR numbers | Fixed (5994c43) |
| D3 | medium | The startup notice when both old files exist recommends a command that does not work as it stands | Fixed (5994c43) |
| D4 | medium | The startup display in the text list has no line for uses | Fixed (d034552) |
| D5 | low | With the text list's sample values, many lines cannot be read | Fixed (d034552). Instead of sample words, a visible marker (‹…›) is inserted |
| D6 | low | `import`'s Usage line makes the runtime's name look required | Fixed (331ca17) |
| D7 | low | `import --help` does not say that a second import appends to config.toml | Fixed (331ca17) |
| D8 | low | The Japanese manual quotes the English exit notice | Fixed (61f19a7) |
| D9 | low | The memory line's "or /clear on" reads as a command | Fixed (61f19a7) |
| D10 | low | The read-only ceiling sentence differs between English and Japanese. The English operating guidance lacks "direct" (from gem-agent) | Fixed (61f19a7) |
| D11 | low | The notice when trust is declined does not say what to fix (from gem-agent) | Fixed (61f19a7) |
| D12 | low | The model-facing lane note does not name some of the protected files (.gem-agent.toml, AGENT.md, GEMINI.md) | Fixed (ce75231). Regenerating the reference was added in cc4023e (at ce75231 a test was failing) |

Each fixed finding got a test that fails with the fix removed, and removing the fix was confirmed to make it fail (except the five wording findings, D5 and D8–D11).

## Second pass (the diff of the fixes only, f950897..5a27507)

No high findings; 8 findings. Verification stops here (a third pass needs the maintainer's agreement).

| # | Severity | Finding | Handling |
|---|---|---|---|
| N1 | medium | A2's fix covers only the first import. On a second import (gem-agent after lagent), a configuration that relies on environment variables for project gets none of `[backend.gemini]` copied. The environment variable that the startup error recommends does not work for a profile other than main either | Fixed. On a second import, the list shows the lines to add, with project written in. For a profile other than main, the startup error does not recommend the environment variable and says "write it in the file" |
| N2 | medium | If the local log cannot be opened, the outward destinations stop too (the reverse of C1) | Fixed. The local log too, if it cannot be opened, is stopped alone, with one notice |
| N3 | low | A skill file replaced after the plan with a link to a regular file is followed and copied (a gap in C10's fix; the test used a link with no target) | Fixed. It is checked with Lstat before copying. A test with a link that has a target was added |
| N4 | low | C7's fix made a `.gem-agent.toml` that is a link inside the project refused (a regression). There is also room for it to be swapped for a FIFO between Lstat and Open | Fixed. It uses Stat (which follows links inside the root) and opens with O_NONBLOCK |
| N5 | low (PLAUSIBLE) | Trace names are unique only within a process; when two nagents write to the same directory, the later call can fail on O_EXCL | Fixed. The process ID goes into the name |
| N6 | low | `/thinking`'s usage display does not list `none` (a gap in A6) | Fixed (English and Japanese) |
| N7 | low | Even when the marker's content is invalid, it says "no marker" | Fixed. It says "missing, or does not hold an absolute path" |
| N8 | low | Usage events (the side calls' share) are emitted only when there is a transcript. This is out of step with CHANGELOG's "every call" | Not taken (a transcript being unavailable is the degraded state in which startup warns and carries on). CHANGELOG was corrected to "the calls the transcript records" |

Issues upstream: four to lagent (A3 is lagent#4, A4 is lagent#5, B1 is lagent#6, B3 is lagent#7) and one to gem-agent (B2 is gem-agent#8). Filed on 2026-11-30, after the operator had checked the wording. The drafts are under "Found in step 11" in `issues/README.md`.
