# 設定

導入、設定ファイル、優先順位、そして知っておく価値のあるプロバイダ側
挙動（コンテンツフィルタ・エンドポイント）。

## 導入

```sh
brew install nlink-jp/tap/nagent
```

または[リリースページ](https://github.com/nlink-jp/nagent/releases)
から署名 + notarize 済みアーカイブを取得します（macOS arm64）。
ソースからは `make build`（`dist/nagent` に出力）。

動作要件: macOS（Apple Silicon）。そのうえで、使うプロファイルの種類ごとに、
`vertex` なら Vertex AI が有効な Google Cloud プロジェクト、Application Default
Credentials（`gcloud auth application-default login`）と `roles/aiplatform.user`。
`openai` なら OpenAI 互換のチャットの API で話すサーバー（LM Studio・mlx-serve・Ollama）と、
読み込んだモデル。

## 設定ファイル

設定は 2 つのファイルに分かれます。`~/.config/nagent/config.toml` がシステムの設定を
持ち、`[model]` の `set` でモデル設定ファイルを名指します。名指されたファイル
`~/.config/nagent/models/<name>.toml` が、接続先（`[backend.<name>]`）と用途ごとの
モデル（`[model.<use>]`）を持ちます（設計 §23.2）。

リポジトリ同梱のテンプレートから始められます:

```sh
mkdir -p ~/.config/nagent/models
cp config.example.toml         ~/.config/nagent/config.toml
cp examples/models/gemini.toml ~/.config/nagent/models/gemini.toml   # または examples/models/local.toml
cp mcp.example.json            ~/.config/nagent/mcp.json             # 任意: MCP サーバー
```

`~/.config/nagent/models/gemini.toml`（モデル設定ファイル）:

```toml
[backend.gemini]          # プロファイル。名前は自分で付ける（マニュアル 15.2）
kind     = "vertex"        # vertex | openai
project  = "your-project-id"
location = "global"        # デフォルト; Gemini 3・4 系は "global" / "us" / "eu" のみ
# safety = "default"       # default | relaxed | off（コンテンツフィルタ参照）
# bucket = "your-bucket"   # 任意; 音声/動画を GCS 経由にする（マニュアル 5.4）

# [backend.local]           # OpenAI 互換のサーバ（「OpenAI 互換のプロファイル」参照）
# kind     = "openai"
# provider = "lmstudio"     # 既定; lmstudio | mlxserve | ollama | openai
# base_url = "http://localhost:1234/v1"   # 既定
# api_key  = ""             # ローカルのサーバには不要; 秘密のキーは api_key_file へ
# trace    = ""             # 要求と生の応答を書くディレクトリ、0600
# api_key_file = "~/.config/nagent/keys/local"  # キーのファイル。持ち主はあなた、0600。api_key と一緒には書けない

[model.main]
name = "<gemini model id>"
# backend = "gemini"       # プロファイルが 1 つなら任意、2 つ以上なら必須
# context_window = 1048576  # 任意; フッター表示と圧縮判定に使う厳密値
# thinking = "high"         # 任意; 思考レベル: minimal|low|medium|high|xhigh
#                           # (openai のプロファイルでは none と max も。未設定 = モデル既定。対応レベルは
#                           #  モデル依存 — たとえば Gemini 4 Hydrogen は xhigh を受け付ける。
#                           #  /thinking でセッション中に変えられる — マニュアル 15.3)

# [model.risk]・[model.summary]・[model.librarian] も同じ項目（backend・name・thinking）を取る。
# 何も書かなければ main と同じもの（librarian は risk と同じもの）。何か書けば専用の枠になり、
# 書かなかった backend と name は main の値、書かなかった thinking はそのモデルの既定になる
# （マニュアル 15.3）。
# [model.risk]              # モデル層 — auto モードのリスク評価・進捗レビュー・read-only
# name = "<judge model>"    # ウォッチャー（マニュアル 7.3）。安い判定器は安全な判定器ではない
# thinking = "low"          # （マニュアル 15.3）
# [model.summary]           # summarize_file / web_fetch 要約用と
# name = "<light model>"    # /riskbook learn の下書き
# thinking = "low"
# [model.librarian]         # [mcp].advertise = "on-request" の find_tools 司書
# name = "<judge model>"    # （マニュアル 12.5）
# thinking = "minimal"
# 残りは main の上で、main の思考レベル（/thinking を含む）で動く: agentic_file_search の
# サブエージェント・web_search・履歴の圧縮は、自分の表を持たない。
```

- モデル設定ファイルが取るのは、`[backend.<name>]` と `[model.<use>]` の表だけです。
  名前は英小文字・数字・`-`、32 文字まで（`1.5` は `1-5` と書く）。`default` は予約済みです（手順書の
  `model_set = "default"` は、`set` が指すファイルを意味します）。
- 読むのは、`set` が指す 1 つと、worker の手順書が `model_set` で名指したものだけです。
  ほかのファイルは、名指されるまで読みません（設計 §23.3）。
- モデルを替えるには、`set` を書き換えるか、別のモデル設定ファイルを指す設定ファイルを
  `--config` で使います。モデル設定ファイルは、その設定ファイルの隣の `models/` から
  読みます。
- `models/` は、設定のディレクトリと同じく、モデルの書き込みから守ります（設計 §23.7）。

`~/.config/nagent/config.toml`:

```toml
[model]
set = "gemini"             # 必須。隣の models/gemini.toml を名指す

[sandbox]
enabled = true             # デフォルト。無効なら read レーンが無く全 shell_exec が確認（マニュアル 7.6）
# read_lane_deny_exec = ["docker"]   # read レーンが起動できないプログラムを組み込み一覧に追加
# read_lane_prompts = false  # true で read レーンのコマンドも確認する（檻はそのまま）
# [sandbox.scratch_caches]   # セッションのディレクトリに向けるツールチェインのキャッシュ（マニュアル 8.7）。既定は GOCACHE = "go-build"
# PIP_CACHE_DIR = "pip"      # 変数 = ディレクトリ名 1 つ。"" で行を削除。ローダー変数は拒否

[directories]              # プロジェクト外で作業するディレクトリ（マニュアル 9）。グローバルのファイルだけ
# write = ["~/notes"]        # ファイルツールと write/operator レーンがプロジェクトと同じく書く
# read = ["/Volumes/Archive/reference"]   # プロジェクトと同じく読み、何も書かない

[agent]
max_turns = 50             # デフォルト。介入チェックポイントで、延長は 3 倍まで（マニュアル 6.8）
shell_timeout_sec = 120    # デフォルト
auto_approve = false       # デフォルト; 起動時から自動承認モードにする
auto_compact = true        # デフォルト; ウィンドウ接近時に古い履歴を要約
compact_at_pct = 80        # デフォルト; 発動するウィンドウ占有率
read_only = false          # デフォルト; セッションを read レーンに抑える
read_only_auto = false     # デフォルト; 打った内容からランタイムが上限を上げるのを許す

[mcp]
enabled = true             # デフォルト; false で全 MCP サーバーを無効化
call_timeout_sec = 60      # デフォルト
startup_timeout_sec = 30   # デフォルト; サーバーが挨拶を返すまでの猶予
#                          # （spawn + 開く処理 + 最初の tools/list）。呼び出し用とは別枠 —
#                          # 起動が遅いサーバーはこの機械の外側の事情で遅い。短くしても得はしない:
#                          # ここで切ったサーバーは後で再接続が要り、待つより高くつく。
#                          # サーバーは並列に起動するので、これが縛るのは合計ではなく最も遅い 1 本
# exclude = ["chrome-pilot", "obsidian/patch_vault_file"]   # 下記参照
# advertise = "all"        # デフォルト; "on-request" は MCP ツールを宣言しない。モデルは
#                          # ツールの書式を文として読み、ロードされたものを mcp_call で呼ぶ —
#                          # ロードはモデルが（find_tools で司書に尋ねる / mcp_load でサーバーを名指す）か、
#                          # あなたが（preload・--allow mcp__<server>__*・/mcp load）（マニュアル 12.5）。
#                          # opt-in: 未設定なら従来どおり全ツールが宣言される
# preload = ["tor-exit-lookup", "asn-lookup"]   # on-request で書式を最初から見せるサーバー

[tui]
theme = "auto"             # auto | dark | light | plain
language = "auto"          # auto | ja | en（マニュアル 4.10・interface.ja.md 参照）
show_thoughts = true       # TUI に思考サマリをライブ表示（マニュアル 4.4）
images = "auto"            # インライン画像: auto | off | iterm | kitty（マニュアル 5.2）
notify = "bell"            # 6 秒キー入力の無い対話を知らせる: bell | osc9 | off（マニュアル 4.6）
window_title = false       # セッションの題をウィンドウの題にも出し、終わるときに戻す（マニュアル 8.9）

[tui.diagram]              # mermaid の絵を描くフォント（マニュアル 4.5）。画像を描ける端末でだけ起動時に
                           # 読む。読めない設定はバナーの警告 1 行と既定のフォントになり、
                           # 起動は止まらない
# font = "/path/Font.ttc"      # 本文。既定はヒラギノ角ゴシック W3
# font_name = "Font-Regular"   # ファイルの中の書体（フル名か PostScript 名）
# bold_font = "/path/Font.ttc" # 実体名・枠の見出し。既定は本文の書体
# bold_font_name = "Font-Bold"

[background]               # アラームと裏の仕事（マニュアル 19、詳細設計 §20）。TUI だけ
notice_turns = 200         # あなたの入力と次の入力のあいだに知らせが始めてよいターンの数。0 は始めない
max_alarms = 32            # 同時に置けるアラームの数。1 以上
max_jobs = 4               # 同時に動く裏の仕事の数。0 は使わせない（shell_exec に background 引数がない）
job_timeout_sec = 3600     # 仕事の時間の上限。Mac が起きているあいだで数える

[session]                  # セッション（マニュアル 8.9、詳細設計 §26）
auto_title = true          # 題の無いセッションに最初のやり取りから題を付ける。要約の用途を 1 回呼ぶ

[telemetry.local]          # この機械の監査ログ（マニュアル 16）— 後述
enabled = true
max_file_bytes = 16777216  # 1 日のファイルの上限
retain_days = 30
[telemetry.otlp]           # OpenTelemetry のコレクタ
enabled = false
protocol = "grpc"          # grpc | http
endpoint = "localhost:4317"
insecure = false
# headers_file = "~/.config/nagent/auth.json"  # 認証ヘッダ・mode 0600
[telemetry.cloud_logging]  # Vertex と同じ ADC で Cloud Logging へ
enabled = false
# project = "..."          # 有効にするなら必須。モデルの設定からは決まらない

[worker]                   # 常駐の worker（manual 15.13・18 章、worker.ja.md）。このファイルからだけ読む
# runbooks = "~/worker/runbooks"   # 手順書セット。絶対パスか ~/ で始まるパス（相対パスは断る）。既定は ~/.config/nagent/runbooks
[worker.env]               # `nagent worker install` がログインシェルから読むものを、名前ごとに上書きする
# PATH = "/opt/homebrew/bin:/usr/bin:/bin"   # PATH・LANG・LC_ALL・GOOGLE_APPLICATION_CREDENTIALS・CLOUDSDK_CONFIG・NO_PROXY だけ。秘密は書かない

[approval]
# trusted_projects = ["/path/to/repo"]  # プロジェクト全体の信頼 — 下の注意を参照
pin_trusted_files = true   # デフォルト。false = 信頼したディレクトリは中身が何であれ信頼されたまま（マニュアル 11.3）
[approval.tools]
# "mcp__tor-exit-lookup__*" = "never"   # ツール別ポリシー — approval.ja.md 参照
```

優先順位: フラグ > 設定ファイル > 既定値。モデルと接続先は、モデル設定ファイルだけで
決まり、フラグ（`--thinking` を除く）でも環境変数でも変わりません。どちらのファイルでも、
未知キーはエラーになり（strict decode）、不正な値はキー名を名指しして起動時に失敗します —
タイポが原因から遠い実行時エラーとして現れてはいけません。

既定の場所に `config.toml` が無いときは、ファイルが無いことと、`[model]` の `set` を書く
場所を言って止まります。モデル設定ファイルを名指すものが無いからです（設計 §22・§23.3）。

**環境変数からは読みません**（設計 §23.5）。v0.11 までは、次の変数からも読んでいました。
今は、どれかが設定されていると、どのコマンドも入口で止まり（`--help`・`--version`・
`nagent help` と、シェルの補完を除く）、設定されている変数の名前と、代わりに書くキーを挙げます。値は出しません。

| やめた環境変数 | 代わりに書くキー（モデル設定ファイル） |
|---|---|
| `NAGENT_MODEL` | `[model.main].name` |
| `NAGENT_PROJECT` | `[backend.<name>].project` |
| `NAGENT_LOCATION` | `[backend.<name>].location` |
| `NAGENT_PROVIDER` | `[backend.<name>].provider` |
| `NAGENT_BASE_URL` | `[backend.<name>].base_url` |
| `NAGENT_API_KEY` | `[backend.<name>].api_key_file`（キーを入れた 0600 のファイルを名指す） |
| `NAGENT_LLM_TRACE` | `[backend.<name>].trace` |
| `NAGENT_REASONING_EFFORT` | `[model.main].thinking` |

- `GOOGLE_CLOUD_PROJECT` と `GOOGLE_CLOUD_LOCATION` も読みません。ほかのツールも使う変数
  なので、設定されていても止まりません。
- `GOOGLE_VERTEX_BASE_URL` が設定されていると、Vertex のクライアントを作る所で止まります。
  SDK がこの変数で送り先を変えるためです。
- `--model` フラグもやめました。定義だけを残してあり、付けた起動は、モデル設定ファイルを
  案内して止まります。

`/settings` は全設定を出所付きでライブ表示します。機械が永続化する
決定（ポリシー編集・プロジェクト信用）は nagent 所有の
`~/.config/nagent/policy.toml` に入り、手書きの `config.toml` は
書き換えられません。

`~/.config/nagent/risk-rules.md` はリスクルールブック（gem-agent ADR-0050）の
手書きベース層です: auto モードのリスク評価器が判定のたびに読む、
自由散文のガイダンス。nagent がこのファイルを書くことはありません。
ルールブックにできること・できないことは[承認](approval.ja.md)を
参照してください — 判定を傾けるだけで、ゲートは決して飛ばしません。

`trusted_projects` は承認の緩和だけでなく**プロジェクト全体の信頼**を与えます。
ここに列挙したディレクトリでは同時に 4 つのことが起きます: その
`.nagent.toml` が承認を外せるようになり、その `.mcp.json` のサーバーが起動し、
その `.claude/skills` が探索され、その指示ファイルが読み込まれます。起動時の
信頼プロンプトに yes と答えるのと同じ判断なので、承認 1 つを緩めたいだけの
つもりで追加しないでください。

### `[hooks]` — オペレーター pre-tool フック

`[[hooks.pre_tool_use]]` の各エントリ（gem-agent ADR-0044）は、matcher が対象と
する全モデルツールコールの前にあなたのコマンドを実行します。1 フック
1 ブロック。一致したフックは順に実行され、最初の拒否で確定します。

```toml
[[hooks.pre_tool_use]]
matcher     = "shell_exec"
command     = "python3 /Users/you/hooks/guard.py --strict"
timeout_sec = 10
```

**`matcher`** — フックが*照合する*もの: 各コールのツール名だけです。
形式は 3 つのみ: 完全一致（`shell_exec`）・`|` 区切りの選択
（`shell_exec|write_file`）・全ツール対象の `"*"`（`mcp__server__tool`
のような名前の MCP ツールも含む）。Claude Code の名前も対応する
nagent ツールに一致します（`Bash` ↔ `shell_exec`、`Write` ↔
`write_file`、`Edit` ↔ `edit_file`、`Read` ↔ `read_file`）。glob や
正規表現はこの 3 形式以外にはありません。

**`command`** — フックが*実行する*もの: シェルのコマンド行であって、
照合パターンではありません。`/bin/sh -c` でプロジェクトディレクトリを
作業ディレクトリに、nagent の環境変数を引き継いで実行されるので、
引数・フラグ・`~`・`$VAR`・パイプはすべて使えます。スクリプトは絶対
パスで指定してください（組織のパス規則）。コマンドは stdin でコールを
1 つの JSON オブジェクトとして受け取ります:

```json
{"hook_event_name": "PreToolUse",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "tool_name": "shell_exec",
 "tool_input": {"command": "sed -i '' 's/a/b/' notes.txt"},
 "cwd": "/path/to/project"}
```

`tool_input` にはモデルが送ったとおりのツール引数が入ります —
`shell_exec` ならコマンド文字列は `tool_input.command` です。

**判定** — フックの拒否方法は 2 つ:

- stdout に `{"hookSpecificOutput": {"permissionDecision": "deny",
  "permissionDecisionReason": "理由"}}` を出力して exit 0 — 組織の
  Claude Code ガードが出す形式で、そうしたスクリプトは無改修でここに
  登録できます。または
- exit code 2 で終了し、理由を stderr へ。

それ以外はすべて素通りです — フックはコールを拒否できますが、承認は
決してできません。出力なしの exit 0 はコールを無言で通常の承認階梯へ
送ります。stdout が JSON 判定でない exit 0 も送りますが、セッションが
その旨を告げます（`hook "…" printed output that is not a verdict — the
call proceeds`）: 判定の前にデバッグ行を印字するガードや、判定が壊れて
出たガードは、さもなければ無言で守るのをやめたガードになるからです。
クラッシュ・タイムアウト（`timeout_sec`・既定 10）も同様に警告を出して
続行します。

完全な最小フックの例:

```sh
#!/bin/sh
# ダウンロードをシェルに直接パイプするコマンドを拒否する
payload=$(cat)
case "$payload" in
  *curl*"| sh"*|*curl*"|sh"*)
    echo "ダウンロードのシェル直パイプはここでは禁止" >&2
    exit 2 ;;
esac
exit 0
```

登録は `matcher = "shell_exec"`、
`command = "/Users/you/hooks/no-curl-sh.sh"`。

deny は最終決定です — 承認階梯・自動承認・セッション allowlist はその
コールを見ることすらなく — 理由はモデルに返り、モデルは修正して再試行
します。グローバル設定専用です: プロジェクト側フックはクローンした
リポジトリに任意コマンドを実行させる経路になります。挙動とゲート順の
中での位置は[承認と安全](approval.ja.md)を参照してください。

#### コンテキストフック: `[[hooks.session_start]]` と `[[hooks.user_prompt_submit]]`

もう 2 つのイベント（gem-agent ADR-0069）が同じ機構と Claude Code の実測契約を
共有しますが、コールを守るのではなく**文脈**を注入します:

```toml
[[hooks.session_start]]
command     = "/Users/you/hooks/session-context.sh"
timeout_sec = 10

[[hooks.session_start]]
matcher     = "resume"          # 任意: startup | resume | clear、"a|b"、"*"
command     = "/Users/you/hooks/on-resume.sh"

[[hooks.user_prompt_submit]]
command     = "/Users/you/hooks/turn-context.sh"
```

`session_start` フックはセッション開始時に 1 回走り — `source` は
`startup`、`--continue`/`--resume` 下では `resume` — `/clear` でも
`source` `clear` として再び走ります。任意の `matcher` が source を
選びます。`user_prompt_submit` フックはモデルに届く全ターン（タイプ
したメッセージ、argv の第 1 メッセージ、`/skill` 展開されたターン、
`-p` のプロンプト。スラッシュコマンドと `!` エスケープは対象外）の
前に走り、`matcher` を取りません。フックのコマンドはどれもプロジェクト
ディレクトリを作業ディレクトリとして `sh -c` で走ります: 例のとおり
スクリプトは絶対パスで指定してください — 相対パスは信頼できない内容である
プロジェクト内で解決されます。それぞれ stdin に JSON オブジェクトを
1 つ受け取ります:

```json
{"hook_event_name": "SessionStart",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "cwd": "/path/to/project",
 "source": "startup"}
```

```json
{"hook_event_name": "UserPromptSubmit",
 "session_id": "20260904-221124",
 "transcript_path": "/path/to/state/sessions/projects/<escaped>/20260904-221124.jsonl",
 "cwd": "/path/to/project",
 "prompt": "あなたがタイプした内容"}
```

セッションログが無効のときは `session_id` と `transcript_path` を空で
送ります。

**文脈の注入** — 印字するだけです: exit 0 で stdout に素のテキスト、
または `hookSpecificOutput.additionalContext` を持つ JSON オブジェクト
（そのフィールドを持たない JSON オブジェクトは何も注入しません —
それは判定であってテキストではありません）。テキストは**次のターンに
データとして**モデルへ届きます: タイプした内容の隣に、ノンスで包まれ
「Attached hook (session_start), quoted as data」と告げられて — system
prompt には決して入らず、auto モードのリスクレビューアが「あなただけが
書く」がゆえに信頼しているタイプ入力の中にも決して入りません。これは
フックの stdout をラベル無しでモデルの文脈に置く Claude Code より厳しい
扱いです。Claude Code から写した hooks ブロックはそのまま動き、出力が
ラベル付きで届くだけです。出力はフック 1 つあたり 8000 rune で上限され
切り詰めは可視で、注入のたびに 1 行が出ます（`session_start hook
(startup) attached N bytes of context as data for the next turn`）。

`session_end` フック（`[[hooks.session_end]]`、matcher なし）はセッションの
終了時 — `reason` は `exit` — と、`/clear` が旧セッションを閉じるとき
（`reason` は `clear`。その後に新セッションの `session_start` が `source`
`startup` で続く。gem-agent ADR-0071 §2 と §4）に走ります。`hook_event_name`、
`session_id`、`transcript_path`、`cwd`、`reason` を受け取り、ブロックできず
出力は無視され、失敗は警告になります。

**プロンプトの拒否** — `user_prompt_submit` フックは、pre-tool フックが
コールを拒否するのと同じ 2 通り — exit 2 + stderr の理由、または JSON
ブロック形式 — でターンを止められます。プロンプトは消え — 履歴にも
トランスクリプトにも入らず — 理由が表示されます。`session_start`
フックはブロックできません。そこからのブロックは失敗したフックとして
報告され、何も注入しません。pre-tool フックと同じく、クラッシュ・
タイムアウト・解析不能な出力は警告付きで続行し何も注入しません。同じ
理由でグローバル設定専用です。

セッションが起動するすべて（シェルコマンド、MCP サーバ、フック）*へ*
export される変数が 3 つあります: セッション id `NAGENT_SESSION_ID`、
プロジェクトディレクトリ `NAGENT_PROJECT_DIR`、セッションの作業ディレクトリ
`NAGENT_WORK_DIR`（gem-agent ADR-0058、gem-agent ADR-0071 §3）— Claude Code の子が見るのと同じ
3 つの事実です。`mcp.json` の args 内の `${NAGENT_SESSION_ID}` はこれに展開
され、セッションごとの状態を持つサーバはこうして自分のセッションを知らされ
ます。`/clear` は新セッションのために 1 つ目と 3 つ目を再 export し、MCP
サーバーを再接続します — 旧 id を引数や環境に持って起動したサーバーは新 id で
起動し直されます（gem-agent ADR-0071 addendum）。

環境変数 `NAGENT_STATE_DIR` はテスト/訓練の隔離用に state ルート全体
（セッション、メモリ、作業ディレクトリ、監査ログ、worker の状態）を差し替えます。launchd の
下の worker には届きません。デバッグ用に、設定ファイル外で直接読まれる
環境変数がもう 2 つあります: `NAGENT_MCP_STDERR=1` は MCP サーバーの stderr を
端末へ流し、`RUNEWIDTH_EASTASIAN` は CJK ロケール下で罫線を測るために固定して
いる幅モデルを上書きします。


### `[mcp].exclude` — このセッションが持たないもの

項目は**サーバー**か、**あるサーバーの 1 ファンクション**である。

```toml
[mcp]
exclude = [
  "chrome-pilot",                 # サーバー全体
  "obsidian/patch_vault_file",    # サーバー配下の 1 ファンクション
  "obsidian/search_and_replace",
]
```

名指されなかったものは全て宣言されるので、空のままなら今までの挙動であり、
`.mcp.json` は今持っている意味をそのまま保つ。

- **ここに書かれたサーバーは起動されない。** プロセス無し・資格情報に触れない・
  ツール宣言にも出ない。それでも `/mcp` には出る —— 項目はサーバーではなく
  `.mcp.json` から来るからで、一度も起動しないまま元に戻せる。
- **ここに書かれたファンクションは宣言されない。** サーバーは他のファンクション
  のために動き続ける。最後の 1 個をオフにしても、サーバーは動いたまま何も宣言
  しない状態になる。プロセスを止めるのはサーバー階層の項目の仕事であって、
  あなたの背後で算術が到達する結論ではない。
- **名前は完全一致。パターンは無い。** サーバーを名指せば既に全体を意味するし、
  サーバー内のパターン（`search_*`）は `search_and_replace` を黙って巻き込む。
- **何にも当たらない名前は起動時に報告する。** 上流で改名されたサーバーや
  ファンクションが、何もしない行として残らないように。
- **組み込みツールは除外できない。** レビュー可能な組み込みを外すと同じ作業が
  `shell_exec` とシェルリダイレクトに流れ、より不可視になるだけで封じ込めに
  ならない。

`/settings` は同じことをテキストエディタ無しで行う。MCP のセクションが設定済みの
サーバーを全て並べ（Enter でそのサーバーのファンクションを開き、←→ で行をオン/オフ）、
各行を決めたファイルを併記する。変更は `policy.toml` に書かれ、**そのサーバー 1 本**の
再接続で適用される: ファンクションの切り替えは動作中のサーバーを再起動せず tools/list を
取り直すだけ（起動時に失敗して動いていないサーバーなら起動する）、サーバーをオフにすればそのプロセスが止まり、オンにすれば起動する。他の
サーバーには触れない。パネルは**そのサーバーの状態を丸ごと**書くので、1 ファンクションを切り替えても、
同じサーバーについて自分の設定ファイルが行っていた除外が落ちることはない。

このキーを持てるファイルは 3 つあり、**サーバー単位で最も近いものが丸ごと決める**。
`policy.toml`（設定パネルが書く）があるサーバーについて何か言っていれば、
`config.toml` のそのサーバーに関する記述は参照しない。プロジェクトの
`.nagent.toml` は**足すことしかできない** —— 他の 2 つが取り除いたものを戻せない
ので、信頼条件を必要としない。書式の誤りは起動を拒否する: 言ったとおりに動かない
除外は、除外が無いより悪い。

正確に何の価値があるか: **このランタイムは、あなたが除外した名前へのコールを
発行しない。** サーバーを封じ込めはしない —— 能力は向こうにあり、あなたの資格情報
は今も届き、read に見えるファンクションが副作用で書く可能性も残る。改名も追えない:
`patch_vault_file` として除外したものが `write_note` として戻れば、また宣言される。
MCP はクライアントが照合できる能力を公開しないので、ファンクション名が意図を言える
唯一の場所である（gem-agent ADR-0077）。

## CLI フラグ

| フラグ | 内容 |
|---|---|
| `-p "<prompt>"` | 単発実行: 1 ターン・stdout・変更系ツール拒否（`--auto` を除く — gem-agent ADR-0053）。パイプ stdin はノンスラップ付きデータとして添付され、プロンプト文には決してならない（gem-agent ADR-0055）。EOF まで読み、2 秒経っても開いたままの pipe は stderr に告知される（gem-agent ADR-0067） |
| `--auto` | 自動承認モードで開始（gem-agent ADR-0004）。単発 `-p` で武装する唯一の方法 — そこでは `[agent].auto_approve` は無視される（gem-agent ADR-0053） |
| `--writable` | レーン上限なし — 既定を明示する形。設定の `read_only = true` や `read_only_auto = true` からこの実行だけ降りる手段であり、実行単位で目に見える（gem-agent ADR-0080） |
| `--read-only` | セッションを `read` レーンに抑える。セッションスクラッチの外は何も変えられない。`--no-sandbox` ではファイルツールと `write`/`operator` レーンを宣言する `shell_exec` は同じく拒否されるが、`read` レーンを宣言したコマンドは何にも縛られず、起動時の行がその旨を表示する |
| `--auto-read-only` | 打った内容からランタイムが上限を締めるのを許す。動かすのは監視だけで、開始時の上限は `read_only` と他 2 フラグが決めたままなので、off で開始しつつ監視させるには `--writable --auto-read-only` と書く。対話時のみ — `-p` では上限はコマンドラインで答えるものであり、prompt から推定しない |
| `--allow <names>` | 実行単位の承認付与: この実行だけ聞かないツール名または `mcp__server__*` 前置（繰り返し・カンマ区切り可。Block 床は引き続き有効 — gem-agent ADR-0053） |
| `-c` / `--continue` | このプロジェクトの最新セッションを再開 |
| `--resume <id>` | 特定セッションを再開 |
| `--title <text>` | セッションの題（詳細設計 §26.4）。起動のときに付けるか、`-c`/`--resume` と一緒なら再開したセッションの題を変える。整えた後で 80 字まで。超えるか、整えて空になれば、何かを始める前に断る。`-p` とは断る |
| `--thinking <level>` | この実行だけ `[model.main].thinking` を上書き: `minimal`\|`low`\|`medium`\|`high`\|`xhigh`（kind=openai の main では `none` と `max` も）、または `default` で設定済みレベルをクリア（対応レベルはモデル依存 — gem-agent ADR-0025、gem-agent ADR-0118） |
| `--config <path>` | 別の設定ファイルを使う。モデル設定ファイルは、そのファイルの隣の `models/` から読む。名指したファイルが無いと起動しない。空のパス（`--config ""`）も断る |
| `--mcp <on\|off>` | この実行だけ `[mcp].enabled` を上書き — `off` は全 MCP サーバー起動をスキップ。`-p` パイプラインが通常求めるもの（gem-agent ADR-0039） |
| `--no-sandbox` | Seatbelt ラップの無効化（デバッグ専用）— 全 `shell_exec` があなたの承認事項になり、ポリシーも auto モードも持ち上げない（gem-agent ADR-0073 §5） |
| `--add-dir <path>` | プロジェクト外のディレクトリを `write` のルートとして足す（繰り返し指定可。`[directories].write` に加わる）。ファイルツールと write・operator レーンがプロジェクトと同じく書き、永続ファイルの名前（`AGENTS.md`・`.mcp.json`・`.git/hooks` など）も同じく守る。中のものは何も読み込まない — 指示ファイルも MCP サーバも skill も読まない（gem-agent ADR-0099） |
| `--read-dir <path>` | ディレクトリを `read` のルートとして足す（繰り返し指定可。`[directories].read` に加わる）。ファイルツールと read レーンが、外付けボリューム上や `~/Library` の下にあっても読む。operator レーンも含めてどのレーンも書かない。`/`・ホーム・プロジェクトを含むもの・`~/.config/nagent`・状態ディレクトリ・資格情報の置き場所の中またはそれを含むもの・共有の一時ディレクトリや `/dev` の中またはそれを含むもの・`/Volumes` や `/Network` そのもの（その内側は足せる。gem-agent ADR-0114）・（`--add-dir` なら）`~/Library` の下（同期フォルダ — `~/Library/CloudStorage` の中のプロバイダのアカウントのフォルダとその下、iCloud Drive — は除く）や使っている設定ファイルを含むもの、（`--add-dir` なら）nagent の守る場所（手順書セット、`--config` の隣のファイル、設定・状態のディレクトリのすぐ下のリンクの先 — [承認](approval.ja.md)）の中またはそれを含むものは断り、理由を示して起動を止める。`[directories]` のパスのうち、プロジェクトを含むもの、すでに覆われているもの、今は存在しないもの、守る場所の中にあるかそれを含む write ルートは、注記を出して飛ばす（gem-agent ADR-0114）。同じパスを 2 回与えても 1 つのルートになる |
| `sessions` | 再開可能なセッション一覧。題のあるセッションは最初の依頼の代わりに題を出す |
| `workdirs` | このプロジェクトのセッション作業ディレクトリ一覧。`workdirs clean [session-id]...` は確認のうえ削除（gem-agent ADR-0058、[sessions](sessions.ja.md) 参照） |
| `worker` | 常駐の worker（Phase 3。詳細設計 §10）。`worker install` で launchd に登録して起動し、`worker status`・`worker pause`・`worker resume`・`worker stop` でどの状態からでも操作し、`worker uninstall` で外す。`worker preflight` は worker が使うディレクトリを一覧し、許可の確認をいま出す。`worker runbooks` は `[worker].runbooks` が名指す手順書セットを確かめ、`worker runbooks confirm <名前>` で 1 本を確かめ、`worker reload` は worker に読み直させ、`worker ledger` は台帳を一覧し、`show`・`approve`（`--overrule` で評価器の拒否を覆す）・`reject`（`--reason`）・`cancel`・`retry` で 1 件を操作する（詳細設計 §11）。`worker run` は launchd が起こすもの、`worker exec` は worker が子ごとに起こすもの（手順書に絞った `-p` のセッション。ADR-0003）。詳しくは[自律実行](worker.ja.md) |
| `trust` | このプロジェクトの信頼状態と信用済みファイルを表示。`--accept` で現在の内容を信頼済みとして記録、`--config <path>` で別の設定ファイルを読む（無いファイルと空のパスはエラー）。設定ファイルは `trusted_projects` と `pin_trusted_files` のためだけに読み、読めない・解けないファイルはエラー、起動に要るほかの項目が揃うか・ほかの値が正しいかは確かめない。`pin_trusted_files = false` のときは、記録の代わりに `trusted files: not compared` と表示する（gem-agent ADR-0074） |
| `import gem-agent\|lagent` | 旧い実行環境の設定と状態を nagent の場所に写す。`--dry-run` は一覧を出すだけで何も書かない。`--project` はこのプロジェクトの `.gem-agent.toml` か `.lagent.toml` を `.nagent.toml` に写す（[下](#gem-agent-か-lagent-から取り込む)） |
| `migrate` | v0.11 までの書き方の `config.toml` にあるモデルの設定を、隣のモデル設定ファイルへ移す。`--dry-run` は見せるだけで何も書かない。`--config <path>` は別のファイルを指す。`--set <名前>` はモデル設定ファイルの名前を決める。`--yes` は尋ねずに書く（[下](#v011-までの-configtoml-を移す)） |

文字列を取るフラグに空の値を渡すと、どのコマンドも、仕事を始める前に誤りで終わります
（`-p "$UNSET"`、`--resume ""`、`--add-dir ""`、`--allow ""` など。詳細設計 §24）。
文は `<フラグ> was given an empty <何が>: <どうするか>` の形です。空の値を「フラグが
無い」と読むと、`-p ""` は対話の起動になり、パイプの入力が運用者の打った行として
読まれ、`[agent].auto_approve` が効きます。`--model` だけは、値が何であっても
「やめた」と答えます。位置の引数（`nagent ""`）と、空白だけの値は変わりません。

## v0.11 までの config.toml を移す

v0.11 までは、`[backend.<name>]`・`[model.<use>]`・`[models.<set>.<use>]` の表を
`config.toml` に書いていました。今は、隣の `models/<name>.toml`（モデル設定ファイル）に
書き、`config.toml` は `[model]` の `set` でその 1 つを名指します。これらの表が残っている
`config.toml` は、起動のときに止まり、このコマンドを案内します。

```bash
nagent migrate --dry-run
```

これは、書くものを見せるだけで、何も書きません。`--dry-run` を外すと、同じ一覧を見せて
から尋ね、書きます。

| ファイル | 中身 |
|---|---|
| `models/<name>.toml` | `[backend.*]` と `[model.*]` の表。注釈も含めて、あなたが書いたとおりです。`<name>` は main が使うプロファイルの名前か、`--set` で指定した名前です |
| `models/<set>.toml` | 名前のついた組ごとに 1 つ。組の表を `[model.<use>]` として書き、その表が使うプロファイルを添えます。手順書の `model_set` は、これまでどおりの名前で指します |
| `config.toml.before-migrate` | 元のままのファイル |
| `config.toml` | 上の表を除いた同じファイル。除いた場所に `[model]` と `set` を置きます。ほかの行は変わりません |

書く前に、新しいファイルを確かめます。読み込めること、そして用途ごとのプロファイル・
モデル・考える深さ・コンテキストの窓が、元のファイルと同じに決まること（組ごとにも）です。
そのため、承認済みの手順書の項目の指紋は変わりません。確かめが通らないとき、また、
文として移せない書き方（素の `[backend]` や `[model]` の表、点でつないだキー、インラインの表）
のときは、何も書かずにそう知らせます。その場合は手で移してください。

- すでにあるファイルは置き換えません。書こうとする文とまったく同じ中身なら、そのままにして
  先へ進みます。違えば止まります。`config.toml` は最後に置き換えるので、途中で止まった実行は、
  もう一度実行すれば終えられます。
- `config.toml` がリンクのときは、リンクを残して、その先を置き換えます。`models/` と写しは、
  リンクの隣に置きます。
- `[telemetry.cloud_logging]` が有効で `project` が無いときは、nagent がプロファイルから
  取っていたプロジェクトを、そこに書きます。nagent は、もうプロファイルからは取りません。
- 書かれたままでは決まらないモデルの設定（プロファイルの `project` や main のモデルの名前を
  環境に頼っていたもの）は、移しません。そのキーを `config.toml` に書いてから、もう一度
  実行してください。
- 移すのは 1 つのファイルです。既定のファイルか、`--config` で指したファイルです。
  `config.toml` を複数持っているなら、それぞれに 1 回ずつ実行します。
- 端末が無いところでは、`--yes` を付けたときだけ書きます。

worker を入れているなら、続けて `nagent worker reload` と `nagent worker status` を
実行します。古い書き方のファイルで起動した worker は、それまで手順書セットを使わず、
何も起こしません。

## gem-agent か lagent から取り込む

`nagent import gem-agent` と `nagent import lagent` は、旧い実行環境が積み上げたものを
nagent の場所に写します（詳細設計 §4）。一覧は標準出力に出ます。`--dry-run` は一覧を
出すだけで、何も書きません。

| 写すもの | 写し元（gem-agent。lagent も同じ形） | 写し先 |
|---|---|---|
| 設定 | `~/.config/gem-agent/config.toml` | `~/.config/nagent/models/gemini.toml`（lagent からは `models/local.toml`）と `~/.config/nagent/config.toml`（下の変換を通す） |
| MCP サーバー | `~/.config/gem-agent/mcp.json` | `~/.config/nagent/mcp.json` |
| 指示ファイル | `~/.config/gem-agent/{AGENTS,AGENT,CLAUDE,GEMINI}.md` | `~/.config/nagent/` |
| スキル | `~/.config/gem-agent/skills/<name>/` | `~/.config/nagent/skills/<name>/`。リンクにせず複写する（gem-agent ADR-0076）。リンクで置かれたスキルはリンク先から写し、スキルの中のリンクはたどらない |
| リスクの規則 | `~/.config/gem-agent/risk-rules.md`、gem-agent の状態ディレクトリにあるプロジェクトの層 | nagent の同じ場所 |
| 承認の方針と信頼 | `~/.config/gem-agent/policy.toml` | `~/.config/nagent/policy.toml`。`.gem-agent.toml`（`.lagent.toml`）の信頼の固定は外す。nagent が読むのは `.nagent.toml` だから |
| メモリー | `<state>/memory/global/*.md` と `<state>/memory/projects/<プロジェクト>/*.md` | nagent の状態ディレクトリの同じ場所。プロジェクトのディレクトリは `.project` ファイルでプロジェクトを知り、それが無いものは写さないと示す。64 KiB を超えるファイルと、nagent に同じ名前のあるものも、写さないと示す |
| 永続ファイルの写し | `<state>/<project>/persistent.json`・`added-persistent.json` | nagent の状態ディレクトリ。初めての起動で、永続ファイルのすべてが「新しい」と出ないようにする |

写さないもの: transcript、作業ディレクトリ、使用記録、キャッシュ。旧い状態ディレクトリは
`~/.local/state/gem-agent`（または `lagent`）です。`GEMAGENT_STATE_DIR`
（`LAGENT_STATE_DIR`）で移していれば、その場所です。

**規則。** 旧いディレクトリは読むだけです。nagent の側にすでにあるファイルは置き換えず、
その項目は「写さない」として一覧に出ます。写したいときは、nagent の側のファイルを先に消します。
同じ名前のスキルとメモリーも、nagent の側のものを残します。終了コードは、写さなかった項目が
あっても 0 で、書き込みに失敗したときだけ 0 以外です。

**変換。** nagent と共通の節（`[sandbox]`・`[agent]`・`[mcp]`・`[tui]`・`[telemetry]`・
`[approval]`・`[hooks]`・`[directories]`）は、書かれたまま `config.toml` に写り、そこに
`[model]` の `set` を足します。接続先と用途の表は、モデル設定ファイル
`models/gemini.toml`（gem-agent から）か `models/local.toml`（lagent から）に書きます
（設計 §23.9）。2 つのファイルは、書く前に nagent 自身の読み込みで組として確かめ、権限は
0600 です。旧いファイルのコメントは写りません。
旧い実行環境がファイルではなく環境変数から取っていた値（gem-agent の project を `GEMAGENT_PROJECT` か
`GOOGLE_CLOUD_PROJECT` から、モデル名を `GEMAGENT_MODEL` か `LAGENT_MODEL` から）は書かずに残し、
どのファイルのどのキーに書けばよいかを一覧で知らせます。nagent はモデルの設定を環境変数から
読まないので、書くまで起動しません。gem-agent の `[gcp]` に `project` が無く、テレメトリが
`backend = "gcp"` のときの `[telemetry.cloud_logging].project` も、同じ扱いです。
ほかの理由で読み込めないときは、理由を示して、どちらのファイルも書きません。

- gem-agent: `[gcp]` と `[model].safety` は `[backend.gemini]`（`kind = "vertex"`）に、
  `[model].name`・`thinking`・`context_window` は `[model.main]` に、`risk`・`summary`・
  `librarian` とその `_thinking` は `[model.risk]`・`[model.summary]`・`[model.librarian]`
  になります。書いていなかった項目は書かずに残すので、各用途の割り当ては gem-agent と同じです。
- lagent: `[llm].provider`・`base_url`・`api_key` は `[backend.local]`（`kind = "openai"`）に、
  `model` と `reasoning_effort` は `[model.main].name` と `thinking` に、`risk_model` と
  `risk_reasoning_effort` は `[model.risk]` に、`[model].context_window` は
  `[model.main].context_window` になります。lagent の評価器の既定は明示します:
  `[model.risk].thinking = "none"`。`[mcp].advertise = "deferred"` は `"on-request"` に
  なり、一覧は、そのとき nagent がモデルに MCP のツールを `mcp_call` で呼ばせることと、
  メインがローカルのモデルでは測っていないこと（そこでは `"all"` を使う）を知らせます（測ったのは Gemini だけで、ホストされたモデルでも測っていません）。書いていなければ nagent の既定の `"all"` になり、一覧がそう知らせます。
  `[approval].model_tier` には nagent のキーが無く、写しません。`--auto` のときは、Review の
  呼び出しすべてをモデルが判定します。
- 一覧には、移した値をすべて出します。`api_key` は名前だけで、値は出しません。

**両方の取り込み。** 2 回目の取り込みは、`config.toml` があるので、それを置き換えず、
自分のモデル設定ファイルだけを書きます（1 回目が gem-agent なら `models/local.toml`）。
旧い設定の残りは写さず、何があったかを一覧に出します。足したモデル設定ファイルを使うには
`config.toml` の `set` を書き換える、とも知らせます。同じ名前のモデル設定ファイルがすでに
あれば、書かずに知らせます。`config.toml` だけを消してやり直したときは、新しい `config.toml` が
指すモデル設定ファイルが、この取り込みの書いたものではなく、置き換えていないことを知らせます。

**旧い実行環境の環境変数。** シェルに設定されているもの（`GEMAGENT_*`・`LAGENT_*`）の
名前だけを出し、値は出しません。nagent はそれらを読まず、子プロセスの環境からも外さないので、
旧い実行環境を使わなくなったら unset してください。

**プロジェクト。** `.gem-agent.toml` か `.lagent.toml` があって `.nagent.toml` が無い
プロジェクトでは、起動時に、そのファイルとコマンドを 1 行で知らせます。
`nagent import --project` がそれを `.nagent.toml` に写します（両方あるときは実行環境の名前を
付けます）。旧いファイルはそのまま残し、nagent が読み込めないファイルは書かず、プロジェクトの外へ
出るリンクは読みません。nagent は `.nagent.toml` をプロジェクトのほかのファイルと同じく内容で
固定するので、信頼したプロジェクトでは、次の起動で信頼するかを聞きます（gem-agent ADR-0074）。

## テレメトリ（gem-agent ADR-0035）

監査イベントは、最大 3 つの送り先に届きます（詳細設計 §6.1）。それぞれ自分の表で
有効にし、どれにも同じイベントが届きます。

| 表 | 既定 | 送り先 |
|---|---|---|
| `[telemetry.local]` | 有効 | `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`。イベントごとに 1 行の JSON（`time`・`event`・`session_id`・`attributes`・`resource` — 版・プロジェクト・main のプロファイルと種類）。ディレクトリは 0700、ファイルは 0600。`max_file_bytes`（16 MiB）が 1 日のファイルの上限、`retain_days`（30）が起動のときに残す日数。消すのは日付の名前のファイルだけ |
| `[telemetry.otlp]` | 無効 | 自前のコレクタへ OpenTelemetry のログレコードを送る。`protocol`（`grpc` か `http`）・`endpoint`・`insecure`・`headers_file` |
| `[telemetry.cloud_logging]` | 無効 | Vertex と同じ ADC で **Cloud Logging** に直接書く — コレクタ基盤ゼロ、Logs Explorer でのログ名は `nagent`（`logging.googleapis.com` の有効化と `roles/logging.logWriter` が必要）。`project` は有効にするなら必須で、書かなければ起動を止めてキーを名指す。書き込み先は書かれた `project` だけで決まり、モデルの設定には従わない |

ローカルのログは待ちません。1 行はキューを通って 1 つの書き手に渡り、キューが
満ちたとき、その日のファイルが上限に達したとき、書き込みに失敗したときは、落として
数えます。数があれば `/usage` に出し、各セッションは、そのセッションの数を運ぶ
`telemetry.dropped` で終わります。

イベント: `session.start/end`（開始は、main の `model` に並べて、用途ごとの
`backend`・`backend_kind`・`model`・`thinking` を `<用途>.backend` などとして持つ）・
`tool.call`（名前・切詰め詳細・所要・結果 — `ok`・`error`・`denied`・`skipped`・
`interrupted`・`abandoned` — と `shell_exec` の `lane`: `read`・`write`・
`operator`、sandbox が裏付けないときは `unverified:`・`unconfined:` 接頭）・
`tool.late_return`（放棄された呼び出しが結局戻った — gem-agent ADR-0065。
`origin_session_id` を持つ）・`approval.decision`（判定とどの層が
決めたか、レーン）・`mode.change`（実行中に動いたセッション設定 —
どの設定が、何に、誰の手で）・`turn.end`（`started_by` を持つ。`operator`、
知らせが始めたターンなら `notice`）・`background.alarm`（`op` —
`alarm_set`・`alarm_fired`・`alarm_cancelled` — と `by`・`late_ms`・
`origin_session_id`。メモは書かない — 詳細設計 §20.15）・`background.job`
（`op` — `job_started`・`job_ended`・`job_stopped`・`job_timed_out`・
`job_failed`・`swept` — と `by`・`lane`・`exit_status`・`duration_ms`・
`origin_session_id`。コマンドも出力も書かない）・`notice.turn`
（`outcome` — `started`・`held_at_bound` — と `notices`・`chain`）・`model.usage`（使った `purpose`・`backend`・
`backend_kind` を持つ）・`compaction`・`media.upload`・`model.switch`（`/model`
か再開が会話を別のモデル設定ファイルへ移した。`cause` — `switch`・`resume` —・
`outcome` — `switched`・`declined` —・`set`・`new_destinations` と、`session.start`
と同じ形の用途ごとの値。プロジェクトやアドレスは載せない — 詳細設計 §30.11）・
`integration.reload`（セッション中の `/mcp reload` / `/skills reload`
がツール面を変えた — gem-agent ADR-0039）・`telemetry.dropped`・`import.done`
（`nagent import` がしたことを、項目の種類ごとの数で）・worker の `worker.state`
（前・後・理由・版）・`trigger.fired`（種類・予定・手順書・状態のトリガーならそのきっかけ・
予定の時刻・発火の時刻・遅れの秒数・結果。外からの呼びかけならその名札と呼びかけの数）・`trigger.missed`（種類・予定・回数・期間・理由。
詳細設計 §10.10）・`trigger.call`（外からの呼びかけ：id・手順書・名札・結果・理由、入力つきならその数と合計の大きさ。詳細設計 §27.8、§29.12）・`discovery.result`（報告・受け付け・重複・落とした数と、使っていない手順書へ送られた数）・
`runbook.change`（手順書・操作・新しい指紋と前の指紋・worker が新しいセットを読み込んだか。詳細設計 §12.10）・`ledger.state`
（項目の id・手順書・前・後・理由のコード・試行の回数。worker と操作者の両方の操作）・`intake.evaluation`（項目の id・手順書・評価器・判定）・`run.start` と `run.end`（子の
手順書・種類・実行と項目の id・試行。結果・理由のコード・起きていた秒数・無かった道具の数）
（詳細設計 §11.13。手順書の本文・タスクの文章・要約は書かない）—
サービス/セッション/プロジェクト/ホストのリソース属性と main のプロファイル付き。
Cloud Logging のエントリは `project_id` をラベルにした `global`
モニタードリソースを持ちます。これは検出ではなく宣言で、クライアント
作成はネットワークに触れないため、有効にしても起動時間は増えません
（gem-agent ADR-0068）。
**メタデータのみ**: プロンプト・応答・ファイル内容・思考サマリは書きません。
全文はローカル transcript が正本のままです。`tool.call` の詳細は 300 文字で切り、
申告された目的も同じで、シェルならコマンド行です — ローカルのファイルを本人だけが
読める権限にするのはこのためです。送り先を有効化・指定できるのはグローバル config
だけで、プロジェクトの `.nagent.toml` からは構造的に不可能です。
OTLP の認証ヘッダは `[telemetry.otlp].headers_file` — モード 0600 の JSON
ファイル（慣例として `~/.config/nagent/auth.json`、ヘッダ名 → 値）
から読みます。ファイルは launchd/cron/新しいシェルでも生きています —
環境変数は消えます。未設定なら標準の `OTEL_EXPORTER_OTLP_HEADERS` に
フォールバックします。
テレメトリは決してセッションをブロックしません: 送信失敗は stderr に
1 回警告して静かに劣化し、終了時 flush は 3 秒上限です。

gem-agent の 1 つの表の `[telemetry]`（`enabled`・`backend`・`endpoint`・`insecure`・
`headers_file`）は、読み込みのときに、代わりに書く表を示して拒みます。
`nagent import gem-agent` が変換します（`backend = "gcp"` は `[telemetry.cloud_logging]`
に、`[gcp]` の `project` をその `project` に書いて。otlp の 2 つは protocol を付けて
`[telemetry.otlp]` に）。

## コンテンツフィルタ

Vertex はリクエストとレスポンスの両方にコンテンツフィルタを適用
します。フィルタが作動した場合、nagent は**空の応答を見せるのでは
なく、API が返した理由を明示して「ブロックされた」と報告**し、
**1 回だけ自動リトライ**します。判定対象はその試行で生成された
テキストなので**フィルタは確定的ではなく**、同じ要求でも次の試行では
通ることが多いためです。実測: インシデント対応手順書を文脈に含む同一
要求で、**`[backend.<name>].safety` の設定に関係なく**ブロックされる試行と
通る試行がありました。

リトライも弾かれた場合はその旨を報告します。要求を狭める、`/clear`
で大きな文書を文脈から外す、といった対処が有効です。

`[backend.<name>].safety` は調整可能な 4 カテゴリの閾値を変更します（`SAFETY`
由来のブロックには有効ですが、**`PROHIBITED_CONTENT` はこの設定が
及ばない別系統のフィルタ**である点に注意）:

| 値 | 効果 |
|---|---|
| `default` | プロバイダ既定の閾値 |
| `relaxed` | 確信度が高いものだけブロック |
| `off` | 該当カテゴリではブロックしない |

緩めるかどうかは意図的な判断であるべきなので、既定値は変更して
いません。

## エンドポイント

2026-09 時点で Gemini 3 系は global エンドポイントと `us` / `eu`
マルチリージョンから提供されています（Vertex のモデルページによる;
`global` と `us` は gemini-3.8-flash / gemini-3.7-flash で実測）。
`us-central1` のような単一リージョン指定は 404 になります（実測）。
既定は `global` で、データ所在地の要件がある場合に
`location = "us"` または `"eu"` を設定してください。Gemini 2.5 系は
`us-central1` 等の単一リージョンで動作するので、使う場合は
`location` をそちらに設定してください。Vertex の一時障害（429/5xx）
は指数バックオフでリトライします。

## OpenAI 互換のプロファイル

`kind = "openai"` のプロファイルは、OpenAI 互換の chat/completions API を
話すサーバ（手元の機械の LM Studio、mlx-serve、Ollama ほか。Amazon Bedrock の
ような、ホストされた口も — マニュアル 15.17）に、標準ライブラリの HTTP
クライアントでつなぎます（SDK は使いません。lagent のクライアント、設計
§3.3）。`provider` が決めるのは、文脈の窓をどこに聞くかだけです。LM Studio
は `/api/v0/models/<id>`、mlx-serve は `/v1/models`、Ollama は `/api/show`
です。ただの `openai` のサーバには聞く先が無いので、`[model.main].context_window`
が必須です。429・5xx・切れた接続・途中で切れたストリームは、Vertex と同じ
バックオフで再送します。ただし、まだ何も届いていないあいだだけです。

この kind では、セッションが次の点で Vertex と違います。どれも、その場で
知らせます。

| 何が | kind=openai では |
|---|---|
| `web_search` / `web_fetch` | main（`web_search`）か summary（`web_fetch`）のプロファイルが kind=vertex のときだけ登録します。登録しなかったものは、起動時の注記で、代わりになる MCP サーバ（brave-search、web-fetch）と一緒に挙げます |
| PDF・音声・動画 | 送りません。`@` での参照と、PDF への `read_document` は、理由を付けて断ります。画像と、Office のファイルから取り出した文字は、Vertex と同じく使えます |
| `thinking` | `reasoning_effort` として、そのままの語で送ります。`none` と `max` を受け付けるのはここだけです（設計 §2.3・§21.3） |
| プロンプトキャッシュに書いたトークン | usage の `prompt_tokens_details.cache_write_tokens` を、返ってきたとおりに、使用の記録の `cache_write` に入れます。サーバがこの数を返さなければ 0 です（設計 §21.4） |
| 文脈の窓 | サーバに聞きます。答えが無ければ何も仮定しません（Vertex は 1M と仮定します）。窓は不明のままで、ゲージと自動の要約は止まり、`[model.main].context_window` を名指す知らせを出します |
| 解析できないツールの引数 | 引数が JSON の object でない呼び出しは、理由を返して動かしません。フックも承認もツールも、その呼び出しを見ません。出力の上限で切れた呼び出しには、内容を落とさずに作業を分ける道を返します |
| mlx-serve 上の `[model.risk]` | サーバが一覧に載せていないモデル名なら、起動を止めます。mlx-serve は、どんな名前にも、読み込んでいるモデルで答えるためです |
| 状態の行 | データが 90 秒届かないと、ストリームが止まったかもしれないと警告します（Vertex の通信の層は、死んだ接続を自分で名指します） |
| システムプロンプトの自己紹介の行 | Gemini ではなく、OpenAI 互換のサーバで動くモデルだと言います |

**API キー。** 設定のホームは read レーンから読めるままです（gem-agent
ADR-0076）。そのため、モデル設定ファイルに書いた `api_key` は、`cat` のような
read レーンのシェルのコマンドから読めます。それを求めたモデルからも読めます。
秘密にしたいキーは、`api_key_file` でキーのファイルを名指してください
（詳細設計 §10.6）。持ち主は
あなたで、権限は 0600 かそれより狭く、サンドボックスがすでに読み取りを拒む場所
（資格情報のディレクトリである `~/.config/nagent/keys/`）に置きます。そうすれば
read レーンから読めません。パスのリンクと `..` は先にすべて解き、本当のファイルが
本当のホームの下の資格情報のディレクトリにあることを求めます。read レーンが読める
場所に行き着くリンクは断り、2 つ以上の名前を持つファイル（ハードリンク）も断ります。
ファイルはリンクを辿らず、待たずに開きます（FIFO は待たずに断ります）。`api_key` と `api_key_file` を両方書くとエラーです。
環境変数 `NAGENT_API_KEY` は読みません。設定されていると、起動しません（設計 §23.5）。

**トレース。** `trace` を設定すると、1 回の
試行ごとに `<時刻>-<番号>-request.json` と `<時刻>-<番号>-response.sse` を
そのディレクトリに書きます。要求の本文と、サーバが送ったとおりの応答です。
会話が推論も含めてそのまま入るので、ディレクトリは 0700、ファイルは 0600 で
作ります。
