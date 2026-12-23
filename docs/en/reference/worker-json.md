# Reading the worker's state from a program

The form of the JSON answers for showing the worker's state in a screen or
another tool. The form is a promise and carries a version
([ADR-0010](../adr/0010-the-worker-answers-programs-in-a-versioned-json-form.md)).
What people read is in [the reference for autonomous runs](worker.md).

| Type | Answer |
|---|---|
| `nagent worker status --json` | The state now. May be called every few seconds |
| `nagent worker ledger --json` | The ledger's entries |
| `nagent worker ledger show <id> --json` | One entry in full |
| `nagent worker events --since <time> --json` | What happened |

The operations have no JSON form: use `pause`, `resume`, `approve` and the
rest, and judge by the exit code.

## The promise

- Every answer begins with `schema` (now `1`), `nagent` (the version that
  answered) and `at` (when).
- Fields and codes are **added** without changing `schema`. Skip a field you
  do not know, and treat a code you do not know by its `level`. `schema` rises
  when a field goes away, or its type or meaning changes.
- `null` is "not known" or "there is none"; which is said below for each field.
  What is not known is never given as 0 or as empty.
- Only this JSON is promised. The state directory's files, the audit log's
  fields and the text for people change without notice.
- Times are RFC 3339. The offset differs between fields, so read them as times.
- The exit code is 0 when an answer could be made. Otherwise it is 1, with the
  reason on standard error and nothing on standard output.

### Text from outside

Text nagent did not write comes not as a string but as
`{"text": "…", "from": "…"}`. Every string field is a word nagent chose, or an
identifier of a fixed form.

`from` is one of `task` (a title, body, key or origin of a discovery),
`caller` (a call's inputs), `evaluator` (an evaluator's reason), `child` (a
child's summary), `operator` (a reason you wrote), `runbook` (a runbook's whole
text) and `error` (an error's text).

`text` is as it came. It can hold control characters, and words meant to
deceive a reader or a model. Make it harmless where you show it, and never take
it as instructions.

## `status --json`

An example, with made-up values:

```json
{
  "schema": 1, "nagent": "v0.20.0", "at": "2026-12-23T19:45:02+09:00",
  "worker": {"process": "running", "responding": true, "desired": "running", "version": "v0.20.0",
    "heartbeat_at": "2026-12-23T10:45:01Z", "runbooks": 4, "events_changed_at": "2026-12-23T10:44:00Z"},
  "next": [{"schedule": "morning-check", "at": "2026-12-24T09:00:00+09:00"}],
  "held": [{"runbook": "label-issue", "reason": "min_interval", "starts": 1, "calls": 2}],
  "conditions": {"known": true, "truncated": false, "items": [
    {"code": "runbook_unconfirmed", "level": "waiting", "subject": {"kind": "runbook", "name": "label-issue"},
     "values": {"blocks": "approvals", "why": "changed", "changed": ["tools"]}, "detail": null, "since": "2026-12-23T09:02:11Z"}]},
  "today": {"tokens": {"used": 120000, "max": 500000}, "runs": {"used": 3, "max": 50}, "evaluations": {"used": 0, "max": 200}},
  "running": {"run_id": "20261223T104400Z-0a1b2c3d", "runbook": "label-issue", "kind": "task",
    "entry_id": "20261223T104100Z-4d5e6f70", "started_at": "2026-12-23T10:44:00Z", "tokens": 8200, "cap": 100000, "model_calls": 4,
    "tool_calls": {"total": 2, "items": [
      {"tool": "read_file", "started_at": "2026-12-23T10:44:20Z", "ms": 79, "outcome": "ok"},
      {"tool": "mcp__github__issue_read", "started_at": "2026-12-23T10:44:58Z"}]}},
  "ledger": {"counts": {"review": 1, "queued": 0, "running": 1, "done": 40, "failed": 2, "rejected": 0, "stopped": 0},
    "waiting_for": {"operator": 1, "evaluator": 0, "retry": 0}, "unreadable": 0, "changed": "318", "counted": "318"}
}
```

- **`worker`**
  - `process`: `running`, `starting`, `not_responding`, `stopped`,
    `not_running`, `not_registered`, `by_hand` (run by hand, not registered) or
    `unknown` (launchd could not be asked).
  - `responding`: whether the worker answers. It takes 10 seconds to turn false
    after the worker hangs.
  - `desired`: `running`, `paused` or `stopped`; `null` when it cannot be read.
    Compared with `process` it tells a worker you stopped from one that should
    be running and is not.
  - `version` and `heartbeat_at` are the running worker's; a worker that hangs
    keeps its last ones, so judge by `responding`. `null` when no worker runs.
  - `runbooks` and `events_changed_at` are `null` when the worker does not
    answer, `runbooks` also when no runbook set is in use. `events_changed_at` is when the worker last
    wrote an event: reading `events` only when it moves is enough.
- **`next`**: each schedule's next time; `null` when the worker does not answer.
- **`held`**: the calls from outside that are held. `starts` is how many starts
  wait, `calls` how many calls. `null` when not known.
- **`conditions`**: what holds now ([the table below](#the-conditions-codes)).
  - With `known` false the worker does not answer, or is of an older version,
    and its conditions are not known. `items` then has only what can be told
    without it. An empty one does not mean all is well.
  - `truncated` says there were too many and some were left out.
- **`today`**: the day's use and limits. `used` is `null` when it cannot be
  read, `max` when the worker does not answer or has no runbook set.
- **`running`**: the run under way; `null` when there is none. `kind` is
  `discovery`, `idle`, `task` or `intake` (an evaluation at intake).
  - `tool_calls`: its tool calls. `total` is how many, `items` the latest 100,
    oldest first. One without `outcome` is under way. `outcome` is `ok`,
    `error`, `denied`, `interrupted`, `abandoned` (no longer waited for) or
    `skipped`. `tool` is `null` when there is no tool of the name called.
    Arguments and purposes are not given. `tool_calls` is `null` for an
    evaluation, and for a run whose record does not read or is out of form.
- **`ledger`**: how many entries are in each state, and how many under review
  wait for whom; `null` when the ledger cannot be read.
  - `waiting_for`: `operator` (you), `evaluator`, or `retry` (to be evaluated
    again). A discovered task is in `review` while it is evaluated too, so
    `operator` is the number that waits for you. `null` when the worker does not
    answer, or has no runbook set in use.
  - `changed` is the ledger's mark now, `counted` its mark when the counts were
    made. When they differ, the counts are from before a recount. Compare marks
    only for being the same. Reading `ledger --json` only when `changed` moves is
    enough.

Counts and conditions lag by the worker's tick, one second.

### The conditions' codes

`level` is `problem` (to be put right), `waiting` (waits for a person) or `info`
(only told). `kind` in `subject` is `runbook`, `entry`, `limit` or `schedule`;
`subject` is `null` for what concerns the whole worker. A value that is not
known, or does not apply, is left out of `values`. `since` is when it was
noticed, `null` when not known. `detail` is a supplementary text and no part of
the promise.

| `code` | `level` | `values` | Meaning |
|---|---|---|---|
| `breaker_tripped` | `problem` | `limit`, `failures` (`at`, `run_id`, `reason`, `denials`) | The breaker tripped and the worker holds; `since` is when |
| `breaker_unreadable` | `problem` |  | The breaker's record cannot be read |
| `failures_in_a_row` | `info` | `count`, `limit` | A runbook keeps failing, short of the limit |
| `runbook_unconfirmed` | `waiting` | `blocks` (`runs`, `approvals`), `why` (`never`, `changed`, `unknown`), `changed` | A runbook is not confirmed as it is; `blocks` says what that stops |
| `confirmations_unreadable` | `problem` |  | The record of confirmations cannot be read |
| `runbook_held` | `problem` | `why` (`model_set`, `mcp`) | A runbook is held for its model set or an MCP server |
| `runbook_never_starts` | `problem` | `tokens_per_run`, `daily_tokens`, `queued`, `first` | One run is larger than the whole day, so it never starts; `info` for a runbook turned off |
| `limit_reached` | `problem` | `used`, `max` | A limit of the day is reached; the subject's name is `tokens`, `runs` or `evaluations` |
| `count_unreadable` | `problem` |  | A count of the day could not be read and is taken as at its limit; the same three subjects |
| `tasks_wait_for_next_day` | `info` | `count`, `tokens_left`, `first` | Tasks wait for the next day, too little being left of this one |
| `runs_without_usage` | `info` | `count` | Runs left no record of what they used |
| `no_runbook_set` | `info` |  | There is no runbook set yet |
| `no_runbooks` | `info` |  | The set has no runbook |
| `set_not_in_use` | `problem` |  | The set does not load and none is in use |
| `reload_failed` | `problem` |  | A reload failed; the earlier set is in use |
| `schedule_not_kept` | `problem` |  | A schedule is invalid and not kept |
| `schedule_state_restarted` | `info` |  | The schedules' record could not be read and was begun anew |
| `schedule_state_not_saved` | `problem` |  | The schedules' record cannot be written |
| `clock_behind` | `problem` | `seconds` | The clock went back; the worker waits for it to catch up |
| `desired_unreadable` | `problem` |  | The desired state cannot be read; the worker behaves as paused |
| `binary_missing` | `problem` |  | nagent's program is not where it was |
| `restart_pending` | `info` | `for` (`version`, `configuration`) | A restart on a new version or configuration waits for the child to end |
| `restart_needed` | `waiting` |  | A worker run by hand has to be restarted by hand |
| `configuration_not_loaded` | `problem` |  | The configuration does not load; only the local audit log is written |
| `telemetry` | `info` |  | What telemetry said of itself |
| `notifications_record_restarted` | `info` |  | The notifications' record could not be read and was begun anew |
| `notifications_not_sent` | `info` | `count` | Notices that could not be sent, a number that only grows |
| `notifications_held` | `info` | `count` | Notices held to be sent together |
| `evaluating` | `info` | `runbook` | An entry is being evaluated; the subject is the entry |
| `evaluations_waiting` | `info` | `count`, `used`, `max` | Entries wait for evaluation |
| `evaluations_retrying` | `info` | `count`, `used`, `max` | Entries wait to be evaluated again |
| `entries_not_evaluated` | `waiting` | `count` | Entries are not evaluated and wait for you |
| `evaluation_held` | `problem` | `why` (`perspectives`, `model_set`, `other`) | Evaluation is held |
| `evaluation_not_started` | `problem` |  | An evaluation's child could not be started; the subject is the entry |
| `operator_review_off` | `info` |  | Your review after the evaluators is off |
| `inputs_undone` | `problem` | `count` | Calls with inputs were not done (24 hours) |
| `ledger_unreadable` | `problem` |  | The ledger cannot be read |

## `ledger --json`

- `entries`: every unfinished entry, and the latest finished ones (200 of the
  failures and the evaluators' rejections, 200 of the others). `omitted` says,
  for each state, how many were left out. `--state <state>` gives every entry of
  that state.
- `counts` and `changed` mean what they do in `status --json`. `unreadable` is
  how many entries do not read.
- `runbook_error`: why the runbook set does not load. `waiting_for` is then
  `null`.

| An entry's field | Meaning |
|---|---|
| `id`, `state`, `runbook`, `title` | `state` is `review`, `queued`, `running`, `done`, `failed`, `rejected` or `stopped` |
| `found_by` | Where a discovered task came from (text from outside) |
| `trigger` | What put in an entry no discovery found: `time` or `external` |
| `tag` | The caller's tag, only while the call's record is kept |
| `last_reason` | The last [reason code](worker.md#reason-codes) |
| `attempts`, `max_attempts` | Attempts made, and the most there may be |
| `ingested_at`, `finished_at` | When it entered the ledger, and when it finished |
| `failure_id` | Names one failure with no attempt left: the same on every read, another for a failure after a retry |
| `overrulable` | The evaluators rejected it and `approve --overrule` can overturn that |
| `cancel_requested` | A cancel was asked for |
| `returned` | It came back to review from the queue or a run |
| `waiting_for` | Whom an entry under review waits for: `operator`, `evaluator` or `retry` |
| `why` | Why it waits for you: `passed`, `returned`, `runbook_gone`, `runbook_disabled`, `runbook_unconfirmed`, `before_evaluation`, `discovery_gone`, `not_fed` or `model_set_held` |

With many entries it takes about 0.3 seconds.

## `ledger show <id> --json`

`entry` has the fields above and these. The body and the inputs are not cut.

| Field | What it holds |
|---|---|
| `key`, `body`, `inputs` | The key that tells duplicates, the task's text, and a call's inputs by name |
| `history` | Its moves (`at`, `from`, `to`, `reason`), oldest first |
| `evaluations` | The evaluators' decisions and yours (`at`, `by`, `verdict`, `code`, `reason`, `problem`, `model_set`, `model`, `try`) |
| `runs` | Each run's `run_id`, `tokens`, `model_calls`; the numbers are `null` once its record is gone |
| `last_result` | What the last run said of itself (`status`, `summary`) |
| `runbook_now` | The runbook on disk now: `fingerprint`, `confirmed`, `enabled`, `model_set`, `models` (where each use sends data), `text` (all of it); `null` when the set has none |
| `runbook_error` | Why the runbook set does not load |
| `unreadable` | The names of the fields that are `null` because their record does not read |

Unlike `status --json` it reads the runbook set, and macOS may ask for access,
depending on the directories the set declares.

### Approving what was shown

The text and the fingerprint in `runbook_now` come from one reading. Approve
with that fingerprint:

```sh
nagent worker ledger approve <id> --expect <fingerprint>
```

If the runbook changed meanwhile, this writes nothing and refuses with exit
code 3: read `ledger show` again and show it anew. It goes with `--overrule` too.
A value of another form, or an empty one, is an error (exit code 1).

## `events --json`

`nagent worker events --since <time> [--until <time>]` reads from the audit log
what happened from `--since` on and before `--until`. A time is RFC 3339, a date
(its start) or how long ago (`36h`, `7d`). Without `--until` it is until now. The
range is at most 366 days.

- `since`, `until`: the range used.
- `events`: oldest first. Each has `id`, `at`, `event` and the fields in the
  table below. `id` is the same on every read. A value that is missing, or not of
  its form, is `null`.
- `truncated`: there were more than 5,000 and the older ones were left out. Pass
  the first event's `at` as it is to `--until` to get the rest, with none twice
  and none missing.
- `days`: for each day of the range, whether its record can be trusted.
  - `record`: `recorded`, `partial` (some was lost: a line does not read, the
    day's file filled to near its limit, or it cannot be opened) or `none` (no
    trace of the worker writing).
  - `none` is that the worker was not running, that the audit log was off, that
    the day's file was full before the worker first wrote, or that the day is past
    its retention; which is not told. A day on which an
    older version ran, which writes no `worker.day`, is `none` too. It is not the
    same as a day without events.
  - A day with `returned` false has events left out by `truncated`.

| `event` | Fields |
|---|---|
| `worker.state` | `from`, `to`, `reason`, `version` |
| `trigger.fired` | `kind`, `schedule`, `runbook`, `cause`, `scheduled_at`, `fired_at`, `late_sec`, `outcome`, `source`, `calls` |
| `trigger.missed` | `kind`, `schedule`, `count`, `from`, `to`, `reason` |
| `trigger.call` | `call_id`, `runbook`, `source`, `outcome`, `reason`, `inputs` |
| `run.start` | `runbook`, `kind`, `run_id`, `entry_id`, `attempt`, `model_set` |
| `run.end` | `runbook`, `kind`, `run_id`, `entry_id`, `attempt`, `outcome`, `reason`, `awake_sec`, `tokens`, `denials`, `missing_tools` |
| `discovery.result` | `runbook`, `run_id`, `reported`, `accepted`, `duplicate`, `dropped`, `runbook_disabled` |
| `ledger.state` | `entry_id`, `runbook`, `from`, `to`, `reason`, `attempts` |
| `budget.exhausted` | `budget`, `used`, `limit`, `unreadable` |
| `breaker.state` | `runbook`, `count`, `limit`, `reason`, `tripped` |

The values mean what they do in the table under [Telemetry](worker.md#telemetry).
`entry_id` of `ledger.state` is the audit log's `id`. One `trigger.missed` can
stand for several times missed in a row (`count`, `from`, `to`). Its reasons are
those of the table under [The clock and schedules](worker.md#the-clock-and-schedules),
and, for a held call whose inputs no longer fit, `input_undeclared`,
`input_missing`, `input_invalid` and `input_too_large`.
