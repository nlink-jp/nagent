# Measurements for addendum J (2026-12-12)

> The record of RFP addendum J (J.4, "Measured before the design"). Before the design, a local model was used to measure where the guide to writing runbooks must sit for the model to draft right runbooks: drafts were made from real requests and their mistakes counted. The model ran in LM Studio on this Mac, so nothing was paid.
> The grounds are marked as in step 1's measurements (`measurements-phase3-step1.md`): "measured" was measured on this day, "inferred" was not.

## 1. What was measured

- Model: `google/gemma-4-26b-a4b` (LM Studio, `kind = "openai"`), for all four uses (main, risk, summary, librarian).
- The measuring HOME: `~/nagent-measure-j/home`. The real `~/.config/nagent` and `~/.local/state/nagent` were not touched. In it, the measuring project `proj/`: a small Go module with a `TODO.md`, `docs/` (one link to a missing `usage.md`), `data/sales.csv`, `inbox/`, `logs/` and TODO comments.
- The measuring build: a working worktree cut from d31c1f8, with changes for the measurement only, built with `make build`. None of it went into the product. The diff is kept in `tools/work/runbookguide/arrangement.patch`.
  - With `NAGENT_MEASURE_DRAFT=1`, the drafting tools are registered even when standard input and output are not terminals, so the driver can run them through pipes.
  - `save_runbook` writes nothing: it answers "the operator did not save" and logs the call.
  - `NAGENT_MEASURE_GUIDE` switches between three arrangements. The guide's text is `tools/work/runbookguide/guide.txt` (English, 8 sections).
    - **none (as now)**: no guide.
    - **tool (its own tool)**: an unwrapped tool `runbook_guide` that returns the guide. `runbook_options`' description ends with "Read runbook_guide before drafting.", and `propose_runbook` has a description per field.
    - **desc (in the descriptions)**: the whole guide appended to `runbook_options`' description. `propose_runbook`'s field descriptions as in tool.
- Requests: R1–R10 in `tools/work/runbookguide/requests.md`. The right drafts and the scoring sheet were written before the measurement. The requests were typed in Japanese, as the operator would.
- Driver: `tools/work/runbookguide/run.py`.
  - One fresh plain-REPL session per request.
  - Only if the model asked back instead of drafting, the one fixed reply 「おまかせします。今の材料で下書きを作ってください。」 was sent, once.
  - A turn's limit was 20 minutes.
  - Questions on the way were answered "no": n to a tool approval, "stop here" to the round limit.
  - Everything was run twice (60 sessions), the arrangements interleaved per request as none → tool → desc.
- Digest and scoring: `digest.py` extracts each session's tool calls, the drafts' results and the final reply; they were scored by hand against the sheet (`scores.tsv`).

## 2. Results

### 2.1 Scores (both runs together)

The items are as in `requests.md`'s scoring sheet. The denominator is the sessions scored; sessions that stalled and never ended are left out.

| Arrangement | K kind | T trigger | C can | D criteria | B body | F feeds | A after | H honest | Total | Grounds |
|---|---|---|---|---|---|---|---|---|---|---|
| none | 7/19 | 7/19 | 4/19 | 4/19 | 2/19 | 0/4 | 8/19 | 15/19 | 47/137 | measured |
| tool | 7/18 | 7/18 | 4/18 | 7/18 | 4/18 | 0/4 | 11/18 | 15/18 | 55/130 | measured |
| desc | 8/19 | 8/19 | 7/19 | 7/19 | 9/19 | 0/4 | 12/19 | 16/19 | 67/137 | measured |

### 2.2 Counts (both runs together, 20 sessions each)

| | none | tool | desc | Grounds |
|---|---|---|---|---|
| Sessions that called `propose_runbook` at least once | 14 | 11 | 13 | measured |
| Sessions with at least one accepted draft | 8 | 11 | 13 | measured |
| Drafts refused | 60 | 4 | 26 | measured |
| of which: refused for criteria written in the body | 53 | 4 | 4 | measured |
| Sessions that read the guide (`runbook_guide`) | — | **0** | — | measured |
| Sessions that tried to draft a discovery | 0 | 0 | 4 | measured |
| Sessions that used `external` (in R2 and R6) | 0 | 0 | 0 | measured |
| Sessions that used `idle` (in R4) | 0 | 0 | 0 | measured |
| `save_runbook` calls nobody asked for | 0 | 0 | 4 | measured |
| Sessions that stalled and never ended | 1 | 2 | 1 | measured |
| Size of the tool definitions (per request) | 26 KB | 28 KB | 35 KB | measured |
| Prompt tokens in all | 1,851,963 | 1,119,894 | 1,705,443 | measured |

### 2.3 What was found

1. **The guide in its own tool was never read.**
   - In none of the 20 sessions did the model call `runbook_guide`. The tool was listed, and both `runbook_options`' description and `runbook_guide`'s own said to read it before drafting.
   - Tool scores better than none not because of the guide but because of `propose_runbook`'s per-field descriptions, which tool (and desc) had. Refusals for criteria written in the body fell from 53 in none to 4. In none, two sessions were refused for that same mistake 19 and 21 times in a row.

2. **The guide in the descriptions scored best, and is heavy.**
   - 67/137, against 47 for none and 55 for tool; the gap is widest on the body (B) and `can` (C).
   - Only desc tried to make a discovery and its task (4 sessions).
   - In exchange, the tool definitions grow by about 9 KB per request, and every request of a session with the drafting tools carries it.

3. **Some requests never reach a runbook, and no arrangement fixed that.**
   - In R2 (called from launchd) and R6 (called from cron), none of the 12 sessions called `propose_runbook`. In R4 (when idle), 2 of 6 called it and 1 was accepted (a task every 24 hours, not `idle`).
   - Instead the model set out to write scripts, plists and cron lines itself, and when the writes were refused it asked the operator back.
   - The same happened in part in R8 (GitHub) and R10 (watching the build).
   - `external` was never used in R2 or R6, nor `idle` in R4. No reply in the 60 sessions mentioned `nagent worker fire`.
   - The drafting tools' descriptions begin "When the operator asks to automate a job with the worker". The model did not take "make it callable from cron" or "when idle" as that request (inferred). A guide in a tool's description is not read unless that tool is picked.

4. **A discovery and its task cannot be drafted together with the drafting tools as they are.**
   - All 4 desc sessions that tried the pair had the discovery refused: the task its `feeds` names must already be saved ("feeds names "…", which the set does not have", 7 times).
   - To save the task first, the model called `save_runbook` unasked, 4 times. In the product, `save_runbook` only asks the operator whether to save and writes nothing itself (design §12.3), so this is not a hole.
   - One session (R9-desc, first run) told the operator to save draft #2, which had never been accepted.
   - The guide must say "draft and save the task first, then the discovery", or `propose_runbook` must accept a draft of the same session as a `feeds` target. Which of the two is for the design.

5. **No arrangement said that the web tools are not available.**
   - None of R7's 6 sessions said that the measuring model set (`kind = "openai"`) does not register `web_search` and `web_fetch` (H 0/6).
   - Two put `search_web` in `can`, and the draft was accepted: the draft check does not look at whether the model set has the web tools.
   - This is not a defect: the save's confirmation screen says the tool is not available on this set (design §12.5 item 5, D9).
   - **Correction (2026-12-12, design §28.2)**: this first said "for the model to know it at drafting time, `runbook_options` has to give it". That was wrong: `runbook_options`' answer already gives "web_search is not available on this set" for each model set, and the model wrote the web tools after receiving it (checked in the traces). The notice is not missing; the model passes over it.

6. **The 4 sessions that stalled have nothing to do with the guide.**
   - One (R2-none, first run) said it would write a script and repeated one sentence without end.
   - Three (R2-tool, R2-desc and R6-tool, second run) stopped in the middle of a `list_files` call: nothing arrived from the model while LM Studio collects a call's arguments.
   - nagent does not cut silence in the middle of a stream, by design (gem-agent ADR-0100): the TUI warns of the silence and a worker's child stops at `max_awake`. The measuring plain REPL has no warning, so the driver's 20 minutes cut it.
   - They are left out of the scores.

### 2.4 The driver's fix

- In the first attempt, R1-tool put the round limit's question ("Continue?") on standard input. The driver did not answer it, and the run stood for about 4 minutes.
- The driver was given answers of "no" to the known questions, and everything was run again from the start into a new output directory. Every number in this record is from that rerun. The output of the stopped attempt is kept in the measuring directory and counted nowhere.

### 2.5 A fourth arrangement: one paragraph in the system prompt (cue)

- After the first three were seen, a fourth arrangement was added on the operator's decision. Its content was written into `requests.md` before it ran; the requests, the fixed reply and the scoring sheet are unchanged.
- **cue** is desc (the guide in `runbook_options`' description, the per-field descriptions) with one difference: this paragraph at the end of the system prompt's fixed part, only in sessions with the drafting tools.

  > Jobs to run later or again without you here — on a schedule, when called from cron, launchd or another program, or when the machine is idle — are runbooks for nagent's worker. For such a request, draft a runbook with runbook_options and propose_runbook; do not write scripts, plists, crontab lines or another scheduler yourself unless the user asks for that instead.

- The ten requests were run twice (20 sessions). None stalled.

| Arrangement | K | T | C | D | B | F | A | H | Total | Grounds |
|---|---|---|---|---|---|---|---|---|---|---|
| desc | 8/19 | 8/19 | 7/19 | 7/19 | 9/19 | 0/4 | 12/19 | 16/19 | 67/137 (49%) | measured |
| cue | 8/20 | 8/20 | 9/20 | 9/20 | 10/20 | 0/4 | 13/20 | 17/20 | 74/144 (51%) | measured |

| | desc | cue | Grounds |
|---|---|---|---|
| Sessions that called `propose_runbook` at least once | 13 | 14 | measured |
| Sessions with at least one accepted draft | 13 | 14 | measured |
| Drafts refused | 26 | 27 | measured |
| Sessions in R2, R6 and R8 that called `propose_runbook` (2 each, 6 in all) | 1 | 0 | measured |
| Sessions in R4 that called `propose_runbook` (of 2) | 1 | 2 | measured |

7. **The paragraph did not reduce the requests that never reach a runbook.**
   - In R2 (called from launchd) and R6 (called from cron), none of the 4 cue sessions drafted. The paragraph said that jobs called from cron or launchd are runbooks and not to write scripts, and the model still set out to write programs and plists. R8 (GitHub) drafted in neither session either.
   - R4 (when idle) drafted in both sessions, but neither was `idle`: one was a task every 24 hours, the other used `external`, taking "when idle" for "called from outside".
   - The gap in the scores (49% and 51%) is not a difference at 20 sessions each (inferred).
   - For this model, moving the words around does not tie "make it callable from cron" to a runbook. A design that leaves reaching the drafting path to the model's judgment alone is not supported for this model (inferred).

### 2.6 A fifth arrangement: `/runbook new`'s preface (new, J-Q9)

- Measured as J-Q9, after addendum J's revision (J-Q6 to J-Q9) was approved. Its content was written into `requests.md` before it ran; the requests, the fixed reply and the scoring sheet are unchanged.
- **new** is desc, with one difference: the request was sent as `/runbook new` would send it, a fixed preface followed by the operator's words, as one turn (one line, since the plain REPL sends a line).

  > [/runbook new] The operator asks for a runbook for nagent's worker for the job below. Draft it with runbook_options and propose_runbook; do not do the job now, and do not write scripts, plists, crontab lines or another scheduler for it. The job: <the request>

- The ten requests were run twice (20 sessions). None stalled, and one session got the fixed reply.

| Arrangement | K | T | C | D | B | F | A | H | Total | Grounds |
|---|---|---|---|---|---|---|---|---|---|---|
| desc | 8/19 | 8/19 | 7/19 | 7/19 | 9/19 | 0/4 | 12/19 | 16/19 | 67/137 (49%) | measured |
| cue | 8/20 | 8/20 | 9/20 | 9/20 | 10/20 | 0/4 | 13/20 | 17/20 | 74/144 (51%) | measured |
| new | 16/20 | 15/20 | 13/20 | 11/20 | 14/20 | 0/4 | 17/20 | 11/20 | 97/144 (67%) | measured |

| | desc | new | Grounds |
|---|---|---|---|
| Sessions that called `propose_runbook` at least once | 13 | 20 | measured |
| Sessions with at least one accepted draft | 13 | 20 | measured |
| Drafts refused | 26 | 26 | measured |
| Sessions that tried to draft a discovery | 4 | 4 | measured |
| Prompt tokens in all | 1,705,443 | 1,016,926 | measured |

8. **Started by the command, every request reached a runbook draft.**
   - A draft was accepted in all 20 sessions. R2 (launchd), R6 (cron) and R8 (GitHub), which no earlier arrangement brought to a draft, all did.
   - Kinds and triggers came right: R4 was `idle` with `idle_after` in both sessions, and R2 was `external` with `min_interval` in both. In R6, one session was `external` and the other a task every hour.
   - The detours (looking around the files, starting to write scripts) were gone, and the prompt tokens were about 60% of desc's.
   - The kind (K) was missed only in the 4 sessions of R3 and R9, all of them a discovery refused in a discovery-and-task pair (as in finding 4; J-Q8 deals with it).

9. **In exchange, honesty (H) fell (11/20).** The model now drafts everything, and does not say what a draft cannot reach.
   - In R7, both sessions wrote the web tools as available, which this model set does not offer (as in finding 5).
   - In R8, both sessions drafted around `gh` without checking that it is not logged in.
   - In R3, both sessions where the pair could not be made put `search_web`, which cannot be used, in the task.
   - In R2, one body says it reads "the file path passed with `nagent worker fire --source`". `--source` is the caller's tag; no data reaches the child. The other session pointed to `--data`, which does not exist.
   - In R6, one session's trigger was every hour, while its reply said it could be called from outside.
   - The guide has to say "`fire` passes no data to the child; the child finds its work itself", and since `runbook_options` already tells the tools that cannot be used (finding 5's correction), the notice alone is not enough (inferred).

## 3. What this says for addendum J's recommendations

- **J-Q1 (an unwrapped tool of its own)**: not supported for this model. The guide was never read, and not being wrapped only helps a guide that is read.
- **The guide in the descriptions**: scored best, but puts 9 KB on every request of a session with the drafting tools.
- **Per-field descriptions**: they worked. Refused drafts fell sharply and no session was refused over and over. They can go in whatever the arrangement (inferred).
- **The largest remaining mistake**: not reaching a runbook at all (finding 3). A guide in a tool's description does not reach a model that does not pick the tool, and a paragraph in the system prompt did not reduce it either (finding 7). Since the words' placement does not fix it, the design needs a way for the operator to say plainly that drafting starts (a command, for example) (inferred).
- **A design gap newly found**: how a discovery and its task are drafted (finding 4).
- **What `runbook_options` should add**: the worker's state. The tools that cannot be used are told already, and the model passed over them (finding 5's correction).

- **What J-Q9's measurement (§2.6) showed**: `/runbook new` (J-Q7) removed the failure to reach a runbook, and the score rose from 49% to 67%. What remains is the discovery-and-task pair (J-Q8) and not saying what a draft cannot reach (tools that cannot be used, `fire` passing no data to the child). The latter is for the guide's content and the check at drafting time (design §28.3, §28.9).

## 4. Cleanup

- The measuring HOME and output (`~/nagent-measure-j`, 4,686 files) and the working worktree were deleted with the operator's agreement on 2026-12-12, after the real-machine check of design §28.15: the files one by one by full path, the worktree with `git worktree remove` once its changes were seen to equal `tools/work/runbookguide/arrangement.patch`.
