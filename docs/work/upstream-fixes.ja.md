# 旧 2 本の安全の修正の取り込み

> 基準のコミット: gem-agent 97eb24f（v0.110.1）、lagent 8c9ad65（ADR-0001）
> 使い方: 基準のコミットより後に gem-agent か lagent に入った修正を 1 行ずつ書き、nagent に入れたか、入れないならその理由を書く。見つけ方は、両リポの `git log 97eb24f..` と `git log 8c9ad65..` を読む
> 最後に読んだところ: gem-agent 09d0ee3、lagent 8d2da49。2026-11-30、段 6 を終えたあと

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
| 2026-11-30 | gem-agent・lagent | 09d0ee3・0d6c39a | mcp_load が返すツールの一覧も、説明文の最初の 1 文を 1 行に畳む（lagent#3 から見つかった同じ形） | 取り込んだ。テストは mcpdesc_test.go の TestToolLineIsOneLine（直す前に落ち、直した後に通ることを確かめた） |
| 2026-11-30 | gem-agent・lagent | 3d4819d・8d2da49 | 長すぎる MCP のツールの説明文を、文字の途中ではなく rune の境目で切る | 取り込んだ。テストは mcpdesc_test.go の TestLongToolDescriptionIsCutOnARune（直す前に落ち、直した後に通ることを確かめた） |
| 2026-11-30 | gem-agent・lagent | da66267・f3fa536、cdc935a・570b4b8 | lint に gofmt の門を足し、ずれを整形する | 同じことを nagent でもした（435cd4e・cad483d。別のセッションからの依頼） |
