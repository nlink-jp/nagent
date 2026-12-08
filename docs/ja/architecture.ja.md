# アーキテクチャ: nagent

> Date: 2026-11-30
> Status: 承認済み（2026-11-30）
> 上位文書: [nagent-rfp.ja.md](nagent-rfp.ja.md)（承認済み 2026-11-30）
> 下位文書: [design.ja.md](design.ja.md)、[development-plan.ja.md](development-plan.ja.md)
> 付録（作業資料）: [機能の対応表](work/appendix/coverage-table.ja.md)、[裁定表 agent・session・llm](work/appendix/settlement-agent-session-llm.ja.md)、[裁定表 tools・config・画面・cmd](work/appendix/settlement-tools-config-ui.ja.md)、[agentkit の検証の所見](work/appendix/verification-agentkit-2026-11-29.ja.md)、[設計の検証の所見と扱い](work/appendix/verification-design-2026-11-30.ja.md)
> 測った版: gem-agent 97eb24f（v0.110.1）、lagent 8c9ad65

## 1. 置き場と全体の形

```
nagent（1 つの Go モジュール、1 つのバイナリ、macOS arm64）
│
├─ cmd/                    起動・フラグ・サブコマンド・import・worker の操作
│
├─ 対話の面（Phase 2）
│   ├─ internal/tui・repl・uitext・banner・diagram・termimg   画面
│   └─ internal/mention                                          @ の添付
│
├─ エージェントの中核（Phase 2）
│   ├─ internal/agent      ループ・承認の梯子（規則の段＋モデルの段）・圧縮・往復の上限
│   ├─ internal/tools      組み込みツール（各ツールが「変更するか」を呼び出しごとに宣言）
│   ├─ internal/session    transcript（JSONL）
│   └─ internal/memory・skills・instructions・hooks・trustpin・riskbook
│
├─ バックエンド（Phase 2）
│   ├─ internal/backend    プロファイルの解決と、用途（main・risk・summary・librarian）への割り当て
│   ├─ internal/llm        中立の型と Backend インターフェイス
│   ├─ internal/llm/vertex  genai（gem-agent の Vertex を移す）
│   └─ internal/llm/openai  OpenAI 互換（lagent の OpenAI を移す）
│
├─ 安全の層（Phase 2）
│   └─ internal/sandbox・risk・policy・approve・bounded・pathid・inert・ignore・statedir・workdir
│
├─ 外とのつながり（Phase 2）
│   ├─ internal/mcp・mcpfilter     MCP クライアント（nlink-jp/mcp）
│   ├─ internal/mediastore・docext  GCS の中継（Vertex のプロファイルだけ）・Office の取り出し
│   └─ internal/telemetry           送り先 3 つ（OTLP・Cloud Logging・ローカルのログ）
│
├─ internal/importer        nagent import（Phase 2）
│
└─ デジタルワーカー（Phase 3）
    ├─ internal/worker/supervisor  常駐の監督役（スケジューラ・トリガー・台帳・取り込み時の評価）
    ├─ internal/worker/runbook     手順書セットの読み込みと宣言の検査
    ├─ internal/worker/ledger      台帳
    ├─ internal/worker/intake      観点ごとの評価器と組み合わせ
    └─ internal/worker/launch      発見とタスクのセッションを子プロセスとして起こす
```

- **出発点のコード**：gem-agent 97eb24f を土台にする（食い違いは gem-agent を正とする）。lagent からは、片方にしか無い機能と、バックエンドの実装（internal/llm/openai）を足す。
- **共有をライブラリにしない**：すべて `internal/` に置く。安全の修正は、1 回のコミットと 1 回のリリースで全体に届く（RFP §3）。
- **依存**：gem-agent の go.mod をそのまま引き継ぐ。lagent が足していた依存は無い（lagent は OpenAI 互換の通信を標準ライブラリで書いている）。

## 2. 部品と、それぞれが受け持つ RFP の項

| 部品 | 受け持つ RFP の項 |
|---|---|
| cmd（フラグ・サブコマンド・スラッシュコマンド） | §2 Commands「両者の和集合を同じ名前で」 |
| internal/backend | §2 Configuration「バックエンドのプロファイル」「指定しなければ gem-agent の割り当ての規則に従う」「どの用途がどのバックエンドかを見せる」 |
| internal/llm/vertex・openai | §2 External Dependencies、§3「中身は移して使う」 |
| internal/agent・tools・session ほか中核 | §2 Commands「対話と 1 回きりの実行」、§3「食い違いは gem-agent を正」 |
| 安全の層 | §1（安全の層を 1 つにする）、§2「実行中の評価」 |
| internal/importer | §2「nagent import」、§3「旧い transcript の再開は扱わない」 |
| 旧いプロジェクトの設定の知らせ（cmd の起動の段） | 利用者の判断（設計の段、2026-11-30）。RFP §2 の import を補う |
| internal/telemetry（3 つの送り先） | §2 Telemetry |
| internal/worker/* | §2「完全自律モード」、§4 Phase 3 |
| 機能の対応表（付録）と、それを固定するテスト | §4 Phase 1「機能の対応表」、Phase 2 の完了の条件 |
| 裁定表（詳細設計 §5 と付録） | §3「食い違いは gem-agent を正」、§4 Phase 1「裁定表」 |

## 3. 各部品の約束

### 3.1 internal/backend（プロファイルと用途）

- **約束**：`[backend.<名前>]` のプロファイルを、`config.toml` が名指すモデル設定ファイルから読んで検査する（詳細設計 §23.2）。主モデル（main）・リスク評価（risk）・要約（summary）・ツールの検索役（librarian）の 4 つの用途に、プロファイルとモデルと思考の段階を割り当てる。
  - 割り当ての規則は、gem-agent のいまの規則をそのまま引き継ぐ（gem-agent ADR-0082・0083）。
  - 何も書かない用途は、main と同じものを使う。librarian だけは risk と同じものを使う。
  - 項目を書いた用途は専用の枠になり、書かなかった思考の段階はモデルの既定になる（詳細設計 §2.2）。
- **約束**：用途ごとの割り当てを、起動の表示、`/settings`、transcript の見出し、テレメトリに同じ形で出す。割り当てを「どこから来た値か」（モデル設定ファイル・フラグ・既定。環境変数からは読まない — 詳細設計 §23.5）と一緒に返す。
- **返さないもの**：黙った切り替え。指定されたプロファイルに繋がらないとき、別のプロファイルへ逃がさない。gem-agent の `[model].risk` と同じく、評価は閉じる側に倒れる（gem-agent ADR-0082）。
- **思考の段階**：設定の語彙は gem-agent のもの（minimal・low・medium・high・xhigh）に、kind=openai のための `none` と `max` を足したものにする（詳細設計 §21.3）。`default` は、gem-agent と同じく、フラグとスラッシュコマンドでだけ使える。kind=openai のプロファイルでは、バックエンドが reasoning_effort に写す（詳細設計 §2.3）。

### 3.2 internal/llm（中立の型と 2 つのバックエンド）

- **約束**：両者の `llm` の型の合併を持つ。JSON のタグは gem-agent のものを土台にし、lagent にしか無い項目（`args_error`）は `omitempty` で足す。
- **約束**：`Backend` は、両者がいま同じ形で持つ `ChatStream(ctx, system, messages, tools, onText)` を引き継ぐ。バックエンドにしか無いもの（Vertex の思考の署名・安全フィルタのブロックの理由・Web の根拠づけ、OpenAI 互換の要求と応答の記録）は、バックエンドの性質として持つ。
- **約束**：引数が JSON の object でない呼び出し（`ArgsError`）は、ツールを動かさず、理由をモデルに返す。lagent の型のコメントが約束していながら実装に無かったもので、不具合として直す（裁定表 B-llm-02）。

### 3.3 中核（agent・tools・session）

- **約束**：ループ、承認の梯子、圧縮、往復の上限、申告された目的、保存した結果は、gem-agent の挙動にする。ローカルのバックエンドでも同じに動く（利用者の判断：ローカル LLM に由来する lagent の違いも gem-agent を正とする）。
- **約束**：lagent が実測で足した、モデルに見せる文の改善は、すべてのバックエンドで入れる（利用者の判断）。範囲外のパスを断るときの request_directory の案内、添付できなかった参照の知らせ、`@` の無い画像のパスの添付、の 3 つである。
- **約束**：見つかった不具合は、正しい側で作る。
  - `ArgsError` を読む（lagent の不具合）。
  - 出力の上限で、資格情報を読まなかったという注記を消さない（gem-agent の不具合。lagent は 2026-09-13 の e6e8f47 で直したが、gem-agent へ移植されていなかった）。
  - 失敗で切れた自動圧縮を、`/clear` と新しいセッションで設定の値に戻す（gem-agent の不具合。gem-agent 自身の Restart のコメントと食い違う）。
- **約束**：transcript の形式は gem-agent のものを土台にし、見出しと使用記録に、用途ごとのプロファイルの名前と kind を足す。

### 3.4 安全の層

- **約束**：gem-agent の Seatbelt の 3 つのレーン、資格情報の判定、承認方針、フック、信頼の固定を、そのまま使う。製品ごとの値（状態ディレクトリ、環境変数の接頭辞、守る設定ファイル名、プローブのファイル名）は `nagent` に揃える。
- **約束**：守るプロジェクトの設定ファイルの一覧に、`.nagent.toml` に加えて `.gem-agent.toml` と `.lagent.toml` も残す。旧い 2 本が同じプロジェクトを開くことがあり、どのランタイムも互いの設定ファイルを守る、といういまの規則（lane.go）を引き継ぐためである。
- **返さないもの**：Linux 向けの代わりの仕組み（gem-agent ADR-0115）。

### 3.5 internal/importer（nagent import）

- **約束**：gem-agent か lagent の、次のものを nagent の場所へ 1 回だけ写す。設定、メモリ、信頼の固定、承認方針、リスクの規則、機械全体の指示ファイル（`~/.config/<旧>/AGENTS.md` など）、機械全体のスキル、永続ファイルの写し（`persistent.json`・`added-persistent.json`）。
- **約束**：何を写し、何を写さなかったか（と理由）を一覧で出す。`--dry-run` で、書かずに一覧だけを出す。
- **返さないもの**：
  - 旧いディレクトリへの書き込み。読むだけである。
  - 旧い transcript の取り込み。旧い場所に残し、nagent では再開しない。
  - nagent の既存のファイルの上書き。上書きになる項目は写さずに一覧で知らせる。
  - プロジェクトのファイルへの書き込み。プロジェクトの `.nagent.toml` は、そのプロジェクトで運用者が明示したとき（`nagent import --project`）だけ作る。

### 3.6 旧いプロジェクトの設定の知らせ

- **約束**：起動の段で、プロジェクトに `.gem-agent.toml` か `.lagent.toml` があり、`.nagent.toml` が無ければ、1 行で知らせる。中身は「このプロジェクトには旧い設定があり、nagent は読まない」という事実と、次に打つコマンド（`nagent import --project`）である。
- **返さないもの**：旧いファイルの中身を効かせること。読まない（利用者の判断）。

### 3.7 internal/telemetry（3 つの送り先）

- **約束**：1 つのイベントの形を、OTLP、Cloud Logging、ローカルのログの 3 つへ書く。どれを有効にするかは送り先ごとに決める（RFP §2）。gem-agent の `[telemetry]` は import で写す。
- **約束**：中身はメタデータだけである。プロンプト、モデルの応答、ファイルの中身、思考は、どの送り先にも書かない（gem-agent ADR-0035）。ただし、監査のために、引数の要約（シェルならコマンド行）と申告された目的を、切り詰めて書く。これもいまの gem-agent の仕様のままである（ADR-0035 §3。詳細設計 §6.2）。
- **約束**：テレメトリはランタイムを傷つけない。ローカルのログへの書き込みは上限つきで、失敗しても止めずに数える。起動を遅らせない。
- **ローカルのログ**：`~/.local/state/nagent/telemetry/` に日ごとの JSONL で書き、権限は 0600 にする。大きさの上限と保持の日数を持ち、既定で有効にする。

### 3.8 デジタルワーカー（Phase 3。ここで決めるのは境界と型だけ）

```
launchd（LaunchAgent。落ちたら起こし直す）
  └─ nagent worker（常駐の監督役）
       ├─ スケジューラ・トリガー（時刻・状態・発見）
       ├─ 台帳（状態ディレクトリの中）
       ├─ 取り込み時の評価（観点ごとの評価器 → 1 つでも拒否すれば拒否）
       │
       ├─ 子プロセス: 発見のセッション（読み取り専用、手順書が許すツールだけ）
       └─ 子プロセス: タスクのセッション（1 件ごとに新しく、手順書が許すツールだけ、人がいない＝拒否）
```

- **監督役はツールを実行しない**：ツールを実行するのは、発見とタスクの子プロセスだけである。子プロセスはいまの `-p` の実行と同じ道を通る。サンドボックス、承認の梯子、拒否の門（人のいないときの拒否。gem-agent ADR-0053）を、そのまま使う。手順書が許したツールは、いまの `--allow` と同じ方針の層に入れる。
- **取り込んだ文章はデータ**：発見の結果は、監督役が評価器にかけてから台帳に入れる。タスクの子プロセスには、ノンスで包んだデータとして渡す（パイプの入力をデータとして扱う、いまの gem-agent ADR-0055 の形）。指示として渡すのは手順書だけである。
- **操作の口**：`nagent worker status|pause|resume|stop`。どの状態からでも止められる。
- 各段の詳細設計は、Phase 3 のそれぞれの段の初めに追補する（RFP §4）。

## 4. 判断

1. **土台は gem-agent。ローカル由来の違いも gem-agent を正とする**（利用者の判断、2026-11-30）。lagent の運用者に起きる変化は、詳細設計 §5.2 に全件挙げ、移行の手引きに載せる。
   - 判定が緩む箇所が、少なくとも 3 つある。1 つ目は、`--auto` のときにモデルが判定する範囲が、Review の呼び出しすべてに広がることである（lagent は shell の書き込みだけだった）。2 つ目は、読み取り専用のセッションで、MCP の呼び出しをモデルの判定に任せること。3 つ目は、往復の上限に来たとき、進み具合の判定で無人の実行を続けることである。
   - そのため、リスク評価の用途を、kind=openai のプロファイルに割り当てたときは、起動の表示で知らせる。理由は、判定役として測ったローカルのモデルが MCP の書き込みを誤って承認したことである（lagent ADR-0032、gem-agent の思考なしの軽いモデルでも同じ実測）。この種類のプロファイルは、手元のサーバーにもホストされた口にも向く。そのほかのモデルは測っていないので、知らせはそのことも言う（詳細設計 §21.2）。ただし、止めはしない。表示は、用途ごとの割り当ての表示（§3.1）の一部であり、新しい制御ではない。
2. **lagent の文の改善は全バックエンドで入れる**（利用者の判断）。gem-agent の運用者にとっては、その場面でだけ、モデルが読む文が変わる。
3. **旧 2 本の不具合は nagent では正しい側で作り、旧 2 本には issue を出すだけにする**（利用者の判断）。issue の文案は、詳細設計 §8 に置く。出すのは、利用者が文面を確かめてからにする。
4. **旧いプロジェクトの設定は読まずに知らせる**（利用者の判断）。
5. **ライブラリにしない**：agentkit を取り下げた理由（版の上げ忘れの経路）による。
6. **Phase 3 の監督役と実行を、プロセスで分ける**：監督役が落ちても、タスクの途中の状態は台帳に残る。タスクの子プロセスが落ちても、監督役は残る。1 件ごとに新しい文脈で始まる。サンドボックスの profile も、子プロセスごとに作られる。

## 5. 範囲外

- Linux・WSL（gem-agent ADR-0115）、GUI、RAG とベクトル記憶、データ分析（RFP §3）
- 旧い transcript の再開、旧いプロジェクトの設定を読むこと
- Phase 2 での新しい機能。例外は次のものに限る。
  - テレメトリのローカルのログとイベントの追加（RFP §4）
  - §3.3 の不具合の直し
  - 統合のために形を変えるもの：バックエンドのプロファイル、`nagent import`（`--project` と、旧い環境変数の知らせを含む）、旧いプロジェクトの設定の知らせ、用途ごとの割り当ての表示、`[backend.*].trace`（lagent の `LAGENT_LLM_TRACE` をプロファイルの項目にしたもの）。どれも、RFP §2 の import とバックエンドのプロファイルか、利用者の判断（2026-11-30）から来ている。
- 旧 2 本のアーカイブ・記録の改訂・不具合の修正、gem-usage-lens と agent-report の追随（RFP §4「依存」）
- `version` サブコマンド。gem-agent を正とすると、`nagent version` は最初のメッセージになる。版は両者にある `--version` で見る。
