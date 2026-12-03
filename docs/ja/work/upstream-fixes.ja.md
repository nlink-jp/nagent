# 旧 2 本の安全の修正の取り込み

> 基準のコミット: gem-agent 97eb24f（v0.110.1）、lagent 8c9ad65（ADR-0001）
> 使い方: 基準のコミットより後に gem-agent か lagent に入った修正を 1 行ずつ書き、nagent に入れたか、入れないならその理由を書く。見つけ方は、両リポの `git log 97eb24f..` と `git log 8c9ad65..` を読む
> 最後に読んだところ: gem-agent 06998cb（v0.111.0）、lagent 8d3fec4（v0.35.0）。2026-12-03、v0.7.0 のあと

| 日付 | リポ | コミット | 修正 | nagent での扱い |
|---|---|---|---|---|
| 2026-11-30 | gem-agent | 34c7b8f・544949f・6557a46 | Run の前に拒否した呼び出し（知らない名前・読み込まれていない名前・レーンの無い呼び出し・読み取り専用の上限）を「実行した」と数えない（`floorRefused`）。数えると、リモートのツールの同じ失敗の連続が途切れた | 取り込んだ（段 4 の最初のコミット）。テストは refused_test.go。直す前に落ち、直した後に通ることを確かめた。risk_test.go のコメントの直し（ADR-0085 §2 → ADR-0086 §3）も入れた |
| 2026-11-30 | lagent | 41506df・4874a4f | 同じ直しの lagent 版 | gem-agent の版を入れた（上の行）。ArgsError の拒否も `floorRefused` を返す |
| 2026-11-30 | lagent | d0660e7・20d4bae・fc8d528・f27c61f | ArgsError（lagent#2）: 引数を解析できない呼び出しは動かさず、理由をモデルに返す。運用者に知らせる。出力の上限で切れた呼び出しには、内容を落とさずに分ける道をツールごとに示す。引数が始まる前に切れた呼び出しを `{}` で動かさない | 段 4 で取り込んだ（詳細設計 §3.2 の実装として）。テストは lagent の argserror_test.go を移した internal/agent/argserror_test.go と、internal/llm/openai_cut_test.go。段 6 で、拒否を外すと lagent#2 の症状（ゲートが空の呼び出しを聞き、ツールが既定値で走る）で落ち、戻すと通ることを確かめた |
| 2026-11-30 | gem-agent | e656823・aefa73d | search_files・list_tree の注記を出力の上限の後ろに付ける（gem-agent#5）。取り消された list_tree が空行で始まらない | 段 6 で取り込んだ（詳細設計 §5.4 の 2 行目）。段 5 で入れた続きの読み方（`truncateNarrow`）は本文に掛けたまま。テストは footercap_test.go（直す前に落ち、直した後に通ることを確かめた）と nav_cancel_test.go の 1 項目 |
| 2026-11-30 | gem-agent | 7ba4630・42271c6・83ff79d・d1333ef | 失敗で切れた自動圧縮が `/clear` で戻る（gem-agent#6）。運用者が入れ直したら失敗の回数を数え直す。運用者が自分で切ったときと入れ直したときは、それに従う | 段 6 で取り込んだ。段 6 の前に利用者が上流の形に合わせると決め、詳細設計 §5.4 の 3 行目を改めた（6abd56b）。テストは compact_test.go の TestAutoCompactGivesUpAfterRepeatedFailures に上流の確認を足したもの。直しの肝（Reset・Restart での入れ直し）を外すと落ち、戻すと通ることを確かめた |
| 2026-11-30 | lagent | 6339164・2662209・65d351e・e0dc8b2 | 同じ自動圧縮の直しの lagent 版 | 上の行と一緒に扱う（gem-agent を正とする） |
| 2026-11-30 | gem-agent・lagent | 7fc2ad9・30686f6 | リリースのコミット | 扱うものは無い |
| 2026-11-30 | lagent | c92ce75 | サーバの instructions を 1 行に畳み、引用符で包んで目録に載せる（lagent#3） | nagent が先に直した（6002161）。lagent#3 は、その直しを受けて nagent から出した issue |
| 2026-11-30 | gem-agent・lagent | 54d7f57（記録したときは 09d0ee3。main には同じ中身の 54d7f57 として入っている）・0d6c39a | mcp_load が返すツールの一覧も、説明文の最初の 1 文を 1 行に畳む（lagent#3 から見つかった同じ形） | 取り込んだ。テストは mcpdesc_test.go の TestToolLineIsOneLine（直す前に落ち、直した後に通ることを確かめた） |
| 2026-11-30 | gem-agent・lagent | 3d4819d・8d2da49 | 長すぎる MCP のツールの説明文を、文字の途中ではなく rune の境目で切る | 取り込んだ。テストは mcpdesc_test.go の TestLongToolDescriptionIsCutOnARune（直す前に落ち、直した後に通ることを確かめた） |
| 2026-11-30 | gem-agent・lagent | da66267・f3fa536、cdc935a・570b4b8 | lint に gofmt の門を足し、ずれを整形する | 同じことを nagent でもした（435cd4e・cad483d。別のセッションからの依頼） |
| 2026-11-30 | gem-agent | 0bf0901 | risk の評価器に渡す MCP ツールの説明文を 1 行に畳んでから切る。改行で `operator instruction (this turn):` などの見出し付きの節を偽造できた。畳む関数を `tools.OneLine` に移す（gem-agent ADR-0046 の追記） | 取り込んだ（536b0d9）。テストは riskdesc_test.go の TestRiskEvalDescriptionStaysOnItsLine。nagent では目録の instructions の畳みも `tools.OneLine` に揃えた。直しを外すと落ちることを確かめた |
| 2026-11-30 | gem-agent | ee154fb・bbe0af7 | find_tools の一覧・librarian の注記・`/mcp` に出る保留の理由・librarian の目録を `tools.OneLine` で畳む | 取り込んだ（536b0d9）。テストは librarian_test.go の TestFindToolsLinesStayOneLine。4 か所それぞれ、直しを外すと落ちることを確かめた |
| 2026-11-30 | gem-agent | 9ee0576 | golang.org/x/crypto v0.59.0（GO-2026-5932）。x/sys・x/term・x/text・x/sync も上げる | 同じ版に上げた（619adf3）。`make vuln` は呼ばれる脆弱性なし |
| 2026-11-30 | gem-agent・lagent | 5cc05d8・66e57ea | AGENTS.md に、畳む関数が守る行の一覧を書く | nagent の AGENTS.md にも同じ注意を書いた（536b0d9） |
| 2026-11-30 | lagent | 7f4d377 | 目録の行のテストに引用符と逆斜線を入れ、`%q` の引用を外すと落ちるようにする | 取り込んだ（8af459b）。TestCatalogLineIsOneQuotedLine。`%q` を素の引用符に替えると落ちることを確かめた |
| 2026-11-30 | lagent | 0664e9d | サーバのエラー本文を 600 バイトの位置で、文字の途中ではなく rune の境目で切る | 取り込んだ（3dd0fec）。テストは apierror_test.go の TestAPIErrorCutsTheBodyOnARune。バイトで切ると落ちることを確かめた |
| 2026-11-30 | gem-agent・lagent | 0b5de93・10237de | リリースのコミット | 扱うものは無い |
| 2026-11-30 | gem-agent | da1c77a | ランタイムが自動圧縮を切ったあと、`/settings` の `agent.auto_compact` の出どころを session にする（gem-agent#7。nagent が出した issue） | nagent が先に同じ形で直した（df58cfb）。gem-agent の直しも `startValues` に入れて `liveSource` を使う同じ形で、取り込むものは無い。テストも同じ 2 点（切れたら session、戻ったら設定の出どころ）を cmd/lagent_extras_test.go の TestSettingsAutoCompactProvenanceFollowsARuntimeSwitchOff で見ている |
| 2026-11-30 | gem-agent | 29b88f9 | リリースのコミット | 扱うものは無い |
| 2026-11-30 | gem-agent・lagent | fee13c1・096ffe3 | librarian の目録の MCP のパラメータ名を `tools.OneLine` で畳む（gem-agent#8）。lagent は畳む関数を `tools.OneLine` に移す | nagent が先に直した（段 11 の B2、ce394fe）。`tools.OneLine` も先に入っている。gem-agent#8 は nagent から出した issue |
| 2026-11-30 | lagent | ddab298・75036d7・cb5b153・7008900 | 引数が `null` の呼び出しを拒む（lagent#4）、1 つの応答の大きさを 64 MiB で止める（lagent#5）、空の応答の聞き直しを再送だけに付ける（lagent#6）、往復の上限の確認の最近の呼び出しを 1 行に畳む（lagent#7） | nagent が先に直した（段 11 の A3・A4・B1・B3）。4 件とも nagent から出した issue。#5 の数え方は下の d8fda5c の行で揃えた |
| 2026-11-30 | gem-agent・lagent | af19399・2a75b2b、60ffe74・30c2cb1 | スキルの説明文と argument-hint を、印字できる rune の 1 行に畳む（U+2028・U+0085・書式の rune を含む） | 取り込んだ（1d99e7d）。テストは skills_test.go の 2 本を移したもの。直す前のコードで落ちることを確かめた |
| 2026-11-30 | gem-agent | a1ff35c | librarian の目録のパラメータ名を 64 rune で切る | 取り込んだ（6c3a4b7）。テストは librarian_test.go の TestLibrarianCatalogueClipsParameterNames。切りを外すと落ちることを確かめた |
| 2026-11-30 | gem-agent・lagent | 6758f13・ad2d4d0、f60be71 | 往復の上限の証拠（記録する所で、呼び出しの名前と詳細をまとめて）、ループの詳細、評価器の理由、評価のエラーを 1 行に畳む | 取り込んだ（cc8a872）。段 11 の B3 は表示の側（`recentCallsText`）で畳んでいたが、記録する所で畳む上流の形も入れた（表示の側の畳みは残す）。テストは roundlimit_test.go の 3 本。直しを外すと 3 本とも落ちることを確かめた |
| 2026-11-30 | gem-agent・lagent | 130ea65・d363612 | 運用者への呼び出しの報告（呼び出しと目的の行、自動承認の知らせ、one-shot の拒否の行、承認の画面の理由）を入口で 1 行に畳む。purposeText は空白の連なりを 1 つにする | 取り込んだ（41b9de3）。テストは surface_test.go・turn_test.go・autoapprove_test.go の 3 本。直す前のコードで 3 本とも落ちることを確かめた |
| 2026-11-30 | lagent | d8fda5c | 応答の上限を、保持した本文と引数ではなくストリームの全バイトで数える（推論や空のツール呼び出しの塊も止まる）。TUI の思考の末尾を 8 KiB に抑える | 取り込んだ（294a85d）。段 11 の A4 の直しも「保持した分」を数えていて、同じ穴があった。テストは openai_test.go の TestChatStreamCountsEveryStreamByteAgainstTheCap（本文・引数・推論・空の呼び出しの 4 通り）と observability_test.go の TestThoughtTailIsBounded。直す前の数え方では推論と空の呼び出しの 2 通りと思考の末尾が落ちることを確かめた |
| 2026-11-30 | gem-agent・lagent | 15071ef・e2f4e39 | リリースのコミット | 扱うものは無い |
| 2026-12-03 | gem-agent・lagent | 94f3e01・77e39e7（gem-agent#9・lagent#8） | すべてのサブコマンドの端末への出力を無害化の流れに通す | nagent が先に同じ形で直していた（`cmd/root.go`・`cmd/worker.go` の hook）。gem-agent#9・lagent#8 は nagent から出した issue |
| 2026-12-03 | gem-agent・lagent | e990a09・bf8fc0b | cobra がサブコマンドのエラーを出すルートの stderr も包む | 取り込んだ（333e22d）。テストは cmd/rootstreams_test.go の 2 本（照合で上流から移し、直す前に落ちることを確かめた）。包みを外すと落ちることを確かめた。hook より前のエラー（知らないサブコマンド・フラグの解析）は、入るのが運用者の引数なので包まない（設計 §12.7） |
| 2026-12-03 | gem-agent・lagent | c127210・3a9575a | ADR-0127・ADR-0057（モデルはランタイム自身の場所に書かない、書き込みは落ちる先で判定する） | nagent の正本は設計 §12.7。照合の結果は §12.7 の追補と §17 |
| 2026-12-03 | gem-agent・lagent | 612fb7a・62d1aea（#12・#11）、64f372b・05ecd53、ed51820・fca8665（#10・#9） | 書き込みが置き換える名前を判定する、`..` を区切りで判定する、落ちる先でもう一度判定する | nagent が先に直していた（v0.3.2）。上流の試験をそのまま当てて通った。issue は nagent から出したもの |
| 2026-12-03 | gem-agent・lagent | 981af58・6227c37（#11・#10） | ランタイム自身の場所を守る | 大部分は nagent が先に直していた（v0.3.2、§12.7）。足りなかった 3 点のうち、`skills` の 1 段下と方針の一時ファイル・ロックは取り込んだ（7d41d6a）。守る場所の中のプロジェクトで起動時の検査が閉じ込めを外す件は直した（386f5cd）。テストは照合で上流から移したもの（直す前に落ちることを確かめた）と足したもの。変異はどれも落ちた |
| 2026-12-03 | gem-agent・lagent | 070a042・d12ad94、c14029a・64e906a | 兄弟のランタイムの場所（と、その skills）を守る。`.nagent.toml` を永続の名前に | `.nagent.toml`・`.gem-agent.toml`・`.lagent.toml` は nagent が先に守っていた。兄弟の場所を守ることは、利用者が一度決めた後、守りの見直し（設計 §17）で取り下げ、受け入れた残余として §12.7 に書いた（兄弟はアーカイブする予定で、守れば既存の設定と手順書が断られる代償が残る） |
| 2026-12-03 | gem-agent・lagent | ea1dc31・f15097d | 落ちるディレクトリまでの途中の要素を、それぞれ根から開く（外へ上るリンクを通る書き込みが失敗していた） | 取り込んだ（fa59bd4）。テストは internal/tools/climblink_test.go（照合で上流から移し、直す前に落ちることを確かめた）。元の歩き方に戻すと落ちることを確かめた |
| 2026-12-03 | gem-agent・lagent | a0af520・abf3345 | 書かれる名前を Clean する。落ちる先の判定で、読み戻したパスを素のままでも分類する | Clean は取り込んだ（fa59bd4。テストは internal/agent/writtenname_clean_test.go、外すと落ちる）。素の分類は、守りの見直し（設計 §17）で取り下げ、受け入れた残余として §12.7 に書いた（前提は判定の 2 回の歩きの隙間を狙った入れ替えで、実測していない） |
| 2026-12-03 | gem-agent・lagent | 9f0d13f・9de0088、4bb9f29・39cc8f9 | AGENTS.md と ADR の文書 | 取り込んだ分だけ nagent の AGENTS.md を改めた（根から開くのは判定の前、判定の後に名前で辿り直さない） |
| 2026-12-03 | gem-agent・lagent | 1cbbb21・06998cb、414e0fe・8d3fec4 | リリースのコミット | 扱うものは無い |
