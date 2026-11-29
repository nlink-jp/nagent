# agentkit 設計の独立検証の所見（2026-11-29）

> 対象: agentkit-rfp.ja.md・architecture.ja.md・design.ja.md・development-plan.ja.md（いずれも取り下げ済み）
> 検証の範囲: (1) RFP との欠けと食い違い、(2) 実測の主張をコードで数え直す、(3) 記録された教訓に反するか。1 回だけ行った
> 測った版: gem-agent 97eb24f・lagent 8c9ad65
> 使い道: nagent の Phase 1（機能の対応表と裁定表）の材料。agentkit の設計は取り下げたので、ここに書いた所見を agentkit の文書へ反映することはしない

| # | 重さ | 確度 | 所見 | 根拠 |
|---|---|---|---|---|
| F1 | 中 | 確定 | RFP §3 が求めた「nlink-jp/pathguard と役割が重ならないかの確認」を、どの設計文書も扱っていない。pathguard は資格情報の一覧と `pathguard/workdir` を持ち、sandbox の credentialDirs・CredentialPath と workdir に重なる | pathguard の README |
| F2 | 中 | 確定 | 運用者から見える変化（S1 で lagent の理由の文にパスが出る、S2 で lagent が止めていた書き込みが通る）を、破壊的変更の手順に乗せる記述が無い | 記録 feedback_breaking_changes |
| F3 | 中 | 確定 | S9 の「両方とも通す点は同じ」は誤り。lagent は denies() より前で判定ではない JSON を判別して `continue` する。そのため、`deny` と書き損じた `decision` の組などを、gem-agent は止め、lagent は知らせて通す。lagent の挙動を入れると gem-agent が緩む | lagent internal/hooks/hooks.go:298・469 |
| F4 | 中 | 確定 | 文脈を注入するフック（SessionStart・PromptSubmit）の差が表に無い。lagent は判定ではない JSON を知らせて注入しない。gem-agent は `additionalContext` を注入する。lagent の方が厳しい | lagent hooks.go:428、gem-agent hooks.go:410 |
| F5 | 中 | 確定 | S9 で gem-agent の挙動を「安全の穴」と呼んだが、仕様として文書化されている。成り立つのは、操作者が自分で書き損じたフックを置いたときだけ | gem-agent ADR-0044（2026-09-13 の修正）、記録 feedback_audit_finding_check_spec_first |
| F6 | 中 | 確定 | ツールの名前の一覧を消すと、その一覧から作られた公開関数の役目（実パスの解決、プロセス内での判定のやり直し）の置き換え先が無い。gem-agent の `JudgesPath` と lagent の `PathJudged` は、集合も違う | gem-agent agent/decision.go:105・agent.go:1724、lagent decision.go:98、knowledge development-process.md |
| F7 | 中 | 推定 | ツールの性質の `Mutating` を固定値にしたが、いまは `tool.MutatesFor(args)` で呼び出しごとに決まる。「表に無いツールは変更とみなす」とすると、表から漏れた読み取りツールが Safe から Review に変わる | tools.go:87・1909 |
| F8 | 中 | 推定 | 環境変数の分け方の検査は `GEMAGENT_` のリテラルを走査する。`p.Env("STATE_DIR")` のように組み立てた名前は掛からず、新しい変数を分類するまでビルドが通らない性質が失われる | archtest/envpartition_test.go:41-66、knowledge security.md |
| F9 | 低 | 確定 | 表の漏れ 2 件。sandbox の LaneProfile で ApprovedCacheRoot と Added の順が逆（意味は同じで profile の文字列が違う）。risk の save_memory の理由の文が違う | gem-agent risk.go:192、lagent risk.go:198 |
| F10 | 低 | 推定 | lagent は書き込みレーンのシェルにモデルの段を持つ（lagent ADR-0032）。S3 の「モデルの段を持たない呼び出し」の扱いで、lagent の文が変わり得る | lagent agent/riskreview.go |
| F11 | 低 | 確定 | lagent の leftovers.go の中身があるのは、gem-agent の lane.go ではなく roots.go | gem-agent roots.go:160・172 |
| F12 | 低〜中 | 確定 | 名前が同じで中身の違うテストが 23 本ある（sandbox 11・risk 5・hooks 3・trustpin 3・skills 1）。例: lagent の TestCredentialReadsAreOperatorOnly は、gem-agent 版に無いパスの例を確かめる | — |
| F13 | 低 | 確定 | llm の型の合併表に、gem-agent の `RetryEvent`・`SourceWebSearch`・`SourceWebFetch`・`WithSource`、lagent の `Response.Truncated()` が無い | — |
| F14 | 低 | 確定 | lagent にしか無い archtest の規則 TestUnwrappedToolResultsAreOnlyTheSkillTool（ツールの結果は skill を除いてノンスで包む）と TestADRCitationsResolve が、分け方の表に無い | lagent archtest/unwrap_test.go |
| F15 | 低 | 確定 | memory は `statedir.Root()` を呼ぶが、製品の値を受け取る側に memory が無い。Limits はすでに Load・Save の引数 | memory.go:51・96・169 |
| F16 | 低 | 確定 | 完了の条件の無い段がある（範囲 A の archtest の表の確定、範囲 B の session と tools） | — |

## 検証者が確かめて正しかったもの

- 製品ごとの値の表は、コードにある製品名の文字列をすべて覆っていた。
- コメント以外の差がゼロの 12 パッケージ（bounded・pathid・inert・approve・policy・repl・mcpfilter・statedir・workdir・instructions・ignore・trustpin）。
- 裁定表の S1・S2・S4〜S8・S10・S11 の記述。
- 片方にしか無いテストの一覧、archtest のファイル数、llm の型の表に挙げた項目と `Backend` の形。
- 計画が他のリポジトリを変える段を持たないこと（ADR-025）。
