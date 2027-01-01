# 設定

導入、設定ファイル、優先順位、そして知っておくとよいプロバイダー側の
挙動（コンテンツフィルタ・エンドポイント）を説明します。

## 導入

```sh
brew install nlink-jp/tap/nagent
```

または[リリースページ](https://github.com/nlink-jp/nagent/releases)
から署名 + notarize 済みアーカイブを取得します（macOS arm64）。
ソースからは `make build`（`dist/nagent` に出力）。

動作要件: macOS（Apple Silicon）。そのうえで、使うプロファイルの種類ごとに、
`vertex` なら Vertex AI が有効な Google Cloud プロジェクト、Application Default
Credentials（`gcloud auth application-default login`）と `roles/aiplatform.user` が必要です。
`openai` なら OpenAI 互換のチャット API を提供するサーバー（LM Studio・mlx-serve・Ollama）と、
そこに読み込んだモデルが必要です。

## 設定ファイル

設定は 2 つのファイルに分かれます。`~/.config/nagent/config.toml` がシステムの設定を
持ち、`[model]` の `set` でモデル設定ファイルを指定します。指定されたファイル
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
[backend.gemini]          # プロファイル。名前は自分で付ける（取扱説明書 15.2）
kind     = "vertex"        # vertex | openai
project  = "your-project-id"
location = "global"        # デフォルト; Gemini 3・4 系は "global" / "us" / "eu" のみ
# safety = "default"       # default | relaxed | off（コンテンツフィルタ参照）
# bucket = "your-bucket"   # 任意; 音声/動画を GCS 経由にする（取扱説明書 5.4）

# [backend.local]           # OpenAI 互換のサーバー（「OpenAI 互換のプロファイル」参照）
# kind     = "openai"
# provider = "lmstudio"     # 既定; lmstudio | mlxserve | ollama | openai
# base_url = "http://localhost:1234/v1"   # 既定
# api_key  = ""             # ローカルのサーバーには不要; 秘密のキーは api_key_file へ
# trace    = ""             # リクエストと生の応答を書き出すディレクトリ、0600
# api_key_file = "~/.config/nagent/keys/local"  # キーのファイル。持ち主はあなた、0600。api_key と一緒には書けない

[model.main]
name = "<gemini model id>"
# backend = "gemini"       # プロファイルが 1 つなら任意、2 つ以上なら必須
# context_window = 1048576  # 任意; フッター表示と圧縮判定に使う厳密値
# thinking = "high"         # 任意; 思考レベル: minimal|low|medium|high|xhigh
#                           # (openai のプロファイルでは none と max も。未設定 = モデル既定。対応レベルは
#                           #  モデル依存 — たとえば Gemini 4 Hydrogen は xhigh を受け付ける。
#                           #  /thinking でセッション中に変えられる — 取扱説明書 15.3)

# [model.risk]・[model.summary]・[model.librarian] も同じ項目（backend・name・thinking）を取る。
# 何も書かなければ main と同じ設定（librarian は risk と同じ設定）。何か書けばその用途専用の設定になり、
# 書かなかった backend と name は main の値、書かなかった thinking はそのモデルの既定になる
# （取扱説明書 15.3）。
# [model.risk]              # モデル層 — auto モードのリスク評価・進捗レビュー・read-only
# name = "<judge model>"    # の監視（取扱説明書 7.3）。安いモデルにしても判定が安全になるわけではない
# thinking = "low"          # （取扱説明書 15.3）
# [model.summary]           # summarize_file / web_fetch 要約用と
# name = "<light model>"    # /riskbook learn の下書き
# thinking = "low"
# [model.librarian]         # [mcp].advertise = "on-request" の find_tools 司書
# name = "<judge model>"    # （取扱説明書 12.5）
# thinking = "minimal"
# 残り（agentic_file_search のサブエージェント・web_search・履歴の圧縮）は専用の表が無く、
# main のモデルと思考レベル（/thinking を含む）で動く。
```

- モデル設定ファイルに書けるのは、`[backend.<name>]` と `[model.<use>]` の表だけです。
  ファイルの名前は英小文字・数字・`-`、32 文字まで（`1.5` は `1-5` と書きます）。`default` は予約済みです（手順書の
  `model_set = "default"` は、`set` が指すファイルを意味します）。
- 読むのは、`set` が指す 1 つと、worker の手順書が `model_set` で指定したものだけです。
  ほかのファイルは、指定されるまで読みません（設計 §23.3）。
- モデルを替えるには、`set` を書き換えるか、別のモデル設定ファイルを指す設定ファイルを
  `--config` で使います。モデル設定ファイルは、その設定ファイルの隣の `models/` から
  読みます。
- `models/` は、設定のディレクトリと同じく、モデルが書き込めないように保護します（設計 §23.7）。

`~/.config/nagent/config.toml`:

```toml
[model]
set = "gemini"             # 必須。隣の models/gemini.toml を指す

[sandbox]
enabled = true             # デフォルト。無効なら read レーンが無く全 shell_exec が確認（取扱説明書 7.6）
# read_lane_deny_exec = ["docker"]   # read レーンが起動できないプログラムを組み込み一覧に追加
# read_lane_prompts = false  # true で read レーンのコマンドも確認する（サンドボックスの制限は変わらない）
# [sandbox.scratch_caches]   # セッションのディレクトリに向けるツールチェインのキャッシュ（取扱説明書 8.7）。既定は GOCACHE = "go-build"
# PIP_CACHE_DIR = "pip"      # 変数 = ディレクトリ名 1 つ。"" で行を削除。ローダー変数は拒否

[directories]              # プロジェクト外で作業するディレクトリ（取扱説明書 9）。グローバルのファイルだけ
# write = ["~/notes"]        # ファイルツールと write/operator レーンがプロジェクトと同じく書く
# read = ["/Volumes/Archive/reference"]   # プロジェクトと同じく読み、何も書かない

[agent]
max_turns = 50             # デフォルト。達すると続けるか確認する。延長は 3 倍まで（取扱説明書 6.8）
shell_timeout_sec = 120    # デフォルト
auto_approve = false       # デフォルト; 起動時から自動承認モードにする
auto_compact = true        # デフォルト; ウィンドウ接近時に古い履歴を要約
compact_at_pct = 80        # デフォルト; 発動するウィンドウ占有率
read_only = false          # デフォルト; true でセッションを read レーンに制限する
read_only_auto = false     # デフォルト; true で、入力した内容から nagent が上限をかけるのを許す

[mcp]
enabled = true             # デフォルト; false で全 MCP サーバーを無効化
call_timeout_sec = 60      # デフォルト
startup_timeout_sec = 30   # デフォルト; サーバーが最初に応答するまでの待ち時間の上限
#                          # （spawn + 接続の初期化 + 最初の tools/list）。呼び出しの上限とは別 —
#                          # サーバーの起動が遅い原因は、この Mac の外側にある。短くしても得はしない:
#                          # ここで打ち切ったサーバーは後で再接続が必要で、待つより時間がかかる。
#                          # サーバーは並列に起動するので、制限するのは合計ではなく最も遅い 1 本の時間
# exclude = ["chrome-pilot", "obsidian/patch_vault_file"]   # 下記参照
# advertise = "all"        # デフォルト; "on-request" は MCP ツールを宣言しない。モデルは
#                          # ツールの書式をテキストとして読み、ロード済みのものを mcp_call で呼ぶ。
#                          # ロードするのはモデル（find_tools で司書に尋ねる / mcp_load でサーバーを指定する）か、
#                          # あなた（preload・--allow mcp__<server>__*・/mcp load）（取扱説明書 12.5）。
#                          # opt-in: 未設定なら従来どおり全ツールが宣言される
# preload = ["tor-exit-lookup", "asn-lookup"]   # on-request で書式を最初から見せるサーバー

[tui]
theme = "auto"             # auto | dark | light | plain
language = "auto"          # auto | ja | en（取扱説明書 4.10・interface.ja.md 参照）
show_thoughts = true       # TUI に思考サマリをライブ表示（取扱説明書 4.4）
images = "auto"            # インライン画像: auto | off | iterm | kitty（取扱説明書 5.2）
notify = "bell"            # ダイアログが 6 秒間キー入力を待ち続けたら通知する: bell | osc9 | off（取扱説明書 4.6）
window_title = false       # セッションのタイトルをウィンドウのタイトルにも表示し、終了時に元へ戻す（取扱説明書 8.9）

[tui.diagram]              # mermaid の図を描くフォント（取扱説明書 4.5）。画像を描ける端末でだけ起動時に
                           # 読む。読めない設定があると、バナーに警告を 1 行出して既定のフォントを
                           # 使う。起動は止まらない
# font = "/path/Font.ttc"      # 本文。既定はヒラギノ角ゴシック W3
# font_name = "Font-Regular"   # ファイルの中の書体（フル名か PostScript 名）
# bold_font = "/path/Font.ttc" # 実体名・枠の見出し。既定は本文の書体
# bold_font_name = "Font-Bold"

[background]               # アラームとバックグラウンドジョブ（取扱説明書 19、詳細設計 §20）。TUI だけ
notice_turns = 200         # あなたの入力と次の入力のあいだに、通知が自動で始めてよいターンの数。0 なら始めない
max_alarms = 32            # 同時に設定できるアラームの数。1 以上
max_jobs = 4               # 同時に動かせるバックグラウンドジョブの数。0 なら使えない（shell_exec に background 引数が付かない）
job_timeout_sec = 3600     # ジョブの実行時間の上限。Mac がスリープしていない時間だけを数える

[session]                  # セッション（取扱説明書 8.9、詳細設計 §26）
auto_title = true          # タイトルの無いセッションに、最初のやり取りからタイトルを付ける。要約用のモデルを 1 回呼ぶ

[telemetry.local]          # この機械の監査ログ（取扱説明書 16）— 後述
enabled = true
max_file_bytes = 16777216  # 1 日のファイルの上限
retain_days = 30
[telemetry.otlp]           # OpenTelemetry のコレクタ
enabled = false
protocol = "grpc"          # grpc | http
endpoint = "localhost:4317"
insecure = false
# headers_file = "~/.config/nagent/auth.json"  # 認証ヘッダー・mode 0600
[telemetry.cloud_logging]  # Vertex と同じ ADC で Cloud Logging へ
enabled = false
# project = "..."          # 有効にするなら必須。モデルの設定からは決まらない

[worker]                   # 常駐の worker（取扱説明書 15.13・18 章、worker.ja.md）。このファイルからだけ読む
# runbooks = "~/worker/runbooks"   # 手順書セット。絶対パスか ~/ で始まるパス（相対パスは受け付けない）。既定は ~/.config/nagent/runbooks
[worker.env]               # `nagent worker install` がログインシェルから読むものを、名前ごとに上書きする
# PATH = "/opt/homebrew/bin:/usr/bin:/bin"   # PATH・LANG・LC_ALL・GOOGLE_APPLICATION_CREDENTIALS・CLOUDSDK_CONFIG・NO_PROXY だけ。秘密は書かない

[approval]
# trusted_projects = ["/path/to/repo"]  # プロジェクト全体の信頼 — 下の注意を参照
pin_trusted_files = true   # デフォルト。false = 信頼したディレクトリは中身が何であれ信頼されたまま（取扱説明書 11.3）
[approval.tools]
# "mcp__tor-exit-lookup__*" = "never"   # ツール別ポリシー — approval.ja.md 参照
```

優先順位: フラグ > 設定ファイル > 既定値。モデルと接続先は、モデル設定ファイルだけで
決まり、フラグ（`--thinking` を除く）でも環境変数でも変わりません。どちらのファイルでも、
未知のキーはエラーになり（strict decode）、不正な値があれば、キー名を示して起動時に
エラーで止まります。タイポが、原因の分かりにくい実行時エラーになるのを防ぐためです。

既定の場所に `config.toml` が無いときは、ファイルが無いことと、`[model]` の `set` を書く
場所を示して止まります。どのモデル設定ファイルを使うかが決まらないからです（設計 §22・§23.3）。

**環境変数からは設定を読みません**（設計 §23.5）。v0.11 までは、次の変数からも読んでいました。
今は、どれかが設定されていると、どのコマンドも実行前に止まり（`--help`・`--version`・
`nagent help` と、シェルの補完を除く）、設定されている変数の名前と、代わりに書くキーを
表示します。値は表示しません。

| やめた環境変数 | 代わりに書くキー（モデル設定ファイル） |
|---|---|
| `NAGENT_MODEL` | `[model.main].name` |
| `NAGENT_PROJECT` | `[backend.<name>].project` |
| `NAGENT_LOCATION` | `[backend.<name>].location` |
| `NAGENT_PROVIDER` | `[backend.<name>].provider` |
| `NAGENT_BASE_URL` | `[backend.<name>].base_url` |
| `NAGENT_API_KEY` | `[backend.<name>].api_key_file`（キーを入れた 0600 のファイルを指定する） |
| `NAGENT_LLM_TRACE` | `[backend.<name>].trace` |
| `NAGENT_REASONING_EFFORT` | `[model.main].thinking` |

- `GOOGLE_CLOUD_PROJECT` と `GOOGLE_CLOUD_LOCATION` も読みません。ほかのツールも使う変数
  なので、設定されていても止まりません。
- `GOOGLE_VERTEX_BASE_URL` が設定されていると、Vertex のクライアントを作る時点でエラーで止まります。
  SDK がこの変数で送信先を変えるためです。
- `--model` フラグも廃止しました。定義だけは残してあり、付けて起動すると、モデル設定
  ファイルを使うよう案内して止まります。

`/settings` は、全設定の現在の値を、どこで決まった値かとともに表示します。画面での
操作による決定（ポリシーの編集・プロジェクトの信頼）は、nagent が管理する
`~/.config/nagent/policy.toml` に保存され、手書きの `config.toml` は
書き換えられません。

`~/.config/nagent/risk-rules.md` はリスクルールブック（gem-agent ADR-0050）の
手書きのベース層です。auto モードのリスク評価器が判定のたびに読む
ガイダンスを、自由な文章で書きます。nagent がこのファイルを書くことはありません。
ルールブックにできること・できないことは[承認](approval.ja.md)を
参照してください。判定に影響を与えるだけで、ゲートを省くことは決してありません。

`trusted_projects` は承認の緩和だけでなく、**プロジェクト全体の信頼**を与えます。
ここに書いたディレクトリでは、同時に 4 つのことが起きます。その
`.nagent.toml` が承認を外せるようになり、その `.mcp.json` のサーバーが起動し、
その `.claude/skills` が探索され、その指示ファイルが読み込まれます。起動時の
信頼の確認に yes と答えるのと同じことなので、承認を 1 つ緩めたいだけなら
追加しないでください。

### `[hooks]` — 利用者の pre-tool フック

`[[hooks.pre_tool_use]]` の各エントリ（gem-agent ADR-0044）は、モデルの
ツール呼び出しのうち matcher に一致するものの前に、毎回あなたのコマンドを実行します。
1 つのフックを 1 つのブロックに書きます。一致したフックは順に実行され、最初の
拒否で確定します。

```toml
[[hooks.pre_tool_use]]
matcher     = "shell_exec"
command     = "python3 /Users/you/hooks/guard.py --strict"
timeout_sec = 10
```

**`matcher`** — フックが*照合する*もの: 各呼び出しのツール名だけです。
形式は次の 3 つのみです。これ以外の glob や正規表現は使えません。

- **完全一致**: `shell_exec`
- **`|` 区切りの選択**: `shell_exec|write_file`
- **全ツール**: `"*"`。`mcp__server__tool` のような名前の MCP ツールも含みます

Claude Code の名前も、対応する nagent ツールに一致します（`Bash` ↔ `shell_exec`、
`Write` ↔ `write_file`、`Edit` ↔ `edit_file`、`Read` ↔ `read_file`）。そのため、
Claude Code の設定からコピーした hooks のブロックは、そのまま使えます。

**`command`** — フックが*実行する*もの: シェルのコマンド行であって、
照合パターンではありません。`/bin/sh -c` でプロジェクトディレクトリを
作業ディレクトリに、nagent の環境変数を引き継いで実行されるので、
引数・フラグ・`~`・`$VAR`・パイプはすべて使えます。スクリプトは絶対
パスで指定してください（組織のパス規則）。コマンドは stdin で呼び出しを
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
  Claude Code ガードが出す形式なので、そうしたスクリプトは変更せずにここに
  登録できます。または
- exit code 2 で終了し、理由を stderr へ。

それ以外では、フックは呼び出しを止めません。フックは呼び出しを拒否できますが、承認は
決してできません。

- **出力なしの exit 0**: 呼び出しは何も表示せずに通常の承認の判定手順へ進みます。
- **exit 0 で、stdout が JSON の判定でない**: 呼び出しは同じように進みますが、その旨を
  表示します（`hook "…" printed output that is not a verdict — the call proceeds`）。
  判定の前にデバッグ行を出力するガードや、壊れた判定を出力するガードが、働いていない
  ことに気付けるようにするためです。
- **クラッシュ・タイムアウト**（`timeout_sec`・既定 10）: 同様に警告を出して続行します。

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

deny は最終決定です。その呼び出しは、承認の判定手順・自動承認・セッション
allowlist には回りません。理由はモデルに返り、モデルは修正して再試行
します。フックを書けるのはグローバル設定だけです。プロジェクト側に書けると、
クローンしたリポジトリが任意のコマンドを実行できてしまうためです。フックの挙動と、
ゲートの中で何番目に実行されるかは[承認と安全](approval.ja.md)を参照してください。

#### コンテキストフック: `[[hooks.session_start]]` と `[[hooks.user_prompt_submit]]`

ほかに 2 つのイベントがあります（gem-agent ADR-0069）。仕組みは同じで、Claude Code の
動作を実測して合わせてありますが、呼び出しを検査するのではなく、**コンテキスト**を追加します:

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

2 つのイベントは、実行される時と `matcher` の扱いが違います:

| フック | 実行される時 | `matcher` |
|---|---|---|
| `session_start` | セッション開始時に 1 回。`source` は `startup`、`--continue`/`--resume` のときは `resume`。`/clear` でも `source` を `clear` として再び実行される | 任意。対象の source を選ぶ |
| `user_prompt_submit` | モデルに届くすべてのターンの前。入力したメッセージ、argv の第 1 メッセージ、`/skill` で展開されたターン、`-p` のプロンプトが対象で、スラッシュコマンドと `!` エスケープは対象外 | 指定できない |

フックのコマンドはどれも、プロジェクトディレクトリを作業ディレクトリとして `sh -c` で
実行されます。例のとおりスクリプトは絶対パスで指定してください。相対パスは、信頼できない
内容であるプロジェクトの中で解決されてしまいます。

それぞれ stdin に JSON オブジェクトを 1 つ受け取ります:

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

**コンテキストの追加** — stdout に出力するだけです。次のどちらかの形で出します:

- プレーンテキストを出して exit 0
- `hookSpecificOutput.additionalContext` を持つ JSON オブジェクト。そのフィールドを
  持たない JSON オブジェクトは、テキストではなく判定とみなし、何も追加しません

テキストは**次のターンにデータとして**モデルへ届きます。入力した内容とは別に、ノンス付きの
タグで囲み、「Attached hook (session_start), quoted as data」という説明を付けて渡します。

- **入らない場所**: system prompt には決して入りません。あなたの入力の中にも決して
  入りません。auto モードのリスク評価器は、あなただけが書くものとして入力を信頼している
  からです。
- **上限**: 出力はフック 1 つあたり 8000 rune までで、切り詰めたことは分かるように
  示します。
- **表示**: 追加するたびに 1 行を表示します（`session_start hook (startup) attached N
  bytes of context as data for the next turn`）。

これは、フックの stdout をラベル無しでモデルのコンテキストに入れる Claude Code より
厳しい扱いです。Claude Code からコピーした hooks ブロックはそのまま動き、違いは出力に
ラベルが付くことだけです。

**セッションの終了** — `session_end` フック（`[[hooks.session_end]]`、matcher なし）は、
次の 2 つの時に実行されます:

- セッションの終了時。`reason` は `exit` です。
- `/clear` が旧セッションを閉じるとき。`reason` は `clear` で、その後に新セッションの
  `session_start` が `source` `clear` で続きます（gem-agent ADR-0071 §2 と §4）。

`hook_event_name`、`session_id`、`transcript_path`、`cwd`、`reason` を受け取ります。
終了を止めることはできず、出力は無視され、失敗すると警告を表示します。

**プロンプトの拒否** — `user_prompt_submit` フックは、pre-tool フックが
呼び出しを拒否するのと同じ 2 通り — exit 2 + stderr の理由、または JSON
ブロック形式 — でターンを止められます。プロンプトは破棄され（履歴にも
transcript にも入りません）、理由が表示されます。

- **`session_start` フック**はセッションを止められません。ブロックを返すと、失敗した
  フックとして報告され、何も追加しません。
- **クラッシュ・タイムアウト・解析できない出力**では、pre-tool フックと同じく、警告を
  出して続行し、何も追加しません。
- **書ける場所**は、同じ理由でグローバル設定だけです。

#### 環境変数

セッションが起動するすべてのもの（シェルコマンド、MCP サーバー、フック）*へ*
export される環境変数が 3 つあります（gem-agent ADR-0058、gem-agent ADR-0071 §3）。
Claude Code が子プロセスに渡すのと同じ 3 つの情報です:

| 環境変数 | 値 |
|---|---|
| `NAGENT_SESSION_ID` | セッション id |
| `NAGENT_PROJECT_DIR` | プロジェクトディレクトリ |
| `NAGENT_WORK_DIR` | セッションの作業ディレクトリ |

- **`mcp.json` での利用**: args 内の `${NAGENT_SESSION_ID}` はセッション id に展開される
  ので、セッションごとの状態を持つサーバーは、どのセッションから使われているかが分かります。
- **`/clear` のとき**: 新セッションのためにセッション id と作業ディレクトリを再 export し、
  MCP サーバーを再接続します。古い id を引数や環境変数で受け取って起動したサーバーは、
  新しい id で再起動されます（gem-agent ADR-0071 addendum）。

次の環境変数は、nagent が設定ファイルを通さず直接読みます:

- **`NAGENT_STATE_DIR`** は、テスト/訓練を隔離するために、state ルート全体
  （セッション、メモリ、作業ディレクトリ、監査ログ、worker の状態）の場所を変えます。
  launchd が起動する worker には効きません。
- **`NAGENT_MCP_STDERR=1`**（デバッグ用）は、MCP サーバーの stderr を端末に表示します。
- **`RUNEWIDTH_EASTASIAN`**（デバッグ用）は、CJK ロケールでも罫線がずれないように固定して
  ある文字幅の設定を上書きします。


### `[mcp].exclude` — このセッションで使わないもの

項目には、**サーバー**か、**あるサーバーのファンクション 1 つ**を書きます。

```toml
[mcp]
exclude = [
  "chrome-pilot",                 # サーバー全体
  "obsidian/patch_vault_file",    # サーバー配下の 1 ファンクション
  "obsidian/search_and_replace",
]
```

ここに書かなかったものはすべてモデルに宣言されます。空のままなら今までどおりに
動き、`.mcp.json` の意味も変わりません。

- **ここに書かれたサーバーは起動されません。** プロセスは作られず、
  資格情報にも触れず、ツール宣言にも載りません。それでも `/mcp` には表示されます。
  一覧の項目はサーバーではなく `.mcp.json` から取るためで、
  一度も起動しないまま元に戻せます。
- **ここに書かれたファンクションは宣言されません。** サーバーは他の
  ファンクションのために動き続けます。最後の 1 個をオフにしても、
  サーバーは動いたままで、何も宣言しない状態になります。プロセスを止めるには
  サーバー自体を項目に書きます。全ファンクションを除外した結果として、
  知らないうちに止まることはありません。
- **名前は完全一致。パターンはありません。** サーバー名を書けばその全体を指しますし、
  サーバー内のパターン（`search_*`）を許すと、気付かないうちに
  `search_and_replace` まで除外してしまいます。
- **何にも一致しない名前は起動時に報告します。** 提供元で改名されたサーバーや
  ファンクションの行が、効果のないまま残るのを防ぐためです。
- **組み込みツールは除外できません。** 内容を確認できる組み込みツールを外すと、
  同じ作業が `shell_exec` とシェルのリダイレクトで行われます。
  確認しにくくなるだけで、できることは減りません。

`/settings` では、同じことをテキストエディタなしで行えます。
MCP のセクションに設定済みのサーバーがすべて並び（Enter でそのサーバーの
ファンクションを開き、←→ で行をオン/オフ）、各行の値を決めたファイルも
表示されます。

変更は `policy.toml` に書かれ、**そのサーバー 1 本**の再接続で適用されます。
他のサーバーには影響しません。

- **ファンクションを切り替えたとき**は、動作中のサーバーを再起動せずに tools/list を
  取り直すだけです。起動時に失敗して動いていないサーバーなら起動します。
- **サーバーをオフにすれば**そのプロセスが止まり、**オンにすれば**起動します。
- **書き込むのはそのサーバーの状態全体**です。ファンクションを 1 つ切り替えても、同じ
  サーバーについて自分の設定ファイルに書いていた除外が失われることはありません。

このキーを書けるファイルは 3 つあり、**サーバーごとに、
最も優先度の高いファイルの記述だけが使われます**。あるサーバーの記述が
`policy.toml`（設定パネルが書く）にあれば、`config.toml` にあるそのサーバーの
記述は参照しません。プロジェクトの `.nagent.toml` は**除外の追加しかできません**。
他の 2 つが除外したものを戻せないので、プロジェクトの信頼は条件にしていません。
書式に誤りがあれば起動しません。書いたとおりに働かない除外は、
除外が無いより悪いからです。

この設定が保証するのは次のことだけです。**このランタイムは、
あなたが除外した名前を呼び出しません。** 次のことは保証しません:

- **サーバーの動作は制限しません。** サーバーの機能はそのまま残り、あなたの資格情報も
  使え、読むだけに見えるファンクションが副作用で書き込む可能性も残ります。
- **改名には追従しません。** `patch_vault_file` として除外したものが `write_note` という
  名前に変わって提供されれば、また宣言されます。

MCP には、クライアントが機能の種類で絞り込むための情報が無いので、
除外したい対象はファンクション名で指定するしかありません（gem-agent ADR-0077）。

## CLI フラグ

| フラグ | 内容 |
|---|---|
| `-p "<prompt>"` | 単発実行: 1 ターンだけ実行し、回答を stdout に出力し、変更系ツールを拒否する（`--auto` を付けたときを除く — gem-agent ADR-0053）。パイプで渡した stdin は nonce タグで囲んだデータとして添付し、プロンプト文としては決して扱わない（gem-agent ADR-0055）。EOF まで読み、2 秒経ってもパイプが開いたままなら stderr に表示する（gem-agent ADR-0067） |
| `--auto` | 自動承認モードで開始（gem-agent ADR-0004）。単発の `-p` で自動承認を有効にする唯一の方法で、そこでは `[agent].auto_approve` は無視される（gem-agent ADR-0053） |
| `--writable` | レーンの上限なし（既定の動作を明示するフラグ）。設定の `read_only = true` や `read_only_auto = true` を、この実行だけ無効にするときに使う。無効にしたことがコマンドラインに残る（gem-agent ADR-0080） |
| `--read-only` | セッションを `read` レーンに制限する。セッション専用の一時ディレクトリ（スクラッチ）の外は何も変えられない。`--no-sandbox` を付けた場合も、ファイルツールと、`write`/`operator` レーンを宣言した `shell_exec` は拒否される。ただし `read` レーンを宣言したコマンドは何にも制限されず、起動時の表示でその旨を伝える |
| `--auto-read-only` | 入力した内容に応じて、ランタイムがセッションを読み取り専用に切り替えることを許す。このフラグが有効にするのは入力の監視だけで、開始時の上限は `read_only` と他の 2 つのフラグで決まる。制限なしで開始して監視だけさせるには `--writable --auto-read-only` と書く。対話時のみ有効で、`-p` では上限をコマンドラインで指定し、プロンプトからは推定しない |
| `--allow <names>` | この実行の間だけ承認を求めないツールを、ツール名か `mcp__server__*` の形の接頭辞で指定する（繰り返し・カンマ区切り可。Block 判定の呼び出しには、この指定は効かない — gem-agent ADR-0053） |
| `-c` / `--continue` | このプロジェクトの最新セッションを再開 |
| `--resume <id>` | 特定セッションを再開 |
| `--title <text>` | セッションのタイトル（詳細設計 §26.4）。起動のときに付けるか、`-c`/`--resume` と一緒なら再開したセッションのタイトルを変える。空白などを整えた後で 80 字まで。超えるか、整えて空になれば、何も始めずにエラーで止まる。`-p` と一緒には使えない |
| `--thinking <level>` | この実行だけ `[model.main].thinking` を上書き: `minimal`\|`low`\|`medium`\|`high`\|`xhigh`（kind=openai の main では `none` と `max` も）、または `default`（設定済みのレベルを使わない）。使えるレベルはモデルによって違う（gem-agent ADR-0025、gem-agent ADR-0118） |
| `--config <path>` | 別の設定ファイルを使う。モデル設定ファイルは、そのファイルの隣の `models/` から読む。指定したファイルが無いと起動しない。空のパス（`--config ""`）でも起動しない |
| `--mcp <on\|off>` | この実行だけ `[mcp].enabled` を上書き — `off` は MCP サーバーをまったく起動しない。`-p` をパイプラインで使うときは、たいていこれでよい（gem-agent ADR-0039） |
| `--no-sandbox` | Seatbelt サンドボックスを無効にする（デバッグ専用）。すべての `shell_exec` にあなたの承認が必要になり、ポリシーでも auto モードでも省略できない（gem-agent ADR-0073 §5） |
| `--add-dir <path>` | プロジェクト外のディレクトリを `write` のルートとして追加する（繰り返し指定可。`[directories].write` に加わる）。ファイルツールと write・operator レーンが、プロジェクトと同じように書き込める。永続ファイルの名前（`AGENTS.md`・`.mcp.json`・`.git/hooks` など）もプロジェクトと同じく保護する。中にある指示ファイル・MCP サーバー・skill は読み込まない（gem-agent ADR-0099） |
| `--read-dir <path>` | ディレクトリを `read` のルートとして追加する（繰り返し指定可。`[directories].read` に加わる）。外付けボリューム上や `~/Library` の下にあっても、ファイルツールと read レーンで読める。書き込みは、operator レーンも含めてどのレーンでもできない。`--add-dir` と `--read-dir` が受け付けないパスは[下](#追加できないディレクトリ)に示す |
| `sessions` | 再開可能なセッション一覧。タイトルのあるセッションは、最初の依頼の代わりにタイトルを表示する |
| `workdirs` | このプロジェクトのセッション作業ディレクトリ一覧。`workdirs clean [session-id]...` は確認のうえ削除（gem-agent ADR-0058、[sessions](sessions.ja.md) 参照） |
| `worker` | 常駐の worker（Phase 3。詳細設計 §10）。サブコマンドは[下](#worker-のサブコマンド)に示す。詳しくは[自律実行](worker.ja.md) |
| `trust` | このプロジェクトの信頼状態と信頼済みファイルを表示。`--accept` で現在の内容を信頼済みとして記録、`--config <path>` で別の設定ファイルを読む（gem-agent ADR-0074）。設定ファイルの読み方は[下](#trust-と設定ファイル)に示す |
| `import gem-agent\|lagent` | 以前のランタイム（gem-agent・lagent）の設定と状態を nagent の場所にコピーする。`--dry-run` は一覧を表示するだけで何も書かない。`--project` はこのプロジェクトの `.gem-agent.toml` か `.lagent.toml` を `.nagent.toml` にコピーする（[下](#gem-agent-か-lagent-から取り込む)） |
| `migrate` | v0.11 までの書き方の `config.toml` にあるモデルの設定を、隣のモデル設定ファイルへ移す。`--dry-run` は内容を表示するだけで何も書かない。`--config <path>` は対象のファイルを指定する。`--set <名前>` はモデル設定ファイルの名前を決める。`--yes` は尋ねずに書く（[下](#v011-までの-configtoml-を移す)） |

文字列を取るフラグに空の値を渡すと、どのコマンドも、処理を始める前にエラーで
終わります（`-p "$UNSET"`、`--resume ""`、`--add-dir ""`、`--allow ""` など。
詳細設計 §24）。メッセージは
`<フラグ> was given an empty <何が>: <どうするか>` の形です。

- **理由**: もし空の値を「フラグが無い」と解釈すると、`-p ""` は対話の起動になり、
  パイプの入力が利用者の入力した行として読まれ、`[agent].auto_approve` が
  効いてしまいます。
- **例外**: `--model` だけは、値が何であっても「廃止した」というエラーになります。
- **変わらないもの**: 位置引数（`nagent ""`）と、空白だけの値の扱いです。

### 追加できないディレクトリ

`--add-dir` と `--read-dir` は、次のパスを受け付けず、理由を示して起動を止めます:

- `/`、ホーム、プロジェクトを含むもの
- `~/.config/nagent`・状態ディレクトリ・資格情報の置き場所の中にあるか、それを含むもの
- 共有の一時ディレクトリや `/dev` の中にあるか、それを含むもの
- `/Volumes` や `/Network` そのもの（その中のディレクトリは追加できます。gem-agent ADR-0114）

`--add-dir` では、さらに次のパスも受け付けません:

- `~/Library` の下にあるもの。ただし同期フォルダー（`~/Library/CloudStorage` の中の
  プロバイダーのアカウントのフォルダーとその下、iCloud Drive）は除きます
- 使っている設定ファイルを含むもの
- nagent の保護対象の場所の中にあるか、それを含むもの。保護対象の場所は、手順書セット、
  `--config` の隣のファイル、設定・状態のディレクトリのすぐ下のリンクの先です
  （[承認](approval.ja.md)）

`[directories]` に書いたパスのうち次のものは、起動を止めずに注記を表示して無視します
（gem-agent ADR-0114）:

- プロジェクトを含むもの
- プロジェクト・作業ディレクトリ・ほかの追加ディレクトリのどれかにすでに含まれているもの
- 今は存在しないもの
- 保護対象の場所の中にあるか、それを含む write ルート

同じパスを 2 回与えても 1 つのルートになります。

### `worker` のサブコマンド

| サブコマンド | 内容 |
|---|---|
| `worker install` | launchd に登録して起動する |
| `worker status`・`worker pause`・`worker resume`・`worker stop` | どの状態からでも操作する |
| `worker uninstall` | 登録を外す |
| `worker preflight` | worker が使うディレクトリを一覧し、macOS のアクセス許可のダイアログを、あなたが操作しているうちに表示させる |
| `worker runbooks` | `[worker].runbooks` が指す手順書セットを検査する。`worker runbooks confirm <名前>` は手順書 1 本を確認済みにする |
| `worker reload` | worker に手順書セットを読み直させる |
| `worker ledger` | 台帳を一覧する。`show`・`approve`（`--overrule` で評価器の拒否を覆す）・`reject`（`--reason`）・`cancel`・`retry` で 1 件を操作する（詳細設計 §11） |
| `worker run` | launchd が起動するコマンド |
| `worker exec` | worker が子ごとに起動するコマンド（手順書の範囲に制限した `-p` のセッション。ADR-0003） |

### `trust` と設定ファイル

`trust` が設定ファイルを読むのは、`trusted_projects` と `pin_trusted_files` のためだけです。

- **エラーになるもの**: 読めないファイル、解析できないファイル。`--config` で指定した
  無いファイルと空のパスもエラーです。
- **検査しないもの**: 起動に必要なほかの項目が揃っているか、ほかの値が正しいか。
- **`pin_trusted_files = false` のとき**: 記録の代わりに `trusted files: not compared` と
  表示します。

## v0.11 までの config.toml を移す

v0.11 までは、`[backend.<name>]`・`[model.<use>]`・`[models.<set>.<use>]` の
表を `config.toml` に書いていました。今は、隣の `models/<name>.toml`
（モデル設定ファイル）に書き、`config.toml` では `[model]` の `set` でその
1 つを指定します。これらの表が `config.toml` に残っていると、
nagent は起動を止め、このコマンドを案内します。

```bash
nagent migrate --dry-run
```

これは、書き込む内容を表示するだけで、何も書きません。`--dry-run` を外すと、
同じ一覧を表示し、確認を求めてから書き込みます。

| ファイル | 中身 |
|---|---|
| `models/<name>.toml` | `[backend.*]` と `[model.*]` の表。コメントも含めて、あなたが書いたとおりです。`<name>` は main が使うプロファイルの名前か、`--set` で指定した名前です |
| `models/<set>.toml` | 名前のついたモデル設定ごとに 1 つ。その表を `[model.<use>]` として書き、使うプロファイルも含めます。手順書の `model_set` には、これまでどおりの名前を書きます |
| `config.toml.before-migrate` | 元のままのファイル |
| `config.toml` | 上の表を除いた同じファイル。除いた場所に `[model]` と `set` を置きます。ほかの行は変わりません |

書き込む前に、新しいファイルを検査します。読み込めること、
そして用途ごとのプロファイル・モデル・思考レベル・コンテキストウィンドウが元の
ファイルと同じになることを（名前のついたモデル設定ごとにも）確認します。
そのため、確認済みの手順書の項目のフィンガープリントは変わりません。
この検査に通らないときや、テキストのまま移せない書き方（名前のない `[backend]`
や `[model]` の表、ドットでつないだキー、インラインテーブル）のときは、
何も書かずにその旨を表示します。その場合は手で移してください。

- すでにあるファイルは置き換えません。書き込もうとする内容とまったく同じなら、
  そのままにして先へ進みます。違えば止まります。`config.toml` は最後に置き
  換えるので、途中で止まっても、もう一度実行すれば完了できます。
- `config.toml` がリンクのときは、リンクは残し、リンク先のファイルを置き
  換えます。`models/` とバックアップは、リンクと同じ場所に置きます。
- `[telemetry.cloud_logging]` が有効で `project` が無いときは、
  nagent がこれまでプロファイルから取っていたプロジェクトを、そこに書きます。
  今の nagent は、プロファイルからは取りません。
- ファイルの記述だけでは決まらないモデルの設定（プロファイルの `project` や
  main のモデル名を環境変数から取っていたもの）は、移しません。
  そのキーを `config.toml` に書いてから、もう一度実行してください。
- 移すのは 1 つのファイルだけです。既定のファイルか、`--config` で指定した
  ファイルです。`config.toml` を複数持っているなら、それぞれに 1 回ずつ
  実行します。
- 端末が無いところでは、`--yes` を付けたときだけ書きます。

worker を登録しているなら、続けて `nagent worker reload` と
`nagent worker status` を実行します。古い書き方のファイルで起動した worker は、
これらを実行するまで手順書セットを使わず、何も起動しません。

## gem-agent か lagent から取り込む

`nagent import gem-agent` と `nagent import lagent` は、
以前のランタイムでためた設定や状態を、nagent の場所にコピーします（詳細設計
§4）。一覧は標準出力に表示します。`--dry-run` は一覧を表示するだけで、
何も書きません。

| コピーするもの | コピー元（gem-agent。lagent も同じ形） | コピー先 |
|---|---|---|
| 設定 | `~/.config/gem-agent/config.toml` | `~/.config/nagent/models/gemini.toml`（lagent からは `models/local.toml`）と `~/.config/nagent/config.toml`（下の変換を通す） |
| MCP サーバー | `~/.config/gem-agent/mcp.json` | `~/.config/nagent/mcp.json` |
| 指示ファイル | `~/.config/gem-agent/{AGENTS,AGENT,CLAUDE,GEMINI}.md` | `~/.config/nagent/` |
| スキル | `~/.config/gem-agent/skills/<name>/` | `~/.config/nagent/skills/<name>/`。リンクにせずコピーする（gem-agent ADR-0076）。リンクで置かれたスキルはリンク先からコピーし、スキルの中のリンクはたどらない |
| リスクルール | `~/.config/gem-agent/risk-rules.md`、gem-agent の状態ディレクトリにあるプロジェクトごとの規則 | nagent の同じ場所 |
| 承認の方針と信頼 | `~/.config/gem-agent/policy.toml` | `~/.config/nagent/policy.toml`。`.gem-agent.toml`（`.lagent.toml`）の信頼の記録（ピン）は除く。nagent が読むのは `.nagent.toml` だから |
| メモリ | `<state>/memory/global/*.md` と `<state>/memory/projects/<プロジェクト>/*.md` | nagent の状態ディレクトリの同じ場所。どのプロジェクトのディレクトリかは `.project` ファイルで判断し、それが無いものはコピーせず、一覧にその旨を表示する。64 KiB を超えるファイルと、nagent に同じ名前のものがあるファイルも同じ |
| 永続ファイルの記録 | `<state>/<project>/persistent.json`・`added-persistent.json` | nagent の状態ディレクトリ。最初の起動で、永続ファイルがすべて「新しい」と報告されるのを防ぐ |

コピーしないもの: transcript、作業ディレクトリ、使用量の記録、キャッシュ。
以前の状態ディレクトリは `~/.local/state/gem-agent`（または `lagent`）です。
`GEMAGENT_STATE_DIR`（`LAGENT_STATE_DIR`）で場所を変えていれば、その場所です。

**規則。** 以前のランタイムのディレクトリは読むだけです。
nagent の側にすでにあるファイルは置き換えず、その項目は「コピーしない」として
一覧に表示します。コピーしたいときは、nagent の側のファイルを先に消します。
同じ名前のスキルとメモリも、nagent の側のものを残します。終了コードは、
コピーしなかった項目があっても 0 で、書き込みに失敗したときだけ 0 以外です。

**変換。** 以前のランタイムの設定ファイル 1 つから、次の 2 つのファイルを書きます。権限は
どちらも 0600 です。
元のファイルのコメントはコピーされません。

- **`config.toml`**: nagent と共通のセクション（`[sandbox]`・`[agent]`・`[mcp]`・
  `[tui]`・`[telemetry]`・`[approval]`・`[hooks]`・`[directories]`）を書かれたまま
  コピーし、そこに `[model]` の `set` を追加します。
- **モデル設定ファイル**: 接続先と用途の表を、`models/gemini.toml`（gem-agent から）か
  `models/local.toml`（lagent から）に書きます（設計 §23.9）。

2 つのファイルは、書き込む前に、nagent 自身の読み込み処理で組み合わせて検査します。
次の場合は、書かない値やファイルがあります:

- **環境変数から取っていた値**: 以前のランタイムがファイルではなく環境変数から取っていた
  値（gem-agent の project を `GEMAGENT_PROJECT` か `GOOGLE_CLOUD_PROJECT` から、
  モデル名を `GEMAGENT_MODEL` か `LAGENT_MODEL` から）は書き込まず、どのファイルの
  どのキーに書けばよいかを一覧に表示します。nagent はモデルの設定を環境変数から
  読まないので、そのキーを書くまで起動しません。
- **Cloud Logging の project**: gem-agent の `[gcp]` に `project` が無く、テレメトリが
  `backend = "gcp"` のときの `[telemetry.cloud_logging].project` も、同じ扱いです。
- **ほかの理由で読み込めないとき**: 理由を示して、どちらのファイルも書きません。

一覧には、移した値をすべて表示します。`api_key` は名前だけを表示し、値は表示しません。

**gem-agent のキー。** 次のように移します。元のファイルに書いていなかった項目は
書き込まないので、各用途に割り当たるモデルは gem-agent のときと同じです。

| gem-agent | nagent |
|---|---|
| `[gcp]`、`[model].safety` | `[backend.gemini]`（`kind = "vertex"`） |
| `[model].name`・`thinking`・`context_window` | `[model.main]` |
| `risk`・`summary`・`librarian` とその `_thinking` | `[model.risk]`・`[model.summary]`・`[model.librarian]` |

**lagent のキー。** 次のように移します:

| lagent | nagent |
|---|---|
| `[llm].provider`・`base_url`・`api_key` | `[backend.local]`（`kind = "openai"`） |
| `model`、`reasoning_effort` | `[model.main].name`、`thinking` |
| `risk_model`、`risk_reasoning_effort` | `[model.risk]` |
| `[model].context_window` | `[model.main].context_window` |
| `[mcp].advertise = "deferred"` | `"on-request"` |

- **評価器の既定値**: lagent の既定値を、`[model.risk].thinking = "none"` と明示的に
  書き込みます。
- **`"on-request"` になったとき**: 一覧には、nagent ではモデルが MCP のツールを
  `mcp_call` で呼び出すことと、main がローカルのモデルの場合は未検証であること（その場合は
  `"all"` を使う）を表示します。検証したのは Gemini だけで、ホスト型のモデルでも
  未検証です。
- **`advertise` を書いていないとき**: nagent の既定の `"all"` になり、一覧にその旨を
  表示します。
- **`[approval].model_tier`**: これにあたるキーが nagent に無いので、コピーしません。`--auto` の
  ときは、Review の呼び出しすべてをモデルが判定します。

**両方の取り込み。** 2 回目の取り込みは、`config.toml` があるので、
それを置き換えず、取り込み元のモデル設定ファイルだけを書きます（1 回目が
gem-agent なら `models/local.toml`）。一覧には、次のことを表示します:

- **残りの設定**: 取り込み元の残りの設定はコピーせず、何が書かれていたかを表示します。
- **追加したファイルの使い方**: 追加したモデル設定ファイルを使うには、`config.toml` の
  `set` を書き換える必要があることを表示します。
- **同じ名前のモデル設定ファイルがすでにあるとき**: 書かずにその旨を表示します。
- **`config.toml` だけを消して取り込みをやり直したとき**: 新しい `config.toml` が指す
  モデル設定ファイルは今回の取り込みで書いたものではなく、置き換えてもいないことを
  表示します。

**以前のランタイムの環境変数。** シェルに設定されているもの（`GEMAGENT_*`・
`LAGENT_*`）の名前だけを表示し、値は表示しません。nagent はそれらを読まず、
子プロセスの環境からも取り除かないので、以前のランタイムを使わなくなったら
unset してください。

**プロジェクト。** `.gem-agent.toml` か `.lagent.toml` があって `.nagent.toml`
が無いプロジェクトでは、起動時に、そのファイルと取り込みのコマンドを 1 行で
表示します。`nagent import --project` がそれを `.nagent.toml` にコピーします
（両方のファイルがあるときは、ランタイムの名前も指定します）。

- 元のファイルはそのまま残します。
- nagent が読み込めない内容になる場合は書き込まず、プロジェクトの外を指すリンクは
  読みません。
- nagent は `.nagent.toml` も、プロジェクトのほかのファイルと同じく、信頼した時点の
  内容と照合します。そのため、信頼済みのプロジェクトでは、次の起動で信頼するかどうかを
  確認します（gem-agent ADR-0074）。

## テレメトリ（gem-agent ADR-0035）

監査イベントは、最大 3 つの送信先に届きます（詳細設計 §6.1）。
送信先ごとの表で有効にします。有効にした送信先には、どれにも同じイベントが
届きます。

| 表 | 既定 | 送信先 |
|---|---|---|
| `[telemetry.local]` | 有効 | `~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`。イベントごとに 1 行の JSON（`time`・`event`・`session_id`・`attributes`・`resource` — 版・プロジェクト・main のプロファイルと種類） |
| `[telemetry.otlp]` | 無効 | 自分で用意したコレクターへ OpenTelemetry のログレコードを送る。`protocol`（`grpc` か `http`）・`endpoint`・`insecure`・`headers_file` |
| `[telemetry.cloud_logging]` | 無効 | Vertex と同じ ADC で **Cloud Logging** に直接書く。コレクターの用意は不要で、Logs Explorer でのログ名は `nagent`（`logging.googleapis.com` の有効化と `roles/logging.logWriter` が必要）。`project` は有効にするなら必須で、書かなければ起動を止め、足りないキーの名前を示す。書き込み先は書かれた `project` だけで決まり、モデルの設定には従わない |

ローカルのログのディレクトリは 0700、ファイルは 0600 です。`max_file_bytes`（16 MiB）が
1 日のファイルの上限、`retain_days`（30）が何日分のファイルを残すかです。古いものは起動時に
消します。消すのは、ファイル名が日付の形のものだけです。

ローカルのログの書き込みが、セッションを待たせることはありません。
1 行ずつキューを経由し、1 つの書き込み処理がファイルに書きます。
キューが満杯のとき、その日のファイルが上限に達したとき、
書き込みに失敗したときは、その行を捨てて件数を数えます。
捨てた行があれば件数を `/usage` に表示します。各セッションは最後に、
そのセッションで捨てた件数（無ければ 0）を `telemetry.dropped` イベントとして記録します。

### イベント

どのイベントにも、サービス・セッション・プロジェクト・ホスト・main のプロファイルが、
リソース属性として付きます。ファイル検索のように作業を任された
エージェントのイベントには、その名前が `agent` として付きます。手順書の本文・
タスクの文章・要約は、どのイベントにも記録しません。

**セッションとモデルの呼び出し**

| イベント | 記録するとき | 属性 |
|---|---|---|
| `session.start` | セッションが始まった | `model`（main のモデル）、`sandbox`、`auto_approve`、`mcp_servers`、`mcp_preloaded_tools`（`advertise = "on-request"` のとき）、用途ごとの `<use>.backend`・`<use>.backend_kind`・`<use>.model`・`<use>.thinking` |
| `session.end` | セッションが終わった | — |
| `turn.end` | ターンが終わった | `rounds`、`duration_ms`、`outcome`、`started_by`（`operator`。通知が始めたターンなら `notice`） |
| `model.usage` | モデルの呼び出しでトークンを使った | `purpose`、`backend`、`backend_kind`、トークン数（`prompt_tokens`・`output_tokens`・`thought_tokens`・`cached_tokens`・`cache_write_tokens`・`tool_prompt_tokens`・`total_tokens`）、時間（`call_ms`・`attempt_ms`・`first_chunk_ms`・`since_prev_ms`）、main の呼び出しでは `prefix`・`history`・`history_cause` |
| `prompt.composition` | システムプロンプトかツールの宣言を組み立てた（次の main の呼び出しの前に記録） | `causes`、`prefix`、`system_bytes`、部分ごとの `part_<name>_bytes`、`decl_builtin`、`decl_builtin_bytes`、`decl_mcp`、`decl_mcp_bytes`。大きさだけで、本文は記録しない |
| `model.switch` | `/model` か再開によって会話が別のモデル設定ファイルへ移った、または移すのを取りやめた | `cause`（`switch`・`resume`）、`outcome`（`switched`・`declined`）、`set`、`new_destinations`（件数）、`session.start` と同じ形の用途ごとの値。プロジェクトやアドレスは記録しない（詳細設計 §30.11） |
| `compaction` | 会話の古い部分を要約した | `messages_summarised`、`messages_kept` |
| `media.upload` | 添付ファイルをバケットにアップロードした | `bytes`、`uri` |

**ツール・承認・設定**

| イベント | 記録するとき | 属性 |
|---|---|---|
| `tool.call` | ツールが呼び出された | `tool`、`mutating`、`detail` と `purpose`（それぞれ 300 文字で切る）、`duration_ms`、`outcome`（`ok`・`error`・`denied`・`skipped`・`interrupted`・`abandoned`）、`via_mcp_call`（`mcp_call` を通した呼び出し）、`shell_exec` では `lane`（`read`・`write`・`operator`。サンドボックスによる制限が効いていないときは `unverified:` か `unconfined:` が前に付く） |
| `tool.late_return` | 待つのをやめた呼び出しが、後から戻ってきた（gem-agent ADR-0065） | `tool`、`mutating`、`duration_ms`、`outcome`、`origin_session_id` |
| `approval.decision` | 呼び出しが承認または拒否された | `tool`、`decision`（`approved`・`denied`）、`source`（何が決めたか：`hook`・`ceiling`・`auto_rule`・`auto_model`・`gate`、読み取り専用の解除なら `operator`）、`must_prompt`、`reason`、`lane` |
| `mode.change` | セッションの途中で設定が変わった | `setting`（`auto_approve`・`read_only`・`read_only_auto`）、`to`、`by`（`operator`・`auto`） |
| `integration.reload` | `/mcp reload` か `/skills reload` によって、使えるツールが変わった（gem-agent ADR-0039） | `kind`（`mcp`・`skills`）、`servers`、`tools` |

**アラーム・バックグラウンドジョブ・通知**

| イベント | 記録するとき | 属性 |
|---|---|---|
| `background.alarm` | アラームが設定された、鳴った、取り消された（詳細設計 §20.15） | `op`（`alarm_set`・`alarm_fired`・`alarm_cancelled`）、`by`、`late_ms`、`origin_session_id`。メモは記録しない |
| `background.job` | バックグラウンドジョブが始まった、終わった | `op`（`job_started`・`job_ended`・`job_stopped`・`job_timed_out`・`job_failed`・`swept`）、`by`、`lane`、`exit_status`、`duration_ms`、`origin_session_id`。コマンドも出力も記録しない |
| `notice.turn` | 通知がターンを始めた、または上限に達して保留された | `outcome`（`started`・`held_at_bound`）、`notices`、`chain`（あなたの前の入力の後に、通知が始めたターンの数） |

**worker**

| イベント | 記録するとき | 属性 |
|---|---|---|
| `worker.state` | worker の状態が変わった | `from`、`to`、`reason`、`version` |
| `worker.day` | worker がその日に動いていた（起動したときと、日が変わったときに記録） | `date`、`max_file_bytes` |
| `trigger.fired` | トリガーが手順書を起動した、または予定の時刻になった（詳細設計 §10.10） | `kind`、`schedule`、`runbook`、`scheduled_at`、`fired_at`、`late_sec`、`outcome`。状態によるトリガーなら `cause`（`idle`・`ledger`）、外部からの呼び出しなら `source`（呼び出し元のタグ）と `calls`（呼び出しの数） |
| `trigger.missed` | 予定の時刻に実行されなかった（詳細設計 §10.10） | `kind`、`schedule`、`count`、`from`、`to`、`reason` |
| `trigger.call` | 外部からの呼び出しを判定した（詳細設計 §27.8、§29.12） | `call_id`、`runbook`、`source`、`outcome`、`reason`。入力つきなら `inputs`（数）と `input_bytes`（合計の大きさ）。入力の名前と値は記録しない |
| `discovery.result` | 発見の手順書が、見つけたタスクを報告した | `runbook`、`run_id` と、件数の `reported`・`accepted`・`duplicate`・`dropped`・`runbook_disabled`（無効にしている手順書へ送られたもの） |
| `intake.evaluation` | 評価器が、発見されたタスクを判定した | `id`、`runbook`、`evaluator`、`verdict`、`code`、`model_set`、`try` |
| `ledger.state` | 台帳の項目の状態が、worker またはあなたの操作で変わった | `id`、`runbook`、`from`、`to`、`reason`、`attempts` |
| `runbook.change` | 手順書セットが変わった（詳細設計 §12.10） | `runbook`、`op`、`fingerprint`、`previous`、`loaded`（worker が新しいセットを読み込んだか） |
| `run.start` | 子プロセスが手順書の実行か、発見したタスクの評価を始めた（詳細設計 §11.13） | `runbook`、`kind`、`run_id`、`entry_id`、`attempt`、`model_set`、`cleared_by`（開始を許可した根拠：`ledger`・`intake`・`confirmed`） |
| `run.end` | その実行か評価が終わった（詳細設計 §11.13） | `runbook`、`kind`、`run_id`、`entry_id`、`attempt`、`outcome`、`reason`、`awake_sec`（Mac がスリープしていなかった秒数）、`missing_tools`、`tokens`、`denials` |
| `budget.usage` | 子プロセスが終わるまでに使った量 | `run_id`、`kind`、`runbook`、`tokens`、`calls`、`unmetered`（使用量が返らなかった呼び出し）、`web_search`、`day_total`、`daily_tokens`、`stopped`（停止の原因になった上限） |
| `budget.exhausted` | 1 日の上限に達した、またはその記録を読めなかった | `budget`（`tokens`・`runs`・`intake`）、`used`、`limit`、`unreadable` |
| `breaker.state` | 手順書の連続失敗の数が変わった、またはブレーカーが作動した、解除された | `runbook`、`count`、`limit`、`reason`、`tripped` |
| `notify.sent` | 通知先の 1 つに通知を送った | `kind`、`channel`（`desktop`・`command`）、`outcome`（`sent`・`failed`・`timeout`）、`count`。通知の文は記録しない |

**ログと取り込み**

| イベント | 記録するとき | 属性 |
|---|---|---|
| `telemetry.dropped` | セッションが終わるとき（1 回）。ローカルのログが有効なら、書けなかったイベントが無くても記録する | `dropped`（そのセッションで書けなかったイベントの件数。無ければ 0） |
| `import.done` | `nagent import` が終わった | `from` と、項目の種類ごとの件数 |

**記録するのはメタデータだけです。** プロンプト・応答・ファイルの内容・思考サマリは
記録しません。全文の記録は、これまでどおりローカルの transcript にあります。
ただし `tool.call` には注意してください。シェルコマンドでは、`detail` がコマンド行
そのものになります。ローカルのファイルを本人だけが読める権限にしているのは
このためです。

### 送信先

- **設定できる場所。** 送信先を有効にしたり指定したりできるのは、グローバルの設定
  ファイルだけです。プロジェクトの `.nagent.toml` からは設定できない作りになっています。
- **Cloud Logging。** エントリは `project_id` をラベルにした `global` モニタード
  リソースを持ちます。このリソースは自動検出ではなく固定で指定しています。
  クライアントの作成時にネットワークへ接続しないので、有効にしても起動時間は
  増えません（gem-agent ADR-0068）。
- **OTLP の認証ヘッダー。** `[telemetry.otlp].headers_file` から読みます。モード 0600
  の JSON ファイル（慣例として `~/.config/nagent/auth.json`、ヘッダー名 → 値）です。
  ファイルにしておけば、環境変数が引き継がれない launchd・cron・新しいシェルからの
  起動でも使えます。未設定なら標準の `OTEL_EXPORTER_OTLP_HEADERS` を使います。
- **失敗したとき。** テレメトリがセッションを止めることはありません。送信に失敗すると
  stderr に 1 回だけ警告し、以後は何も表示せずにセッションを続けます。終了時に
  残りを送り終えるのを待つのは、最大 3 秒です。

gem-agent のように 1 つの `[telemetry]` の表にまとめた書き方（`enabled`・
`backend`・`endpoint`・`insecure`・`headers_file`）は、読み込み時にエラーとし、
代わりに書く表を示します。`nagent import gem-agent` を使えば変換できます:

- `backend = "gcp"` は `[telemetry.cloud_logging]` に変換し、`[gcp]` の `project` を
  その `project` に書きます。
- otlp の 2 種類は、protocol を付けて `[telemetry.otlp]` に変換します。

## コンテンツフィルタ

Vertex はリクエストとレスポンスの両方にコンテンツフィルタを適用します。
フィルタが作動した場合、nagent は**空の応答を表示するのではなく、
API が返した理由を示して「ブロックされた」と報告**し、**1 回だけ
自動リトライ**します。

リトライするのは、**フィルタの結果が毎回同じとは限らず**、同じリクエストでも次の試行では
通ることが多いためです。毎回同じにならないのは、判定の対象が、その試行で生成された
テキストだからです。
インシデント対応の手順書をコンテキストに含む同一のリクエストで
実測したところ、**`[backend.<name>].safety` の設定に関係なく**、
ブロックされる試行と通る試行がありました。

リトライもブロックされた場合は、その旨を報告します。依頼の範囲を絞る、
`/clear` で大きな文書をコンテキストから外す、といった対処が有効です。

`[backend.<name>].safety` は調整可能な 4 カテゴリの閾値を変更します（`SAFETY`
由来のブロックには有効ですが、**`PROHIBITED_CONTENT` はこの設定が
及ばない別系統のフィルタ**である点に注意）:

| 値 | 効果 |
|---|---|
| `default` | プロバイダー既定の閾値 |
| `relaxed` | 確信度が高いものだけブロック |
| `off` | 該当カテゴリではブロックしない |

緩めるかどうかは意図的な判断であるべきなので、既定値は変更して
いません。

## エンドポイント

既定は `global` です。データの所在地に要件がある場合は `location = "us"` または
`"eu"` を設定してください。使えるエンドポイントはモデルの系列で違います:

- **Gemini 3 系**: 2026-09 時点で、global エンドポイントと `us` / `eu` マルチリージョンから
  提供されています（Vertex のモデルページによる; `global` と `us` は gemini-3.8-flash /
  gemini-3.7-flash で実測）。`us-central1` のような単一リージョン指定は 404 になります
  （実測）。
- **Gemini 2.5 系**: `us-central1` 等の単一リージョンで動作するので、使う場合は `location`
  をそちらに設定してください。

Vertex の一時障害（429/5xx）は指数バックオフでリトライします。

## OpenAI 互換のプロファイル

`kind = "openai"` のプロファイルは、OpenAI 互換の chat/completions API に
対応したサーバーに接続します。手元のマシンの LM Studio、mlx-serve、Ollama などのほか、
Amazon Bedrock のようなホスト型のエンドポイントも使えます（取扱説明書 15.17）。
接続には標準ライブラリの HTTP クライアントを使います（SDK は使いません。lagent の
クライアント、設計 §3.3）。

`provider` が決めるのは、コンテキスト長をどこに問い合わせるかだけです:

| サーバー | 問い合わせ先 |
|---|---|
| LM Studio | `/api/v0/models/<id>` |
| mlx-serve | `/v1/models` |
| Ollama | `/api/show` |
| 汎用の `openai` | 無い。`[model.main].context_window` が必須 |

429・5xx・切れた接続・途中で切れたストリームは、Vertex と同じバックオフで再送します。
ただし、再送するのは応答がまだ何も届いていないときだけです。

この kind では、セッションの動作が次の点で Vertex と違います。どの違いも、
該当する場面で表示します。

| 何が | kind=openai では |
|---|---|
| `web_search` / `web_fetch` | main（`web_search`）か summary（`web_fetch`）のプロファイルが kind=vertex のときだけ登録します。登録しなかったツールは、代わりになる MCP サーバー（brave-search、web-fetch）と一緒に、起動時の注記に表示します |
| PDF・音声・動画 | 送りません。`@` での参照と、PDF への `read_document` は、理由を付けて拒否します。画像と、Office のファイルから取り出したテキストは、Vertex と同じく使えます |
| `thinking` | `reasoning_effort` として、設定した語のまま送ります。`none` と `max` を受け付けるのはここだけです（設計 §2.3・§21.3） |
| プロンプトキャッシュに書いたトークン | usage の `prompt_tokens_details.cache_write_tokens` を、返ってきたとおりに、使用の記録の `cache_write` に入れます。サーバーがこの数を返さなければ 0 です（設計 §21.4） |
| コンテキストウィンドウ | サーバーに問い合わせます。答えが無くても値を仮定しません（Vertex では 1M と仮定します）。大きさは不明のままになり、使用量のゲージと自動の要約は止まります。このとき、`[model.main].context_window` を設定するよう促す通知を表示します |
| 解析できないツールの引数 | 引数が JSON の object でない呼び出しは、実行せず、モデルに理由を返します。その呼び出しは、フック・承認・ツールのどれにも渡りません。出力の上限で途中で切れた呼び出しには、内容を省かずに作業を分割する方法を返します |
| mlx-serve 上の `[model.risk]` | サーバーの一覧に無いモデル名なら、起動を止めます。mlx-serve は、どんな名前を指定しても、読み込み済みのモデルで応答するためです |
| ステータス行 | データが 90 秒届かないと、ストリームが止まった可能性があると警告します（Vertex では、切れた接続を通信層が自分で検出して報告します） |
| システムプロンプトでモデル自身を説明する行 | Gemini ではなく、OpenAI 互換のサーバーで動くモデルだと書きます |

**API キー。** 秘密にしたいキーは別のファイルに書き、`api_key_file` でそのファイルを
指定してください（詳細設計 §10.6）。モデル設定ファイルに書いた `api_key` は、`cat` の
ような read レーンのシェルコマンドで読めます。つまり、そのコマンドを呼び出したモデルにも
読めます。設定ディレクトリは、read レーンから読める状態だからです（gem-agent ADR-0076）。

キーのファイルは、次の条件をすべて満たすように置きます。そうすれば read レーンから
読めません:

- 所有者があなたで、権限が 0600 かそれより狭い。
- サンドボックスがもともと読み取りを拒否する場所（資格情報のディレクトリである
  `~/.config/nagent/keys/`）にある。

nagent は、キーのファイルを次のように検査します:

- **リンクと `..`**: パスの中のものを先にすべて解決し、実際のファイルが、実際のホームの下の
  資格情報のディレクトリにあることを条件にします。解決した先が read レーンで読める場所に
  なるリンクは拒否します。
- **ハードリンク**: 2 つ以上の名前を持つファイルは拒否します。
- **開き方**: ファイルを開くときはリンクをたどらず、待ち状態にもなりません（FIFO は
  待たずに拒否します）。

`api_key` と `api_key_file` を両方書くとエラーです。環境変数 `NAGENT_API_KEY` は
読みません。設定されていると nagent は起動しません（設計 §23.5）。

**トレース。** `trace` を設定すると、1 回の試行ごとに
`<時刻>-<番号>-request.json` と `<時刻>-<番号>-response.sse` をその
ディレクトリに書きます。中身は、リクエストの本文と、サーバーが送ったとおりの
応答です。会話全体が推論も含めてそのまま入るので、ディレクトリは 0700、
ファイルは 0600 で作ります。
