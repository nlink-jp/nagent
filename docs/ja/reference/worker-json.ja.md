# worker の状態を、プログラムから読む

worker の状態を画面や別のツールに表示するための、JSON の答えの形式です。この形式は
互換性を約束するもので、バージョンが付いています（[ADR-0010](../adr/0010-the-worker-answers-programs-in-a-versioned-json-form.ja.md)）。
人が読む出力は [自律実行のリファレンス](worker.ja.md) にあります。

| コマンド | 答え |
|---|---|
| `nagent worker status --json` | いまの状態。数秒ごとに呼んでよい |
| `nagent worker ledger --json` | 台帳の項目の一覧 |
| `nagent worker ledger show <id> --json` | 項目 1 件の全部 |
| `nagent worker events --since <時刻> --json` | 起きたこと |

操作には JSON の形式はありません。`pause`・`resume`・`approve` などのコマンドを使い、結果は
終了コードで判定します。

## 約束

- どの答えも `schema`（いまは `1`）・`nagent`（答えた nagent のバージョン）・`at`（答えた時刻）で始まります。
- フィールドとコードは、`schema` を変えずに**増えます**。知らないフィールドは読み飛ばし、知らない
  コードは `level` にもとづいて扱ってください。フィールドが無くなる・型や意味が変わるときは `schema` が上がります。
- `null` は「分からない」か「無い」です。どちらを指すかは、以下でフィールドごとに説明します。分からないことを
  0 や空にはしません。
- 約束するのはこの JSON だけです。状態ディレクトリのファイル・監査ログの項目・人が読む
  文は、予告なく変わります。
- 時刻は RFC 3339 です。時差（オフセット）はフィールドによって違うので、文字列ではなく時刻として読んでください。
- 答えを作れたら終了コードは 0 です。作れなければ 1 で、理由を標準エラーに書き、標準出力には
  何も書きません。

### 外部から来た文章

nagent が書いたものではない文章は、文字列ではなく `{"text": "…", "from": "…"}` の形で返します。
文字列のフィールドの値は、すべて nagent が決めた語か、形式の決まった識別子です。

`from` は `task`（タイトル・本文・キー・発見の出どころ）・`caller`（呼び出しの入力）・`evaluator`（評価器の
理由）・`child`（子の要約）・`operator`（あなたの書いた理由）・`runbook`（手順書の全文）・`error`
（エラーの文）のどれかです。

`text` は受け取ったままの内容です。制御文字や、読む人やモデルをだます文が入っていることがあります。表示する側で
無害化し、指示として扱わないでください。

## `status --json`

例（値は架空のもの）：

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
    （登録していない）・`by_hand`（登録せずに手で動かしている）・`unknown`（launchd に問い合わせられなかった）。
  - `responding`：worker が応答しているか。worker が固まってから偽になるまで 10 秒かかります。
  - `desired`：`running`・`paused`・`stopped`。読めなければ `null`。`process` と比べると、あなたが止めた
    worker なのか、動いているはずなのに動いていない worker なのかが分かります。
  - `version`・`heartbeat_at` は、動いている worker のものです。worker が固まると最後の値が残るので、
    応答しているかどうかは `responding` で判断します。動いていなければ `null`。
  - `runbooks`・`events_changed_at` は、worker が応答しなければ `null` です。`runbooks` は、使っている手順書
    セットが無いときも `null` です。
    `events_changed_at` は worker が最後にイベントを記録した時刻です。この値が変わったときにだけ `events` を
    読めば足ります。
- **`next`**：予定ごとの次の時刻。worker が応答しなければ `null`。
- **`held`**：保留している外部からの呼び出し。`starts` は待っている起動の数、`calls` は呼び出しの数。
  分からなければ `null`。
- **`conditions`**：いま起きていること（[下の表](#状況のコード)）。
  - `known` が偽なら、worker が応答しないか古いバージョンで、状況は分かりません。`items` には、worker なしで
    分かるものだけが入ります。空でも「異常なし」という意味ではありません。
  - `truncated` が真なら、多すぎたため一部を省いています。
- **`today`**：その日の使用量と上限。`used` は読めなければ、`max` は worker が応答しないか手順書セットが
  無ければ `null`。
- **`running`**：動いている実行。無ければ `null`。`kind` は `discovery`・`idle`・`task`・`intake`
  （取り込み時の評価）です。
  - `tool_calls`：ツールの呼び出し。`total` は数、`items` は最新の 100 件を古い順に並べたものです。
    `outcome` の無いものが、いま実行中の呼び出しです。`outcome` は `ok`・`error`・`denied`・`interrupted`・
    `abandoned`（待つのをやめた）・`skipped`。`tool` が `null` なのは、呼ばれた名前のツールが無いときです。引数と
    目的は含みません。評価の実行と、記録が読めないか形式の崩れた実行では、`tool_calls` が `null` です。
- **`ledger`**：状態ごとの件数と、審査中の項目が待つ相手ごとの件数。台帳が読めなければ `null`。
  - `waiting_for`：`operator`（あなた）・`evaluator`（評価器）・`retry`（評価のやり直し）。発見された
    タスクは評価のあいだも `review` にいるので、あなたを待っている数は `operator` で確認します。worker が応答しないか、
    使っている手順書セットが無ければ `null`。
  - `changed` は台帳の現在の状態を表す値、`counted` は件数を数えたときの値です。両者が違えば、件数は
    数え直す前のものです。値は、同じか違うかだけを比べてください。`changed` が変わったときにだけ `ledger --json` を読めば足ります。

件数と状況は 1 秒ごとの worker の定期チェックで更新するため、その分だけ遅れます。

### 状況のコード

`level` は `problem`（対処が必要なもの）・`waiting`（人の判断を待つもの）・`info`（知らせるだけのもの）です。`subject` の
`kind` は `runbook`・`entry`・`limit`・`schedule` で、worker 全体のことなら `subject` は `null` です。`since` は
気付いた時刻で、分からなければ `null`。分からない値と当てはまらない値は、`values` に
入りません。`detail` は補足の文で、約束の対象ではありません。

| `code` | `level` | `values` | 意味 |
|---|---|---|---|
| `breaker_tripped` | `problem` | `limit`・`failures`（`at`・`run_id`・`reason`・`denials`） | ブレーカーが作動して止まっている。`since` は作動した時刻 |
| `breaker_unreadable` | `problem` |  | ブレーカーの記録が読めない |
| `failures_in_a_row` | `info` | `count`・`limit` | 手順書の失敗が続いている（まだ上限に達していない） |
| `runbook_unconfirmed` | `waiting` | `blocks`（`runs`・`approvals`）・`why`（`never`・`changed`・`unknown`）・`changed` | 手順書がいまの内容で確認されていない。`blocks` は、そのために止まっているもの |
| `confirmations_unreadable` | `problem` |  | 手順書の確認の記録が読めない |
| `runbook_held` | `problem` | `why`（`model_set`・`mcp`） | モデル設定か MCP サーバーが原因で、手順書を保留にしている |
| `runbook_never_starts` | `problem` | `tokens_per_run`・`daily_tokens`・`queued`・`first` | 1 回分の上限が 1 日の上限より大きく、決して起動しない。無効にした手順書なら `info` |
| `limit_reached` | `problem` | `used`・`max` | その日の上限に達した。対象の名前は `tokens`・`runs`・`evaluations` |
| `count_unreadable` | `problem` |  | その日の使用量が読めず、上限に達したものとして扱っている。対象は同じ 3 つ |
| `tasks_wait_for_next_day` | `info` | `count`・`tokens_left`・`first` | その日の残りが足りず、翌日を待つタスクがある |
| `runs_without_usage` | `info` | `count` | 使用量の記録を残さなかった実行がある |
| `no_runbook_set` | `info` |  | 手順書セットがまだ無い |
| `no_runbooks` | `info` |  | セットに手順書が 1 本も無い |
| `set_not_in_use` | `problem` |  | セットが読めず、使っているセットが無い |
| `reload_failed` | `problem` |  | 読み直しに失敗し、前のセットで動いている |
| `schedule_not_kept` | `problem` |  | 予定が不正で、守れない |
| `schedule_state_restarted` | `info` |  | 予定の記録が読めず、新しく始めた |
| `schedule_state_not_saved` | `problem` |  | 予定の記録が書けない |
| `clock_behind` | `problem` | `seconds` | 時計が戻り、追いつくまで待っている |
| `desired_unreadable` | `problem` |  | 目標の状態が読めないので、一時停止として動作している |
| `binary_missing` | `problem` |  | nagent の実行ファイルが元の場所に無い |
| `restart_pending` | `info` | `for`（`version`・`configuration`） | 新しいバージョンか設定で再起動するため、子が終わるのを待っている |
| `restart_needed` | `waiting` |  | 手で動かした worker を、手で再起動する必要がある |
| `configuration_not_loaded` | `problem` |  | 設定が読めず、ローカルの監査ログだけを書いている |
| `telemetry` | `info` |  | テレメトリ自身についての通知 |
| `notifications_record_restarted` | `info` |  | 通知の記録が読めず、新しく始めた |
| `notifications_not_sent` | `info` | `count` | 送れなかった通知の数（増えるだけで減らない） |
| `notifications_held` | `info` | `count` | まとめて送るために保留している通知 |
| `evaluating` | `info` | `runbook` | 項目を評価している。対象は台帳の項目 |
| `evaluations_waiting` | `info` | `count`・`used`・`max` | 評価を待つ項目がある |
| `evaluations_retrying` | `info` | `count`・`used`・`max` | 評価のやり直しを待つ項目がある |
| `entries_not_evaluated` | `waiting` | `count` | 評価の対象にならず、あなたの承認を待つ項目がある |
| `evaluation_held` | `problem` | `why`（`perspectives`・`model_set`・`other`） | 評価が止まっている |
| `evaluation_not_started` | `problem` |  | 評価の子を起動できなかった。対象は台帳の項目 |
| `operator_review_off` | `info` |  | 評価器の後にあなたが審査する設定が、オフになっている |
| `inputs_undone` | `problem` | `count` | 入力つきの呼び出しに、実行されなかったものがある（直近 24 時間） |
| `ledger_unreadable` | `problem` |  | 台帳が読めない |

## `ledger --json`

- `entries`：終わっていない項目のすべてと、終わった項目のうち新しいもの（失敗と評価器の却下で 200 件、ほかで
  200 件）。省いた数は、状態ごとに `omitted` に入ります。`--state <状態>` を付けると、その状態の項目を
  すべて返します。
- `counts`・`changed` は `status --json` と同じ意味です。`unreadable` は読めない項目の数です。
- `runbook_error`：手順書セットが読めない理由。このとき `waiting_for` は `null` です。

| 項目のフィールド | 意味 |
|---|---|
| `id`・`state`・`runbook`・`title` | `state` は `review`・`queued`・`running`・`done`・`failed`・`rejected`・`stopped` |
| `found_by` | 発見したタスクの出どころ（外部の文章） |
| `trigger` | 発見以外の項目が、何によって台帳に入ったか：`time`・`external` |
| `tag` | 呼び出しのタグ。呼び出しの記録が残っているあいだだけ入る |
| `last_reason` | 最後の[理由のコード](worker.ja.md#理由のコード) |
| `attempts`・`max_attempts` | 試行の数と上限 |
| `ingested_at`・`finished_at` | 台帳に入った時刻と、終わった時刻 |
| `failure_id` | 試行を使い切った失敗 1 回を表す ID。読み直しても変わらず、再試行の後の失敗では別の ID になる |
| `overrulable` | 評価器が却下した項目で、`approve --overrule` で覆せる |
| `cancel_requested` | 取り消しが要求されている |
| `returned` | 実行待ちか実行中から、審査に戻ってきた |
| `waiting_for` | 審査中の項目が待つ相手：`operator`・`evaluator`・`retry` |
| `why` | あなたの判断を待っている理由：`passed`・`returned`・`runbook_gone`・`runbook_disabled`・`runbook_unconfirmed`・`before_evaluation`・`discovery_gone`・`not_fed`・`model_set_held` |

項目が多いと 0.3 秒ほどかかります。

## `ledger show <id> --json`

`entry` に、上のフィールドに加えて次が入ります。本文と入力は途中で切りません。

| フィールド | 中身 |
|---|---|
| `key`・`body`・`inputs` | 重複を見分けるキー・タスクの文章・呼び出しの入力（名前ごと） |
| `history` | 状態の移り変わり（`at`・`from`・`to`・`reason`）。古い順 |
| `evaluations` | 評価器とあなたの判断（`at`・`by`・`verdict`・`code`・`reason`・`problem`・`model_set`・`model`・`try`） |
| `runs` | 実行ごとの `run_id`・`tokens`・`model_calls`。記録が消えていれば数は `null` |
| `last_result` | 最後の実行が報告した結果（`status`・`summary`） |
| `runbook_now` | いまディスクにある手順書：`fingerprint`・`confirmed`・`enabled`・`model_set`・`models`（用途ごとの送信先）・`text`（全文）。セットに無ければ `null` |
| `runbook_error` | 手順書セットが読めない理由 |
| `unreadable` | 記録が読めないため `null` になっているフィールドの名前 |

`status --json` と違い、手順書セットを読みます。セットが宣言するディレクトリによっては、macOS が
アクセスの許可を求めることがあります。

### 表示した内容のまま承認する

`runbook_now` の全文とフィンガープリントは、同じ 1 回の読み取りで得たものです。承認には、そのフィンガープリントを添えます。

```sh
nagent worker ledger approve <id> --expect <fingerprint>
```

手順書がそのあいだに変わっていれば、何も書かずに終了コード 3 で拒否します。もう一度 `ledger show` を読み、
改めて表示してください。`--overrule` にも付けられます。形式の違う値と空の値はエラーです（終了コード 1）。

## `events --json`

`nagent worker events --since <時刻> [--until <時刻>]` は、`--since` 以後、`--until` より前のイベントを
監査ログから読みます。時刻は RFC 3339・日付（その日の 0 時）・現在からさかのぼる長さ（`36h`・`7d`）で指定します。`--until` を
省くと現在までです。範囲は 366 日までです。

- `since`・`until`：実際に使った範囲。
- `events`：古い順。どれも `id`・`at`・`event` と、下の表のフィールドを持ちます。`id` は読み直しても変わりません。
  値が無いか、決まった形式でなければ `null` です。
- `truncated`：真なら、5,000 件を超えたため古いものを省いています。最初のイベントの `at` をそのまま `--until` に
  渡すと、残りを重なりも抜けもなく取得できます。
- `days`：範囲の日ごとに、記録を信頼してよいか。
  - `record`：`recorded`（記録がある）・`partial`（一部が失われた：読めない行があるか、その日のファイルが
    上限の近くまで埋まったか、開けない）・`none`（worker が書いた形跡が無い）。
  - `none` になるのは、worker が動いていなかった・監査ログをオフにしていた・worker が最初に書く前に
    その日のファイルが埋まっていた・保存期限を過ぎた、のどれかで、どれなのかは
    分かりません。`worker.day` を書かない古いバージョンが動いていた日も `none` です。イベントの無い日とは違います。
  - `returned` が偽の日には、`truncated` で省いたイベントがあります。

| `event` | フィールド |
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
です。`trigger.missed` の 1 件は、連続して逃した複数回を表すことがあります（`count`・`from`・`to`）。理由は
[時計と予定](worker.ja.md#時計と予定)の表のほか、保留した呼び出しの入力が合わなくなったときの
`input_undeclared`・`input_missing`・`input_invalid`・`input_too_large` です。
