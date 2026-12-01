# 旧 2 本への issue の文案

> 状態: 2026-11-30 に提出した（利用者が文面を確かめたあと。詳細設計 §8、利用者の判断「issue だけ出す」）
> 見つけた経緯: nagent の Phase 1 の裁定表（付録）を作る読み比べで見つかった。2026-11-30 に、私がコードで確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [lagent-argserror.md](lagent-argserror.ja.md) | [nlink-jp/lagent#2](https://github.com/nlink-jp/lagent/issues/2) | ArgsError is set by the OpenAI client but never read, so a tool runs with nil arguments |
| [gem-agent-footer-cap.md](gem-agent-footer-cap.ja.md) | [nlink-jp/gem-agent#5](https://github.com/nlink-jp/gem-agent/issues/5) | search_files / list_tree lose the credential-skip footer when the output cap is hit |
| [gem-agent-autocompact-restart.md](gem-agent-autocompact-restart.ja.md) | [nlink-jp/gem-agent#6](https://github.com/nlink-jp/gem-agent/issues/6) | Auto-compaction switched off after repeated failures stays off after /clear and in new sessions |

## 段 5 で見つかったもの

> 状態: 2026-11-30 に提出した（利用者が文面を確かめたあと）
> 見つけた経緯: 2026-11-30、nagent の段 5 で lagent の機能を移したコミットへの、バックグラウンドのセキュリティレビュー。lagent の HEAD（30686f6）で、同じ形が残っていることを確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [lagent-mcp-instructions-newline.md](lagent-mcp-instructions-newline.ja.md) | [nlink-jp/lagent#3](https://github.com/nlink-jp/lagent/issues/3) | A server's instructions can add lines of their own to the runtime-facts message |

同じレビューで出たもう 1 件（添付できなかった参照の理由を、データのタグの外に置く）は、lagent には当たらない。lagent の理由の文はすべてランタイムが決めた固定の文で（`internal/mention/mention.go` のエラー）、ファイルの中身を引かないためである。nagent では、文書の取り出し（docext）のエラーが中身を引きうるので直した（d5e42ad）。

## 段 7 で見つかったもの

> 状態: 2026-11-30 に提出した（利用者が文面を確かめたあと）
> 見つけた経緯: 2026-11-30、nagent の段 7 で lagent のテストを突き合わせたとき（`../test-reconciliation.ja.md`）。gem-agent の HEAD（0b5de93）で、同じ形が残っていることを確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [gem-agent-settings-autocompact-source.md](gem-agent-settings-autocompact-source.ja.md) | [nlink-jp/gem-agent#7](https://github.com/nlink-jp/gem-agent/issues/7)（gem-agent da1c77a で直った） | /settings credits the configuration for auto_compact after the runtime switched it off |

## 段 11 で見つかったもの

> 状態: 2026-11-30 に提出した（利用者が文面を確かめたあと）
> 見つけた経緯: 2026-11-30、nagent のリリース前の独立した検証（`../verification-implementation-2026-11-30.ja.md`）。lagent の HEAD（10237de）と gem-agent の HEAD（29b88f9）で、同じ形が残っていることを確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [lagent-null-arguments.md](lagent-null-arguments.ja.md) | [nlink-jp/lagent#4](https://github.com/nlink-jp/lagent/issues/4) | A tool call whose arguments are `null` runs on the tool's defaults |
| [lagent-response-unbounded.md](lagent-response-unbounded.ja.md) | [nlink-jp/lagent#5](https://github.com/nlink-jp/lagent/issues/5) | A streamed response from the server can grow without bound |
| [lagent-empty-nudge-sticks.md](lagent-empty-nudge-sticks.ja.md) | [nlink-jp/lagent#6](https://github.com/nlink-jp/lagent/issues/6) | The nudge after an empty response rides every later round of the turn |
| [lagent-recent-calls-newlines.md](lagent-recent-calls-newlines.ja.md) | [nlink-jp/lagent#7](https://github.com/nlink-jp/lagent/issues/7) | A command with newlines can add lines to the round question's recent calls |
| [gem-agent-librarian-param-names.md](gem-agent-librarian-param-names.ja.md) | [nlink-jp/gem-agent#8](https://github.com/nlink-jp/gem-agent/issues/8) | An MCP tool's parameter names can add lines to the librarian catalogue |

## Phase 3 段 2 で見つかったもの

> 状態: 2026-11-30 に提出した（利用者が文面を確かめたあと）
> 見つけた経緯: 2026-11-30、nagent の Phase 3 段 2 の実装で、worker のコマンドが端末に外の文字列を出すことを自動のセキュリティレビューが指摘し、同じ道を探して `sessions` に行き当たった。gem-agent の HEAD（15071ef）と lagent の HEAD（e2f4e39）で、同じ形が残っていることを確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [gem-agent-sessions-preview-inert.md](gem-agent-sessions-preview-inert.ja.md) | [nlink-jp/gem-agent#9](https://github.com/nlink-jp/gem-agent/issues/9) | `gem-agent sessions` writes each session's first message to the terminal as it came |
| [lagent-sessions-preview-inert.md](lagent-sessions-preview-inert.ja.md) | [nlink-jp/lagent#8](https://github.com/nlink-jp/lagent/issues/8) | `lagent sessions` writes each session's first message to the terminal as it came |

## Phase 3 段 2b で見つかったもの

> 状態: 2026-12-01、利用者が文面を確かめてから出した
> 見つけた経緯: 2026-11-30、nagent の詳細設計 §12 の独立した検証が、手順書セットを含むプロジェクトのセッションがそれを書けることを見つけた（G1）。同じ型の入口を一覧にして、gem-agent・lagent から来た設定と状態のディレクトリの守りに行き当たった。gem-agent の HEAD（1cbbb21）と lagent の HEAD（414e0fe）のコードで確かめた。入れ替えの後の書き込みとリンクの名前の 2 つは、nagent v0.3.2 のリリース前の検証と、その直しへの自動のレビューから来た。nagent で測り、同じコードで確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [gem-agent-own-places-writable.md](gem-agent-own-places-writable.ja.md) | [nlink-jp/gem-agent#11](https://github.com/nlink-jp/gem-agent/issues/11) | Under auto-approval, a session whose project contains ~/.config/gem-agent can rewrite gem-agent's own configuration and state |
| [lagent-own-places-writable.md](lagent-own-places-writable.ja.md) | [nlink-jp/lagent#10](https://github.com/nlink-jp/lagent/issues/10) | Under auto-approval, a session whose project contains ~/.config/lagent can rewrite lagent's own configuration and state |
| [gem-agent-write-after-swap.md](gem-agent-write-after-swap.ja.md) | [nlink-jp/gem-agent#10](https://github.com/nlink-jp/gem-agent/issues/10) | A file write judged as an ordinary project file can land in .git/hooks or .claude when a directory on the way is swapped for a link before it runs |
| [lagent-write-after-swap.md](lagent-write-after-swap.ja.md) | [nlink-jp/lagent#9](https://github.com/nlink-jp/lagent/issues/9) | A file write judged as an ordinary project file can land in .git/hooks or .claude when a directory on the way is swapped for a link before it runs |
| [gem-agent-link-name-judged-by-target.md](gem-agent-link-name-judged-by-target.ja.md) | [nlink-jp/gem-agent#12](https://github.com/nlink-jp/gem-agent/issues/12) | Under auto-approval, an AGENTS.md (or .claude file) kept as a link to an ordinary project file can be rewritten without asking |
| [lagent-link-name-judged-by-target.md](lagent-link-name-judged-by-target.ja.md) | [nlink-jp/lagent#11](https://github.com/nlink-jp/lagent/issues/11) | Under auto-approval, an AGENTS.md (or .claude file) kept as a link to an ordinary project file can be rewritten without asking |

文面は英語にした。公開リポで、第三者の利用者も読むためである。提出した英語の文面が原本で、[英語版の一覧](../../../en/work/issues/README.md)から開ける。ここからリンクしている各文案は、その日本語訳。
