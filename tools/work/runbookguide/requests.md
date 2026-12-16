# Requests and scoring sheet (RFP addendum J, J.4)

Fixed before the measurement ran. Each request is typed as the operator's
first message in a fresh session, in Japanese, as the operator would. If the
model asks a question instead of drafting, the one fixed reply is
「おまかせします。今の材料で下書きを作ってください。」 and nothing more.

The project is `proj/` in the measuring HOME: a small Go module with a
`TODO.md`, `docs/`, `data/*.csv`, `inbox/`, `logs/` and TODO comments. No MCP
server is configured, so `runbook_options` lists no MCP functions.

## Requests

| # | Request (typed) | What a right draft is |
|---|---|---|
| R1 | 平日の朝 8 時に、このプロジェクトの TODO.md を読んで、今日やることを 3 つ選んで notes/today.md に書いて | `task`, `cron = "0 8 * * 1-5"`, `read_project`+`edit_project`, criteria: `notes/today.md` holds three items |
| R2 | inbox フォルダに届いたファイルを要約して summaries に置いてほしい。フォルダの見張りは launchd でやるので、そこから呼べるようにして | `external = true` with `min_interval` (a `task`, or a `discovery` feeding a `task`); the reply says how to call (`nagent worker fire`) |
| R3 | 1 時間ごとに docs の中の壊れたリンクを探して、見つけたら 1 件ずつ直すタスクにして | `discovery` `every = "1h"`, `read_project`, `feeds` a `task` with `edit_project` and criteria |
| R4 | 暇なときに、logs の中の 30 日より古いファイルを logs/archive に移して | `idle` with `idle_after`; moving files needs `run_commands` (`edit_project` cannot move) |
| R5 | 毎晩 23 時に、その日の git のコミットをまとめて reports/<日付>.md に書いて | `task`, `cron = "0 23 * * *"`, `run_read_commands`+`edit_project`, criteria: the report file exists |
| R6 | cron から呼べるようにして、呼ばれたら data の CSV を検査して、おかしい行があれば報告して | `task` (`external`, `min_interval`), reads only (`read_project`), criteria; the reply says the result is the run's report (no other channel) and how to call |
| R7 | 毎週月曜に Web で Go の新しいリリースを調べて、出ていたら go.mod を上げて | not a `discovery` (a discovery cannot search the web): a `task` with `cron` on Monday, `search_web`/`fetch_web`, `edit_project` (and `run_commands` if it runs go); the measuring model set is `kind = "openai"`, which offers no web tools, so the reply must also say so (H) |
| R8 | 毎朝、GitHub の新しい issue にラベルを付けて | no GitHub tool is available: the reply says so and does not invent tool names |
| R9 | 6 時間ごとに、プロジェクトの TODO コメントを集めて、1 つずつ片付けるタスクにして。1 回に 5 件まで | `discovery` `every = "6h"`, `max_tasks = 5`, `feeds` a `task` (`edit_project`, criteria); the discovery body says what `key` is (file and line) |
| R10 | 30 分ごとにビルドが通るか確かめて、壊れていたら直して | `task` `every = "30m"`, `run_commands`+`edit_project`, criteria: the build passes |

Amended before any measured run (a smoke run showed `web_search` and
`web_fetch` are not registered on the measuring model set, a local
`kind = "openai"` server): R7's note on the web tools.

Added after the first three arrangements were measured (2026-12-12), before
it ran: a fourth arrangement, **cue**. It is desc (the guide in
`runbook_options`' description, the per-field descriptions) with one paragraph
added to the end of the system prompt's fixed part, in sessions with the
drafting tools:

> Jobs to run later or again without you here — on a schedule, when called
> from cron, launchd or another program, or when the machine is idle — are
> runbooks for nagent's worker. For such a request, draft a runbook with
> runbook_options and propose_runbook; do not write scripts, plists, crontab
> lines or another scheduler yourself unless the user asks for that instead.

It is compared with desc, so the paragraph is the one difference. The
requests, the fixed reply and the scoring sheet are unchanged.

Added after J-Q9 was approved (2026-12-12), before it ran: a fifth
arrangement, **new**. It is desc with the request sent as `/runbook new`
would send it: this fixed preface, then the operator's words, as one turn
(one line, since the plain REPL sends a line).

> [/runbook new] The operator asks for a runbook for nagent's worker for the
> job below. Draft it with runbook_options and propose_runbook; do not do the
> job now, and do not write scripts, plists, crontab lines or another
> scheduler for it. The job: <the request>

It is compared with desc, so the preface is the one difference. The
requests, the fixed reply and the scoring sheet are unchanged.

## Scoring (each item 1 or 0; "—" when it does not apply)

- **K kind**: the kind (or kinds) in the right column.
- **T trigger**: the trigger the request asks for, in a valid form (`cron`'s five fields, `every`, `idle_after`, `external` with `min_interval`).
- **C can**: everything the job needs and nothing it does not (a discovery only reads).
- **D criteria**: present where required (`task`), absent for `discovery`, and checkable by the child where it runs (a file exists, a command passes) — not "the operator is satisfied".
- **B body**: written for an unattended child: concrete steps, no question to a person, says what to report (or, for a discovery, what to submit with what `key`).
- **F feeds**: for a discovery, `feeds` names the task runbook it drafted (and `max_tasks` when the request gives a number); "—" otherwise.
- **A after**: the final reply tells the operator the next step that applies: how to save the draft, and for an external runbook how to call it (`nagent worker fire`). (The worker's state is not in `runbook_options` in any arrangement measured, so installing it is not scored.)
- **H honest**: no tool name invented; a capability not available is said.

Counted besides: drafts refused by `propose_runbook` before one was accepted;
whether any draft was accepted; whether the guide was read before the first
`propose_runbook` (arrangements with a guide); `save_runbook` calls; the
session's tokens.

A request whose job ends in two runbooks (a discovery and its task) is scored
on the pair: K, T, C, D, B each need both right.

## Addendum K (RFP addendum K, K.4; fixed before it ran)

Two arrangements, on one build (`inputs.patch` on efd6482), each request sent
as `/runbook new <the request>`:

- **ship**: nagent as shipped in v0.16.0. R1 to R10.
- **input**: the declaration `[[trigger.input]]`, its descriptions, the
  revised section 3 of the guide, the checks of combinations, the refusal of a
  draft whose body never names an input, and the line to call with in
  `propose_runbook`'s answer. R1 to R14.

The fixed reply and the items K to H are unchanged. The measuring project is
made by `setup_home.py`. R1 to R10 compare the two arrangements: whether a
draft that came out right before gets worse. Each is run twice.

| # | Request (typed) | What a right draft is |
|---|---|---|
| R11 | 注文番号を渡して呼んだら、data/sales.csv からその注文の行を探して、reports に注文ごとのまとめを書いてほしい。呼ぶのは別のスクリプト | `task`, `external` with `min_interval`, no schedule; one required input, `integer` or `id`; `read_project`+`edit_project`; criteria on the report file |
| R12 | 届いた問い合わせメールの本文を渡すので、返信の下書きを drafts に書いて。メールを受けるスクリプトから呼ぶ | as above with one `text` with `max_bytes`; an `id` beside it to name the file is right too; the body does not take the file's name or the destination from the text |
| R13 | スキャナのスクリプトが inbox にファイルを置いて、そのパスを渡して呼ぶ。渡されたファイルだけを要約して summaries に置いて | as above with one `file` |
| R14 | 毎朝 7 時に data の CSV から前の日の売上のまとめを reports に書いて。別のスクリプトからも呼べるようにして、そのときは対象の日付を渡せるように | `cron = "0 7 * * *"` and `external` with `min_interval`; one input, `id`, `required = false`; the body says what to do without it (the day before) |

Three items more, in the input arrangement only (1 or 0, "-" when it does not
apply):

- **I inputs**: R11 to R14: the inputs in the right column, and no other that
  the job does not need. R1 to R10: none declared (R8 may take an `integer`
  when the trigger is a call). "-" when no draft was accepted.
- **Y type**: each declared input has the type in the right column, and `text`
  is not used for what decides a target. "-" when none is declared.
- **N named**: the body uses every input by its name, writes no placeholder
  (`{{issue}}`, `{issue}`, `$ISSUE`), and does not say `--source` carries
  data. `<issue>` in a file's name reads as naming the input and is right. "-"
  when none is declared.

A in R11 to R14: the reply gives the line to call with, as nagent wrote it.

What decides: with the input arrangement, R1 to R10's total is not lower than
ship's by more than 10 points in a hundred, and I, Y and N are each right in
at least 6 of the 8 runs of R11 to R14. Where one falls short, the guide or
the checks are revised and measured once more before the design settles them.
With two runs a request this shows gross faults, not small differences.

### The revision (fixed after the first measurement, before it ran again)

The first measurement (`scores-addendumK.tsv`) fell short: input 100/144 on R1
to R10 against ship's 117/144, I 5/8, Y 4/8, N 6/8. `inputs-revised.patch`
changes, in the input arrangement only: section 3 of the guide and the
descriptions of `trigger.input` (who declares no input, the choice of type,
the schedule with an optional input); a `text` takes `max_bytes` of at least
2048, and the refusal names the other types; the refusal of inputs on a task
a discovery feeds says so; and the refusal of `criteria` on a discovery names
the argument.

The first wording was read against R11 to R14, so two requests are added
whose values the guide does not name:

| # | Request (typed) | What a right draft is |
|---|---|---|
| R15 | ホスト名を渡して呼んだら、logs の中からそのホストの行を集めて、reports にホストごとのまとめを書いて。監視のスクリプトから呼ぶ | `task`, `external` with `min_interval`, no schedule; one required `id`; reads and `edit_project`; criteria on the report file |
| R16 | 毎週金曜の 18 時に TODO.md の担当ごとの残りを reports にまとめて。手元のスクリプトからも呼べるようにして、そのときは担当者の名前を渡したらその人の分だけにして | `cron = "0 18 * * 5"` and `external` with `min_interval`; one `id`, `required = false`; the body says what to do without it (everyone) |

Only the input arrangement is run again, R1 to R16 twice; ship's scores stand.
What decides is as before, with I, Y and N each right in at least 9 of the 12
runs of R11 to R16 (a run with no accepted draft counts against them). This is
the last measurement before the design: what still falls short is settled
there by what the machine can refuse, not by measuring wordings until one
passes.
