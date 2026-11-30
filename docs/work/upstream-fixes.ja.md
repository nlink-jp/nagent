# 旧 2 本の安全の修正の取り込み

> 基準のコミット: gem-agent 97eb24f（v0.110.1）、lagent 8c9ad65（ADR-0001）
> 使い方: 基準のコミットより後に gem-agent か lagent に入った修正を 1 行ずつ書き、nagent に入れたか、入れないならその理由を書く。見つけ方は、両リポの `git log 97eb24f..` と `git log 8c9ad65..` を読む
> 最後に読んだところ: gem-agent 15071ef（v0.110.5）、lagent e2f4e39（v0.34.4）。2026-11-30、v0.1.1 のあと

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
