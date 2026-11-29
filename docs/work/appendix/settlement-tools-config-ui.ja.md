# 裁定表: internal/tools ほか（nagent Phase 1）

比べた版: gem-agent 97eb24f（v0.110.1）・lagent 8c9ad65（v0.34.1）。
範囲: internal/tools・mention・config・tui・uitext・banner・diagram と cmd/。gem-agent だけのパッケージ（telemetry・docext・mediastore・riskbook）は一覧だけにした。
cmd/ の表は、この文書の後半（「cmd/」の章）にある。

## 件数

### パッケージごと（行の数）

| パッケージ | 衝突 | 追加 | 製品の違い | 名前だけ | 計 | lagent が緩む | 要判断 |
|---|---|---|---|---|---|---|---|
| internal/tools | 3 | 7 | 1 | 1 | 12 | 2（どちらも選び方による） | J-tools-1・2・3 |
| internal/mention | 0 | 2 | 2 | 0 | 4 | 0 | J-mention-1（J-tools-2 も関わる） |
| internal/config | 2 | 4 | 4 | 2 | 12 | 2（B-cmd-08・09 と同じ緩み） | J-cmd-3・4・5 に従う |
| internal/tui | 3 | 5 | 1 | 1 | 10 | 0 | J-tui-1 |
| internal/uitext | 0 | 3 | 1 | 1 | 5 | 0 | — |
| internal/banner | 0 | 2 | 1 | 0 | 3 | 0 | — |
| internal/diagram | 0 | 0 | 0 | 1 | 1 | 0 | — |
| **internal の計** | **8** | **23** | **10** | **6** | **47** | **4** | **5（J-tools-1 は J-cmd-7 と同じ問い）** |
| cmd/（後半の章） | 12 | 15 | 7 | 3 | 37 | 3 | 7（J-cmd-1〜7） |
| **全体** | **20** | **38** | **17** | **9** | **84** | **7 行（別々の緩みは 5 つ）** | **11 件** |

「lagent が緩む」の 7 行の内訳:
- cmd: B-cmd-08（モデルの段の範囲）、B-cmd-09（規則集のプロジェクトの層と学習）、B-cmd-10（進捗レビューで無人の実行が続く）。
- config: B-config-05 は B-cmd-08 と、B-config-10 は B-cmd-09 と同じ緩みを設定の側から見た行である。別に数えない。
- tools: B-tools-04（割り当てを入れない選び方のとき、窓があふれる守りが消える）、B-tools-06（gem のままにすると、資格情報のファイルを読まなかったという注記が出力の上限で消える）。どちらも要判断の選び方による。

### 宣言の数（コメントを除いて比べたもの）

| パッケージ | 本体: 同じ / 違う / gem だけ / lagent だけ | テスト: 同じ / 違う / gem だけ / lagent だけ |
|---|---|---|
| tools | 194 / 15 / 26 / 12 | 202 / 11 / 13 / 20 |
| mention | 23 / 5 / 6 / 4 | 27 / 1 / 7 / 1 |
| config | 57 / 10 / 11 / 6 | 35 / 22 / 18 / 9 |
| tui | 163 / 20 / 15 / 2 | 253 / 22 / 20 / 7 |
| uitext | 5 / 3 / 0 / 0 | 6 / 1 / 0 / 0 |
| banner | 6 / 4 / 0 / 0 | 9 / 5 / 0 / 0 |
| diagram | 10 / 2 / 0 / 0 | 34 / 0 / 0 / 2 |
| cmd | 255 / 86 / 113 / 27 | 300 / 68 / 142 / 59 |

## 方法（やり直せるように）

1. 道具: `settle-tools/declcmp/main.go`（自作、標準ライブラリだけ）。`cd settle-tools/declcmp && go build -o declcmp .` で作る（リポの外なので `make build` の規則の対象外）。
2. `declcmp <gem-agent のパッケージ> <lagent のパッケージ> <出力先>` を、パッケージごとに 1 回走らせる。中で行うこと:
   - `go/parser` を `ParseComments` なしで使い、コメントを捨てる。トップレベルの宣言（func・type・var・const、import は除く）ごとに `go/printer` で書き直す。
   - 製品名を正規化する: `github.com/nlink-jp/(gem-agent|lagent)`→`MODULE`、`gem-agent|lagent`→`PRODUCT`、`GEM_AGENT|GEMAGENT|LAGENT`→`PRODUCTENV`、`GemAgent|Lagent`→`Product`、`gemagent|gem_agent`→`product`。
   - 宣言は、受け手の型つきの名前で、ファイルをまたいで突き合わせる（ファイルの分け方が違っても拾える）。本体と `_test.go` は別に比べる。
   - 出力: `<出力先>/{src,test}.report`（同じ・違う・片側だけと、両側の file:line）と、違う宣言ごとの `<名前>.gem`・`<名前>.lag`。
3. 違う宣言は `diff -u x.gem x.lag` で 1 件ずつ読んだ。理由は、両リポの `git log -S` と `docs/en/adr/` で確かめた。
4. 今回の出力は `settle-tools/out/<パッケージ>/` にある。

正規化の副作用: `.gem-agent.toml` と `.lagent.toml` は両方 `.PRODUCT.toml` になる。gem の文に `.PRODUCT.toml, .PRODUCT.toml` と出たら、両方の名前を挙げているという意味である（B-tools-09）。

「確度」の意味: CONFIRMED はコードと履歴で確かめたもの。PLAUSIBLE は理由や影響を推し量ったもの（どこを推したかを行に書いた）。

## 裁定の規則（運用者の決定）

- 挙動が衝突したら gem-agent が正。
- 片方にしか無い機能で、もう片方の結果を変えないものは入れる（上位互換）。
- バックエンドや製品から来る差（環境変数の名前・上限・Vertex 固有の機能）は、パラメータかバックエンドのプロファイルの属性にする。
- lagent の方が厳しいのに gem-agent が勝つ所は、緩むことを明記する。
- ADR に決定として書かれた挙動は仕様であって穴ではない。lagent の ADR がローカルの LLM の理由（プロンプトの大きさ・文脈の窓・小さいモデルのツール呼び出しの確かさ）で意図して離れた所は「要判断」にした。

## internal/tools

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-tools-01 | datetime.go:11-241; tools.go:166（New で登録） | — | `datetime` ツール（読み取り専用）: now・info・add・diff・convert。日付の計算をモデルにさせない | 無い。移植のコミット 561c5bf で「Vertex に縛られた機能」と一緒に外した。ただしこのツールは Vertex に縛られておらず、ADR-0002 の表にも無い | 追加 | 入れる（すべてのプロファイルで登録する） | no | yes（ツールの一覧に増える） | 0032 / —（0002 に載っていない） | CONFIRMED |
| B-tools-02 | doc.go:17-121; child.go:27（`read_document` をファイルの子で動かす）; tools.go:166 | — | `read_document`: PDF は応答に文書の部品として付け、モデルがそのまま読む（12 MiB まで）。docx・xlsx・pptx は docext で手元で文字を取り出す | 無い（561c5bf で外した） | 製品の違い | **要判断 J-tools-2**（PDF の部品は Vertex に固有。Office の取り出しはバックエンドに依らない） | no | yes | 0026・0086 / 0002（PDF は載っていない） | CONFIRMED |
| B-tools-03 | callid.go:9-22 | — | ツールの呼び出しの id を ctx で Run に渡す。find_tools と mcp_load が読み込みを id の下に置き、ループが結果と一緒に確定か取り消しをする | 無い（lagent の mcp_load は別の仕組み） | 追加 | 入れる。使い方は B-cmd-04・05（司書と mcp_load の段）と J-cmd-3 に従う | no | no | 0083 §3 / 0004 | CONFIRMED |
| B-tools-04 | — （各ツールは自分の上限だけ: `OutputCap`・`readCap`） | allot.go:16-65（WithAllot・Allot・capFor・CutUnkept）; tools.go:56（`Tool.KeepWhole`）; fileinfo.go:36・tools.go:1497,1567,1929・nav.go:97,298（`capFor` で上限を下げる） | 1 回の結果の上限はツールごとに固定。1 ラウンドの合計に上限は無い | 窓が分かるときは、1 ラウンドの結果が窓の予算を分け合う。各呼び出しは「割り当て」を ctx で受け、自分の上限より小さければそれに従う。従わなかった結果はランタイムが切り「残りは保存していない」と書く。`KeepWhole` のツール（スキルの本文・ask_user の答えなど）は数えるが切らない | 追加（gem の結果も変わりうる） | **要判断 J-tools-1**（= J-cmd-7） | 条件つき（入れないと決めたとき yes。窓があふれる守りが消える） | yes（長い読み取りが短く返ることがある） | — / 0034・0033 | CONFIRMED |
| B-tools-05 | bytewindow.go:81; tools.go:1241,1260 | bytewindow.go:81,138; tools.go:1257,1267,1278,1342; allot.go:43-53（`narrowRoute`・`truncateNarrow`）; tools.go:1567（read_file の説明） | バイトの窓の注記は `[bytes a–b of n]` だけ。行の窓は、上限を越えるまで行を足し、越えた分は落として経路を書かない。長い行を切ったときも経路を書かない | 「続きの読み方」を必ず書く: `offset=N reads on`・`start_line=K reads on`（行の窓は行の切れ目で止める）・`offset/length reads a long line whole`。一覧と検索を切ったときは「path か pattern を狭めよ」。read_file の説明にも書く | 追加（gem のツールの出力の文と、行の窓の切れ目が変わる） | J-tools-1 に従う。推奨: 経路の文は割り当てと切り離して両方に入れる（gem ADR-0096「見せなかったものには行き方がある」をそのまま広げた形） | no | no（モデルが読む文） | 0096 / 0029・0034 §3 | CONFIRMED |
| B-tools-06 | nav.go:279（list_tree）・nav.go:522（search_files）: 注記を本文に足してから全体を `OutputCap` で切る | nav.go:522 など: 本文だけを切り、注記を後ろに付ける | 出力が上限を越えると、後ろの注記（一致の集計・無視した数・**`[not read: …]` 資格情報のファイルを読まなかった**）が消える | 注記は上限で消えない（e6e8f47「独立レビュー: 上限で切れた検索が資格情報を飛ばした注記を黙って失う」） | 衝突 | **要判断 J-tools-3**（gem のままだと、知られた不具合を残す） | 条件つき（gem のままにすると yes: 読まなかったファイルがあると分からなくなる） | no | 0085 §2 / 0015 §2 | CONFIRMED（コードで確認） |
| B-tools-07 | nav.go:97,257; nav_flat_test.go | nav.go:97,249 | `dirs_only` でサブディレクトリが無いとき、ファイルを並べ、シンボリックリンクに `@` を付ける。説明文に「サブディレクトリが無ければファイルを並べる」とある | ファイルを並べる（`@` は無い）。続きは `[+N more files — list_files shows them]`。説明文にその一文が無い | 衝突 | gem が正（`@` と説明文）。`list_files shows them` の経路の語は B-tools-05 と一緒に扱う | no | no | 0084 / 0008 | CONFIRMED |
| B-tools-08 | tools.go:1973 | netclient.go:15-90; tools.go:2029 | read レーンで失敗したとき、拒否の文字列が出ていたら read レーンの注記を付ける | それに加えて、コマンドが通信の道具（curl・wget・ssh・dig など、決まった一覧）か、git の fetch・pull・clone・push・ls-remote なら、黙って失敗しても注記を付ける（2026-09-10 の実測: `curl -s` が何も出さず、モデルが同じレーンで 3 回やり直した） | 追加 | 入れる（失敗したときの注記が増えるだけで、判定は変わらない） | no | no | — / 0008（ccda67c） | CONFIRMED |
| B-tools-09 | tools.go:1881（writeLaneDeniedNote）, 1883（shell_exec の説明） | tools.go:1927, 1929 | 説明と注記が守るファイルを全部挙げる（AGENTS.md・CLAUDE.md・AGENT.md・GEMINI.md・.mcp.json・`.gem-agent.toml`・`.lagent.toml`・.claude/）。「バイナリをプロジェクトに書くなら write」 | 挙げる名前が少ない（AGENT.md・GEMINI.md・`.gem-agent.toml` が無い）。read レーンの例に「go run, go vet, go test」がある | 衝突（説明文だけ。サンドボックスは両方とも全部の名前を守る: sandbox/lane.go:267 / 264） | gem が正。名前は `.nagent.toml` に揃え、古い 2 つの名前をサンドボックスで守り続けるかは internal/sandbox の裁定に合わせる。read レーンの文は J-cmd-2 と揃える | no | no | 0073・0084 / 0008 | CONFIRMED |
| B-tools-10 | fileinfo.go:36; tools.go:1528 | fileinfo.go:36; tools.go:1567 | file_info の説明に資格情報の一文が無い。read_file は「承認のあるときだけ読む」 | file_info の説明に「資格情報のファイルは先に操作者に聞く」とある。read_file は「毎回」と書く | 追加（説明文だけ。資格情報で止める処理は両方で同じ） | 入れる（文が実際の挙動に合う） | no | no | 0085 / 0015 | CONFIRMED |
| B-tools-11 | tools.go:1414 | tools.go:341-349（OutsideRootsRoute）, 1445; agent.go:1563 | ルートの外のパスは「path escapes the project directory」で終わる | その後ろに「必要なら request_directory でディレクトリを頼め、ユーザーが答える」を足す（そのツールが登録されているときだけ）。ゲートの拒否にも同じ文を足す | 追加 | 入れる（判定は変わらず、次の一手が書かれるだけ） | no | no | 0099 / 0046・0008（a551fb1） | CONFIRMED |
| B-tools-12 | tools.go:260 | tools.go:269 | AddDirs が途中で失敗したら、開いたものを `close()` する | `retire()` する | 名前だけ（開いたばかりで持ち主が 0 なので、どちらもすぐ閉じる） | どちらでもよい。gem に合わせる | no | no | 0099 / 0046 | CONFIRMED |

## internal/mention

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-mention-01 | mention.go:108-117（IsDocumentPath）, 392-421（attachDocument）, 62（DocumentBytes 12 MiB） | — | `@x.pdf` は PDF のまま添付（12 MiB まで、切らずに断る）。`@x.docx` などは docext で文字を取り出して添付 | 文書の道は無い。`@x.pdf` は普通のファイルとして扱われる | 製品の違い | J-tools-2 と同じ裁定にする | no | yes | 0026 / 0002 | CONFIRMED |
| B-mention-02 | mention.go:123-137（mediaMIME）, 429-467（attachMedia）; 72（`Attachment.URI`）; 30（`Limits.UploadMedia`・MediaBytes 15 MiB） | — | 音声・動画を添付する。`[gcp].bucket` があれば GCS に上げて gs:// で渡し、無ければ 15 MiB までそのまま。拡張子だけ合う平文は断る | 無い（音声・動画は添付できない） | 製品の違い（gs:// を読めるのは Vertex だけ） | プロファイルの属性にする（vertex だけ）。OpenAI 互換では、`@x.mp3` を「このバックエンドでは添付できない」と理由つきで断る（いまの lagent は普通のファイルの道に落ちる。そこで何と出るかは測っていない） | no | yes | 0027 / 0002 | CONFIRMED（断りの文の形は PLAUSIBLE） |
| B-mention-03 | mention.go:159（Refs: `@` の後だけ） | mention.go:108-135, 159-198（bareImageRefs・openers） | 添付は `@` を付けたものだけ | `@` が無くても、文の頭か空白・引用符・括弧の後に始まる絶対パスか `~/` のパスで、拡張子が画像なら添付する（端末に画像を落とすとパスだけが入るため） | 追加（gem の結果が変わる: 文の中に画像の絶対パスを書くだけで、その画像が送られる） | **要判断 J-mention-1** | no | yes | 0012（`@` は操作者が打つものだから外からでもよい） / 0005 | CONFIRMED |
| B-mention-04 | mention.go:159 | mention.go:142-159（scanPath・unescapeSpaces） | `@a\ b.png` は `a\` までで切れ、見つからないと出る | `\ ` を空白として 1 つのパスに読む | 追加（gem で失敗していた入力だけが変わる） | 入れる | no | yes | 0012 / 0005 | CONFIRMED |

メモ: lagent は添付の合計と 1 ファイルの上限を、窓が分かるとき ADR-0034 §5 の予算で下げる（agent.go:817-823。mention の外）。J-tools-1 の裁定に含める。

## internal/config

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-config-01 | config.go:22, 321-327（GCPConfig）, 542（defaults: location=global）, 683（applyEnv: GOOGLE_CLOUD_PROJECT・GOOGLE_CLOUD_LOCATION・*_PROJECT・*_LOCATION・*_MODEL）, 720（validate: `[gcp].project` と `[model].name` が必須、location は空にできない） | config.go:23, 311-337（LLMConfig）, 434（defaults: provider=lmstudio・base_url=http://localhost:1234/v1）, 539（applyEnv: *_PROVIDER・*_BASE_URL・*_MODEL・*_API_KEY・*_REASONING_EFFORT）, 595（validate: `[llm].model` が必須、provider は 4 つから、base_url は絶対 URL） | Vertex の場所と認証 | OpenAI 互換のサーバの場所 | 製品の違い | RFP どおり `[backend.<名前>]`（type = vertex / openai）の属性にする。必須のキー・既定値・環境変数の名前は種類ごとに持つ。`GOOGLE_CLOUD_*` を読む層は vertex の種類だけ | no | yes | 0023 / 0002・0031 | CONFIRMED |
| B-config-02 | config.go:107（`.gem-agent.toml`）; 環境変数の接頭辞 `GEMAGENT_` | config.go:113（`.lagent.toml`）; `LAGENT_` | — | — | 名前だけ | `.nagent.toml`・`NAGENT_` に揃える（RFP §2）。古い名前は `nagent import` だけが読む | no | yes | — | CONFIRMED |
| B-config-03 | config.go:333 以降（`[model].safety` = default/relaxed/off）, 720 | — | Vertex の安全フィルタの強さ | 無い（ローカルのサーバに設定するフィルタが無い） | 製品の違い | vertex のプロファイルの属性にする | no | yes | — / 0002 | CONFIRMED |
| B-config-04 | config.go:408-425（thinkingLevels: minimal…xhigh・ValidThinking）; `[model].thinking`・`risk_thinking`・`librarian_thinking`; 565・603（Overrides.Thinking、`--thinking`、`default`） | config.go:311-337（`[llm].reasoning_effort`・`risk_reasoning_effort` をそのまま送る。判定役の既定は `"none"`: 考えさせても良くならず 6 倍遅いと測った） | 段階の語を検めて送る | サーバの語をそのまま送る | 製品の違い（調節の語彙はバックエンドの API のもの） | J-cmd-4 に従う。判定役の既定（none）は openai のプロファイルの既定値として残す | no | yes | 0025・0098・0118 / 0009 | CONFIRMED |
| B-config-05 | config.go:376-403（RiskSlot・RiskModel: `[model].risk`・`risk_thinking`） | config.go:66・82-87（`[approval].model_tier` = off/shell、既定 off）, 595; `[llm].risk_model`; rulebook_test.go:64（プロジェクトの設定では変えられない） | `--auto` のとき、モデルの段はいつも動く。モデルの段は自分の枠（別のモデル）を持てる | モデルの段は既定で off。on でも write レーンの shell だけ | 衝突 | J-cmd-5 に従う（= B-cmd-08）。`model_tier` のキーを残すなら、プロジェクトの設定から変えられない形も残す | yes（B-cmd-08 と同じ緩み。別に数えない） | yes | 0082 / 0010・0032 | CONFIRMED |
| B-config-06 | config.go:376-388（LibrarianSlot・LibrarianModel: `[model].librarian`・`librarian_thinking`） | — | 司書（find_tools）のモデルの枠 | 無い | 追加 | B-cmd-05・J-cmd-3 に従う。入れるなら、どのプロファイルを使うかを RFP の「用途ごとのプロファイル」で指す | no | yes | 0083 §2 / — | CONFIRMED |
| B-config-07 | config.go:284-318（`[mcp].advertise` = all / on-request、既定 all; OnRequest） | config.go:276-304（deferred / all、既定 deferred） | 既定ですべての MCP のツールを見せる | 既定では見せず、読み込みを待つ | 衝突（既定値。値の名前も違う） | J-cmd-3 に従う。値の名前は gem の `on-request` に揃え、`deferred` は読み替える | no | yes | 0083 / 0004 | CONFIRMED |
| B-config-08 | config.go:269-277（TelemetryConfig: gcp / otlp-grpc / otlp-http、既定 gcp、グローバルの設定だけ）, 720（検め） | — | 監査のイベントを外へ送る | 無い（ADR-0002: Phase 1 ではテレメトリを持たない） | 追加 | 入れる。形は RFP §2 Telemetry（送り先 3 つ、送り先ごとに有効にする、ローカルのログ）で作り直す。`gcp` の送り先は ADC が要るので、openai だけの構成で既定にしない | no | yes | 0035・0068 / 0002 | CONFIRMED |
| B-config-09 | config.go:487-507（`[agent].read_only_auto`）; 565・603（Overrides.ReadOnlyAuto） | — | 入力から読み取り専用を自動で上げる見張りを付ける（付けるだけでは何も制限しない） | 無い | 追加 | 入れる（= B-cmd-11） | no | yes | 0080 / — | CONFIRMED |
| B-config-10 | internal/riskbook（BaseFileName `risk-rules.md`・層ごとに 4,000 字で切り、切ったと書く）; config に規則集のキーは無い | rulebook.go:17-65（LoadRulebook: config.toml の隣の `risk-rules.md`、4,000 字で切る） | 規則集は基本の層とプロジェクトの層、それに学習 | 基本の層だけを、gem の riskbook.Compose と同じ形で読む | 追加（gem の方が多い） | gem の riskbook を使い、rulebook.go は捨てる（= B-cmd-09） | yes（B-cmd-09 と同じ緩み。別に数えない） | yes | 0050 / 0032 | CONFIRMED |
| B-config-11 | config.go:720 | config.go:595 | hooks の session_end と user_prompt_submit、MCP の 2 つの時間の検める順が違う | 同じ検めを別の順で | 名前だけ（いくつも誤っているとき、どれを先に言うかだけ） | gem に合わせる | no | no | 0044・0069 / 0012・0014 | CONFIRMED |
| B-config-12 | config.go:333（`[model].context_window`: 0 なら 1,048,576 と仮定） | config.go:339（0 ならサーバに聞く）; 595（provider=openai では必須） | 窓が分からなければ仮定する | 窓が分からなければ聞く。聞く先が無ければ設定を必須にする | 製品の違い | プロファイルの属性（= B-cmd-22）。J-tools-1 を入れるなら「窓が分かっている」の意味に関わる（仮定の窓で割り当てを効かせるか） | no | yes | 0006 / 0033 | CONFIRMED |

`trackedKeys`（gem config.go:702 / lagent config.go:581。`/settings` の出どころの記録）は、上の行のキーに従う。

## internal/tui

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-tui-01 | model.go:740-752, 2019, 2106-2161（settingsFitRows・settingsPlan・settingsFrame）, 2295; settings.go:103, 254-335（settingsViewIn） | model.go:1934, 2127; settings.go:82, 251 | `/settings` を開くと、入るなら会話のすぐ下に出し、入らなければ画面いっぱいに使ってスクロールする。高さを変えると計り直す（4cc17c6） | いつも画面の下に、高さから 5 行引いた分で出す | 衝突 | gem が正 | no | yes | 0009・0024 / — | CONFIRMED（ADR の対応は PLAUSIBLE） |
| B-tui-02 | model.go:1221（heartbeatLine に止まりの警告が無い）; uitext `ConnectionLost` | model.go:1143-1170（`stallSeconds = 90`、90 秒データが無く、ツールが動いていなければ警告） | 黙っていても「止まった」とは言わない。死んだ接続は通信の層が名指しする | 90 秒黙ると「ストリームが止まったかもしれない」と出す（gem ADR-0056 を移した版） | 衝突 | **要判断 J-tui-1**（規則では gem が正。ただし OpenAI 互換の通信の層が死んだ接続を名指すかは internal/llm の裁定による） | no | yes | 0100（0056 を置き換えた） / —（0056 を移したまま） | CONFIRMED |
| B-tui-03 | model.go:1945-1955（`/clear` のときだけ文脈のゲージを戻す） | msgs.go:74（Compacted）; model.go:778; cmd/frontends.go:206 | 手での `/compact` の後、次のラウンドの報告まで古いゲージが残る | 要約が 1 件でも置き換えたらゲージを戻す（addec21） | 追加 | 入れる（= B-cmd-30） | no | yes | 0006 / 0033 | CONFIRMED |
| B-tui-04 | msgs.go:110（`ContextWindow.Assumed`）; model.go:810, 2718（`~1M` と出す） | msgs.go:106; model.go:774, 2550 | 仮定の窓は `~` を付けて出す | 仮定しないので印が無い | 製品の違い | プロファイルの属性（= B-cmd-22・B-config-12）。印は残す | no | yes | 0006（e6a6bff） / 0033 | CONFIRMED |
| B-tui-05 | msgs.go:81（BackgroundNote）, 135（Output）; model.go:652（firstFramed）, 924-955; inert.go:107（`reflect.Func`） | — | 画面が描かれる前に来た警告（テレメトリの送り出しの失敗など）を、バナーか最初の描画の後に必ず出す。終わりの要約を最後に置く（1c8d66d） | 無い | 追加 | 入れる（テレメトリと一緒に。RFP の「落とした件数を数えて出す」もここで出せる） | no | yes | 0035・0079 / — | CONFIRMED |
| B-tui-06 | model.go:2760-2770（`🔒auto-read-only`・`auto-read-only` の印） | model.go:2550 以降（`🔒read-only` だけ） | 自動の読み取り専用の見張りを足元に出す | 無い | 追加 | 入れる（= B-cmd-11） | no | yes | 0080 / — | CONFIRMED |
| B-tui-07 | model.go:152（RiskbookLearn）; submit（`/riskbook learn` をターンとして動かす） | — | `/riskbook learn` の間、状態を出して止められるようにする | 無い | 追加 | 入れる（= B-cmd-09） | no（緩みは B-cmd-09 で数える） | yes | 0045・0048 / — | CONFIRMED |
| B-tui-08 | sweep.go:44-110, 172-190, 290（EnableTrace・Trace・Note・Arms・DrawnCells） | sweep.go:50, 76, 113, 128, 198 | 幅を縮めたときの消し方を、頼まれたときだけ記録する（既定では何も残さない） | 記録の仕組みが無い | 追加 | 入れる（診断だけ。既定では動かない） | no | no | 0094（91f9a1d） / 0026 | CONFIRMED |
| B-tui-09 | model.go:523 | model.go:503-516 | 空白だけの文も glamour に通す | 空白だけなら空を返す（移植のとき e70b0fb で変えた。理由の記録は無い） | 衝突 | gem が正。OpenAI 互換で空白だけの断片が空行になると分かったら、そのとき測って変える | no | yes（空行が 1 行出るかどうか） | — / — | CONFIRMED（lagent の理由は PLAUSIBLE: ローカルのモデルが空白だけの断片を出す） |
| B-tui-10 | model.go:1829（submit: `/settings`・`/auto` を expandInput より先に見る）; Options・Model の欄の並び | model.go:1766（後に見る） | — | — | 名前だけ（expandInput は `/skill` で始まる入力しか扱わないので、順は結果を変えない） | gem に合わせる | no | no | 0010 / 0011 | CONFIRMED |

## internal/uitext

uitext は言葉だけの差が多いので、まとめた。gem uitext.go:72（Messages）・440（en）・668（ja）、lagent uitext.go:74・374・571。

| id | 内容 | 型 | 裁定案 | lagent が緩む | 操作者に見える | 確度 |
|---|---|---|---|---|---|---|
| B-uitext-01 | gem だけの機能の文: Riskbook*（20 件、B-cmd-09）、Thinking*（B-cmd-07）、ReadOnlyAuto*・ReadOnlyUsage の auto（B-cmd-11）、CeilingMemoryFmt（上限のあるセッションでメモリを書くと後のセッションが信じるものが変わる、と言う）、MCPAllAdvertised・MCPLoadedFmt・MCPWithheldFmt（B-cmd-05）、SkillsReloadedFmt（B-cmd-21）、ExitFlushing（テレメトリ）、RoundVerdict*・RoundLimitContinuedFmt「進捗レビューが続けた」（B-cmd-10）、FilterRetryFmt（Vertex のフィルタ）、ConnectionLost（B-tui-02） | 追加 | それぞれの機能の行に従って入れる | no | yes | CONFIRMED |
| B-uitext-02 | lagent だけの機能の文: StallFmt（B-tui-02）、RoundRecentCallsFmt（回数の上限で聞くとき直近の呼び出しを並べる）、ContextWindowUnknownFmt（B-cmd-22）、CompactingFmt・CompactNoRoomFmt・「heading for %d%%」の言い方（lagent ADR-0033 の「あふれる前に要約する」）、EmptyRetried（lagent ADR-0007）、RiskReviewFailedFmt（B-cmd-08）、RoundLimitContinuedFmt「あなたの指示で続けた」 | 追加 | それぞれの機能の行に従う。RoundRecentCallsFmt は gem の進捗レビューの判定と並べて出せるので入れる。要約と空の応答の文は internal/agent・internal/llm の裁定に従う | no | yes | CONFIRMED（RoundRecentCallsFmt を並べられるかは PLAUSIBLE） |
| B-uitext-03 | `/help` の一覧: gem に `/thinking`・`/riskbook`・`/readonly auto`・`/skills reload`、lagent に `/remember`・`/forget`（B-cmd-20）。`/compact` は gem「古い半分」、lagent「古い部分」 | 追加 | 和集合にする。`/compact` の言い方は要約の切り方（internal/agent）の裁定に合わせる | no | yes | CONFIRMED |
| B-uitext-04 | 言葉だけ: AddedSkippedFmt、GrantUnconfined（gem「このセッションのほかの操作と同じく」）、NothingToCompact・CompactedFmt・CompactOffSuffix の日本語、`/mcp` の説明 | 名前だけ | gem に合わせる | no | yes | CONFIRMED |
| B-uitext-05 | ConnectionLost・`[gcp].bucket` を名指す文など、バックエンドの名前を含む文 | 製品の違い | バックエンドの名前を差し込む形にする | no | yes | CONFIRMED |

## internal/banner

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-banner-01 | banner.go:24（Facts.Skills・Memories）, 89（inventory） | banner.go:26, 91 | 起動の 1 行にスキルとメモリの数を出し、`/skills`・`/memory` を案内する | MCP の数だけ | 追加 | 入れる（= B-cmd-31） | no | yes | 0078 / — | CONFIRMED |
| B-banner-02 | banner.go:151（ReadOnlyLines の auto の行） | banner.go:145 | 自動の読み取り専用が付いていると書く | 無い | 追加 | 入れる（= B-cmd-11） | no | yes | 0080 / — | CONFIRMED |
| B-banner-03 | banner.go:225（Sample: `gemini-3.8-flash`） | banner.go:216（`google/gemma-4-26b-a4b-qat`） | 見本の値 | 見本の値 | 製品の違い | 見本はプロファイルごとに持つか、どちらか 1 つに | no | no（テストと見本だけ） | — | CONFIRMED |

## internal/diagram

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-diagram-01 | diagram.go:42, 81（Split: 絵が描けるならまず絵、そうでなければ箱の絵） | diagram.go:39, 69（同じ分かれを逆の順で書く） | — | — | 名前だけ（同じ意味） | gem に合わせる | no | no | 0092・0095 / 0025・0027 | CONFIRMED |

## gem-agent だけのパッケージ（一覧だけ）

lagent だけのパッケージは無い（lagent の internal/ の 29 個は、すべて gem-agent にも同じ名前がある。中身の比べは internal/llm・agent などの別の表でする）。

| パッケージ | 何をするか | 依存しているもの（gem-agent の中） | lagent の相当 | 裁定の行 |
|---|---|---|---|---|
| internal/telemetry | 監査のイベントを Cloud Logging（ADC）か OTLP（gRPC・HTTP）へ送る。中身はメタデータだけ（ADR-0035） | cmd（5 ファイル）、internal/agent（6 ファイル） | 無い（lagent ADR-0002） | B-config-08・B-tui-05・B-cmd-12。RFP でローカルのログを足す |
| internal/docext | docx・xlsx・pptx から標準ライブラリだけで文字を取り出す（ADR-0026） | internal/tools（doc.go）、internal/mention | 無い | B-tools-02・B-mention-01（J-tools-2） |
| internal/mediastore | 音声・動画を利用者の GCS のバケットに内容のハッシュの名前で上げ、gs:// を返す（ADR-0027） | cmd（1 ファイル） | 無い | B-mention-02・B-cmd-13（vertex のプロファイルだけ） |
| internal/riskbook | リスクの規則集: 手書きの基本の層とプロジェクトの層、transcript からの学習（ADR-0050・0045・0048） | cmd（3 ファイル）、internal/agent | config/rulebook.go（基本の層だけ） | B-config-10・B-tui-07・B-cmd-09 |

外の依存: telemetry は `cloud.google.com/go/logging` と `go.opentelemetry.io/otel/*`、mediastore は `cloud.google.com/go/storage`。どれも gem-agent の go.mod にすでにあり、新しく増える依存ではない。

## テストの比較（internal）

### 片側だけのテスト

| 側 | パッケージ | テスト | 何を確かめるか | 関わる行 |
|---|---|---|---|---|
| gem | tools | datetime_test.go（7 件） | datetime の各 op、正規化の明示、誤りの文、読み取り専用で登録 | B-tools-01 |
| gem | tools | doc_test.go TestReadDocumentTool | PDF の部品と Office の取り出し | B-tools-02 |
| gem | tools | nav_flat_test.go TestListTreeDirsOnlyListsAFlatDirectory | 平らなディレクトリで、`@` の印・無視の規則まで | B-tools-07 |
| gem | tools | TestViewImageToolReturnsMetadataNotBytes | view_image の結果が画像のバイトでなくメタデータで、読み取り専用 | lagent も同じコードなのにテストが無い。移す |
| lagent | tools | allot_test.go（9 件） | 割り当てが各ツールで効く・全部のツールが分類されている・経路を言う・負の値は 0 | B-tools-04・05 |
| lagent | tools | netclient_test.go（3 件） | 通信の道具の一覧と、黙った失敗の説明 | B-tools-08 |
| lagent | tools | credential_test.go TestFootersSurviveTheOutputCap | 上限を越えた検索と木でも注記が残る | B-tools-06 |
| lagent | tools | TestListTreeDirsOnlyFlatDirectorySaysSo、TestOutsideRootsRouteFollowsTheTool | 平らなディレクトリの経路、ルートの外の経路 | B-tools-07・11 |
| gem | mention | document_test.go、media_test.go（4 件）、TestUploadUsesTheVerifiedFile | 文書と音声・動画の添付、バケットが勝つ、上げるのは検めたファイル | B-mention-01・02 |
| lagent | mention | TestRefsTakeDroppedImagePathsAndEscapedSpaces | `@` の無い画像のパスと `\ ` | B-mention-03・04 |
| gem | config | librarian_test.go（5 件）、riskslot_test.go（3 件）、thinking_test.go（3 件）、TestTelemetryValidation、TestReadOnlyConfigLoadsBothIndependently、TestReadOnlyOverridesAreIndependent | 司書・リスクの枠・思考の段階・テレメトリ・見張りのキー | B-config-04〜09 |
| gem | config | TestDirectoriesAreGlobalOnly | プロジェクトの設定は `[directories]` を持てない | lagent に同じ守りがあるかテストで確かめていない。移す |
| gem | config | TestHooksConfig（1 件で全部） | hooks の読み込みと検め | lagent は TestHooksLoadAndValidate・TestContextHooksLoadAndValidate の 2 件に分けている。中身は同じ範囲 |
| lagent | config | TestLLMSectionIsValidated、TestLoadRulebook、TestModelTierIsValidatedAndOffByDefault、TestProjectFileCannotSetModelTier、TestMCPAdvertiseAndPreload、TestReadOnlyConfigLoads、TestReadOnlyOverrideRunsBothWays | `[llm]` の検め・規則集・モデルの段のキー・プロジェクトでは変えられない・deferred | B-config-01・05・07・10 |
| gem | tui | BackgroundNote の 3 件、TestDiagramNoteIsInert、TestInjectAndDrawnCells、TestSweepWriterKeepsNothingUnlessAsked、TestRiskbookLearnSetsToolStateAfterTheReset、settings_fill_test.go（3 件）、TestSilenceIsNeverAnAccusation | 警告を落とさない・図の注記を無害にする・記録は頼まれたときだけ・設定の画面の位置・黙っても責めない | B-tui-01・02・05・07・08 |
| gem | tui | TestCompactRunsAsATurnNotAsASlashCommand、TestCompactFallsBackToTheSlashHandler、TestExpandInputRoutesSkillInvocationsToATurn、TestToolStateEndsOnToolDoneNotOnSideCallChunks、TestReplyDrawsMermaidFence・TestReplyKeepsWideArtIntact・TestReplyKeepsSourceWithNote・TestReplyDrawsJapaneseSequence | 同じコードを lagent も持つが、lagent にテストが無い | 移す |
| lagent | tui | TestCompactedResetsContextGauge | `/compact` の後のゲージ | B-tui-03 |
| lagent | tui | 止まりの警告の 5 件（TestStallWarningAfterSilence ほか） | 90 秒の警告と、出さない場合 | B-tui-02（gem を正にするなら捨てる） |
| lagent | tui | TestReplyArtBypassesTheRenderer | 広い箱の絵をそのまま通す・図の中の制御文字を描かない・inertArt が ESC を消す | gem に無い確かめ。移す |
| lagent | diagram | TestSplitWithoutPictureDrawsArt、TestSplitLeavesQuotedAndUnclosedFences | 絵が無いとき箱の絵、引用と閉じない囲みは触らない | 移す |

### 同じ名前で中身が違うテスト

| パッケージ | テスト | gem だけが確かめること | lagent だけが確かめること |
|---|---|---|---|
| tools | TestReadFileByteWindow*（5 件） | — | 注記の後ろの `offset=N reads on`（B-tools-05） |
| tools | TestRegistryShape | read_document・datetime が登録されている | — |
| tools | TestDropAddedDirs | 部分のレジストリ（Subset）から親へ届く | — |
| tools | TestWalksListNamesAndNameWhatTheyCannotRead | `.ssh/id_rsa`・`credentials.json` を一覧が隠さない | `.aws/`・`sk-` の印を読まない・`.env.example` と普通の文書は見つかる |
| tools | opensThatCannotWait、TestShellExec*PipeHoldingChild | — | ADR の番号の書き方だけが違う |
| mention | TestExpandThroughAnOutsideLink | 外のリンクを通って追加したディレクトリへ届く | 外のリンクを通ってプロジェクトへ届く。両方とも残す |
| config | TestLoadFileWithDefaults・TestMissingRequiredFields・TestExampleConfigLoads ほか `[gcp]`→`[llm]` の書き換え（約 15 件） | location=global、見本と既定の要約のキーが揃う | provider・base_url・context_window の既定が見本と揃う |
| config | TestCompactThresholdIsRangeChecked | — | 既定（auto_compact on、80%）も確かめる |
| config | TestReadOnlyRejectsAnUnknownOverride | 見張りの上書きの誤り | — |
| tui | TestReplyPictureOnlyWhereImagesDraw | — | 箱の絵に図の文字が入り、元の書き方と画像の符号が出ない |
| tui | TestSettingsViewNeverExceedsTheTerminal | 画面の高さまで使ってよい | 高さ − 1 まで（B-tui-01 に従う） |
| tui | TestStatusLineKeepsTheCtrlCHintAt80Columns | 600 秒黙っても Ctrl+C の案内が残る | 警告の文でも残る（B-tui-02） |
| tui | TestEveryOptionsCallbackIsAccountedFor・TestFooterBadgeCarriesBothSettings | Riskbook の受け口・auto の印 | — |
| banner | 5 件 | スキルとメモリの数・auto の行 | — |

## 要判断（internal）

- **J-tools-1（B-tools-04・05、mention のメモ。= J-cmd-7）1 ラウンドの結果を窓の予算で分ける割り当て。** lagent ADR-0034 は、窓 168k のローカルのモデルで、1 ラウンドに 4 つの read_file が 506 KB を返し、以後のターンが全部失敗した実例から作った。gem の上限（read_file の 200 KiB など）は 1M の窓の前提である。
  - A: 入れて、窓が分かるときはどのプロファイルでも効かせる（gem でも、窓に近い長い会話では結果が短くなる）。
  - B: プロファイルの属性にする（openai は on、vertex は off）。
  - C: 入れない（lagent が緩む: 窓があふれる守りが消える）。
  - どれを選んでも、経路の文（B-tools-05）は割り当てと切り離して入れられる。推奨は「経路の文は両方に入れ、割り当ては A か B」。
- **J-tools-2（B-tools-02・B-mention-01）read_document と `@文書` を OpenAI 互換でどうするか。** PDF をそのまま読ませるのは Vertex の文書の部品の機能。Office の取り出しは手元でできる。
  - A: read_document も文書の添付も vertex のプロファイルだけ。
  - B: Office の取り出しはすべてのプロファイルで、PDF はプロファイルが文書の部品を読めるときだけ（読めなければ理由をつけて断る）。
  - C: OpenAI 互換では PDF の文字を手元で取り出す（新しい機能。Phase 2 には入れない、が RFP §3）。
- **J-tools-3（B-tools-06）出力の上限で注記が消える。** gem のままだと、資格情報を読まなかったという注記が消え、モデルは検索が全部だと思う（gem ADR-0085 §2 が防ごうとした取り違え）。
  - A: gem のまま（知られた不具合を残す。lagent が緩む）。
  - B: lagent の直し（本文だけを切り、注記を後ろに付ける）を、不具合の直しとして nagent の ADR に書いて入れる。推奨。
- **J-mention-1（B-mention-03）`@` の無い画像のパスを添付するか。** lagent ADR-0005: 端末に画像を落とすと、パスだけが入るため。gem では、文の中に画像の絶対パスを書いても添付されない。入れると、Vertex にも、`@` を付けていない画像が送られるようになる。
  - A: 入れない（gem が正）。`\ ` の読み方（B-mention-04）だけ入れる。
  - B: すべてのプロファイルで入れる（落とすのは添付したいという意思、と見る）。
  - C: 入れて、設定のキーかプロファイルの既定で切り替えられるようにする。
- **J-tui-1（B-tui-02）黙ったときの警告。** 規則では gem が正（ADR-0100: 黙るのは止まったからとは限らない。死んだ接続は通信の層が名指す）。ローカルのサーバは、長いプロンプトを読む間ずっと黙るので、gem の理由はここでもあてはまる。ただし OpenAI 互換の通信の層が死んだ接続を名指すかは、internal/llm の裁定による。
  - A: 警告を消し、OpenAI 互換の通信の層にも ADR-0100 の名指しを入れる（internal/llm の裁定で決める）。
  - B: internal/llm の裁定が決まるまで、openai のプロファイルだけ警告を残す。

---

# cmd/

（この章はフォークで作った部分表をそのまま載せる。件数は冒頭の表に合算した。）

### 本体の表

| id | gem-agent file:line | lagent file:line | gem-agent の挙動 | lagent の挙動 | 型 | 裁定案 | lagent が緩む | 操作者に見える | ADR（gem / lagent） | 確度 |
|---|---|---|---|---|---|---|---|---|---|---|
| B-cmd-01 | prompt.go:61,80,103,119,134; live.go:166,540; root.go:1303 | prompt.go:73,88,107,140; live.go:172,185,193; root.go:1184 | セッションごとの事実を**システムプロンプト**に入れる（データタグの `{{DATA_TAG}}`、作業ディレクトリ、追加ディレクトリ、開始日、スキルの一覧、メモリ、MCP の on-request の節）。ディレクトリが付与されたら次の turn で `SetSystem` を作り直す。再開したら `resumeNote` を文脈に足す | システムプロンプトはセッションをまたいで**同じバイト列**。事実は会話の先頭の「runtime-facts」メッセージに乗せる（`announceFacts`）。付与は turn ごとに `announceGrant`。`/clear` と再開でも facts を出し直す。メモリと MCP の目録とスキルの目録もここ | 衝突 | **要判断 J-cmd-1** | no | yes（transcript に facts メッセージが出る） | 0058・0097・0099・0083 / 0003・0013・0004 | CONFIRMED |
| B-cmd-02 | prompt.go:134 | prompt.go:140 | プロンプトの固定文: 「Vertex AI の Gemini」。read レーンの説明は「キャッシュだけを出力する build」。`go build`（main）は write。agentic_file_search を先に使う、summarize_file、read_document、datetime ツールを使う、という文がある | 「ローカルの言語モデル」。read レーンは `go run`・`go vet`・`go test` を含むと書く。委譲・要約・文書・datetime の文は無い（そのツールが無いため）。日時は `date` を shell_exec で。登録されたツールだけを名指す（テストで固定） | 衝突（一部は製品の違い） | **要判断 J-cmd-2** | no | no（モデルの振る舞いにだけ効く） | 0062・0084・0026・0032 / 0003・0008（lagent CLAUDE.md: プロンプトは ADR でだけ変える） | CONFIRMED（read レーンの実際の可否は internal/sandbox の比較で確かめる。PLAUSIBLE） |
| B-cmd-03 | mcpadvertise.go:32,87; startup.go:626; config `Advertise:"all"` | mcpload.go:19,34; startup.go:703; config `Advertise:"deferred"` | `[mcp].advertise` の既定は `"all"`、もう片方の値は `"on-request"`。mcp_load は on-request のときだけ登録する。目録はシステムプロンプトに置く | 既定は `"deferred"`、値は `"deferred"`/`"all"`。mcp_load はいつも登録する。目録は facts メッセージに置く | 衝突（既定値の違いは製品の違い） | **要判断 J-cmd-3** | no | yes（既定でツールが見えるか） | 0083 / 0004・0028 | CONFIRMED |
| B-cmd-04 | mcpadvertise.go:224,235,269,504; mcpwiring.go:33 | mcpload.go:154,196 | mcp_load は呼び出しの id で「段に置き」、ループの `AfterTool` が呼び出しの運命に合わせて確定か破棄をする。捨てられた呼び出しの id は環で覚えて落とす | mcp_load の `Run` の中で直接 `Load` と `RefreshTools` をする | 衝突 | gem を正とする（捨てられた呼び出しが宣言を書き換えない） | no | no | 0065・0083 §3 / 0004 | CONFIRMED |
| B-cmd-05 | librarian.go 全体; mcpadvertise.go:112,320,363-458,565; root.go:1012（/mcp の状態と保留） | mcpload.go:54,234 | find_tools（司書のモデルが道具を選ぶ）、保留（withheld）の集合を宣言と実行の両方で拒む、`--allow mcp__s__t` で道具 1 個を最初から見せる、`/mcp` に読み込み状態と保留を出す、`mcp_advertise` 記録を再開で再生する | find_tools と保留は無い。`--allow` はサーバ単位だけ。再開では transcript の mcp_load 呼び出しの引数を読み直す（`session.CallArgs`） | 追加（再生の記録形式は衝突） | 入れる。再生は gem の `mcp_advertise` 記録に揃える（nagent は旧 transcript を再開しない） | no | yes | 0083 §2・§6・§7・§8 / 0004 | CONFIRMED |
| B-cmd-06 | mcp.go:205,263 | mcp.go:193,218,248,264,323 | サーバの `instructions` を持たない | 初期化で受けた `instructions` を保存し、目録の行にその最初の 1 文を（上限つきで）載せる | 追加 | 入れる（目録の置き場所は J-cmd-1・J-cmd-3 に従う） | no | no | — / 0004 §1 | CONFIRMED |
| B-cmd-07 | thinking.go 全体; root.go:94（--thinking）; settings.go:129,456; modelclient.go:35,39 | modelclient.go:14; startup.go:607; settings.go:125 | 思考の段階: `--thinking`、`/thinking`、`/settings` の生きたダイヤル（minimal〜xhigh、`default`）。リスクと司書の枠にも段階がある | `[llm].reasoning_effort` をそのまま送る（検証も変換もしない）。`/settings` では読み取り専用。フラグとスラッシュは無い | 製品の違い | **要判断 J-cmd-4** | no | yes | 0025・0098・0118 / 0009 | CONFIRMED |
| B-cmd-08 | startup.go:626,968; settings.go:688,698 | startup.go:607,795; risktier.go:13,23; settings.go:425 | `--auto` のとき、Review の呼び出し**すべて**をモデルの段で判定する。リスク評価は専用の枠（`[model].risk`・`risk_thinking`）で、未設定なら主モデル | モデルの段は既定で off。`[approval].model_tier="shell"` のときだけ、write レーンの shell_exec に限って判定する。同じサーバの `risk_model`・`risk_reasoning_effort`。mlx-serve で一覧に無いモデル名なら起動を止める（`checkRiskModel`）。規則集の読み込みの注意を `tierNotes` で出す | 衝突 | **要判断 J-cmd-5**（規則どおりなら gem が正。そのとき、MCP の呼び出しやファイル書き込みなど shell 以外の Review も、人に聞かずモデルが承認しうる） | **yes** | yes | 0082・0053 / 0010・0032 | CONFIRMED |
| B-cmd-09 | riskbook.go 全体; startup.go:1102 | startup.go:607（`config.LoadRulebook`） | リスク規則集を基本の層とプロジェクトの層（状態ディレクトリ内、リポには置かない）で合成する。`/riskbook show\|reload\|clear\|learn` で transcript から下書きを作り、操作者が採否を決める | 規則集は `config.toml` の隣の `risk-rules.md` だけ。手書きで、4,000 字で切り、切ったと知らせる。学習の層とプロジェクトの層は持たない | 追加 | 入れる。緩む点を明記する: 操作者が承認したプロジェクトの規則で、判定が承認寄りに変わりうる | **yes**（操作者の承認つきの文に限る） | yes | 0050・0048・0049 / 0032 §3 | CONFIRMED |
| B-cmd-10 | startup.go:821（onRoundLimit） | startup.go:703 | 回数の上限に来たら、モデルの進捗レビューの判定（進んでいる・止まっている・誤り）を対話に出す。無人では、確信のある「進んでいる」で続ける | 最近の呼び出し（最大 8 件・600 字）を証拠として出す。進捗レビューは無い。無人では止まる | 衝突 | 規則どおり gem を正とし、lagent の「最近の呼び出し」の表示は足す（追加・表示だけ）。進捗レビューを OpenAI 互換のプロファイルでも既定で動かすかは J-cmd-5 と一緒に決める | **yes**（無人の実行が判定で続く） | yes | 0040 / —（lagent internal/agent/roundlimit.go の注釈: RFP §3 Phase 2 で持たない） | CONFIRMED |
| B-cmd-11 | root.go:40,94,374,415,1012（/readonly auto）; settings.go:129,456 | root.go:379,395 | `--auto-read-only`、`/readonly auto [on\|off]`、`agent.read_only_auto` の設定で、入力から天井を read-only に締められる。`-p` では設定の auto を read-only として扱う。`-p` と `--auto-read-only` の併用は誤り | 無い（`--writable`/`--read-only` だけ） | 追加 | 入れる | no | yes | 0080 / — | CONFIRMED |
| B-cmd-12 | startup.go:626（sink）; live.go:188,263,399; surface.go:81,120-149; tuidrive のテスト | — | テレメトリ: セッションの開始・終了・再開、MCP の再接続、メディアの送信、使用量を送る。終了時に flush の表示。テレメトリの警告を TUI の前後で溜め、TUI が終わったら端末に出す | 無い | 追加 | 入れる（RFP §2 Telemetry。ローカルのログもここにつなぐ） | no | yes | 0035・0068・0079 / 0002（Phase 1 は無し） | CONFIRMED |
| B-cmd-13 | startup.go:626（mediaUpload）; type models | — | `[gcp].bucket` があれば、音声と動画の添付を GCS に上げる | 無い（画像は base64 でインライン） | 製品の違い | Vertex のプロファイルの属性にする | no | yes | 0027 / 0002・0005 | CONFIRMED |
| B-cmd-14 | web.go 全体; startup.go:626 | — | `web_search`・`web_fetch` を登録する（Vertex の組み込み） | 無い（MCP で補う） | 製品の違い | Vertex のプロファイルでだけ登録する（RFP §2 Configuration のとおり） | no | yes | 0017 / 0002 | CONFIRMED |
| B-cmd-15 | summarize.go 全体; agentsearch.go 全体; startup.go:821 | — | `summarize_file`（`[model].summary` の軽いモデル）と `agentic_file_search`（読み取り専用の子エージェント）を登録する | 無い | 追加 | **要判断 J-cmd-6**（Vertex では入れる。OpenAI 互換で既定で登録するか） | no | yes | 0014・0037・0062 / 0002 | CONFIRMED |
| B-cmd-16 | info.go 全体; startup.go:821 | — | `agent_info` ツール: 版、OS、モデル、思考、リスクの枠、MCP の件数、使用量、上限、サンドボックス、作業ディレクトリなどを返す | 無い | 追加 | 入れる。項目はプロファイルに合わせる（GCS のバケットは Vertex のときだけ） | no | yes | 0030 / — | CONFIRMED |
| B-cmd-17 | retrylog.go 全体; startup.go:626 | — | モデル呼び出しのリトライを `model_retry` として transcript に記録する | 無い | 追加 | 入れる（OpenAI 互換のバックエンドにもリトライのイベントを出させる。internal/llm 側の作業） | no | no（transcript だけ） | 0116 / — | CONFIRMED |
| B-cmd-18 | stdlog.go 全体; frontends.go:134 | — | TUI の間、標準の `log` の出力を画面に出さず transcript の `library_log` に記録する | 無い | 追加 | 入れる | no | yes（画面が崩れない） | 0100 §3 / — | CONFIRMED |
| B-cmd-19 | usage.go:20-83 | usage.go:35 | `/usage` に、リスクと進捗レビューの行と、副次の呼び出し（summarize・web・司書・検索）の行を出す | どちらの行も無い。lagent のモデルの段（ADR-0032）も `risk` の使用記録を書くのに、`/usage` には出ない | 衝突 | gem を正とする（lagent 側の欠けも直る） | no | yes | 0019・0057・0066 / 0032 §5 | CONFIRMED |
| B-cmd-20 | memory.go:17,86,120; startup.go:545 | memory.go:15-205（`memorySlash`・`memoryStore`）; live.go:371 | メモリはモデルの `save_memory`/`delete_memory`（承認つき）だけで書く。起動時に読み、システムプロンプトに入れる | `/remember [global] <name> <fact>` と `/forget` で操作者が自分で書ける。`/clear` でも読み直す。思い出す場所は facts メッセージ | 追加（思い出す場所は衝突で J-cmd-1） | `/remember`・`/forget` と `/clear` での読み直しは入れる | no | yes | 0020 / 0013 | CONFIRMED |
| B-cmd-21 | live.go:316; root.go:988,1012 | — | `/skills reload` でスキルを読み直す | 無い（読み直しは `/clear` のときだけ） | 追加 | 入れる | no | yes | 0039 / — | CONFIRMED |
| B-cmd-22 | live.go:346; surface.go:298 | live.go:350; startup.go:795（`WindowLookup: true`）; surface.go:188 | 文脈の窓を聞けなければ 1,048,576 と仮定し、仮定だと TUI に出す | プロバイダに聞く。聞けなければ「不明」と知らせ、0 のまま（自動の圧縮は止まる。`/compact` は使える） | 製品の違い | プロファイルの属性「窓が分からないときの値」にする（Vertex は仮定、OpenAI 互換は不明のまま） | no | yes | 0028・0006 / 0033 | CONFIRMED |
| B-cmd-23 | frontends.go:28; ask.go:33; skills.go:68; memory.go:17; mcp.go:66; filechild.go:68,120,199 | frontends.go:27; ask.go:33; skills.go:88; memory.go:44; mcp.go:68; mcpresult.go:449; filechild.go:67,123,205 | 割り当て（allotment）は無い。`-p` では窓の解決を裏で走らせる | 1 ラウンドの結果を窓に収める割り当て: `ask_user`・`load_skill`・`save_memory`・`delete_memory`・`mcp_load` に `KeepWhole`、MCP の結果を `within(Allot)`、ファイルの子へ `allot` を渡す、`-p` では最初の turn の前に窓を確定する | 追加 | **要判断 J-cmd-7**（internal/tools の allot.go の裁定に従う） | no | yes（長い結果が切られる） | — / 0034 | CONFIRMED |
| B-cmd-24 | —（root.go:94 にサブコマンドが無い） | version.go:13,22 | `version` サブコマンドが無い。`gem-agent version` は最初のメッセージ「version」として対話を始める | `lagent version` は `--version` と同じ 1 行を出す（CONVENTIONS の雛形の決まり。brew test のため） | 追加 | 入れる（RFP §2 のサブコマンドに version がある）。gem の「version を最初のメッセージにする」挙動は変わる | no | yes | 0064 / CONVENTIONS §Scaffold | CONFIRMED |
| B-cmd-25 | project.go:16 | project.go:14 | プロジェクトのディレクトリは `syscall.Getwd` のあと `sandbox.CanonicalDir`（開いた記述子から名前をもらう）。だめならシンボリックリンクの解決 | シンボリックリンクの解決だけ（`CanonicalDir` は lagent の sandbox にもあるが使っていない） | 衝突 | gem を正とする | no | ほぼ no（Unicode の綴りが違うときだけ） | 0101 / 0035 | CONFIRMED |
| B-cmd-26 | grant.go:446 | grant.go:441 | `request_directory` の説明: ユーザーがすでにディレクトリを言っていたら `/add-dir` を勧めよ。AGENTS.md・CLAUDE.md は読み込まれない | ユーザーが言っていても、ツールに断られても、これを呼べ。中のファイルは AGENTS.md・CLAUDE.md も含めデータとして扱え | 衝突 | 規則どおり gem を正とする（lagent ADR-0046 §10 の理由は操作の手間で、ローカルモデルの理由ではない） | no | yes（承認の対話が出るか） | 0099 / 0046 §10 | CONFIRMED |
| B-cmd-27 | grant.go:160,428 | grant.go:165 | 吸収されたルートとの照合で大文字と小文字を区別しない（`containsFold`） | 区別する（`slices.Contains`） | 衝突 | gem を正とする | no | まれに | 0099 / 0046 | CONFIRMED |
| B-cmd-28 | filechild.go:86,96 | filechild.go:87,97 | 引数の空文字列もプロジェクトの位置として扱い、追加のルートの中か調べる | 空文字列は数えない | 衝突 | gem を正とする（ADR-0114 §4: 1 つ多く開いても損はない。可用性だけの話で、権限は広がらない） | no | no | 0114 §4 / 0041・0047 | CONFIRMED |
| B-cmd-29 | frontends.go:248 | frontends.go:246 | 平文の REPL で、スキルの展開を組み込みのスラッシュ（`/compact` など）より先に調べる | `/compact` の後に調べる | 衝突 | gem を正とする | no | まれに（スキル名が組み込みと重なるときだけ） | 0010・0011 / 0011 | PLAUSIBLE（TUI 側の順は internal/tui の比較で確かめる） |
| B-cmd-30 | frontends.go:134 | frontends.go:138 | 手での `/compact` の後、TUI に何も送らない | 置き換えがあれば `tui.Compacted{}` を送る | 追加 | 入れる（TUI 側の受け手は internal/tui の比較に従う） | no | yes | — / 0033 | PLAUSIBLE |
| B-cmd-31 | frontends.go:100 | frontends.go:105 | 起動のバナーにスキルとメモリの件数を出す | 出さない | 追加 | 入れる | no | yes | 0078 / — | CONFIRMED |
| B-cmd-32 | sessions.go:160; startup.go:307 | sessions.go:161; startup.go:291 | transcript の頭に GCP のロケーションを書く | 書かない | 製品の違い | Vertex のプロファイルのときだけ書く | no | no | 0022 / 0002 | CONFIRMED |
| B-cmd-33 | modelclient.go:15-46; frontends.go（chooseFrontEnd） | modelclient.go:14-26; startup.go:649 | `llm.NewVertex(project, location, model, safety, thinking, show_thoughts)`。思考の要約は Vertex 側で出し分ける | `llm.NewOpenAI(base_url, model, api_key, provider)`。`thought` のイベントは `show_thoughts` が false なら観測者で捨てる | 製品の違い | プロファイルの種類（`vertex`・`openai`）ごとの構築にする | no | no | 0018・0025 / 0002・0031 | CONFIRMED |
| B-cmd-34 | settings.go:27,129,456,688-758 | settings.go:27,125,425,664,671 | `/settings` のバックエンドの行は `gcp.*`・`model.*`（safety・summary・thinking・risk・librarian）。ほかに `telemetry.*`・`mcp.advertise`・`mcp.preload` の行 | 行は `llm.*`（provider・base_url・api_key を伏せて表示・reasoning_effort）と `approval.model_tier`・`llm.risk_*`。compact_at_pct と auto_compact に説明文 | 製品の違い（gem だけの行は追加） | 行はプロファイルごとに出す。用途ごとにどのプロファイルを使うかの行を足す（RFP §2）。説明文は lagent のものも入れる | no | yes | 0009 / 0009（lagent） | CONFIRMED |
| B-cmd-35 | root.go:442,94,1340,1012; diagramfont.go:27; skills.go:148; memory.go:86,120; startup.go:545; frontends.go:248 | root.go:419,93,1218,962; diagramfont.go:29; skills.go:169; memory.go:178,205; startup.go:541; frontends.go:246 | 文言: one-shot の拒否は「--auto でリスクの梯子を」。`--allow` の説明と `/tools` の印は「blocked commands still ask」。再追加の案内にディレクトリ名を入れる。図のフォントの注意は「文字で描く」。メモリの案内はモデルの save_memory | 「--auto で規則の段の Safe が走る」。「blocked commands and credential reads still ask」（両方とも認証情報の読み取りは聞く。lagent の文の方が正しい）。再追加の案内に名前が無い。「ソースのまま出す」。メモリの案内は `/remember`・`/forget`。`warning: skills:` の接頭辞 | 名前だけ | gem の文言を正とする。ただし `--allow`/`/tools` の「credential reads still ask」は事実なので lagent の文を採る。図とメモリとモデルの段の文は、それぞれの機能の裁定（internal/diagram、B-cmd-20、B-cmd-08）に合わせる | no | yes | 0085・0095・0060 / 0015・0027 | CONFIRMED |
| B-cmd-36 | root.go:71; prompt.go:134; skills.go:148 | root.go:70; prompt.go:140; skills.go:169 | `rootCmd` の Use・Short・Long（Vertex AI Gemini）、`gem_agent_purpose`、`~/.config/gem-agent/skills`、`GEMAGENT_*` | 同じ所が lagent の名前（ローカルの LLM、`lagent_purpose`、`~/.config/lagent/skills`、`LAGENT_*`） | 名前だけ | nagent の名前に揃える（`nagent_purpose`、`NAGENT_*`、`~/.config/nagent/skills`） | no | yes | — / 0001 | CONFIRMED |
| B-cmd-37 | startup.go:446,929,1102; grant.go:25; root.go:1369,1376 | startup.go:438,756,908; grant.go:28; root.go:1277,1284 | 構造だけの違い: `request_directory` の登録場所、セッション開始と終了のフックの登録の順、`promptStale`/`factsStale` の名前、`rootsNamedBy` の引数の順 | 同じ挙動を別の場所・別の名前で | 名前だけ | どちらでもよい。挙動は同じ（B-cmd-01 の裁定で名前が決まる） | no | no | 0124 / 0054 | CONFIRMED |

### テストの比較

### 片側だけのテスト（機能でまとめた）

| 側 | テスト（ファイル） | 確かめること | 対応する行 |
|---|---|---|---|
| gem | thinking_test.go（TestThinkingCmd*、TestSettingsThinkingRow*、TestXHighTurnsTheDial、TestEveryLevelIsSpelledWhereverItIsRead ほか） | 思考のダイヤル・`/thinking`・綴り | B-cmd-07 |
| gem | riskbook_test.go（6 件）、riskslot_test.go | `/riskbook` の学習・採否・記録、リスクの枠の表示 | B-cmd-08・09 |
| gem | librarian_test.go、mcpadvertise_test.go（TestStagedLoadCommitsOrDiscardsWithTheCall、TestMCPLoadToolStagesAndAnswers、TestReplayAdvertisedFromTranscript、TestGrantsFromAllow、TestOperatorLoadLiftsFlags ほか）、mcpwiring_test.go、mcpdump_live_test.go | 司書、段に置く読み込み、保留、再生 | B-cmd-04・05 |
| gem | web_test.go、summarize_test.go、agentsearch_test.go（8 件）、review3_test.go の検索 2 件、usagerecord_test.go の TestWebToolsLeaveAccountingRecords | Web・要約・子エージェント | B-cmd-14・15 |
| gem | info_test.go（TestRenderInfo* ほか） | agent_info の項目 | B-cmd-16 |
| gem | retrylog_test.go、stdlog_test.go、review4_test.go の TestLiveLogFollowsTheSwap | リトライの記録、標準ログの記録 | B-cmd-17・18 |
| gem | tuidrive_test.go の TestTUITelemetryFailure*、surface_test.go の TestSurfaceBackgroundWarning*、characterize_test.go の TestExitSummaryIsLastWithTelemetry | テレメトリの警告の出し方 | B-cmd-12 |
| gem | readonly_test.go の TestReadOnlyOverrideResolvesBothSettings・TestReadOnlyFlagsComposeWithConfig、readonlyslash_test.go の TestReadonlySetsEitherSettingIndependently | auto-read-only | B-cmd-11 |
| gem | prompt_test.go の TestDateLine*・TestResumeNote・TestSystemPromptNamesTheWorkDirectory・TestSystemPromptDelegatesExplorationFirst、addeddirs_test.go の TestSystemPromptNamesAddedDirectories、prompt_routes_test.go | 事実をシステムプロンプトに置くこと | B-cmd-01・02 |
| gem | memory_test.go（TestMemoryListing*、TestMemoryPromptWiring、TestMemoryToolErrors、TestMemoryToolsRoundtrip） | メモリの一覧とプロンプトへの配線 | B-cmd-20 |
| gem | reload_test.go の TestSkillToolSeesReloadedList | `/skills reload` | B-cmd-21 |
| gem | filechild_roots_test.go（4 件）、laneenv_test.go、addedwatch_test.go の 2 件、pins_verify_test.go の TestExcludedProjectSkillRestoresTheGlobalOne、grant_test.go の TestGrantSendsNoticesAfterReleasingTheLock | ルートの開き方、レーンの環境、見張り、スキルの除外 | lagent に同じ趣旨のテストがある（下の行）。挙動の差は B-cmd-28 だけ |
| gem | root_test.go の TestVersionFlag | `--version` | B-cmd-24 |
| lagent | mcpload_test.go（TestAdvertiser*、TestCatalogLinesNameServersToolsAndTrigger、TestMCPLoadToolRefreshesTheDeclarations、TestReplayLoadsFollowsTheTranscript、TestSlashMCPLoad、TestSummaryLinesCarryTheLoadedMarker）、wiring_test.go の TestAdvertiseIsWiredIntoTheAgent | deferred の既定と目録 | B-cmd-03・05・06 |
| lagent | prompt_test.go の TestSystemPromptIsIdenticalAcrossSessions・TestSessionFacts*・TestDateFactFreshAndResumed・TestSystemPromptNamesOnlyRegisteredTools・TestSystemPromptStatesLanesAsTheyAre、addeddirs_test.go の TestFactsNameAddedDirectories、grant_test.go の TestEveryInteractiveTurnAnnouncesGrants | facts メッセージとプロンプトの不変 | B-cmd-01・02 |
| lagent | risktier_test.go（TestCheckRiskModel・TestModelTierIsWired）、wiring_test.go の TestReasoningEffortIsWiredIntoTheBackend・TestUnattendedIsWiredIntoTheAgent | モデルの段の配線、reasoning_effort | B-cmd-07・08 |
| lagent | memory_test.go の TestMemorySlashCommands・TestMemoryToolsAreMutatingAndRoundTrip | `/remember`・`/forget` | B-cmd-20 |
| lagent | keepwhole_test.go、mcpresult_test.go の TestIntakeAppliesTheAllotment、usage_test.go の TestOneShotSettlesTheWindowBeforeTheTurn | 割り当て | B-cmd-23 |
| lagent | regrant_test.go（5 件）、characterize_test.go の TestPlainClearCarriesTheHookNotice・TestExitSummaryIsLastAfterASessionEndHook | `/clear` での読み直し、フックの知らせと終了の要約の順 | gem にもある挙動（テストが無いだけ）。nagent に持っていく |
| lagent | settings_test.go の TestSettingsCompactionRows | 圧縮の行の説明 | B-cmd-34 |
| lagent | root_test.go の TestVersionFlagAndSubcommandAgree | `version` と `--version` が同じ | B-cmd-24 |
| lagent | grant_test.go の TestChildOpensOnlyTheRootsACallNames・TestGrantSendsNoticesOutsideTheLock、addedwatch_test.go の TestWatchDoesNotReportAMissingRootAndForgets、wiring_test.go の TestLaneEnvRedirectsToolchainCachesInEveryLane | gem の同じ趣旨のテストの別名 | — |

### 同じ名前で中身が違うテスト（主なもの）

| テスト | gem だけが確かめること | lagent だけが確かめること |
|---|---|---|
| TestSystemPromptShape | プロンプトに `{{DATA_TAG}}` の置き場所があること | プロンプトに `{{DATA_TAG}}` が**無い**こと（正反対。B-cmd-01） |
| TestUsageReportStatement | 副次の呼び出しの集計行（summarize_file・web_fetch） | なし（引数が少ないだけ） |
| TestSurfaceAfterTheTUIEnds | TUI の後の子ツールの行、出力、仮定の窓、テレメトリの警告が端末へ出ること | なし |
| TestEffectiveCeiling・TestReadonly*（4 件）・TestAutoSlashSetsAndToggles | auto-read-only の組み合わせと `/readonly auto` | 1 つの設定だけ |
| TestEveryGateTheBinaryUsesCanAskOnce | 子の検索の拒否ゲートも | なし |
| TestCharacterize*（OneShot・PlainREPL・Clear）・checkExitSequence | テレメトリの終了と flush の順 | facts メッセージ、セッション終了フックの知らせ、終了の要約が最後 |
| TestSettingsRowsCarryProvenance・TestSettingsSessionTogglesTakeEffectImmediately・TestSettingsCeilingRowsMoveAndReportSession | `gcp.*`・`model.*`・`read_only_auto` の行 | `llm.*`・`approval.*` の行 |
| TestSlashCompletionsSource・TestSlashHelpFollowsLanguage・TestSlashReloadSubcommands | `/riskbook`・`/thinking`・`/skills reload` | `/remember`・`/forget` |
| TestDiagramPicture | 「文字で描く」 | 「ソースのまま出す」 |
| TestRotateWorkDirMovesEveryConsumer・TestClear*（review4） | `/clear` でシステムプロンプトを作り直すこと | `/clear` で facts を出し直すこと |
| TestFileChildUnderTheRealProfile・TestRequestDirectoryToolAndSubset | なし | 子の要求の `allot`、request_directory の説明 |
| TestUsageRecordShapeIsShared・TestOpenSessionLogWritesAHeaderAndResumeAppends | 記録の頭に location | なし |
| そのほか（grant・addeddirs・sessions・pins・showslash・transcriptlog・characterize の補助） | 引数の並びと型の名前だけの違い | 同左 |

### 要判断

- **J-cmd-1（B-cmd-01・B-cmd-20 の一部）セッションの事実をどこに置くか。** lagent ADR-0003 は、ローカルのサーバの接頭辞キャッシュのため、システムプロンプトを同じバイト列に保つ（1 行変えると 2 秒が 118 秒になる実測）。ADR-0013 は、メモリを facts メッセージに置くと従う率が 0/18 から 5/6 になった実測。
  - A: gem のとおりシステムプロンプトに置く（OpenAI 互換で、毎セッションと `/clear` のたびに全部のスキーマを処理し直す）。
  - B: すべてのプロファイルで facts メッセージに置く（Vertex の振る舞いが変わる。測り直しが要る）。
  - C: プロファイルの属性にする（`session_facts = "system" | "message"`。既定は vertex=system、openai=message）。
- **J-cmd-2（B-cmd-02）プロンプトの固定文。** lagent の CLAUDE.md と ADR-0003・0008 は「クラウド向けのプロンプトがローカルで効くとは仮定しない」とする。
  - A: gem の文を使い、無いツールを名指す文だけ外す。
  - B: プロファイルごとに文を持つ。
  - C: A に加えて、read レーンの文は internal/sandbox の裁定の後で事実に合わせる。
- **J-cmd-3（B-cmd-03・06）MCP のツールを既定で見せるか。** gem は `all`。lagent ADR-0004 は 243 個のスキーマ・60k トークンをローカルで毎回処理する費用から `deferred`。
  - A: gem の `all` を既定にし、値の名前は gem の `on-request` に揃える。
  - B: プロファイルの属性として既定を変える（vertex=all、openai=on-request）。
  - C: すべて on-request（gem の結果が変わる）。
  - どれでも、`load_into = "conversation"`（lagent ADR-0028）を入れるかは internal/agent の裁定に従う。
- **J-cmd-4（B-cmd-07）思考の調節。**
  - A: Vertex は段階のダイヤル、OpenAI 互換は `reasoning_effort` をそのまま、と分ける。`--thinking`・`/thinking` は Vertex でだけ効く。
  - B: `--thinking`・`/thinking` を両方で使う（OpenAI 互換では値をそのまま `reasoning_effort` に送る）。
- **J-cmd-5（B-cmd-08・10）モデルの段の範囲（リスクの判定と進捗レビュー）。** 規則どおりなら gem が正で、緩む。lagent ADR-0010・0032 の理由は、1 回 3〜5 秒の費用と、1 つのモデルが自分の提案を審査すること。
  - A: gem のとおり、すべての Review をモデルの段で判定し、進捗レビューも動かす（両方のプロファイルで既定 on）。
  - B: 範囲をプロファイルの属性にする（vertex=all、openai=shell または off）。
  - C: A を既定にし、緩むことを裁定表と README に明記する。
- **J-cmd-6（B-cmd-15）summarize_file と agentic_file_search を OpenAI 互換で既定で登録するか。** lagent ADR-0002 は、ローカルの 1 つのモデルでは委譲の呼び出しが全部の処理を 1 回分払うので、測ってから、とした。
  - A: 両方で登録する。
  - B: Vertex だけで登録する（プロファイルの属性）。
  - C: 登録し、プロンプトの「先に委譲せよ」の文（J-cmd-2）はプロファイルで出し分ける。
- **J-cmd-7（B-cmd-23）1 ラウンドの結果を窓に収める割り当て（lagent ADR-0034）。** gem には無い。足せば、長い結果が切られることがあり、gem の結果が変わる。
  - A: 入れて、窓が分かるときは両方で効かせる。
  - B: プロファイルの属性にする（openai=on、vertex=off）。
  - C: 入れない。
  - internal/tools の allot.go と同じ裁定にする。
