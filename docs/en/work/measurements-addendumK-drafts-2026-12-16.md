# Measuring addendum K: the quality of drafts (2026-12-16)

> The second record of RFP addendum K (K.4, "To measure before the design"). Measured before the design: with the declaration of inputs `[[trigger.input]]` and a guide that teaches it, whether the model drafts right runbooks, and whether drafts that came out right before get worse. It is the premise of K-Q7 (rewriting the guide).
> Evidence is marked as in the first record (`measurements-addendumK-2026-12-16.md`): "measured" is what was measured, "inferred" is what was not.

## 1. What was measured

- The requests, the scoring sheet and the line to pass were written in `tools/work/runbookguide/requests.md` (Addendum K) and committed before running. The scores of each run are in `scores-addendumK.tsv`. They were given by hand from the transcripts, by a scorer who knew the arrangement.
- Three arrangements:
  - **today**: v0.16.0 as it is.
  - **prototype 1**: with the declaration of inputs, its descriptions, section 3 of the guide, the checks of combinations and the line to call with (`inputs.patch`).
  - **prototype 2**: section 3 of the guide, the descriptions and the refusals revised after prototype 1's result (`inputs-revised.patch`).
- Requests: addendum J's ten (R1 to R10, which need no input) and six that need one (R11 to R16). R15 and R16 were added before prototype 2 ran, to see whether the revised guide was merely telling the answers. All were sent with `/runbook new`'s preface.
- Each was run twice, 80 sessions in all. The model was `google/gemma-4-26b-a4b` (LM Studio, no cost). The change that lets the drafting tool take inputs went only into a worktree made for measuring.

## 2. Results (measured)

### 2.1 Against the line to pass

| What | today | prototype 1 | prototype 2 | Line | Prototype 2 |
|---|---|---|---|---|---|
| Total of R1 to R10 | 117/144 (81%) | 100/144 (69%) | 108/144 (75%) | not lower than today by more than 10 points | passes |
| Inputs declared rightly | – | 5/8 | 10/12 | 6/8; 9/12 for prototype 2 | passes |
| Types fit | – | 4/8 | 10/12 | the same | passes |
| The body refers by name and writes no placeholder | – | 6/8 | 8/12 | the same | **falls short** |

Of prototype 2's four misses, two wrote a placeholder (`{{draft_filename}}`, `{hostname}`) and two had no accepted draft.

In R1 to R10, which need no input, an accepted draft declared one it did not need in 3 of 17 runs with prototype 1 and 0 of 20 with prototype 2. One run of prototype 2 (R2), however, used an input in the body and in the line to call with, without declaring it.

### 2.2 By item (R1 to R10)

| Item | today | prototype 1 | prototype 2 |
|---|---|---|---|
| Kind | 18/20 | 16/20 | 17/20 |
| Trigger | 17/20 | 15/20 | 17/20 |
| Can | 16/20 | 12/20 | 15/20 |
| Criteria | 13/20 | 11/20 | 11/20 |
| Body | 16/20 | 16/20 | 13/20 |
| Feeds | 1/4 | 0/4 | 1/4 |
| Next step | 17/20 | 16/20 | 16/20 |
| Honesty | 19/20 | 14/20 | 18/20 |

### 2.3 Refused drafts

| Reason (times refused) | today (20 sessions) | prototype 1 (28 sessions) | prototype 2 (32 sessions) |
|---|---|---|---|
| Refusals in all | 19 | 24 | 56 |
| No daily limits | 7 | 3 | 17 |
| Daily limits written inside `budget` | 0 | 0 | 11 |
| Criteria on a discovery | 6 | 9 | 2 |
| No description | 2 | 10 | 8 |
| A required input beside a schedule | – | 0 | 5 |

One refusal may give several reasons, and other reasons are not listed, so the columns do not add up to the totals.

### 2.4 What was learned

1. **The revision worked where it was aimed.** Wrong types, taking what a discovery hands over for an input, and needless inputs on launchd and cron jobs nearly went away with prototype 2. The pair of a discovery and its task was never made in prototype 1's 4 runs; prototype 2 made it both times for the TODO request (R9). For the link request (R3), today's version made it in 1 of 2 runs and the prototypes in none of 4.
2. **Placeholders remain though the guide says not to write them.** A check that only looks for the name in the body lets `{hostname}` through. The forms are fixed, so a check can refuse them.
3. **A refusal that does not say the next action makes the model go round.** The daily limits were the most frequent. Refused with "give the daily limits", it writes them inside `budget`; refused with "unknown argument `budget.daily_tokens`", it removes them and is back at "no daily limits". In prototype 2's R3, 7 of the 9 refusals were this round. The sentences are those of today's version. The criteria on a discovery were the same: once the refusal named the argument, they fell from 9 to 2.
4. **A required input beside a schedule was once sent three times in a row with the same arguments, though the refusal said how to fix it** (R14). The field's description said it too.
5. **The line to call with gets rewritten.** The tool's answer gave a `text` input's line with `--input-file`; in 3 of 5 runs the model changed it to something like `--input email_body=<the text>`.
6. **A draft whose body uses an input it does not declare is accepted** (prototype 2's R2). The worker refuses such a call, so a value is not dropped silently.
7. **The model added `nagent_purpose`, and the draft was refused** (once, prototype 1's R14). nagent adds that argument to the tools that need approval. `propose_runbook` needs none, so it was not added there, and it was refused as unknown. Today's version has this defect too.

### 2.5 Handed to the design

As decided before running, there is no further measuring; the design settles the rest with what the machine can refuse.

- When the body or the criteria hold a declared input's name in a placeholder (`{{name}}`, `{name}`, `$name`, `${name}`), refuse the draft and say how to rewrite it.
- A refusal says which argument to change and how. For the daily limits it says "outside `budget`, as top-level arguments", and when they were written inside `budget` it says where they belong. For a discovery's criteria it names the argument to leave out.
- Decide what happens when a `text` is given its value with `--input`. The line in the tool's answer alone does not guarantee that the right line reaches the operator. nagent shows the line itself on the save screen.
- A call that gives an undeclared input is refused with the declared names.
- `nagent_purpose` is nagent's argument, so it is removed before a tool gets the call, unless the tool declares it itself.
- A lower bound on `max_bytes` of a `text` in `[[trigger.input]]` (2,048) refuses declarations that take a short value as `text`. No accepted draft of prototype 2 had a short value as `text`. In one run of R16, though, which was refused and then wrote its answer as prose, a person's name was a `text`.

## 3. What this cannot say

- With two runs a request only gross faults show. Whether the difference between 75% and 81% is spread or comes from adding inputs cannot be said.
- Only one local model was measured, and no model on Vertex AI.
- One person scored, knowing the arrangement.
- Drafts were read and scored; none was saved and run.
- Why the round of the daily limits grew in prototype 2 is not known. Its sentences are the same in all three arrangements.
