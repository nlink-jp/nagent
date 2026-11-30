# 裁定表の材料: internal/agent・internal/session・internal/llm

> 対象: gem-agent 97eb24f（v0.110.1）と lagent 8c9ad65（v0.34.1）
> 作成: 2026-11-30。読むだけで作った（両リポに変更なし）
> 運用者の規則: 挙動が食い違うところは gem-agent を正とする。片方だけにある機能で、もう片方の結果を変えないものは入れる。バックエンドや製品から来る違い（環境変数名・上限・バックエンド固有の機能）は、パラメータかバックエンドのプロファイルの性質にする。lagent の方が厳しく、gem-agent が勝つところは、緩むことを明示する。

## 1. 件数

### パッケージ別・型別（行の数）

| パッケージ | 衝突 | 追加 | 製品の違い | 名前だけ | 計 | うち lagent が緩む | うち 要判断 |
|---|---|---|---|---|---|---|---|
| agent | 10 | 16 | 11 | 1 | 38 | 3 | 7 行（要判断 1〜5） |
| session | 1 | 1 | 3 | 1 | 6 | 0 | 1 行（要判断 5） |
| llm | 0 | 3 | 13 | 1 | 17 | 0 | 1 行（要判断 6） |
| 計 | 11 | 20 | 27 | 3 | 61 | 3 | 6 件 |

- **lagent が緩む行**: B-agent-03（自動承認でモデルが判定する範囲）、B-agent-04（読み取り専用のセッションでの MCP 呼び出し）、B-agent-10（往復の上限での進み具合の判定）。3 行とも要判断に回した（§5）。
- 型の意味: **衝突** は両方にあって中身が違うもの。**追加** は片方にだけあるもの。**製品の違い** はバックエンド（Vertex AI Gemini か OpenAI 互換のローカル LLM か）か、片方にしかないツールから来るもの。**名前だけ** は製品名・識別子・置き場所だけが違い、挙動は同じもの。

### コードの差の規模（コメントと空行を除き、製品名を揃えたあと）

| ファイル | gem-agent 行 | lagent 行 | 違う行 |
|---|---|---|---|
| agent/agent.go | 1212 | 1101 | 513 |
| agent/autoapprove.go（lagent は riskreview.go に分割） | 177 | 42（＋147） | 143 |
| agent/compact.go | 176 | 387 | 281 |
| agent/decision.go | 213 | 193 | 42 |
| agent/roundlimit.go | 135 | 64 | 83 |
| agent/purpose.go・prompthook.go・remotefault.go・saved.go | — | — | **0（完全に同じ）** |
| agent/autoceiling.go（gem-agent だけ） | 60 | — | — |
| agent/riskreview.go・roundbudget.go（lagent だけ） | — | 147・45 | — |
| session/session.go | 581 | 613 | 76 |
| llm/types.go | 111 | 82 | 41 |
| llm のバックエンド | vertex.go 426・web.go 134・transport.go 41 | openai.go 658 | 別物 |

### テスト（関数名で突き合わせ）

| パッケージ | gem-agent の Test | lagent の Test | 共通の名前 | うち本体が違う | gem-agent だけ（うち live） | lagent だけ（うち live） |
|---|---|---|---|---|---|---|
| agent | 243 | 215 | 162 | 54 | 81（5） | 53（1） |
| session | 41 | 43 | 40 | 2 | 1 | 3 |
| llm | 60 | 20 | 2 | 1 | 58（14） | 18（1） |

## 2. 方法（再実行できる形）

1. **正規化**: `settle-agent/tool/main.go`（`go/parser` を `ParseComments` なしで読み、`go/printer` で宣言ごとに出力し、空行を落とし、`gem-agent|lagent`・`GEMAGENT|GEM_AGENT|LAGENT`・`gemagent|gem_agent` を `PRODUCT`/`PRODUCTENV` に置き換える）。トップレベルの宣言 1 つを 1 ファイル（`<file>__<Recv.Name>.go`）にするので、並び順やファイルの移動に左右されずに宣言どうしを比べられる。
2. **一括実行**: `bash settle-agent/tool/tests.sh <空の新しいディレクトリ>`。非テストの宣言の差（DIFF/GEM/LAG）、同名で本体が違うテスト、片側だけのテストを出す。2026-11-30 の実行結果は §1 の数と一致した（`settle-agent/rerun-check/out.txt`）。
3. **読み**: 差のある宣言はすべて元のソース（コメント付き）で読み、コメントが引く ADR を両リポの `docs/en/adr/` で確かめてから分類した。ADR に決定として書かれた挙動は仕様として扱い、不具合とは呼んでいない。不具合と書いたのは、コードと自分のコメント（契約）が食い違うところだけである。
4. **確度**: CONFIRMED はコードを読んで挙動を確かめたもの。PLAUSIBLE はコードから推したが、実行では確かめていないもの（主に「gem-agent の結果は変わらない」という見立て）。
5. 構造体のフィールドの並び順だけの差は数えていない（フィールドの集合を比べた）。

## 3. 裁定表

列: id ／ 場所（G=gem-agent、L=lagent、`internal/<pkg>/` を省略）／ gem-agent の挙動 ／ lagent の挙動 ／ 型 ／ 裁定案 ／ lagent が緩むか ／ 運用者に見えるか ／ ADR（G / L）／ 確度

### 3.1 agent

| id | 場所 | gem-agent | lagent | 型 | 裁定案 | 緩む | 見える | ADR (G / L) | 確度 |
|---|---|---|---|---|---|---|---|---|---|
| B-agent-01 | G agent.go:724,839,1073,1392,1443,1495,1509,1550,1631,1664,1838,1869,2173, compact.go:96 ／ L なし | 監査イベントを出す（turn.end、tool.call の所要時間と結果、承認の出どころ、mode.change、tool.late_return、compaction）。`Options.Telemetry` が nil なら何もしない | 監査イベントはない | 追加 | 入れる。設定しない限り出ないので lagent の結果は変わらない | no | yes（`[telemetry]` を設定したときだけ） | G 0035・0068 / L 0002（Phase 1 は出さない） | CONFIRMED |
| B-agent-02 | G agent.go:1073 ／ L agent.go:1020 | ループ検出で止めた呼び出しをテレメトリの tool.call（outcome=skipped）だけに残す | セッションの記録 `tool_skipped` に残す | 追加（両側） | 両方入れる（記録とイベントは別の読み手） | no | no（記録だけ） | G 0040・0035 / L 0002 | CONFIRMED |
| B-agent-03 | G autoapprove.go:162–223 ／ L autoapprove.go:47–72, riskreview.go:91–97 | 自動承認では、規則が Review にした呼び出しのうち、記憶の書き込みと OperatorOnly 以外は**すべて**モデルが 2 回判定する（MCP も、shell の書き込みの経路も） | モデルの判定は既定で切（`[approval].model_tier="shell"` で入）。入れても、サンドボックスが効いている shell_exec の write 経路で、規則が Review にしたものだけ。他の Review はすべて運用者に聞く | 衝突 | **要判断 1** | **yes**（gem-agent を正とすると、MCP とそれ以外の Review がローカルのモデルの判定で通るようになる） | yes | G 0004・0081・0082 / L 0010・0032 | CONFIRMED |
| B-agent-04 | G agent.go:1561–1580, autoapprove.go:113–123, decision.go:55–62 ／ L decision.go:55–58 | 読み取り専用のセッションの MCP 呼び出し（上限で縛れない呼び出し）は、自動承認ならモデルが「読み取り専用」の一行を添えて判定し、承認すれば聞かない | 必ず運用者に聞く（モデルは MCP を判定しない） | 衝突 | **要判断 1**（B-agent-03 と一緒に決まる） | **yes** | yes | G 0080 §5 / L 0032 §1 | CONFIRMED |
| B-agent-05 | G autoapprove.go:68–123,128–133 ／ L riskreview.go:47–62 | 判定に渡すものに、MCP の自己説明（600 字で切る）と読み取り専用の一行を足す。規則集の一文は「基本の層と案件の層」を名指す | 両方とも足さない（MCP と読み取り専用の write は判定に来ないため）。規則集の一文から層の句を外す | 衝突 | gem-agent を正とする（判定の範囲が B-agent-03 で決まったあと、その範囲で効く） | no（単独では） | no | G 0046・0050・0080 §5 / L 0032 §2–3 | CONFIRMED |
| B-agent-06 | G agent.go:603（SetRulebook/Rulebook）／ L agent.go:261,409（Options.Rulebook） | 規則集を実行中に差し替えられる（基本の層＋案件の層、学習した規則は運用者が見て採る） | 起動時に読む基本の層だけ。lagent は書かない | 追加 | 入れる（gem-agent の機能。案件の層は状態ディレクトリに置かれ、リポには置かれない） | no | yes（`/riskbook` 系の操作が増える） | G 0050 / L 0032 §3 | CONFIRMED |
| B-agent-07 | G autoapprove.go:158,189–191 | 記憶の書き込み（save_memory・delete_memory）は、自動承認でもモデルに判定させない | 該当なし（lagent のモデルは shell しか判定しない。記憶の書き込みは Review のまま運用者に聞く） | 追加 | 入れる（B-agent-03 で範囲を広げるなら必須） | no | no | G 0020 §4 / L 0013 §3 | CONFIRMED |
| B-agent-08 | L riskreview.go:126–139, agent.go:502 | 判定が失敗しても黙って運用者に回す | 判定の失敗をセッションに 1 回だけ知らせる。運用者の中断は失敗と数えず、知らせない | 追加 | 入れる（知らせが出るだけで、承認の結果は変わらない） | no | yes | — / L 0032 §4 | CONFIRMED |
| B-agent-09 | G agent.go:35–（UsageStats の RiskCalls 等）, autoapprove.go:348, autoceiling.go:86, roundlimit.go:122 | 判定・読み取り専用の推定・進み具合の判定の呼び出しを `/usage` の集計に数える | 数えない（記録の usage 行には書く） | 追加 | 入れる | no | yes（lagent の `/usage` に行が増える） | G 0019・0057 / L 0032 §5 | CONFIRMED |
| B-agent-10 | G roundlimit.go:97–198 ／ L roundlimit.go:76–96 | 往復の上限とループ検出で、モデルが進み具合を判定する。対話なしの実行では判定だけで続けるか止めるかが決まり、自動承認で「進んでいる」と自信があれば運用者に聞かずに続ける | 判定はない。対話なしなら止める。自動承認でも運用者に聞く | 衝突 | **要判断 2** | **yes**（gem-agent を正とすると、無人の実行と自動承認でモデルの判定だけで延長される。延長の絶対上限 3×max_turns は両方にある） | yes | G 0040 / L 0010（RFP §3 Phase 2） | CONFIRMED |
| B-agent-11 | G roundlimit.go:58–75 ／ L roundlimit.go:50–63 | 運用者に見せる情報に判定の結果（Progressing・Confidence・Reason・ReviewErr）を載せる | 直近の呼び出しの一覧（RecentCalls）を載せる | 追加（両側） | 両方入れる（画面の文言は uitext の側で揃える） | no | yes | G 0040 §2 / L 0010 | CONFIRMED |
| B-agent-12 | G roundlimit.go:174–191 ／ L roundlimit.go:88–92 | 運用者が「続ける」と答えたときは知らせを出さない（判定が続けたときだけ出す） | 運用者が続けたときも知らせを出す | 衝突 | gem-agent を正とする | no | yes（lagent で一行減る） | G 0040 / L 0010 | CONFIRMED |
| B-agent-13 | G autoceiling.go 全体, agent.go:684, agent.go:1488, logModeStart | 「自動」の状態では、運用者が打った文からモデルが読み取り専用を推定して上限を締める（締めるだけで緩めない）。記録に read_only_auto・auto を書く | ない | 追加 | 入れる（その状態を選んだときだけ動き、締めることしかしない） | no | yes（`--auto-read-only` 等が増える） | G 0080 §2 / — | CONFIRMED |
| B-agent-14 | G agent.go:1313,1332–1348 ／ L agent.go:1232,1245 | 無人の実行では、理由つきの拒否と上限の拒否にも「承認なしで動くものを続けるか、終えて残りを言え」の一文を足す。無人の拒否の文は「読み取りのファイルツール」 | 理由つきの拒否と上限の拒否は対話のときと同じ文（「/readonly off」「ask the user」）。無人の拒否の文は「**普通のファイルに対する**読み取りのファイルツール」 | 衝突 | gem-agent を正とする（3 か所すべてに無人の経路）。「普通のファイルに対する」は資格情報の読み取りが無人では断られる事実（両方にある）に合うので、文言だけ取り込むかは文言の裁定に回す | no | no（モデルが読む文） | G 0084 §2・0065 / L 0008 §2・0015 | CONFIRMED |
| B-agent-15 | G agent.go:2167–2190 ／ L agent.go:1993–2012 | 資格情報の読み取りを聞き直して断られたとき、理由があれば「利用者がこの理由で断った: …」の文。実行の文脈に呼び出しの id を載せる | 「Tool execution denied by the user. … The reason given: …」の文。id は載せない | 衝突 | gem-agent を正とする（id は B-agent-35 の仕組みが使う） | no | no | G 0060・0086 §2 / L 0016 §2 | CONFIRMED |
| B-agent-16 | G agent.go:1724, risk/risk.go:209–219 ／ L agent.go:1580, tools/child.go:27–33 | カーネルが資格情報の読み取りを断ったとき聞き直すのは read_file・view_image・show_image・read_document・file_info・summarize_file | read_file・view_image・show_image・file_info・**search_files** | 衝突 | gem-agent を正とする（search_files は名前で判定せず、読めなかったものを名指す側。ErrCredentialRead を返す経路は見つからなかった） | no | no | G 0085・0086 §3・0105 §2 / L 0015・0016・0039 §2 | PLAUSIBLE（search_files が ErrCredentialRead を返さないことは未実行） |
| B-agent-17 | L agent.go:1561–1564, tools/tools.go:344–349 | 範囲外のパスの拒否は拒否の文だけ | request_directory があるセッションでは「必要なら request_directory でそのディレクトリを頼め」を足す | 追加 | **要判断 3**（gem-agent のモデルが読む文が変わる） | no | no | G 0084 / L 0008・0046 | CONFIRMED |
| B-agent-18 | L agent.go:703–706,839–841,1192 | 添付できなかった @参照は運用者にだけ知らせる | モデルにも「添付されていない: 参照 — 理由」を渡す（言わないとモデルは読んだ体で答えた、と実測） | 追加 | **要判断 3** | no | no | — / L 0005 | CONFIRMED |
| B-agent-19 | G agent.go:972–989,2072–2075 ／ L agent.go:925–939,1093,1099 | 中身のない応答は、内容フィルタの止め（BlockReason）のときだけ 1 回送り直す。それ以外は即エラー。空白だけの文は中身ありとして記録する | 中身のない応答は最大 2 回、送るときだけ「答えるかツールを呼べ」の一行を足して聞き直す（履歴には残さない）。空白だけも中身なしとみなす | 製品の違い | バックエンドのプロファイルの性質にする（聞き直す回数・一行・空白の扱い）。Vertex は gem-agent の値（フィルタで 1 回、他は 0）、ローカルは lagent の値 | no | yes（ローカルの知らせ） | G 0021 / L 0007・0031 | CONFIRMED |
| B-agent-20 | G agent.go:995–1001,1156–1180 ／ L agent.go:945–947,1105–1115 | 途中で切れた知らせは、終わり方が STOP 以外か BlockReason があれば出す。空の応答の説明は MAX_TOKENS・SAFETY・RECITATION・フィルタごとに違い、「/thinking low」などの直し方を言う | 切れた知らせは `length` のときだけ。説明は length・空/stop・その他 | 製品の違い | 判定と説明はバックエンドが持つ（B-llm-05）。gem-agent の「正常以外はすべて知らせる」を正とし、OpenAI 互換では stop・tool_calls 以外を知らせる | no | yes（lagent で content_filter 等にも知らせが出る） | G 0021 §8 / L CLAUDE.md の length の規則 | CONFIRMED |
| B-agent-21 | G agent.go:933–936,1148–1154 | 接続が死んだとき（ErrConnectionLost）は運用者の言葉で言い、記録に connection_lost を書く | ない | 追加 | 入れる（バックエンドがその誤りを返したときだけ動く） | no | no（ローカルでは返らない） | G 0100 §3 / — | CONFIRMED |
| B-agent-22 | G agent.go:872,882,937–946,520–529, wrapToolMessages | バケットに上げた音声・動画（gs:// の URI）を添付として運ぶ。400 のとき「消えていれば /clear」と言う。包むときの名詞を document・media に分ける | ない（画像だけ、バイトで運ぶ） | 製品の違い | Vertex のプロファイルの機能にする（URI のある添付があるときだけ動く） | no | no | G 0026・0027 / L 0002 | CONFIRMED |
| B-agent-23 | G agent.go:1114–1125 | read_document の PDF をツールの結果に載せて送る | ない（read_document がない。OpenAI 互換のクライアントは画像以外のバイトを断る） | 製品の違い | Vertex のプロファイルの機能にする（バックエンドが PDF を運べるかで決める） | no | no | G 0026 / L 0002 | CONFIRMED |
| B-agent-24 | G agent.go:1003–1014 | 応答の思考の署名を履歴に残して次の要求で送り返す | 残すのは呼び出しの id だけ | 製品の違い | 型は両方のフィールドを持ち（B-llm-01）、送り返しはバックエンドが決める | no | no | G 0005・CLAUDE.md / L 0002 | CONFIRMED |
| B-agent-25 | L roundbudget.go 全体, agent.go:819–823,965–1077 | 1 往復の結果の大きさは各ツールの上限だけで決まる | 1 往復の結果を、窓から計った予算で割り当てる（ツールに配分を渡し、超えた分は印を付けて切る）。添付の上限も同じ予算で縛る。圧縮できず余地がなければ errWindowFull で止める | 追加 | 入れる。100 万トークンの窓では配分が各ツールの上限より大きく、窓が埋まるまでは gem-agent の結果は変わらない | no | yes（窓が埋まったときだけ） | — / L 0034 | PLAUSIBLE（gem-agent の窓で配分が効かないことは計算から。実行は未） |
| B-agent-26 | L agent.go:310–315,442–450, compact.go:524–533, SetContextWindow | 窓は設定から分かっている | 窓をサーバに問い合わせる間、最初の往復は最大 15 秒待つ | 製品の違い | プロファイルの性質にする（問い合わせのあるバックエンドだけ待つ。Vertex は待たない） | no | no | — / L 0034 §7 | CONFIRMED |
| B-agent-27 | G compact.go:225–237, agent.go:500–512,531–548,949–951 ／ L compact.go:443–520,563–577 | 自動圧縮は、直前に**測った**入力の大きさが閾値を超えたら往復の間で行う。測る前（再開直後を除く）は行わない。再開時の見積もりはバイト÷4（添付のバイトも数える） | これから送る要求の大きさを、直前の測定＋その後の変化の見積もり（バイト÷3、画像は 1 枚 2000）で**予測**して判定する。測定が見積もりの半分未満なら測定を使わない | 製品の違い | プロファイルの性質にする（「測定で判定」か「予測で判定」）。Vertex は gem-agent の測定、ローカルは lagent の予測。小さい窓では 1 往復で溢れるので予測が要る | no | yes（圧縮の起きる時点） | G 0006 / L 0033 §2–3 | CONFIRMED |
| B-agent-28 | L compact.go:250–303,349–381,580–598 | 切る位置は末尾 6 件より前の、ツールの結果でない最初の位置。要約に渡す文は 1 種類の切り詰め | 残す末尾を大きさでも縛る。要約に渡す文を窓の半分に収まるまで 3 段で詰め、それでも入らなければ切る位置を戻す。圧縮しても閾値を下回らないなら 1 回だけ言って見送る | 追加 | 入れる（大きな窓では最初の段が gem-agent の切り詰めと同じで、gem-agent の結果は変わらない） | no | yes（見送りの知らせ） | G 0006 / L 0033 §4・0034 §4 | PLAUSIBLE（同上） |
| B-agent-29 | L compact.go:150–157,330–335 | 要約が空なら断る | さらに、出力の上限で切れた要約と、セッションの印の名前を写した要約も断り、履歴をそのままにする | 追加 | 入れる（gem-agent の結果が変わるのは、切れた要約で履歴を置き換えていた場合だけで、そこは失われていた） | no | yes（失敗の知らせ） | G 0006 / L 0033 §5 | CONFIRMED |
| B-agent-30 | L compact.go:139–149,183–247,357–371 | 該当なし（セッションの事実はシステムプロンプトにある） | 切られる側にセッションの事実の文があれば、要約の文の頭にそのまま載せて残し、要約には渡さない | 製品の違い | B-agent-31 に従う | no | no | — / L 0003・0033 | CONFIRMED |
| B-agent-31 | L agent.go:718–733, session.go:101 | 印の名前・作業ディレクトリ・日付はシステムプロンプトに入る | それらは会話の最初の利用者の文（「Runtime facts for this session:」）に入れ、システムプロンプトをセッション間で同じバイトに保つ（ローカルのサーバの前置きキャッシュのため） | 製品の違い | プロファイルの性質にする（事実の置き場所）。Vertex は gem-agent、ローカルは lagent | no | no | G 0018 / L 0003・0013 | CONFIRMED |
| B-agent-32 | G compact.go:96,262 ／ L compact.go:604–624 | 圧縮が終わってから知らせる（割合・置き換えた数・残り）。テレメトリにも出す | 始める前に「圧縮している」と知らせ、終わってからも知らせる（割合なし） | 追加 | 始める前の知らせは入れる。終わりの知らせの中身は gem-agent を正とする（割合を含める） | no | yes（gem-agent で一行増える） | G 0006 / L 0033 §6 | CONFIRMED |
| B-agent-33 | G agent.go:447–498 ／ L agent.go:459–515 | /clear では compactedAt と測定を消すだけ。失敗の回数・一度だけの知らせ・失敗で切った自動圧縮はそのまま。新しいセッション（Restart）は失敗の回数と知らせを消すが、切った自動圧縮は戻さない | /clear でも新しいセッションでも、失敗の回数と知らせを消し、自動圧縮を設定の値に戻す | 衝突 | **要判断 4** | no | yes | G 0072（review round 4）/ L 0033 | CONFIRMED |
| B-agent-34 | L compact.go:422–429 | 要約に渡す文では、利用者が添付した画像は「画像（N バイト）」と書く | ツールの結果の画像（view_image）も「見せた画像（N バイト）」と書く | 追加 | 入れる（バイトは両方とも渡さない） | no | no | G 0012 / L 0005 | CONFIRMED |
| B-agent-35 | G agent.go:280–286,1427–1434,1716,1738–1740 ／ L agent.go:336–341,1311–1317 | 宣言していないツールの呼び出しは、存在しないツールと同じ文で断る。ツールが呼び出しの id の下に読み込みを仕込み、ループが後で宣言を作り直す（AfterTool） | 宣言していないツールの呼び出しには「MCP サーバが読み込まれていない。mcp_load を呼べ」と道を言う | 製品の違い | **要判断 5**（MCP を必要なときに読み込む仕組み: 司書か mcp_load か） | no | no | G 0083 / L 0004・0028 | CONFIRMED |
| B-agent-36 | G decision.go:80,219–222,237–238 | 読み取り専用の上限で記憶の書き込みを断るとき、「後のセッションが信じるものを変える」と専用の文で言う | 一般の「上限の外で状態を変える」の文で断る（断ることは同じ） | 衝突 | gem-agent を正とする | no | yes（確認の画面の文） | G 0080・0020 / L 0013 | CONFIRMED |
| B-agent-37 | G decision.go:274–278 ／ L decision.go:246–249 | パスを本当の場所に直すツールに read_document・summarize_file を含む | 含まない（そのツールがない） | 製品の違い | ツールの一覧に従う（gem-agent の一覧を正とする） | no | no | G 0108 / L 0041 | CONFIRMED |
| B-agent-38 | 各所 | riskBackend・tierBackend()・tierModel()・withRealPaths（変わったときだけ写す）・toSet（空なら nil）・JudgesPath・メソッドの deniedWithReason・AutoCompact と contextWindow は agent.go | riskBE・riskBackend()・riskModelName()・realPathArgs（いつも写す）・その場の map・PathJudged・関数の deniedWithReason・それらは compact.go。operatorWrite の条件の並び、EscalationReason の switch の形、フィールドの並び | 名前だけ | gem-agent の名前にする | no | no | — | CONFIRMED |

### 3.2 session

| id | 場所 | gem-agent | lagent | 型 | 裁定案 | 緩む | 見える | ADR (G / L) | 確度 |
|---|---|---|---|---|---|---|---|---|---|
| B-session-01 | G session.go:60–71 ／ L session.go:61–65 | usage の出どころに summarize_file・web_search・web_fetch・agentic_file_search・riskbook_learn・librarian がある | main・risk・progress_review・compact だけ | 追加 | 入れる（gem-agent の機能の記録名） | no | no | G 0057・0066・0083 / L 0002 | CONFIRMED |
| B-session-02 | G session.go:118–120 | ヘッダに Vertex のリージョン（Location）を書く | 書かない | 製品の違い | Vertex のプロファイルが書く（omitempty なので他は空） | no | no | G 0057 §4 / L 0002 | CONFIRMED |
| B-session-03 | G session.go:99–102,790–793 ／ L session.go:93–101,798–814,840–843 | 再開の知らせの文（「…was resumed on」）を一覧の見出しにしない | セッションの事実の文を一覧の見出しにせず、その文だけのセッションは「会話がない」とみなす | 製品の違い | 両方の接頭辞を知る。「事実の文だけなら会話がない」は B-agent-31 で事実の文を使うときだけ効く | no | yes（一覧に出るセッション） | G 0097 §4 / L 0003・0030 | CONFIRMED |
| B-session-04 | G session.go:123–129,466–476 ／ L session.go:119–131,472–484 | 圧縮の記録の前に読めない行が 1 つでもあれば再開を断る | 圧縮の記録に「そのとき履歴が何件だったか」（Before）を書き、読み戻した件数と合うかで判定する。合えば読めない行（壊れた usage 行など）があっても再開する。Before のない古い記録は gem-agent と同じ判定 | 衝突 | 両方の判定を重ねる（読めない行があれば断る、かつ Before があれば件数も確かめる）。gem-agent の記録（Before なし）では gem-agent と同じ結果。lagent は、壊れた usage 行のある記録の再開を断られるようになる（厳しくなる方で、緩みではない） | no | yes（lagent で再開を断られる場合が増える） | G 0006・0021 / L 0033 | CONFIRMED |
| B-session-05 | L session.go:497–532 | ない | 記録から、clear 以降のある tool の呼び出しの引数を拾う（再開時に mcp_load したサーバを読み込み直すため。圧縮で消えた呼び出しも拾う） | 製品の違い | **要判断 5** に従う | no | no | — / L 0004・0033 | CONFIRMED |
| B-session-06 | G session.go:154,324,454 ／ L session.go:157,327,457 | `GEMAGENT_SESSION_ID`、「another gem-agent process」など | `LAGENT_SESSION_ID`、「another lagent process」など。移植元のコミットを書いた見出しのコメント | 名前だけ | `NAGENT_*`・nagent に揃える | no | yes（環境変数の名前） | G 0069・0071 / L 0001 | CONFIRMED |

### 3.3 llm（types.go はすべて。バックエンドはランタイムの他の部分が頼るものだけ）

| id | 場所 | gem-agent | lagent | 型 | 裁定案 | 緩む | 見える | ADR (G / L) | 確度 |
|---|---|---|---|---|---|---|---|---|---|
| B-llm-01 | G types.go:29–33,65–69,142–143, vertex.go:507–541,589–627 | ToolCall.ThoughtSignature、Message.ThoughtPartSigs・TextPartSig、Response の同名のフィールド。記録に残し、次の要求で送り返す | ない | 製品の違い | 型は両方のフィールドを持つ。読み書きは Vertex のバックエンドだけ | no | no | G CLAUDE.md・0005 / L 0002 | CONFIRMED |
| B-llm-02 | L types.go:34–39, openai.go:632–637 | ない（SDK が引数を解析済みで渡す） | ToolCall.ArgsError: モデルの引数が JSON の object でないとき Args を nil にし、理由を入れる。コメントは「実行側がこれをモデルに返し、ツールは動かさない」と言う | 追加 | 入れる。**ただし lagent の agent に読む側がない**（`ArgsError` を参照するのは llm と session のテストだけ）。Args が nil のままツールが走る。**要判断 6** | no | no | — / L （コメントの契約のみ、ADR なし） | CONFIRMED（読む側がないこと） |
| B-llm-03 | G types.go:49–53 | Attachment.URI（gs://） | ない | 製品の違い | 型は持つ。使うのは Vertex（B-agent-22） | no | no | G 0027 / L 0002 | CONFIRMED |
| B-llm-04 | G types.go:149–153, vertex.go:480–481 | Response.BlockReason（入力が内容フィルタで止まった理由） | ない | 製品の違い | 型は持つ。OpenAI 互換は空のまま | no | no | G 0021 / L 0002 | CONFIRMED |
| B-llm-05 | G types.go:149–152, vertex.go:486–487 ／ L types.go:136–140,160–161 | FinishReason は Gemini の語（STOP・MAX_TOKENS・SAFETY・RECITATION）。切れたかどうかの判定は agent の側にある | FinishReason は OpenAI の語（stop・tool_calls・length・content_filter）。`Response.Truncated()` は length のとき真 | 製品の違い | `Truncated()`（と空の応答の説明）をバックエンドごとに持たせる。Vertex は gem-agent の判定（STOP 以外か BlockReason）、OpenAI 互換は stop・tool_calls 以外（gem-agent の「正常以外は知らせる」に合わせる）。B-agent-20 と同じ裁定 | no | yes（lagent で content_filter にも知らせ） | G 0021 §8 / L CLAUDE.md | CONFIRMED |
| B-llm-06 | G types.go:182–231, vertex.go:58–92 | RetryEvent と SetRetryRecorder: 待った再送をセッションの記録に残す。WithSource で呼び出しの種類（main・risk・compact…）を載せ、外側の名前を優先する。SourceWebSearch・SourceWebFetch | 再送は StreamEvent（表示だけ）で、記録には残らない。WithSource はない | 追加 | 入れる。OpenAI 互換のバックエンドにも SetRetryRecorder を持たせる | no | yes（lagent の記録に retry 行が増える） | G 0116 / — | CONFIRMED |
| B-llm-07 | G transport.go 全体, vertex.go:371 | 31 秒黙った接続を ping で確かめ、死んでいれば ErrConnectionLost で止める | ない | 製品の違い | Vertex のトランスポートの性質。agent の側の扱い（B-agent-21）はバックエンドに依らない | no | no | G 0100 / — | CONFIRMED |
| B-llm-08 | G vertex.go:309–330,423–443 ／ L openai.go:403,445–469,665–682 | 再送するのは 429・500・502・503・504 で、まだ何も受け取っていないときだけ（5 回、0.5〜15 秒） | 同じ状態コードに加えて、ネットワークの誤りと途中の EOF も、まだ何も使っていなければ再送（回数と待ちは同じ） | 製品の違い | バックエンドごとに持つ（ローカルのサーバの再起動はネットワークの誤りで見える） | no | no | G 0033・0116 / L — | CONFIRMED |
| B-llm-09 | G vertex.go:158–201,252–279,461–465 ／ L openai.go:58,553–557 | 思考の段階（low〜xhigh）を実行中に切り替えられ、側の呼び出しには別の段階を付けられる。説明の文で「どの設定から来たか」を言う | reasoning_effort を設定の値として送るだけ。reasoning_content は表示だけ | 製品の違い | プロファイルの性質にする | no | no | G 0025・0098・0118 / L 0009 | CONFIRMED |
| B-llm-10 | G vertex.go:231–250 ／ L cmd 側の別クライアント, openai.go:773 | WithModel で同じクライアントから別のモデルの枠（要約・判定・司書）を作る | 判定のモデルは別のクライアントで作る。mlx-serve で一覧にないモデルは ErrModelNotListed で起動を止める | 製品の違い | バックエンドごとに持つ | no | no | G 0082 / L 0031・0032 §4 | CONFIRMED |
| B-llm-11 | G vertex.go:279 ／ L openai.go:76–92,709–772 | ContextWindow は Vertex の側で決まる | ContextWindow はサーバの種類（lmstudio・mlxserve・ollama・openai）ごとに問い合わせる。Provider() | 製品の違い | バックエンドごとに持つ（B-agent-26 の待ちと組） | no | no | G 0006 / L 0031・0033 | CONFIRMED |
| B-llm-12 | G web.go 全体 | SearchWeb・FetchURL・WebSource、側の呼び出しの usage（tool_prompt の枠） | ない | 製品の違い | Vertex のプロファイルの機能にする | no | no | G 0017・0066 / L 0002 | CONFIRMED |
| B-llm-13 | L openai.go:60–61,116–142 | ない | `LAGENT_LLM_TRACE` を設定すると、要求と生の応答を 0600 のファイルに書く | 追加 | 入れる（`NAGENT_LLM_TRACE`）。設定しなければ何も書かない | no | no | — / L （テストのみ） | CONFIRMED |
| B-llm-14 | G vertex.go:423–443（genai.APIError）／ L openai.go:161–170 | SDK の誤りの型から状態コードを読む | 自前の APIError | 製品の違い | バックエンドの内側に閉じる | no | no | — | CONFIRMED |
| B-llm-15 | G vertex.go:201–224 | SafetySettings（`[model].safety`） | ない | 製品の違い | Vertex のプロファイルの設定 | no | no | G 0021 / L 0002 | CONFIRMED |
| B-llm-16 | G vertex.go:410–421 | SDK が続きを自動で取りに行かないようにし、1 回の呼び出しを 1 回の要求に保つ | 該当なし（stdlib の HTTP で 1 要求） | 製品の違い | Vertex のバックエンドの内側 | no | no | G 0117 / — | CONFIRMED |
| B-llm-17 | types.go のコメント | Usage の Cached・ToolPrompt の意味、StreamEvent の thought の出どころ（Gemini の思考の要約） | 同じ型で、意味の説明だけ違う（Cached はサーバが言えば、ToolPrompt は常に 0、thought は reasoning_content） | 名前だけ | コメントをバックエンドごとの説明に書き直す | no | no | G 0057・0066 / L 0002 | CONFIRMED |

## 4. テストの違い

### 4.1 同名で本体が違うテスト（57 本）

| テスト | パッケージ | gem-agent が確かめて lagent が確かめないこと | lagent が確かめて gem-agent が確かめないこと |
|---|---|---|---|
| TestUnattendedDenialNamesTheRoute | agent | 理由つきの拒否と上限の拒否にも無人の経路が入ること（B-agent-14）。shell の呼び出しで確かめる | 無人でない拒否が deniedResult そのものであること。write_file で確かめる |
| TestCeilingRefusesWhatNeedsAHigherLane・TestCeilingReasonNamesTheRightThing | agent | save_memory が上限で断られ、専用の文になること。「自動」で締める前は断らないこと | — |
| TestCeilingUnboundedUnderAuto | agent | モデルが断れば聞き、承認すれば聞かないこと（B-agent-04） | モデルが承認する答えを用意しても聞くこと、判定に問い合わせないこと |
| TestCeilingUnboundedReasonSurvivesTheLadder | agent | モデルの理由が確認の画面に残ること | 判定なしの「auto-approve escalated」が残ること |
| TestCeilingChangesAreRecorded | agent | read_only_auto の切り替えが記録されること | read_only の off が記録されること |
| TestKernelRefusalBecomesTheOperatorsQuestion | agent | Run を通してモデルが見る結果と、確認に path=.env が出ること | execCall を直接呼んで、denied の旗と中身が出ないこと |
| TestAutoCompactFiresAtTheThresholdAndIsRecorded | agent | テレメトリの compaction イベント | 始める前と終わりの 2 つの知らせ、CompactCalls が 1 |
| TestAutoCompactGivesUpAfterRepeatedFailures | agent | 失敗を BlockReason で作る | 新しいセッションで自動圧縮が設定の値に戻ること（B-agent-33） |
| TestAutoCompactDoesNotSpin・TestCompactCut*（3 本）・TestCompactLeavesHistoryIntactWhenTheSummariserFails | agent | 末尾がちょうど keepRecent 件残ること（StableUnderGrowth）。フィルタで止まった要約を断ること | 切れた要約を断ること。大きな窓の数値で作る |
| TestCompactReplacesHeadWithASummaryQuotedAsData | agent | 送る文に「quoted as data」があること | 送る文がセッションの印で包まれていること |
| TestSummaryMessageFramesTheSummaryAsAPastRecord | agent | — | 「re-read a file before editing」の一文があること |
| TestRenderTranscriptKeepsShapeAndClipsBulk | agent | 全体が切り詰めの 2 倍を超えないこと | ツールの結果の画像が「見せた画像」になり、バイトが渡らないこと |
| TestEmptyResponseDoesNotPoisonHistory | agent | 1 回の空でエラーになること | 3 回の空でエラーになること（B-agent-19） |
| TestEmptyResponseErrorNamesTheCause | agent | PROHIBITED_CONTENT・「--thinking low」・SAFETY | length・content_filter |
| TestTruncatedResponseIsReported・TestCompleteResponseNotReported | agent | MAX_TOKENS・STOP | length・stop |
| TestPlainAnswer | agent | 組み込みのツールが 12 | 10 |
| TestLoopEvidenceAuditAndToolDone | agent | 進み具合の判定に 3 回の list_files が渡ること、テレメトリの skipped | 運用者に渡る RecentCalls に 3 回の list_files、記録の tool_skipped（B-agent-02） |
| TestRoundLimitOperatorDecides | agent | 画面に Progressing が載ること | 画面に RecentCalls が載ること（B-agent-11） |
| TestRoundCapIsCeiling | agent | 運用者なしで上限に当たること | 運用者が続けても上限で止まること |
| TestInterventionSkipsWhenCancelled | agent | 中断した往復で進み具合の判定を走らせないこと | — |
| TestAbandonedMutatingCallIsAnnouncedNextTurn・TestLateReturnAfterRestartStaysWithTheOldSession | agent | テレメトリの tool.late_return と、その origin_session_id が古いセッションであること | 記録の tool_late_return |
| TestFloor*（4 本） | agent | 結果の分類をテレメトリから読む | 結果の分類を記録から読む（同じ分類） |
| TestPreToolHookDenyIsAFloor | agent | — | フックの文が印で包まれること、hook_denied の記録に理由があること |
| TestPromptHookContextRidesAsData・TestPromptHookBlockErasesThePrompt | agent | 打った文が履歴の先頭であること | 事実の文が先にある前提で、打った文を探すこと（B-agent-31） |
| TestRiskEvaluatorIsToldTheAddedDirectories | agent | decideAuto を直接呼ぶ | write 経路の shell を Run から通す（判定の範囲が違うため） |
| TestTheRewrittenCallDoesNotFollowASwappedLink | agent | 追加した書き込みのルート 2 つの間でリンクを差し替える | 案件と作業ディレクトリの間で差し替え、直した呼び出しの判定が Safe であること |
| TestALinkToTheProjectsInstructionsIsTheOperators | agent | 確認の文に「the operator decides」があること | — |
| TestRestartDropsTheOldSessionsNotes | agent | Restart で失敗の回数と知らせが消えること | — |
| TestRestartDropsPendingAttachments | agent | フックの添付で確かめる | 標準入力の添付で確かめる |
| TestRequestDirectoryStaysOperatorOnly・TestApprovalDetailLeadsWithTheCut・TestGateReceivesTheFullCall | agent | 自動承認のモデルが承認する答えを用意する | 用意しない（モデルが判定しないため） |
| TestTheSavedNoteIsCountedAsSent | agent | 見積もりがバイト÷4 | バイト÷3（B-agent-27） |
| TestNoCatalogMeansEnglish・TestToolResultsNonceWrapped・TestWrapExemptsDenialByProvenanceOnly・TestExcludedTool*（2 本）・purpose の 5 本 | agent | 手伝いの関数・文言だけが違う | 同左 |
| TestLoadRestoresFullFidelityHistory | session | 思考の署名 3 種が往復すること | 呼び出しの id と ArgsError が往復すること |
| TestUsageRecordAlwaysWritesToolPrompt | session | web_fetch の出どころで確かめる | main の出どころで確かめる |
| TestTheOnlyBackoffIsRetryBackoff | llm | retryBackoff を使うのが ChatStream と generateWithRetry であること | retryBackoff がどこかで使われていること |

### 4.2 片側だけのテスト（主なもの。全件は `rerun-check/out.txt`）

- **名前を変えただけの対**（中身の意図は同じ）: TestPreToolHookDoesNotSeeThePurpose ↔ TestPreToolHookSeesNoPurpose、TestToolCallLoopPreservesSignatures ↔ TestToolCallLoopPreservesIDs、TestInstructionToolResultsAreNotWrapped ↔ TestInstructionToolsAreSentUnwrapped、TestUnadvertisedToolIsNeitherDeclaredNorCallable ↔ TestAdvertiseHidesRegisteredToolsUntilRefreshed、TestExcludedToolReachesNoHookAndNoGate ↔ TestExcludedToolReachesNoGate（gem-agent はフックに届かないことも見る）、TestWriteThroughAnOutsideLinkLandsInTheRoot ↔ …InTheProject、TestIntoRootsRewritesOnlyFileToolPaths ↔ TestIntoRootsLeavesEverythingElse、TestRenderTranscriptKeepsThePriorSummaryWhole ↔ TestASecondCompactionReadsTheFirstSummary、TestResumeNoteIsNeverThePreview ↔ TestFactsMessageIsNotAConversation、TestAutoReviewApprovedByModel ↔ TestModelTierApprovesWriteLaneShellInTwoRounds、TestCancelDuringRiskReviewSkipsTheGate ↔ TestModelTierCancelIsNotAFailureNotice。
- **裁定で片方が捨てられるテスト**（要判断の結果で書き直しが要る）: gem-agent の TestRoundLimitAutoContinues・TestRoundLimitExtendsOnProgress・TestNonInteractiveContinueNotifies ↔ lagent の TestRoundLimitAutoStillAsks・TestRoundLimitNonInteractiveStops・TestNonInteractiveCheckpointStops（要判断 2）。gem-agent の TestAutoReviewLowConfidenceEscalates ほか判定とその入力の 30 本ほど ↔ lagent の TestModelTierScope・TestModelTierOffAsksTheOperator・TestAutoReviewGoesToTheGateWithoutAModelCall（要判断 1）。gem-agent の TestContentFilterBlockRetriesOnce ↔ lagent の TestEmptyResponseIsAskedAgain・TestWhitespaceOnlyResponseIsAskedAgain（B-agent-19。プロファイルごとに両方残す）。
- **gem-agent だけの機能のテスト**: テレメトリ（TestTelemetryAuditEvents ほか）、読み取り専用の自動の状態（autoceiling の 5 本、TestCeilingAndWatcherAreIndependent ほか）、判定に渡すもの（riskcontext・riskdesc・rulebook・readonlyeval・composition の各本）、判定の枠（riskslot の 3 本）、接続の死（connlost の 2 本）、記憶の書き込みを判定しない（TestMemoryWritesNeverAutoApproved・TestRulebookDoesNotReachMemoryWrites）、AfterTool（TestAfterToolHookRebuildsDeclarationsForTheNextRound）。llm では Vertex の組み立て・思考の段階・再送の記録・ping・web の各本（58 本、うち live 14 本）。
- **lagent だけの機能のテスト**: 1 往復の予算（roundbudget の 13 本）、圧縮の予測と収め方と事実の持ち越し（compact の 14 本）、判定の範囲と失敗の知らせ（riskreview の 9 本）、空の応答の聞き直し（2 本）、添付できなかった参照をモデルに言う（TestUnattachedReferenceIsToldToTheModel）、事実の文（TestAnnounceSessionOpensTheConversation）、session の CallArgs と Before（2 本）。llm では OpenAI 互換の組み立て・再送・窓の問い合わせ・trace の各本（18 本）。

## 5. 要判断（規則だけでは決まらないもの）

### 要判断 1: 自動承認でモデルが判定する範囲（B-agent-03・04・05・07）

両方とも理由を決定として書いている。gem-agent は、Review の呼び出しをすべてモデルの 2 回の判定に通し、読み取り専用のセッションの MCP も判定に任せる（ADR-0004・0080 §5・0081）。lagent は、ローカルのモデルで測って範囲を絞った（ADR-0032: MCP の書き込みを 0.90〜0.95 の自信で承認した、Obsidian の保管庫にファイルを作る呼び出し。gem-agent が Gemini 3.5 Flash-Lite を退けたのと同じ失敗）。結果を決めているのはバックエンドのモデルなので、規則の「衝突は gem-agent」と「バックエンドから来る違いはプロファイル」が両方当てはまる。

- (a) gem-agent を正とする。lagent の運用者では、MCP とそれ以外の Review がローカルのモデルの判定で通るようになる（**緩む**）。
- (b) **判定の範囲をプロファイルの性質にする**（all ／ shell ／ off）。Vertex の既定は all（gem-agent のまま）、ローカルの既定は off（lagent の既定のまま）、shell は lagent の `[approval].model_tier="shell"` に当たる。どちらの運用者の結果も変わらない。
- (c) 設定のキーにして、既定はバックエンドに依らず gem-agent の all。lagent の既定が緩む。

推し: (b)。

### 要判断 2: 往復の上限での進み具合の判定（B-agent-10）

gem-agent の ADR-0040 は判定を置き、無人の実行と自動承認ではその判定で続ける。lagent は判定を Phase 2 の範囲外にし（RFP §3、ADR-0010: ローカルでは 1 回の判定が 3〜5 秒かかり、会話のキャッシュを押し出す）、無人なら止め、自動承認でも聞く。

- (a) gem-agent を正とする。lagent の無人の実行と自動承認が、モデルの判定だけで延長される（**緩む**）。絶対上限（3×max_turns）は両方にある。
- (b) 判定の有無をプロファイルの性質にする（Vertex は入、ローカルは切）。
- (c) 設定のキーにして既定は gem-agent。

推し: (b)。lagent ADR-0032 は mlx-serve で 2.9 秒・キャッシュは保たれたと測ったので、ローカルで入れるかは測ってから決める。

### 要判断 3: gem-agent のモデルが読む文を変える lagent の追加（B-agent-17・18）

範囲外のパスの拒否に request_directory の道を足すことと、添付できなかった参照をモデルにも言うこと。どちらも lagent が実測で入れたもので（ADR-0008・0005）、gem-agent の「道を示す」原則（ADR-0084）にも合う。しかし gem-agent のモデルが見る文が変わるので、「もう片方の結果を変えない追加」には当たらない。

- (a) すべてのバックエンドで入れる（上位互換。gem-agent の結果はその場面でだけ変わる）。
- (b) プロファイルの性質にする（ローカルだけ）。
- (c) 入れない（gem-agent を正とする）。lagent が実測で直した場面が元に戻る。

推し: (a)。gem-agent の運用者の結果が変わるので、運用者が決める。

### 要判断 4: /clear と新しいセッションでの自動圧縮の状態（B-agent-33）

gem-agent は、失敗で切った自動圧縮を /clear でも新しいセッションでも戻さず、/clear では失敗の回数も消さない。gem-agent 自身の Restart のコメント（review round 4）は「失敗の回数と一度だけの知らせは、終わるセッションのもの」と言っており、自動圧縮の切り替えだけが引き継がれるのは、その考えと食い違う。lagent はそこを揃えている（テスト TestAutoCompactGivesUpAfterRepeatedFailures の末尾）。

- (a) gem-agent を正とする（規則どおり）。
- (b) lagent の扱いにする。gem-agent の潜在的な不具合として扱い、gem-agent の側の修正はそのリポの仕事にする。

推し: (b)。不具合かどうかは運用者の判断が要る。

### 要判断 5: MCP のツールを必要なときに読み込む仕組み（B-agent-35・B-session-05）

gem-agent は「司書」（find_tools の側の呼び出しで宣言を選ぶ。宣言していないツールは存在しないツールと同じ文で断る。ツールが呼び出しの id の下に仕込み、AfterTool で作り直す。ADR-0083）。lagent は mcp_load（モデルがサーバの名前で読み込む。宣言していないツールには mcp_load の道を言う。再開時は記録の CallArgs から読み込み直す。ADR-0004・0028）。どちらもバックエンドの費用から来ている（ローカルでは側の呼び出し 1 回が要求 1 回分の重さ）。agent・session だけでは決まらず、tools と mcp の裁定表と一緒に決める。

- (a) プロファイルの性質にする（Vertex は司書、ローカルは mcp_load）。宣言していないツールの文も仕組みに従う。
- (b) 司書だけにする。ローカルで側の呼び出しの費用がかかる。
- (c) 両方を持ち、運用者が選ぶ。

推し: (a)。

### 要判断 6: lagent の ArgsError を読む側がない（B-llm-02）

lagent のバックエンドは、引数が JSON の object でないとき Args を nil にして ArgsError に理由を入れ、型のコメントは「実行側がこれをモデルに返し、ツールは動かさない」と約束している。しかし agent の側に読むコードがなく、Args が nil のままツールが走る（CONFIRMED: `ArgsError` を参照するのは llm と session のテストだけ）。合流の問いではなく、見つかった不具合である。

- (a) nagent の実行側で ArgsError を読み、ツールを動かさずに理由を返す（lagent の書かれた契約どおり）。lagent の側の修正はそのリポの仕事にする。
- (b) そのまま移す（不具合が残る）。

推し: (a)。Phase 2 の「新しい機能は入れない」に当たらない（契約の実装漏れの修正）。
