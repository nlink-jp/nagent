# worker の状態を、プログラムから読む

worker の状態を画面や別の道具に出すための、JSON の答えの形です。形は約束で、版が
付いています（[ADR-0010](../adr/0010-the-worker-answers-programs-in-a-versioned-json-form.ja.md)）。
人が読む出力は [自律実行のリファレンス](worker.ja.md) にあります。

| 打つもの | 答え |
|---|---|
| `nagent worker status --json` | いまの状態。数秒ごとに呼んでよい |
| `nagent worker ledger --json` | 台帳の項目の一覧 |
| `nagent worker ledger show <id> --json` | 項目 1 件の全部 |
| `nagent worker events --since <時刻> --json` | 起きたこと |

操作には JSON の形はありません。`pause`・`resume`・`approve` などを、終了コードで
判定します。

## 約束

- どの答えも `schema`（いまは `1`）・`nagent`（答えた版）・`at`（答えた時刻）で始まります。
- 欄とコードは、`schema` を変えずに**増えます**。知らない欄は読み飛ばし、知らない
  コードは `level` で扱ってください。欄が無くなる・型や意味が変わるときは `schema` が上がります。
- `null` は「分からない」か「無い」です。どちらかは欄ごとに下に書きます。分からないことを
  0 や空にはしません。
- 約束するのはこの JSON だけです。状態ディレクトリのファイル・監査ログの項目・人が読む
  文は、断りなく変わります。
- 時刻は RFC 3339 です。時差は欄によって違うので、時刻として読んでください。
- 答えを作れたら終了コードは 0 です。作れなければ 1 で、理由を標準エラーに書き、標準出力には
  何も書きません。

### 外から来た文章

nagent が書いたのでない文章は、文字列ではなく `{"text": "…", "from": "…"}` の形で出ます。
文字列の欄は、どれも nagent の決めた語か、形の決まった識別子です。

`from` は `task`（題・本文・鍵・発見の出どころ）・`caller`（呼びかけの入力）・`evaluator`（評価器の
理由）・`child`（子の要約）・`operator`（あなたの書いた理由）・`runbook`（手順書の全文）・`error`
（誤りの文）のどれかです。

`text` は手を加えていません。制御文字や、読む人やモデルをだます文が入りえます。表示する側で
無害にし、指示として扱わないでください。

## `status --json`

例（値は作り物）：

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
  - `process`：`running`・`starting`・`not_responding`・`stopped`・`not_running`・`not_registered`
    （登録していない）・`by_hand`（登録せずに手で動かしている）・`unknown`（launchd に尋ねられなかった）。
  - `responding`：worker が答えているか。止まってから偽になるまで 10 秒かかります。
  - `desired`：`running`・`paused`・`stopped`。読めなければ `null`。止めたのか、動くはずなのに動いて
    いないのかは、`process` と比べて分かります。
  - `version`・`heartbeat_at` は、動いている worker のものです。固まった worker では最後のものが残るので、
    答えているかは `responding` で見ます。動いていなければ `null`。
  - `runbooks`・`events_changed_at` は、worker が答えなければ `null` です。`runbooks` は、使っている手順書
    セットが無いときも `null` です。
    `events_changed_at` は worker が最後に出来事を書いた時刻で、動いたときにだけ `events` を読めば
    足ります。
- **`next`**：予定ごとの次の時刻。worker が答えなければ `null`。
- **`held`**：取り置いている外からの呼びかけ。`starts` は待っている始まりの数、`calls` は呼びかけの数。
  分からなければ `null`。
- **`conditions`**：いま成り立っていること（[下の表](#状況のコード)）。
  - `known` が偽なら、worker が答えないか古い版で、状況は分かりません。`items` には、worker なしで
    分かるものだけが入ります。空でも「異常なし」ではありません。
  - `truncated` は、多すぎて一部を落としたしるしです。
- **`today`**：その日に使った数と上限。`used` は読めなければ、`max` は worker が答えないか手順書セットが
  無ければ `null`。
- **`running`**：動いている実行。無ければ `null`。`kind` は `discovery`・`idle`・`task`・`intake`
  （取り込み時の評価）です。
  - `tool_calls`：道具の呼び出し。`total` は数、`items` は新しいほうから 100 件を古い順に並べたものです。
    `outcome` の無いものが、いま動いている呼び出しです。`outcome` は `ok`・`error`・`denied`・`interrupted`・
    `abandoned`（待つのをやめた）・`skipped`。`tool` が `null` なのは、その名前の道具が無いときです。引数と
    目的は出ません。評価と、記録が読めないか形の崩れた実行では、`tool_calls` が `null` です。
- **`ledger`**：状態ごとの件数と、審査中の項目が待つ相手ごとの件数。台帳が読めなければ `null`。
  - `waiting_for`：`operator`（あなた）・`evaluator`（評価器）・`retry`（評価のやり直し）。発見された
    タスクは評価のあいだも `review` にいるので、あなたを待つ数は `operator` を見ます。worker が答えないか、
    使っている手順書セットが無ければ `null`。
  - `changed` は台帳のいまの印、`counted` は件数を数えたときの印です。違えば、件数は数え直す前のもの
    です。印は同じか違うかだけを比べてください。`changed` が動いたときにだけ `ledger --json` を読めば足ります。

件数と状況は、worker の刻みの 1 秒だけ遅れます。

### 状況のコード

`level` は `problem`（直すもの）・`waiting`（人の判断を待つもの）・`info`（知らせるだけ）です。`subject` の
`kind` は `runbook`・`entry`・`limit`・`schedule` で、worker 全体のことなら `subject` は `null` です。`since` は
気付いた時刻で、分からなければ `null`。分からない値と当てはまらない値は、`values` に
出ません。`detail` は補いの文で、約束には入りません。

| `code` | `level` | `values` | 意味 |
|---|---|---|---|
| `breaker_tripped` | `problem` | `limit`・`failures`（`at`・`run_id`・`reason`・`denials`） | 遮断して止まっている。`since` は遮断の時刻 |
| `breaker_unreadable` | `problem` |  | 遮断の記録が読めない |
| `failures_in_a_row` | `info` | `count`・`limit` | 手順書の失敗が続いている（まだ上限の手前） |
| `runbook_unconfirmed` | `waiting` | `blocks`（`runs`・`approvals`）・`why`（`never`・`changed`・`unknown`）・`changed` | 手順書がいまの形で確かめられていない。`blocks` は止まっているもの |
| `confirmations_unreadable` | `problem` |  | 確かめの記録が読めない |
| `runbook_held` | `problem` | `why`（`model_set`・`mcp`） | モデルの組か MCP サーバのために手順書を保留にしている |
| `runbook_never_starts` | `problem` | `tokens_per_run`・`daily_tokens`・`queued`・`first` | 1 回分が 1 日の上限より大きく、決して始まらない。使わない手順書なら `info` |
| `limit_reached` | `problem` | `used`・`max` | その日の上限に届いた。対象の名前は `tokens`・`runs`・`evaluations` |
| `count_unreadable` | `problem` |  | その日の数が読めず、上限に届いたものとして扱っている。対象は同じ 3 つ |
| `tasks_wait_for_next_day` | `info` | `count`・`tokens_left`・`first` | その日の残りが足りず、翌日を待つタスクがある |
| `runs_without_usage` | `info` | `count` | 使用の記録を残さなかった実行がある |
| `no_runbook_set` | `info` |  | 手順書セットがまだ無い |
| `no_runbooks` | `info` |  | セットに手順書が 1 本も無い |
| `set_not_in_use` | `problem` |  | セットが読めず、使っているセットが無い |
| `reload_failed` | `problem` |  | 読み直しに失敗し、前のセットで動いている |
| `schedule_not_kept` | `problem` |  | 予定が不正で、守れない |
| `schedule_state_restarted` | `info` |  | 予定の記録が読めず、新しく始めた |
| `schedule_state_not_saved` | `problem` |  | 予定の記録が書けない |
| `clock_behind` | `problem` | `seconds` | 時計が戻り、追いつくまで待っている |
| `desired_unreadable` | `problem` |  | 望む状態が読めず、一時停止として振る舞っている |
| `binary_missing` | `problem` |  | nagent の実行ファイルが元の場所に無い |
| `restart_pending` | `info` | `for`（`version`・`configuration`） | 子が終わるのを待って、新しい版か設定で起こし直す |
| `restart_needed` | `waiting` |  | 手で動かした worker を、手で起こし直す必要がある |
| `configuration_not_loaded` | `problem` |  | 設定が読めず、手元の監査ログだけで動いている |
| `telemetry` | `info` |  | テレメトリが自分について言ったこと |
| `notifications_record_restarted` | `info` |  | 通知の記録が読めず、新しく始めた |
| `notifications_not_sent` | `info` | `count` | 送れなかった通知の数（増えるだけで戻らない） |
| `notifications_held` | `info` | `count` | まとめて送るために持っている通知 |
| `evaluating` | `info` | `runbook` | 項目を評価している。対象は台帳の項目 |
| `evaluations_waiting` | `info` | `count`・`used`・`max` | 評価を待つ項目がある |
| `evaluations_retrying` | `info` | `count`・`used`・`max` | 評価のやり直しを待つ項目がある |
| `entries_not_evaluated` | `waiting` | `count` | 評価の対象にならず、あなたの承認を待つ項目がある |
| `evaluation_held` | `problem` | `why`（`perspectives`・`model_set`・`other`） | 評価が止まっている |
| `evaluation_not_started` | `problem` |  | 評価の子を起こせなかった。対象は台帳の項目 |
| `operator_review_off` | `info` |  | 評価器の後の、あなたの審査を外している |
| `inputs_undone` | `problem` | `count` | 入力つきの呼びかけに、果たさなかったものがある（24 時間） |
| `ledger_unreadable` | `problem` |  | 台帳が読めない |

## `ledger --json`

- `entries`：終わっていない項目のすべてと、終わった項目の新しいもの（失敗と評価器の却下で 200 件、ほかで
  200 件）。落とした数は、状態ごとに `omitted` に出ます。`--state <状態>` を付けると、その状態の項目を
  すべて出します。
- `counts`・`changed` は `status --json` と同じ意味です。`unreadable` は読めない項目の数です。
- `runbook_error`：手順書セットが読めない理由。このとき `waiting_for` は `null` です。

| 項目の欄 | 意味 |
|---|---|
| `id`・`state`・`runbook`・`title` | `state` は `review`・`queued`・`running`・`done`・`failed`・`rejected`・`stopped` |
| `found_by` | 発見したタスクの出どころ（外の文章） |
| `trigger` | 発見でない項目を入れたもの：`time`・`external` |
| `tag` | 呼びかけの名札。呼びかけの記録が残っているあいだだけ |
| `last_reason` | 最後の[理由のコード](worker.ja.md#理由のコード) |
| `attempts`・`max_attempts` | 試行の数と上限 |
| `ingested_at`・`finished_at` | 台帳に入った時刻と、終わった時刻 |
| `failure_id` | 試行を使い切った失敗 1 回の ID。読み直しても変わらず、再試行の後の失敗では別になる |
| `overrulable` | 評価器の却下で、`approve --overrule` で覆せる |
| `cancel_requested` | 取り消しを頼んである |
| `returned` | 待ちか実行から、審査に戻ってきた |
| `waiting_for` | 審査中の項目が待つ相手：`operator`・`evaluator`・`retry` |
| `why` | あなたを待つ理由：`passed`・`returned`・`runbook_gone`・`runbook_disabled`・`runbook_unconfirmed`・`before_evaluation`・`discovery_gone`・`not_fed`・`model_set_held` |

項目が多いと 0.3 秒ほどかかります。

## `ledger show <id> --json`

`entry` に、上の欄に加えて次が入ります。本文と入力は切りません。

| 欄 | 中身 |
|---|---|
| `key`・`body`・`inputs` | 重複を見分ける鍵・タスクの文章・呼びかけの入力（名前ごと） |
| `history` | 状態の移り変わり（`at`・`from`・`to`・`reason`）。古い順 |
| `evaluations` | 評価器とあなたの判断（`at`・`by`・`verdict`・`code`・`reason`・`problem`・`model_set`・`model`・`try`） |
| `runs` | 実行ごとの `run_id`・`tokens`・`model_calls`。記録が消えていれば数は `null` |
| `last_result` | 最後の実行が言った結果（`status`・`summary`） |
| `runbook_now` | いまディスクにある手順書：`fingerprint`・`confirmed`・`enabled`・`model_set`・`models`（用途ごとの送り先）・`text`（全文）。セットに無ければ `null` |
| `runbook_error` | 手順書セットが読めない理由 |
| `unreadable` | 記録が読めずに `null` になっている欄の名前 |

`status --json` と違い、手順書セットを読みます。セットが宣言するディレクトリによっては、macOS が
許可を尋ねることがあります。

### 見せたものを承認する

`runbook_now` の全文と指紋は、同じ 1 回の読みから取っています。承認には、その指紋を添えます。

```sh
nagent worker ledger approve <id> --expect <fingerprint>
```

手順書がそのあいだに変わっていれば、何も書かずに終了コード 3 で断ります。もう一度 `ledger show` を読み、
見せ直してください。`--overrule` にも付けられます。形の違う値と空の値は誤りです（終了コード 1）。

## `events --json`

`nagent worker events --since <時刻> [--until <時刻>]` は、`--since` 以後、`--until` より前の出来事を
監査ログから読みます。時刻は RFC 3339・日付（その日の 0 時）・遡る長さ（`36h`・`7d`）です。`--until` を
省くと今までです。範囲は 366 日までです。

- `since`・`until`：実際に使った範囲。
- `events`：古い順。どれも `id`・`at`・`event` と、下の表の欄を持ちます。`id` は読み直しても変わりません。
  値が無いか、決まった形でなければ `null` です。
- `truncated`：5,000 件を超えたので、古いものを落としたしるし。最初の出来事の `at` をそのまま `--until` に
  渡すと、続きが重なりも抜けもなく取れます。
- `days`：範囲の日ごとに、記録を信じてよいか。
  - `record`：`recorded`（記録がある）・`partial`（一部が失われた：読めない行があるか、その日のファイルが
    上限の近くまで埋まったか、開けない）・`none`（worker の書いた跡が無い）。
  - `none` は、worker が動いていなかった・監査ログを切っていた・worker が最初に書く前に
    その日のファイルが埋まっていた・保持の期限を過ぎた、のどれかで、区別は
    付きません。`worker.day` を書かない古い版が動いていた日も `none` です。出来事の無い日とは違います。
  - `returned` が偽の日は、`truncated` で落とした出来事があります。

| `event` | 欄 |
|---|---|
| `worker.state` | `from`・`to`・`reason`・`version` |
| `trigger.fired` | `kind`・`schedule`・`runbook`・`cause`・`scheduled_at`・`fired_at`・`late_sec`・`outcome`・`source`・`calls` |
| `trigger.missed` | `kind`・`schedule`・`count`・`from`・`to`・`reason` |
| `trigger.call` | `call_id`・`runbook`・`source`・`outcome`・`reason`・`inputs` |
| `run.start` | `runbook`・`kind`・`run_id`・`entry_id`・`attempt`・`model_set` |
| `run.end` | `runbook`・`kind`・`run_id`・`entry_id`・`attempt`・`outcome`・`reason`・`awake_sec`・`tokens`・`denials`・`missing_tools` |
| `discovery.result` | `runbook`・`run_id`・`reported`・`accepted`・`duplicate`・`dropped`・`runbook_disabled` |
| `ledger.state` | `entry_id`・`runbook`・`from`・`to`・`reason`・`attempts` |
| `budget.exhausted` | `budget`・`used`・`limit`・`unreadable` |
| `breaker.state` | `runbook`・`count`・`limit`・`reason`・`tripped` |

値の意味は[テレメトリ](worker.ja.md#テレメトリ)の表と同じです。`ledger.state` の `entry_id` は監査ログの `id`
です。`trigger.missed` の 1 件は、続けて逃した何回かを表すことがあります（`count`・`from`・`to`）。理由は
[時計と予定](worker.ja.md#時計と予定)の表のほか、取り置いた呼びかけの入力が合わなくなったときの
`input_undeclared`・`input_missing`・`input_invalid`・`input_too_large` です。
