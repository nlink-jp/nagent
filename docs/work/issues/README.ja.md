# 旧 2 本への issue の文案

> 状態: 文案（まだ出していない）。出すのは、利用者が文面を確かめてから（詳細設計 §8、利用者の判断「issue だけ出す」2026-11-30）
> 見つけた経緯: nagent の Phase 1 の裁定表（付録）を作る読み比べで見つかった。2026-11-30 に、私がコードで確かめた

| ファイル | 出す先 | 題 |
|---|---|---|
| [lagent-argserror.md](lagent-argserror.md) | nlink-jp/lagent | ArgsError is set by the OpenAI client but never read, so a tool runs with nil arguments |
| [gem-agent-footer-cap.md](gem-agent-footer-cap.md) | nlink-jp/gem-agent | search_files / list_tree lose the credential-skip footer when the output cap is hit |
| [gem-agent-autocompact-restart.md](gem-agent-autocompact-restart.md) | nlink-jp/gem-agent | Auto-compaction switched off after repeated failures stays off after /clear and in new sessions |

文面は英語にした。公開リポで、第三者の利用者も読むためである。
