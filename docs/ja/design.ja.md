# 詳細設計: nagent

> Date: 2026-11-30
> Status: 承認済み（2026-11-30）
> 上位文書: [architecture.ja.md](architecture.ja.md)、[nagent-rfp.ja.md](nagent-rfp.ja.md)
> 測った版: gem-agent 97eb24f（v0.110.1）、lagent 8c9ad65
> 範囲: Phase 2 は全部。Phase 3 は境界と型だけ（§9）で、各段の詳細は段の初めに追補する

## 1. 共通の取り決め

- **移し方**：gem-agent 97eb24f の `cmd/` と `internal/` を出発点にする。lagent からは、片方にしか無い機能と `internal/llm` の OpenAI 互換の実装を足す。各パッケージの doc コメントに、移した元のリポとコミットを書く。
- **コメントの ADR の参照**：「ADR-0073」のような参照には、「gem-agent ADR-0073」「lagent ADR-0032」とリポの名前を付ける。nagent の決定は `docs/{en,ja}/adr/` に nagent の ADR として書く。最初の ADR（nagent ADR-0001）は「gem-agent と lagent を出発点にし、出典をコミットで固定する」で、lagent ADR-0001 と同じ形にする。
- **製品ごとの値**：`gem-agent`・`GEMAGENT_`・`.gem-agent.toml`・`~/.config/gem-agent`・`~/.local/state/gem-agent` は、`nagent`・`NAGENT_`・`.nagent.toml`・`~/.config/nagent`・`~/.local/state/nagent` に揃える。対応表（付録）の §5・§9 に全件ある。
- **テストの扱い**：§7。

## 2. 設定とバックエンド

### 2.1 設定の形

```toml
[backend.gemini]            # 名前は運用者が付ける
kind     = "vertex"
project  = "my-project"
location = "global"         # Gemini 3・4 系は global・us・eu だけ
safety   = "default"
bucket   = ""               # 添付の GCS の中継（kind=vertex だけ）

[backend.local]
kind     = "openai"
provider = "lmstudio"       # lmstudio | ollama | mlxserve | openai
base_url = "http://localhost:1234/v1"
api_key  = ""
trace    = ""               # 要求と応答の記録先（kind=openai だけ。lagent の LAGENT_LLM_TRACE）

[model.main]
backend        = "gemini"
name           = "gemini-3.8-flash"
thinking       = "high"
context_window = 0          # 0 は自動

[model.risk]                # 何も書かなければ main と同じもの。書いたら専用の枠（§2.2）
name     = "gemini-3.7-flash"
thinking = "low"

[model.summary]
[model.librarian]
```

- `[backend.*]` の項目は kind ごとに決まっている。kind に合わない項目（kind=openai の `bucket` など）は、起動のエラーにする。知らない項目も、いまの両者と同じくエラーにする（未知のキーの検出）。
- `[model.<用途>]` の用途は `main`・`risk`・`summary`・`librarian` の 4 つに限る。

### 2.2 用途への割り当て

gem-agent のいまの割り当て（`cmd/startup.go:716-755`、gem-agent ADR-0082・0083）を、そのまま引き継ぐ。

| 用途 | 何も書かないとき | `name`・`thinking`・`backend` のどれかを書いたとき |
|---|---|---|
| risk | main と同じもの（main の backend・name・thinking） | 専用の枠になる。書かなかった項目は、backend と name が main の値、thinking はそのモデルの既定（送らない。用途は main の思考を受け継がない） |
| summary | main と同じもの | 同上 |
| librarian | risk と同じもの（risk が専用の枠ならそれ、でなければ main） | 同上 |

`context_window` は、どの用途も指定が無ければ 0（自動）とする。

**`backend` の軸は nagent で新しく足すもの**である（gem-agent には無い）。そこで、次の 2 つを決める。

- 用途の `backend` が、main の backend と kind の違うプロファイルを指すときは、`name` を必ず書く。書かなければ起動のエラーにする。Gemini のモデル名を OpenAI 互換のサーバへ送らないためである（検証 N7）。
- `backend` を書いただけでも、その用途は専用の枠になり、思考の段階はモデルの既定になる。gem-agent で `[model].risk` を書いたときと同じ規則である。`/settings` には「専用の枠（思考はモデルの既定）」と出す。

この規則は 2 か所で見せる。

- `/settings`：枠を指定していない用途に「main と同じ」「risk と同じ」と出す。gem-agent の「follows model.thinking」の表示と同じ形である。
- import：gem-agent の設定にある `[model].risk`・`risk_thinking`・`summary`・`librarian`・`librarian_thinking` を、そのまま写す。書かれていなかった項目は書かずに残す。これで、取り込んだあとの割り当ては gem-agent と同じになる。

そのほかの規則：

- main の `backend` が無いときは、プロファイルが 1 つだけならそれを使う。2 つ以上あるなら、起動のエラーにして、`[model.main].backend` を書くよう案内する。
- プロファイルが 1 つも無く、環境変数（`NAGENT_PROJECT` か `GOOGLE_CLOUD_PROJECT`）で project が与えられたときは、kind=vertex の暗黙のプロファイル `default` を作る（location は `global`、safety は `default`）。gem-agent は設定ファイルが無くても環境変数だけで起動できたので、上位互換のために残す（2026-11-30、段 3 を行ったときに書き足した）。
- 用途の backend が、存在しないプロファイルを指していたら起動のエラーにする。繋がらないときは、評価が閉じる側に倒れる。リスク評価は承認せず、人に聞く（`-p` なら拒否）。別のプロファイルへは逃がさない。
- **リスク評価が kind=openai のプロファイルに割り当たったとき**は、起動の表示に 1 行足す。止めはしない（アーキテクチャ §4 の 1）。中身は次の 3 つである。
  - その事実。
  - ローカルのモデルが MCP の書き込みを誤って承認した実測があること。
  - 次に打つこと。`[model.risk].backend` と `name` で Vertex のモデルに向けられる。`thinking = "none"` を書いている場合は、Vertex では使えないので一緒に書き換える（§2.3）。

### 2.3 思考の段階

設定ファイルの `thinking` が取る値は、gem-agent の設定の語彙（`minimal`・`low`・`medium`・`high`・`xhigh`。書かなければモデルの既定）に、kind=openai のための `none` を足したものである。`none` を足すのは語彙を広げることだが、lagent の `reasoning_effort = "none"`（リスク評価の既定）を写すために要る。`default` は、いまの gem-agent と同じく、フラグ（`--thinking`）とスラッシュコマンド（`/thinking`）でだけ使え、「設定の値に戻す」を意味する（gem-agent `internal/config/config.go:408・417・639`）。

| 値 | kind=vertex | kind=openai |
|---|---|---|
| 書かない | 何も送らない | 何も送らない |
| `none` | 起動のエラー。どのキーかと、書き換える値を言う | `reasoning_effort: "none"` |
| `minimal`・`low`・`medium`・`high`・`xhigh` | gem-agent と同じ（モデルが受け付けない値は、gem-agent と同じく最初のターンの 400 を案内つきで出す） | `reasoning_effort` に同じ値を送る（LM Studio が検証してモデルに写す。mlx-serve は検証しない） |

`--thinking` と `/thinking` は main の段階を動かす（gem-agent ADR-0098 の、その場で回せる目盛り）。

### 2.4 フラグと環境変数

| 入力 | 効き先 |
|---|---|
| `--model` | `[model.main].name` |
| `--thinking` | `[model.main].thinking` |
| `NAGENT_MODEL` | `[model.main].name` |
| `NAGENT_PROJECT`・`GOOGLE_CLOUD_PROJECT`、`NAGENT_LOCATION`・`GOOGLE_CLOUD_LOCATION` | main の backend の `project`・`location`。main の backend が kind=vertex でなければ使わず、起動の表示に「使わなかった」と出す |
| `NAGENT_PROVIDER`・`NAGENT_BASE_URL`・`NAGENT_API_KEY`・`NAGENT_REASONING_EFFORT` | main の backend の対応する項目。kind=openai でなければ、同じく使わずに知らせる |
| `NAGENT_LLM_TRACE` | main の backend の `trace`（kind=openai だけ） |
| `NAGENT_STATE_DIR` | 状態ディレクトリ（いまの `GEMAGENT_STATE_DIR`・`LAGENT_STATE_DIR`） |
| `NAGENT_MCP_STDERR` | MCP サーバの標準エラーを見せる切り替え（いまの `*_MCP_STDERR`） |

優先順は、いまの両者と同じで、フラグ ＞ 環境変数 ＞ 設定 ＞ 既定である。`/settings` には、値の出どころも一緒に出す（gem-agent ADR-0009）。

子プロセスへ渡す環境変数（`NAGENT_WORK_DIR`・`NAGENT_SESSION_ID`・`NAGENT_PROJECT_DIR`）は、名前が変わる。運用者のフックやスクリプトは書き換えが要るので、移行の手引きに挙げる。

自分で読む環境変数と子へ渡す環境変数で名前空間を分ける規則（gem-agent ADR-0087）と、その検査（archtest）は、`NAGENT_` で引き継ぐ。

旧 2 本が自分で読んでいた環境変数（`GEMAGENT_*`・`LAGENT_*`）は、子プロセスから外さない。nagent から見ると、それらは他の製品の名前空間である。外してよいのは自分の名前空間だけで、運用者の環境には触らない（gem-agent ADR-0087、`internal/sandbox/lane.go:931-939`）。外すと、nagent の下で動かす gem-agent や gem-usage-lens に `GEMAGENT_PROJECT`・`GEMAGENT_STATE_DIR` が届かなくなる。

それでも、旧い lagent のために `LAGENT_API_KEY` を環境に残したまま nagent を使うと、そのキーが子プロセスに届く（検証 F8）。これには次の 2 つで対処する。

- 移行の手引きに、旧 2 本を使わなくなったら `unset` する変数の一覧を書く。
- `nagent import gem-agent|lagent` は、そのとき環境に旧い自分用の変数が設定されていれば、名前だけを一覧で知らせる（値は出さない）。知らせるだけで、何も変えない。

一覧は、gem-agent 97eb24f の `runtimeOwnEnv`（`GEMAGENT_STATE_DIR`・`PROJECT`・`LOCATION`・`MODEL`・`MCP_STDERR`）と、lagent 8c9ad65 の同じ一覧（`LAGENT_STATE_DIR`・`PROVIDER`・`BASE_URL`・`MODEL`・`API_KEY`・`REASONING_EFFORT`・`LLM_TRACE`・`MCP_STDERR`）である。

### 2.5 割り当ての見せ方

- **起動の表示**：用途ごとに 1 行で出す。形は `main: gemini (vertex) gemini-3.8-flash high`。main と同じ用途は、まとめて 1 行にする。
- **`/settings`**：用途ごとに、backend・name・thinking と、それぞれの値の出どころを出す。
- **transcript の見出し**と**使用記録**：用途ごとのプロファイルの名前と kind を足す（§6.3）。

## 3. internal/llm

### 3.1 型の合併

`types.go` は両者でほぼ同じである。gem-agent のものに、次を足す。

| 型.項目 | 出どころ | 扱い |
|---|---|---|
| `ToolCall.ArgsError`（`args_error,omitempty`） | lagent | 足す。§3.2 |
| `Response.Truncated()` | lagent | 足す（`FinishReason == "length"`） |

gem-agent にしか無いもの（思考の署名・`BlockReason`・`Attachment.URI`・`RetryEvent`・`WithSource` と `SourceWebSearch`・`SourceWebFetch`）は、そのまま持つ。kind=openai のバックエンドは、署名を空のまま返し、`WithSource` の文脈を受け取る。リトライを記録する口（`SetRetryRecorder`）は、kind=openai でも同じ形で実装する。理由は、gem-agent の archtest（TestEveryModelCallNamesItsSource）が、すべてのモデルの呼び出しに出どころを付けることを求めているからである。

### 3.2 ArgsError

- バックエンドが `ArgsError` を立てた呼び出しは、承認の梯子にもツールにも渡さない。
- モデルには、ツールの結果として「引数が JSON の object ではない」と理由を返す。transcript にも記録する。
- テストで固定する。ArgsError のある呼び出しで、ツールが動かないこと、承認が求められないこと、理由が返ることを確かめる。

### 3.3 kind=openai の実装

lagent の `internal/llm/openai.go` を移す。リトライ、SSE の組み立て、引数の差分の組み立て、`length` での部分のターンを含む。mlx-serve に無いモデル名なら起動を止める `checkRiskModel` は、lagent の `cmd/risktier.go:23`（呼び出しは `cmd/startup.go:632`）から移し、リスク評価の用途が kind=openai で provider=mlxserve のときに当てる。

**Web の組み込みツール**：`web_search` は main の backend を使い、`web_fetch` は summary の backend を使う（gem-agent `cmd/startup.go:741`）。それぞれ、その用途の backend が kind=vertex のときだけ登録する。登録しないときは、起動の表示に、登録しなかったことと、MCP（brave-search・web-fetch）で補えることを出す。ただし、そのサーバがこのセッションでつながっているときは、運用者にすることが残らないので、何も出さない。この知らせは、ほかの起動の表示と同じく、運用者の言語で出す（2026-11-30、利用者の判断）。死んだ接続を名指すこと（gem-agent ADR-0100）は、OpenAI 互換の通信の層にはまだ無い。そのため kind=openai では、lagent の「黙ったときの警告」を残す（裁定表 B-tui-02。製品の違い）。

**システムプロンプトの身元の 1 文**：プロンプトは gem-agent のもの（§5.5 の J-cmd-1・J-cmd-2）だが、モデルに「何の上で動いているか」を言う 1 文だけは main の kind で変える。kind=vertex は gem-agent の文（Vertex AI の Gemini）のまま、kind=openai は「OpenAI 互換のサーバの言語モデル」と言う。ローカルのモデルに自分を Gemini だと思わせないためで、バックエンドから来る違いを kind ごとの性質にする規則（§5.1）に当たる。段 4 で入れ、リリース前の検証で設計に書いていないと指摘され、利用者の判断で設計に足した（2026-11-30）。

## 4. nagent import と、旧いプロジェクトの知らせ

### 4.1 写すもの

`nagent import gem-agent|lagent [--dry-run]`

| 写すもの | 旧い場所（gem-agent の例。lagent は名前を置き換える） | nagent の場所 |
|---|---|---|
| 設定 | `~/.config/gem-agent/config.toml` | `~/.config/nagent/config.toml`（§4.2 の変換を通す） |
| MCP の設定 | `~/.config/gem-agent/mcp.json` | `~/.config/nagent/mcp.json` |
| 機械全体の指示ファイル | `~/.config/gem-agent/{AGENTS,AGENT,CLAUDE,GEMINI}.md` | `~/.config/nagent/` の同じ名前 |
| 機械全体のスキル | `~/.config/gem-agent/skills/` | `~/.config/nagent/skills/`（ディレクトリごと複写。リンクにしない。gem-agent ADR-0076） |
| リスクの規則（基本の層） | gem-agent: riskbook の基本の層、lagent: `~/.config/lagent/risk-rules.md` | nagent の riskbook の基本の層（lagent の規則は、基本の層の手書きの規則として写す） |
| リスクの規則（プロジェクトの層） | gem-agent: `<state>/risk-rules/projects/<esc>/rules.md`（`internal/riskbook/store.go:39-50`） | `~/.local/state/nagent/risk-rules/projects/<esc>/rules.md` |
| 承認方針・信頼の固定 | `~/.config/gem-agent/policy.toml`（設定ファイルの隣。`internal/config/policyfile.go:166`） | `~/.config/nagent/policy.toml` |
| メモリ | 状態ディレクトリのメモリ | 同上 |
| 永続ファイルの写し | `<state>/<esc>/persistent.json`・`added-persistent.json` | 同上。写さないと、初めての起動で「変化あり」が出てしまう |

写さないもの：transcript、作業ディレクトリ（workdirs）、使用記録、キャッシュ。

### 4.2 設定の変換

- gem-agent の `[gcp]` と `[model]` は、`[backend.gemini]`（kind=vertex）と `[model.main]`・`[model.risk]`・`[model.summary]`・`[model.librarian]` に写す。`risk_thinking` のような用途の思考の段階は、各用途の `thinking` に写す。
- lagent の `[llm]` と `[model]` は、`[backend.local]`（kind=openai）と `[model.main]`・`[model.risk]` に写す。
  - lagent がいま効かせている既定のうち、nagent の既定と違うものは、明示の値として写す。たとえば `risk_reasoning_effort`（lagent の既定は `none`、nagent の既定は送らない）は `[model.risk].thinking = "none"` として写す。これで、lagent の運用者のリスク評価の速さが変わらない。
  - 写した値は一覧に出す。
- `mcp.advertise`：lagent の `deferred` は、nagent（gem-agent の語彙）の `on-request` に写す。既定は gem-agent の `all` である。lagent で値を書いていなかった運用者は、`all` に変わる。この点を一覧で知らせる。
- `telemetry`：gem-agent の `[telemetry]` は、外への送り先を `backend`（`gcp`・`otlp-grpc`・`otlp-http`）で 1 つ選ぶ形である。これを、送り先ごとの表（§6.1）に写す。`backend = "gcp"` なら `[telemetry.cloud_logging]`、`otlp-*` なら `[telemetry.otlp]`（`protocol`・`endpoint`・`insecure`・`headers_file`）にし、`enabled` を写す。
- lagent の `approval.model_tier`：nagent には対応するキーが無い（gem-agent を正とする）。写さずに、一覧で「この設定はなくなり、`--auto` のときは Review の呼び出しすべてをモデルが判定する」と知らせる。
- 変換できないキーは写さずに、理由と一緒に一覧に出す。

### 4.3 規則

- 旧いディレクトリは読むだけで、書き込まない。
- nagent の側にすでにあるファイルは上書きしない。その項目は写さず、一覧で知らせる。上書きしたいときは、運用者が nagent の側のファイルを先に消す。
- `--dry-run` では何も書かず、写す予定と写さないものを一覧で出す。
- gem-agent と lagent の両方を取り込むことはできる。2 回目の import では、すでにある項目は上書きしない規則で写さない。プロファイルは別の名前（`gemini` と `local`）になるので、両方が残る。
- 一覧は標準出力に出す。終了コードは、写せないものがあっても 0 とする。書き込みに失敗したときだけ 0 以外にする。

### 4.4 プロジェクトの取り込みと知らせ

- 起動の段で、プロジェクトのディレクトリに `.gem-agent.toml` か `.lagent.toml` があり、`.nagent.toml` が無ければ、1 行で知らせる。
  - 知らせる中身は、事実（旧い設定があり、nagent は読まない）と、次に打つコマンド（`nagent import --project`）である。
  - 同じプロジェクトでは、セッションごとに 1 回出す。
- `nagent import --project [gem-agent|lagent] [--dry-run]` は、カレントのプロジェクトの旧い設定を `.nagent.toml` に写す。利用者が選んだ「見つけたら知らせる」の案は、「`.nagent.toml` を作る取り込みの手順を示し、作るかは運用者が決める」を含んでいた。このコマンドがその手順である。
  - 旧いファイルには書き込まない。`.nagent.toml` がすでにあれば何もしない。
  - 写したあとの `.nagent.toml` は、信頼の固定（中身で固定する。gem-agent ADR-0074）の対象になる。そのため、次の起動では、信頼するかを運用者に聞く。

## 5. 裁定表

### 5.1 当てはめた規則と件数

| 規則 | 決めた人 |
|---|---|
| 同じ入力で結果が違う「衝突」は gem-agent を正とする。ローカル LLM に由来する lagent の違いも含める | 利用者（2026-11-29・2026-11-30） |
| 片方にしか無い機能で、もう片方の結果を変えないもの（追加）は入れる | RFP §3 |
| バックエンドの機能から来る違い（Web の根拠づけ、GCS、PDF の部品、要求の記録、死んだ接続の名指し）は、kind ごとの性質にする | RFP §3（製品の違い） |
| lagent が実測で足した、モデルに見せる文の改善は、全バックエンドで入れる | 利用者（2026-11-30） |
| 見つかった不具合は、正しい側で作る | 組織の方針（知られた不具合を残さない） |

| 裁定表 | 行 | 衝突 | 追加 | 製品の違い | 名前だけ |
|---|---|---|---|---|---|
| 範囲 A（安全の層ほか。agentkit の表 S1〜S11 と検証の所見 F4・F9 の 2 件） | 14 | 5（S1・S2・S9・F4・F9 の理由の文） | 4（S4・S7・S8・S10） | 3（S3・S5・S6） | 2（S11・F9 の profile の順） |
| agent・session・llm（付録） | 61 | 11 | 20 | 27 | 3 |
| tools・mention・config・画面・cmd（付録） | 84 | 20 | 38 | 17 | 9 |

付録の表の「裁定案」と「要判断」は、上の規則で次の §5.2〜§5.5 のとおりに決める。付録の表は、作業資料として直さずに残す。

### 5.2 lagent の運用者に起きる変化（移行の手引きに載せる）

**判定が緩むもの**：

| 裁定 | 変化 | 出典 |
|---|---|---|
| 自動承認でモデルが判定する範囲 | `--auto` のとき、Review の呼び出しすべてをモデルが判定する（lagent は shell の書き込みだけ。既定は判定しない） | B-agent-03・B-cmd-08・B-config-05 |
| 読み取り専用のセッションでの MCP | モデルの判定に任せる | B-agent-04 |
| 往復の上限 | 進み具合の判定で、無人の実行を続けることがある（lagent は止まる）。lagent の「最近の呼び出し」の表示は残す | B-agent-10・B-cmd-10 |
| リスクの規則 | 運用者が承認したプロジェクトの層の規則で、判定が承認寄りに変わりうる（gem-agent の riskbook） | B-cmd-09・B-config-10 |
| 1 往復の結果の割り当て | 窓から計った予算で切る仕組みがなくなる。窓の小さいローカルのモデルでは、1 往復の大きな結果で以後のターンが失敗しうる（lagent ADR-0034 の実例） | B-tools-04 |
| 書き込みのパスの資格情報の判定 | パスを単語に分けずに、全体で判定する。名前に `.ssh` などの語を含むファイルへの書き込みが止まらなくなる（gem-agent が誤検知として直したもの） | 範囲 A S2 |
| フックの判定ではない JSON（PreToolUse） | 判定の項目を持たない JSON も判定として読む。書き損じは知らせない（gem-agent ADR-0044 の仕様） | 範囲 A S9・検証 F3 |
| 文脈を注入するフックの判定ではない JSON | `additionalContext` を注入する（lagent は知らせて注入しない） | 検証 F4 |

**判定以外で変わるもの**（主なもの。全件は付録の表）：

| 変化 | 出典 |
|---|---|
| システムプロンプトとセッションの事実の置き方が gem-agent の形になる。lagent が接頭辞キャッシュのために固定していたバイト列（1 行変えると 2 秒が 118 秒になった実測）と、メモリを facts メッセージに置く形（従う率 0/18 → 5/6 の実測）はなくなる | J-cmd-1・J-cmd-2 |
| MCP のツールの見せ方の既定が `all` になる。必要なときに読み込む仕組みは、gem-agent の `on-request`（司書の `find_tools` と `mcp_load` を一緒に登録する。gem-agent `cmd/mcpadvertise.go:77・504`）になる。lagent の、いつも登録される `mcp_load` の実装はなくなる | J-cmd-3・要判断 5 |
| summarize_file と agentic_file_search が、kind=openai でも既定で登録される | J-cmd-6 |
| 思考の段階の語彙が gem-agent のものになる（`none` は kind=openai でだけ使える。§2.3） | J-cmd-4 |
| `version` サブコマンドがなくなる（`--version` を使う） | 対応表 §2 |
| テレメトリのローカルのログが、既定で書かれる（lagent にはテレメトリが無かった） | RFP §2 |
| `/remember`・`/forget` は残る（lagent にしか無い追加） | 対応表 §3 |

### 5.3 gem-agent の運用者に起きる変化

| 変化 | 出典 |
|---|---|
| 範囲外のパスを断るとき、モデルに request_directory の道を案内する | B-agent-17（利用者の判断） |
| 添付できなかった参照を、モデルにも伝える | B-agent-18（利用者の判断） |
| `@` の無い画像の絶対パス（端末に画像を落としたとき）を添付する。`\ ` の読み方も入れる | B-mention-03・04（利用者の判断） |
| 出力の上限を越えても、資格情報を読まなかったという注記が残る | B-tools-06（不具合の直し） |
| 失敗で切れた自動圧縮が、`/clear` と新しいセッションで戻る（運用者が画面で切ったものは切ったまま） | B-agent-33（不具合の直し。2026-11-30 改訂） |
| 名前・場所・環境変数が `nagent` になる。`nagent import` で写す | §1・§4 |
| 用途ごとの割り当ての表示と、テレメトリのローカルのログが増える | §2.5・§6 |

### 5.4 不具合の直し（旧 2 本には issue の文案を §8 に置く）

| 不具合 | 直す側 | nagent での形 |
|---|---|---|
| ArgsError を読まず、引数が空のままツールが動く | lagent | §3.2 |
| 出力の上限で、資格情報の注記が消える | gem-agent（lagent は e6e8f47 で直した） | lagent の直し（本文だけを切り、注記を後ろに付ける）を移す |
| 失敗で切れた自動圧縮が戻らない | gem-agent | 上流の両方の直し（gem-agent 7ba4630・42271c6・83ff79d・d1333ef、lagent の同等の 4 件）。失敗が切ったときだけ印を付け、`/clear` と新しいセッションはその印のあるときだけ入れ直し、失敗の回数と一度だけの知らせも消す。運用者が画面で切り替えたら印を消してその選択を保ち、入れ直したら失敗の回数を数え直す。失敗の呼び出しの最中に運用者が切り替えたら、運用者の操作が勝つ |

3 行目は、2026-11-30 の段 6 の前に改めた（利用者の判断）。承認したときの形は「lagent の扱い（`/clear` と新しいセッションで設定の値に戻し、失敗の回数も消す）」だったが、その日のうちに上流の両方が、運用者が自分で切った自動圧縮まで `/clear` で戻すのを不具合として直し、いまの形に揃えた。承認したときの形に合わせると、上流が直した動きを nagent にだけ持ち込むことになる。

### 5.5 要判断の決め方（付録の表の要判断の全件）

| 要判断 | 決め方 |
|---|---|
| 対応表 1・2・4・6〜8（`--model`・思考の段階） | §2.2〜§2.4 |
| 対応表 3（`completion` サブコマンド） | gem-agent のまま（cobra の既定のまま残す） |
| 対応表 5（`gcp.bucket`） | kind=vertex のプロファイルの項目（§2.1） |
| 対応表 9（`mcp.advertise`） | gem-agent の語彙と既定。import で写す（§4.2） |
| 対応表 10・11（テレメトリの形） | 送り先ごとの表（§6.1）。gem-agent の `[telemetry]` は import で写す（§4.2） |
| 対応表 12（`approval.model_tier`） | キーを持たない（§4.2） |
| 対応表 13〜22（環境変数） | §2.4 |
| 対応表 23・J-tools-2（read_document を kind=openai で） | Office の取り出しは、すべての kind でできる。PDF は、そのまま読める kind（vertex）だけで扱い、kind=openai では理由を付けて断る。PDF の文字を手元で取り出すのは新しい機能なので入れない |
| 対応表 24・検証 F3・F4（フック） | gem-agent（§5.2 に緩む点を挙げた） |
| 対応表 25・26（記録の項目） | §6.3 |
| 対応表 27〜30（import の範囲） | §4.1 |
| 対応表 31（旧いプロジェクトの設定） | §4.4（利用者の判断） |
| 対応表 32（要求の記録） | kind=openai の `trace`（§2.1） |
| 要判断 1・2・J-cmd-5（モデルの段・進み具合の判定） | gem-agent（利用者の判断） |
| 要判断 3（モデルに見せる文の改善） | 全バックエンド（利用者の判断） |
| 要判断 4・6・J-tools-3（不具合） | §5.4 |
| 要判断 5・J-cmd-3（MCP を必要なときに読み込む仕組み） | gem-agent の司書だけ |
| J-cmd-1・J-cmd-2（プロンプト） | gem-agent のもの |
| J-cmd-4（思考の調節） | §2.3 |
| J-cmd-6（委譲のツールの登録） | gem-agent（すべての kind で登録） |
| J-cmd-7・J-tools-1（1 往復の割り当て） | gem-agent（入れない）。経路の文（B-tools-05）は、モデルに見せる文の改善として入れる（利用者の判断の 3 に当たる） |
| J-mention-1（`@` の無い画像） | 入れる（利用者の判断） |
| J-tui-1（黙ったときの警告） | kind=vertex では gem-agent のまま消す。kind=openai では残す（§3.3） |
| 範囲 A の S1〜S11 と検証 F9 | agentkit の設計の裁定のうち、gem-agent を正とするもの。S6（プロンプトへの組み立て）は gem-agent の文面にする |

## 6. テレメトリ

### 6.1 設定

RFP §2 Telemetry のとおり、3 つの送り先を、それぞれ有効にするかを決める。どれも同じ形のイベントを書く。

```toml
[telemetry.local]           # 新しく足す
enabled        = true       # 既定で有効
max_file_bytes = 16777216   # 1 日のファイルの上限（16 MiB）
retain_days    = 30

[telemetry.otlp]            # gem-agent の backend = "otlp-grpc" | "otlp-http"
enabled      = false
protocol     = "grpc"       # grpc | http
endpoint     = "localhost:4317"
insecure     = false
headers_file = ""

[telemetry.cloud_logging]   # gem-agent の backend = "gcp"
enabled = false
project = ""
```

- 外への送り先（OTLP・Cloud Logging）を両方とも有効にすることもできる。いまの gem-agent は 1 つしか選べないので、これは追加である。テレメトリは RFP §4 が認めた Phase 2 の例外に入る。
- Cloud Logging の `project` を書かなければ、次の順で探す。main の backend が kind=vertex ならその `project`、そうでなければ kind=vertex のプロファイルが 1 つだけならその `project`。どれにも当たらなければ起動のエラーにして、`[telemetry.cloud_logging].project` を書くよう案内する（いまの gem-agent は `[gcp].project` を使う。`internal/config/config.go:271-278`）。
- 送り先の初期化は、いまの gem-agent と同じく、起動を遅らせない。

### 6.2 ローカルのログ

- **場所**：`~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl`。ディレクトリの権限は 0700、ファイルは 0600。
- **1 行の形**：OTLP に送るログの記録と同じ項目を JSON にしたもの。`time`、`event`、`session_id`、`attributes`（gem-agent の telemetry の属性）、`resource`（版・プロファイル）を持つ。
- **書き方**：
  - 書き込みは、イベントごとに 1 行を追記する。チャネルを介して、1 つの書き手の goroutine で書く。チャネルが満ちたときは、待たずに落として数える。
  - その日のファイルが `max_file_bytes` に達したら、その日はもう書かずに数える。
  - 起動のとき、`retain_days` より古いファイルを消す。消すのは、自分の命名の形に合うファイルだけである。
- **落とした件数**：`/usage` と、セッションの終わりのイベントに出す。
- **中身の規則**：gem-agent のいまの規則（ADR-0035）をそのまま引き継ぐ。どの送り先にも同じ属性を書く。
  - 入れないもの：プロンプト、モデルの応答、ファイルの中身、思考。
  - 切り詰めて入れるもの：`tool.call` の `detail`（引数の要約。シェルならコマンド行。300 字）と `purpose`（申告された目的。300 字）、`approval.decision` の `reason`（200 字）。gem-agent ADR-0035 §3 が「コマンドの無い監査証跡は監査証跡ではない」として決めた仕様である（`internal/telemetry/telemetry.go:302-359`）。
  - そのためローカルのログには、切り詰めたシェルのコマンド行と、申告された目的が残る。権限を 0600 にし、保持の日数を持たせるのはこのためである。この点は README に書く。

### 6.3 増やすイベントと項目（Phase 2）

- `session.start` に、用途ごとの `backend`（プロファイルの名前）・`backend_kind`・`model`・`thinking` を足す。
- `model.usage` に、`purpose`（main・risk・summary・librarian）・`backend`・`backend_kind` を足す。
- `approval.decision` の `source` 属性は、いまのまま変えない。すでにすべての経路で埋まっている。テレメトリに出る値は hook・ceiling・operator・auto_rule・auto_model・gate で、許可リストで通した呼び出しは `gate` として出る。`allowlist` は transcript の記録にだけ書かれる（gem-agent `internal/agent/agent.go:1443`・`1657-1664`）。
- `import.done`：何を写し、何を写さなかったかの件数（中身は書かない）。
- `telemetry.dropped`：落とした件数（セッションの終わりに 1 回）。
- transcript の見出し（kind=`session`）と使用記録（kind=`usage`）にも、同じく用途ごとの `backend`・`backend_kind` を足す。gem-usage-lens と agent-report が読む項目の追加であり、既存の項目は変えない。

## 7. 試験の設計

1. **両者のテストを移す**：
   - 片方にしか無いテストは、どちらも移す。gem-agent を正とした挙動を否定するテストは、移さずに、裁定表の行と一緒に「移さなかったテスト」として一覧にする。
   - 名前が同じで中身の違うテストは、gem-agent の本体を取る。lagent の本体だけが確かめていたことは、裁定に反しない限り、別の名前のテストとして残す。
   - 対象の一覧は、件数を書き写さずにスクリプトで作る（製品名を揃え、コメントを除いて、本体を比べる）。範囲 A・agent・session・llm に限らず、全パッケージを対象にする（検証 F6）。
2. **特性テスト**：gem-agent の `cmd/characterize_test.go`（テストのバイナリを子プロセスとして起こし、台本どおりに答えるモデルで起動全体を動かす）を、kind=vertex と kind=openai の 2 つのプロファイルの形で動かす。台本のモデルは、両方の kind の通信の形を真似る。
3. **機能の対応表を固定するテスト**：付録の対応表の抽出（go/ast）を nagent のコードに当て、対応表の「nagent での扱い」と合わない行があれば失敗させる。対応表は、テストの材料として `testdata/` に置く。
4. **裁定を固定するテスト**：§5.2〜§5.4 の各行に 1 つ置く。
5. **バックエンドのテスト**：
   - §2.2 の割り当て（指定の無い項目、プロファイルが 1 つか 2 つ以上か、存在しないプロファイル、繋がらないとき）。
   - §2.3 の思考の段階を、kind ごとに確かめる。
   - §2.4 の環境変数の効き先と「使わなかった」の表示。
6. **import のテスト**：
   - §4.1 の各項目。
   - 上書きしないこと、`--dry-run` が何も書かないこと、旧いディレクトリに書かないこと（書き込みを禁じた一時ディレクトリで確かめる）。
   - §4.2 の変換（lagent の既定の明示、`deferred` → `on-request`、`model_tier` の知らせ）。
   - 両方の取り込み。
7. **テレメトリのテスト**：
   - ローカルのログの権限、日ごとの分割、上限、保持。
   - 落とした件数が数えられること。
   - 本文が入らないこと（台本のモデルの応答に印の文字列を入れ、ログに出ないことを確かめる）。
8. **archtest**：gem-agent の 12 ファイルを移し、lagent にしか無い規則を 2 つ足す。
   - TestUnwrappedToolResultsAreOnlyTheSkillTool：ツールの結果は、skill を除いてノンスで包む。
   - TestADRCitationsResolve（lagent `internal/archtest/adr_test.go:23`）：他のリポの ADR を、リポの名前を付けて参照する。§1 の参照の規則を強制する。
   - 環境変数の名前空間の検査は、`NAGENT_` で行う。
9. **サンドボックスの実機のテスト**：`sandbox-exec` を実際に走らせるテストは、外での成功と中での失敗の両方を確かめる、いまの形のまま移す。

## 8. 旧 2 本への issue の文案

利用者の判断で、旧 2 本の不具合は issue だけを出す。出すのは、利用者が文面を確かめてからにする。文案は [issues/](work/issues/README.ja.md) に置いた（英語の文面。公開リポで第三者も読むため）。

1. **lagent**：「ArgsError が実行側で読まれず、引数が空のままツールが動く」
   - 根拠：`internal/llm/types.go:34-39` のコメントの約束と、`internal/llm/openai.go:636` でだけ立っていること。
   - 案：実行側で読み、ツールを動かさずに理由を返す。
2. **gem-agent**：「search_files と list_tree の出力が上限を越えると、資格情報を読まなかったという注記が消える」
   - 根拠：lagent e6e8f47（2026-09-13）が同じ問題を直したこと。gem-agent ADR-0085 §2 が防ごうとした取り違えであること。
   - 案：lagent の直しを移植する。
3. **gem-agent**：「失敗で切れた自動圧縮が、/clear と新しいセッションで戻らない」
   - 根拠：`internal/agent/compact.go:256`、Restart のコメント（失敗の回数と一度だけの知らせは終わるセッションのもの）との食い違い、lagent `internal/agent/agent.go:466` の扱い。
   - ADR-0006 の意図の確認を求める。

## 9. Phase 3 の境界と型

各段の初めに詳細設計を追補する（RFP §4）。ここで決めるのは、後の段で作り直しにならない境界だけである。

- **プロセス**：`nagent worker` が監督役で、発見とタスクは子プロセスとして起こす（アーキテクチャ §3.8）。子プロセスの起動には、いまの `-p` の道を使う。
  - 手順書が許すツールは `--allow` と同じ方針の層に入れる。
  - `--auto` で承認の梯子を動かす。
  - 発見は `--read-only` で動かす。
  - 取り込んだタスクの文章は、標準入力からデータとして渡す（gem-agent ADR-0055）。
- **台帳の 1 件**：id、手順書の名前、発見元、取り込んだ時刻、状態（待ち・審査中・却下・実行中・完了・失敗・止めた）、試行の回数、評価の記録への参照、最後の理由。台帳と評価の記録は、状態ディレクトリの中に置く（transcript とは別）。
- **手順書の先頭の宣言**（項目だけを決める。形式は Phase 3 の段 2 で決める）：種類（発見・アイドル・タスク）、トリガー、許可するツール、予算、完了の条件、止める条件。
- **評価器の口**：入力は、取り込んだ文章（ノンスで包む）と手順書の範囲である。出力は、判定（承認・拒否）と理由と観点の名前。組み合わせは「1 つでも拒否すれば拒否」で、評価器が答えないときも拒否にする。
- **テレメトリ**：RFP §2 Telemetry の Phase 3 のイベントを、各段で足す。

## 10. Phase 3 段 1 の追補：常駐とスケジューラ・トリガー

> 状態: 承認済み（2026-11-30）。独立した検証を 1 回通し、所見を仕分けて直した（[記録](work/verification-phase3-step1-design-2026-11-30.ja.md)）。決定 P1〜P5 は利用者が決めた（2026-11-30）。根拠は [Phase 3 段 1 の実機の測定](work/measurements-phase3-step1.ja.md)（表の番号 L1〜T4 で引く）。測っていないことには「推測」と書く。

### 10.1 この段で作るもの・作らないもの

- **作る**：常駐の監督役（`nagent worker run`）、launchd への登録と外し（`nagent worker install`・`uninstall`）、操作の口（`nagent worker status|pause|resume|stop`）、時刻のトリガーを評価する仕組み（スケジューラ）と予定の状態の保存、子プロセスに渡す環境の組み立て、保護されたフォルダの事前の許可（`nagent worker preflight`）、この段のテレメトリのイベント。
- **作らない**（段 2 以降）：手順書の形式と読み込み、台帳、発見とタスクの子プロセスの実際の起動とその後片づけ、取り込み時の評価、予算・遮断・通知。
- スケジューラは、発火を「起こす相手」（`Dispatcher`）の口に渡すところまでを作る。段 1 の `Dispatcher` は、発火を記録するだけのもの（とテストの偽物）である。段 2 で、手順書の子プロセスを起こすものに差し替える。§10.5 と §10.7 のうち子プロセスに関わるもの（スリープを抑えること、1 回の実行の上限、子プロセスの連なりでの許可の確かめ）は、境界と決まりだけをここで決め、作るのは段 2 である。
- **決定 P1**（利用者の判断、2026-11-30）：RFP の操作の口は `status|pause|resume|stop` の 4 つである。launchd に任せるには登録が要るので、`install`・`uninstall`（と、launchd が起こす `run`、許可を先に済ませる `preflight`）を足す。
- **決定 P4**（利用者の判断、2026-11-30）：RFP §2 のトリガーのうち、状態のトリガー（アイドルになったら・台帳がある状態になったら）は段 2 に回す。どちらも「子プロセスが動いているか」と台帳に依るためである。開発計画の段 2 の完了の条件に足した。

### 10.2 プロセスと launchd

- 領域は、ログイン中の利用者の `gui/<uid>`。ラベルは `jp.nlink.nagent.worker`。plist は `~/Library/LaunchAgents/jp.nlink.nagent.worker.plist`。
- `RunAtLoad = true`、`KeepAlive = {SuccessfulExit = false}`、`ExitTimeOut = 45`（秒。§10.3 の子プロセスを待つ 30 秒より長くする。launchd の既定は文書で 20 秒）。
  - 0 以外で終わったとき（75 を含む）と強制終了されたときは起こし直され、0 で終われば起こし直されない（L2・L6・L7）。
  - 起こし直しの 10 秒の間隔は、前の起動から数える。長く動いていた worker は、落ちるとすぐ起こし直される。起動してすぐ落ち続けるときだけ、10 秒ごとになる（L1・L6・L7）。
- `ProgramArguments` の先頭は、バイナリの**安定したパス**にする。`install` は自分の実行ファイルのパスを調べ、Homebrew の Cellar の中（`…/Cellar/nagent/<版>/bin/nagent`）なら、それを指すリンク（`/opt/homebrew/bin/nagent`）に置き換えて書く。リンクの付け替えと実体の削除では、動いている worker は止まらず、次に起こし直されたときに新しい版になる（B1。`brew upgrade` そのものではなく、その形を模して測った）。その場で上書きされると強制終了されるが（B2）、Homebrew はリンクの付け替えで入れ替えるとみている（推測。実装の段で `brew upgrade` そのもので確かめる）。
- 標準出力と標準エラーは、状態ディレクトリの `worker/` の下のファイルに書く（`StandardOutPath`・`StandardErrorPath`）。
- **同時に 2 つの監督役を動かさない**。状態ディレクトリの `worker/lock` を排他のロック（`flock`）で取り、取れたら、そのファイルに自分の pid と起動の時刻を書く。
  - launchd が起こしたもの（環境の `XPC_SERVICE_NAME` がラベルと同じ。L5）がロックを取れなければ、終了コード 75 で終わる。launchd は起こし直し続け、ロックが空いたら引き継ぐ。0 で終わると起こし直されず、`desired = running` なのに何も動かなくなるからである。
  - 手で打った `nagent worker run` は、登録されているあいだは動かず、`resume` を使うように言う（終了コード 0）。登録されていないときにロックが取れなければ、動いているものの pid を言って終わる。
- ログアウト中は動かない（K3）。これは RFP §7 のとおり受け入れる。`status` は「ログイン中でなければ動かない」と書く。
- **バイナリが無くなったとき**（`brew uninstall`、リンクの付け替えの途中）：§10.9 のとおり、worker は止まらずに知らせる。launchd が起こし直そうとして実行ファイルが無ければ、起動に失敗し続ける。そのときは `nagent` 自体が無いので `uninstall` を打てない。manual に、`launchctl bootout gui/<uid>/jp.nlink.nagent.worker` と plist を消す手順を書く。

### 10.3 操作の口：望む状態と、どの状態からでも効く止め方

- 状態ディレクトリの `worker/desired` に、運用者が望む状態（`running`・`paused`・`stopped`）を 1 語で書く。書き込みは一時ファイルと rename で行う。`install` が `running` を書く。
- **読めないとき**：`desired` が無い・空・知らない語・読めない、のどれでも、worker は `paused` として振る舞う（新しい発火を起こさない）。`status` とテレメトリ（`worker.state` の `reason = desired_unreadable`）で知らせる。動き出す側に倒さない。
- worker は 1 秒ごとの刻みで `desired` を読み直す。`SIGUSR1` を受けたらすぐに読み直す。
- **信号の宛先**：信号は pid を推して送らない。
  - 登録されているときは `launchctl kill <信号> gui/<uid>/jp.nlink.nagent.worker` で送る。launchd が今の pid を知っているので、使い回された pid に当たらない。
  - 手で動かしている（登録されていない）ときは、`worker/lock` に書かれた pid に送る。送る前に、その pid の起動の時刻（`ps -o lstart=`）がロックに書かれたものと同じかを確かめる。違えば送らず、「worker は動いていない」と言う。
- **`pause`**：`desired = paused` にし、`SIGUSR1` で知らせる。新しい発火は起こさず記録だけする（`trigger.fired` の `outcome = paused`）。動いている子プロセスは最後まで動かす。
- **`resume`**：`desired = running` にする。worker が動いていなければ `launchctl kickstart gui/<uid>/jp.nlink.nagent.worker` で起こす。登録されていなければ、`nagent worker install` を打つように言う。
- **`stop`**：`desired = stopped` にしてから、`SIGTERM` を送る。
  - worker は、子プロセスに止めるよう伝えて終わるのを待ち（30 秒まで）、終了コード 0 で終わる（起こし直されない。L2）。
  - 決めた時間（35 秒）で終わらなければ、`stop` が `SIGKILL` を送る。強制終了された worker はすぐ起こし直されるが（L7）、最初に `desired` を読んで `stopped` なら、何もせずに 0 で終わる。こうして、応答しない worker でも止められる。
  - `desired` を書けなかったときは、`launchctl bootout` で launchd から外して止め、そう言う（次のログインで起き上がる。`resume` か `install` で戻す）。
- **`SIGTERM` が `stop` から来たのではないとき**（ログアウト、`bootout`、手での `kill`）：worker は子プロセスを止めて終わるが、終了コードは `desired` で決める。`stopped` なら 0、それ以外なら 75。こうして、`desired = running` のまま止まり続けることを作らない。
- worker は起動したときも `desired` を読む。`stopped` ならすぐ 0 で終わる。ログインのたびに `RunAtLoad` で起こされても、止めたままになる。
- **`status`**：次を 1 画面に出す。
  - 登録されているか、launchd の状態（pid、起動の回数、最後の終了の理由。`launchctl print` から）
  - `desired`（読めなければそう書く）
  - worker の心拍（`worker/heartbeat`。刻みごとに、pid、起動の時刻、時刻、版、次に発火する予定、動いている子プロセス、知らせ（バイナリが無い、`desired` が読めない）を書く）。心拍の pid と起動の時刻が `worker/lock` と合わなければ古い心拍として扱う。時刻が古ければ「応答していない」と書く。
  - 最近の発火と逃した発火（テレメトリのローカルのログから）
- **どの状態からでも効くこと**：状態と操作の組み合わせごとの期待を表にし、テストと実機で確かめる（§10.11）。

| 状態 ＼ 操作 | `status` | `pause` | `resume` | `stop` |
|---|---|---|---|---|
| 登録されていない | 未登録と言い、`install` を勧める | `desired` を書き、未登録と言う | 未登録と言い、`install` を勧める | `desired` を書き、未登録と言う |
| 動いている（running） | すべて出す | 新しい発火を止める | 変わらない | 子を止めて 0 で終わる |
| 一時停止（paused） | すべて出す | 変わらない | 発火を再開する | 子を止めて 0 で終わる |
| 止めている（stopped、launchd は待機） | 止めていると言う | `desired` を書く（起こさない） | `kickstart` で起こす | 変わらない |
| 応答しない（心拍が古い） | 応答していないと言う | `desired` を書く。効くのは応答が戻ったとき | `desired` を書く | 35 秒で `SIGKILL`、起き直して 0 で終わる |
| 起こし直しの待ちのあいだ | 待ちと言う | `desired` を書く | `desired` を書く | `desired` を書く。起きても 0 で終わる |
| 版の入れ替えの待ち（§10.9） | 待ちと言う | 新しい発火を止める | 変わらない | 子を止めて 0 で終わる（75 ではない） |
| 手で動かしている | 手で動かしていると言う | 確かめた pid に送る | `desired` を書く | 確かめた pid に送る |

### 10.4 スケジューラ：時刻は worker が自分で決める

- 時刻のトリガーは、launchd の `StartCalendarInterval`・`StartInterval` を使わず、worker が壁時計を見て決める（nagent ADR-0002）。
  - 理由：`StartInterval` は眠っていた時間を数えない（S4）。`StartCalendarInterval` は逃した分を 1 回にまとめる（S3）。どちらも、遅れたり捨てられたりしたことを後から知る手段が無い（S5）。
- 刻みは 1 秒の短い間隔にし、毎回、壁時計（`time.Now().Round(0)`。Go の単調時計はスリープで止まる。S1）と予定を比べる。長い 1 本のタイマーで次の予定まで眠ることはしない。刻みそのものがまとめられて遅れるかは測っていない。遅れは発火ごとの記録（`late`）に出る。
- **予定の書き方**は 2 種類：決まった時刻（cron の 5 つの欄。地域の時刻で評価する）と、間隔（壁時計での経過。例「6 時間ごと」）。書く場所は手順書の先頭の宣言（段 2）で、段 1 では型と評価の仕組みだけを作る。
- **予定の状態**：状態ディレクトリの `worker/schedule.json` に、予定ごとに「最後に評価した壁時計の時刻」と「最後に発火させた予定の時刻」を書く（一時ファイルと rename）。
  - 予定が初めて現れたときは、その時刻から数える。`install` の前の時間を逃したことにはしない。
  - 間隔の予定は、最後に発火させた予定の時刻から数える。
- 1 回の発火ごとに結果を記録する：`on_time`（予定から 1 分以内）、`late`（それより遅い）、`paused`。起こさなかったものは `missed`。
- **逃した発火**：起きたとき・worker が起動したときに、最後に評価した時刻から今までに予定にあった回数を数え、`trigger.missed` に記録する。理由は次で決める。
  - `stopped`：そのあいだ `desired = stopped` だった（`desired` を書いた時刻を `worker/desired` の横に残す）
  - `asleep`：そのあいだにカーネルが眠っていた（`kern.sleeptime`・`kern.waketime`）
  - `not_running`：上のどれでもなく、worker が動いていなかった（心拍が途切れていた）
- 逃したあとは、その予定について 1 回だけ取り戻しの発火（`outcome = late`）を起こす。**決定 P2**（利用者の判断、2026-11-30）：既定で 1 回取り戻す（launchd の暦と同じ。S3）。手順書ごとに変えられるようにするかは段 2 で決める。
- **起きた直後の短い DarkWake では始めない**：スリープの途中の DarkWake のあいだも worker は動く（S6）。眠りの境目（壁時計と単調時計のずれ）から、単調時計で 60 秒続けて起きているまでは、新しい発火を起こさない（`late` になる）。短い DarkWake で仕事を始めて、そのまま眠るのを避けるためである（60 秒は推測から決めた値。実装の段で DarkWake の長さを測り直す）。
- **時計の飛び**：壁時計が戻ったときは、「最後に発火させた予定の時刻」より前の予定を発火させない（二重に起こさない）。進んだときは、逃した発火として数える。
- **夏時間**：地域の時刻で存在しない時刻の予定は、その日は起こさず `missed`（理由 `no_such_time`）とする。2 回現れる時刻は 1 回だけ起こす（「最後に発火させた予定の時刻」で判定）。日本は夏時間が無いが、地域の時刻の評価として決めておく。
- **前の実行中**：同じ予定の前の発火の仕事がまだ動いているときは、次の発火を起こさず `missed`（理由 `previous_running`）として記録する。黙って捨てない（S5 の反対）。

### 10.5 スリープ（子プロセスに関わる部分は段 2 で作る）

- 子プロセスが動いているあいだは、システムがアイドルで眠るのを抑える。`/usr/bin/caffeinate -i -w <子の pid>` を子と一緒に起こす（cgo は使わない）。蓋を閉じたときのスリープは抑えられない。DarkWake のあいだや電池のときに `caffeinate -i` がどこまで効くかは測っていない（段 2 で測る）。
- 眠っても子プロセスは止まるだけで、起きると続く（S1 は待っているだけのプロセスで測ったもの）。ただし、モデルやネットワークの呼び出しの途中で眠ると、接続が切れて失敗しうる（推測）。それは子プロセスの失敗として扱う。
- 子プロセスの 1 回の実行の上限（段 4 の予算とは別）は、起きている時間で数える（Go の単調時計。S1）。スリープしていた時間を「働いた時間」に数えないためである。**決定 P3**（利用者の判断、2026-11-30）：起きている時間で数える。
- 子プロセスは worker とは別のプロセスグループで起こす。worker が強制終了されたときに子と `caffeinate` が残りうるので、起こすたびに pid と起動の時刻を `worker/children` に書き、worker が起動したときに、残っているものを確かめて止める（組織の knowledge「launchd デーモンのバイナリを他者のライフサイクルに置かない」の形）。

### 10.6 子プロセスに渡す環境

- launchd が渡す環境は最小限で、`PATH` に `/opt/homebrew/bin` が無く、`LANG` も無い（L5）。そのまま子に渡すと、git や MCP サーバーのコマンドが見つからない。
- `install` のとき、利用者のログインシェルから、決まった名前の一覧の変数だけを読み（`$SHELL -l -c` で表示させる）、運用者に見せてから plist の `EnvironmentVariables` に書く。一覧は秘密を持たない変数に限る：`PATH`、`LANG`、`LC_ALL`、`GOOGLE_APPLICATION_CREDENTIALS`（ファイルのパス）、`CLOUDSDK_CONFIG`、`NO_PROXY`。設定の `[worker].env` に書いたものは、そちらを使う。
- **秘密は plist に書かない**。plist は誰でも読めるファイルである（組織の記録：sensor-lens）。`HTTPS_PROXY` のように資格情報を含みうるものも一覧に入れない。
- **決定 P5**（利用者の判断、2026-11-30）：worker の子プロセスは、秘密（OpenAI 互換のサーバーのキーなど）を、設定で名指した 0600 のキーのファイルから読む。今の `NAGENT_API_KEY` は、launchd の下では環境変数が無いので届かない。
  - 設定の項目は `[backend.<name>].api_key_file`（パス）とする。持ち主が利用者でなく、権限が 0600 でなければ、読まずに起動のエラーにする。`api_key` と `api_key_file` を両方書くのもエラーにする。
  - そのファイルは read レーンのコマンドから読めないようにする（資格情報のファイルと同じ扱い）。実装では、設定のパスをサンドボックスに渡すのではなく、`~/.config/nagent/keys/` をサンドボックスの資格情報のディレクトリに足し、`api_key_file` は資格情報の場所（そのディレクトリや `~/.ssh` など）にあるものだけを受け付けることにした。これで、どこに置いても read レーンから読めないことが、サンドボックスの既存の規則だけで保たれる。
  - 選ばなかった案：設定の `api_key`（read レーンのコマンドから読める）、ログインキーチェーン（ロック中も読めるが、nagent が読むときに確認が出ないかを測っていない。出れば誰もいないときに止まる）。
- 子プロセスには、worker の環境から上の値を渡す。それ以外は、いまの `-p` と同じ規則（gem-agent・lagent から引き継いだ、子に渡さない変数の一覧）に従う。

### 10.7 保護されたフォルダ（TCC）と、ほかの許可の確認

- launchd の下で、許可の無い保護されたフォルダ（書類・デスクトップ・ダウンロード、外付けの装置など）に初めて触ると、確認が出て、答えが出るまで呼び出しが返らない。誰も答えなければ、少なくとも 3 分 53 秒は止まったままだった（T1・T2）。確認の相手は、バイナリの署名の識別子（nagent なら `nagent`）である（T1）。
- フォルダのほかにも、誰もいないときに確認で止まりうるものがある（推測）：オートメーション（Apple イベント）、連絡先、カレンダー、写真、フルディスクアクセスの領域、ACL に入っていないキーチェーンの項目。MCP サーバーがこれに触れることがある。事前の許可は、フォルダのものだけを扱う。それ以外は、§10.5 の 1 回の実行の上限（段 2）で止める。
- **先に許可を済ませる（`nagent worker preflight`）**：`install` の最後に、launchd の 1 回きりのジョブとして `nagent worker preflight` を起こす。これは worker が使うディレクトリ（手順書セットのディレクトリ、手順書が名指すプロジェクト、`[directories]` の根）を 1 つずつ一覧するだけのものである。運用者がいるあいだに確認が出るので、その場で答えられる。
  - `install` は、このジョブを 2 分まで待つ。終わらなければ、`launchctl bootout` でジョブを外し、どのディレクトリで止まったかを言う。
  - 答えは識別子に付くので、worker とその子プロセスにも効くとみている（推測。子プロセスの連なりで確かめるのは段 2）。版を上げても同じ識別子と Team ID なので許可が残るとみている（推測。段 1 の最初のリリースで、上げたあとに確かめる）。
  - 手順書を足したときも、運用者が `nagent worker preflight` を打てる。
- **時間切れ**：それでも子プロセスが確認で止まったときは、§10.5 の上限で終わらせ、「許可の確認で止まった可能性」と記録する（段 2）。`status` は、長く止まっている子プロセスを書く。
- 断られたフォルダは、すぐ `operation not permitted` になる（T3）。これは子プロセスの失敗として扱う。
- 許可の記録は `tccutil` で識別子ごとに消せない（T4）。システム設定から外せるかは確かめていない。`uninstall` は記録を消さず、そのことを言う。「許可しない」を押してしまったときの戻し方は、実装の段で確かめて manual に書く。

### 10.8 キーチェーン

- ログインキーチェーン（ファイル型）の項目は、画面のロック中も、その項目の ACL に入っている道具（`/usr/bin/security`）から読めた（K1）。ACL に入っていないプログラムが読むと確認が出るはずで（推測）、それは §10.7 のとおり誰もいなければ止まりうる。データ保護キーチェーンは、ロック中は読めないとみられる（K2）。
- nagent 自身は、Vertex の資格情報を ADC のファイルから読み、キーチェーンを使わない。OpenAI 互換のサーバーのキーは P5 で決める。
- 子プロセスが起こす MCP サーバーがキーチェーンを使うと、画面のロック中や、確認が出たときに失敗するか止まりうる。worker は特別な扱いをせず、子プロセスの失敗（か上限での終了）として記録する。manual に書く。

### 10.9 版の入れ替え

- worker は刻みごとに、plist に書いたパスのリンクの先（実体のパス）を見る。
  - 別の実体を指すようになったら（`brew upgrade`）、新しい発火を止め、動いている子プロセスが終わるのを待ってから、終了コード 75 で終わる。launchd が新しい版で起こし直す（L6・L7・B1）。待っているあいだに `stop` が来たら、0 で終わる（§10.3 の表）。
  - リンクが無い・どこも指さないとき（付け替えの途中、`brew uninstall`）は、終わらない。止まらずに動き続け、心拍と `status` で「バイナリが無い」と知らせる。終わると、launchd が起こそうとして失敗し続けるからである。リンクが戻れば、上の入れ替えになる。
- こうして、古い監督役が新しい版の子プロセスを起こす、という版のずれを作らない。
- 新しい版が起動してすぐ落ちるときは、launchd が 10 秒ごとに起こし直し続ける（L1）。worker は止められない。`status` が起動の回数と最後の終了の理由を出すので、運用者は版を戻すか `uninstall` できる。

### 10.10 テレメトリ（段 1 の分）

- `worker.state`：`from`・`to`（`running`・`paused`・`stopped`・`exited`）、`reason`（`start`・`pause`・`resume`・`stop`・`upgrade`・`stopped_at_start`・`signal`・`desired_unreadable`・`binary_missing`）、版。
- `trigger.fired`：トリガーの種類（`time`。段 2 で `state` と `discovery` を足す）、予定の名前、手順書の名前（段 2 から）、予定の時刻、発火の時刻、遅れの秒数、`outcome`（`on_time`・`late`・`paused`）。
- `trigger.missed`：トリガーの種類、予定の名前、逃した回数、逃した期間の始まりと終わり、理由（`asleep`・`not_running`・`stopped`・`previous_running`・`no_such_time`）。
- どれもメタデータだけで、手順書の中身は書かない（RFP §2 Telemetry）。ローカルのログに書くので、`status` はそこから最近の発火を読める。

### 10.11 試験の設計

- **スケジューラ**：時計（壁時計と単調時計の両方）、予定の状態、`Dispatcher` を差し込めるようにし、偽物で試す。
  - 予定どおりの発火、スリープをまたいだ逃しと理由（`asleep`・`not_running`・`stopped`）、取り戻し、初めての予定が過去を逃しに数えないこと、`previous_running`、`paused` の記録、起きた直後 60 秒は始めないこと、壁時計が戻ったときに二重に起こさないこと、夏時間の存在しない時刻と 2 回現れる時刻
- **操作の口**：launchd を呼ぶ部分（`launchctl` の bootstrap・bootout・kickstart・kill・print）と、pid の起動の時刻を調べる部分を差し込めるようにし、偽物で試す。§10.3 の表の各行・各列を 1 つずつテストにする。そのほか：
  - `desired` が無い・空・知らない語・読めないときに `paused` になること
  - 心拍の pid がロックと合わないときに古いと見ること
  - 確かめた pid が違えば信号を送らないこと
  - `SIGTERM` の出どころで終了コードが変わること
  - launchd が起こしたものがロックを取れないときに 75 で終わること
- **plist を作る関数**：Cellar のパスをリンクに直すこと、`EnvironmentVariables` が決まった一覧に限られること、`KeepAlive` と `ExitTimeOut` の形。
- **実機**：表の状態を実際に作って、`install` → `status` → `pause` → `resume` → `stop` → 強制終了からの再起動で止まったままか → `resume` → 応答しない worker（`SIGSTOP` で止めたもの）への `stop` → `uninstall` を、`tools/workerprobe` と同じ手順で確かめ、後片づけまでする。preflight の確認が `nagent` の識別子に付くこと、`brew upgrade` そのものでの入れ替えも、ここで確かめる。

### 10.12 リリース前の検証で改めたこと

リリース前の独立した検証（[記録](work/verification-phase3-step1-implementation-2026-11-30.ja.md)）を受けて、次を改めた。

- **`api_key_file` の置き場所の確かめ方**（§10.6）：パスのリンクと `..` をすべて解き、本当のファイルが、本当のホームの下の資格情報のディレクトリにあることを求める（サンドボックスの拒否と同じ基準。パスのどこかに `.ssh` があるだけでは足りない）。リンクを辿らずに開き、持ち主と権限は開いたものに対して確かめる。この基準が本物の read レーンのプロファイルと食い違わないことを、テストで確かめる。
- **逃した理由に `clock_changed` を足す**（§10.4・§10.10）：壁時計が単調時計より進んだが、カーネルは眠っていなかった（時計が進められた）。時計が戻ったときは、二重に起こさないことは変えず、予定が追いつくまで待っていることを心拍と `status` で知らせる。
- **起きた直後の待ち**（§10.4）：待ちのあいだに来た予定は `late` として記録する。worker が起きた直後（DarkWake の中など）に起動したときも、同じように待つ。
- **長い停止**：数え上げの上限に達したら、次の刻みで続きを数える。逃した回数をすべて数え、取り戻すのは最も新しい予定にする。間隔の予定は 1 分より短くできない。
- **版の入れ替えの待ち**（§10.9）：待っているあいだは予定を評価しない。そのあいだに来たものは、新しい版が数えて取り戻す。
- **ロック**（§10.3）：`Held` はロックを取らず、持ち主の pid と起動の時刻だけで判断する（取ると、その瞬間に起動した worker がロックを取れなかった）。起動の時刻は `LC_ALL=C`・`TZ=UTC` で読む。
- **`status`**：心拍は、いま動いている worker のものだけを今のものとして出す。前のプロセスのものは「最後に動いていた版」としてだけ出す。launchd に問い合わせられなかったときは、未登録とみなさずにそう言う。
- **`preflight`**（§10.7）：手で打ったときも launchd の 1 回きりのジョブとして動く（ターミナルから一覧すると、答えはターミナルのものになる）。中断やエラーのときも、ジョブと plist を必ず外す。「許可しない」を押されたディレクトリには、戻し方を言う。
- **`install`**：設定を、worker と同じく `NAGENT_*`・`GOOGLE_CLOUD_*` の無い状態で読み込んで確かめる。ログインシェルの読み取りは、裏で動き続けるものがあっても止まらないように上限を付ける。
