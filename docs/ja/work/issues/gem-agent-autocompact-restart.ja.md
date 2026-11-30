**タイトル:** 失敗が続いて切られた自動圧縮が、/clear のあとも新しいセッションでも切れたままになる

**リポジトリ:** nlink-jp/gem-agent（97eb24f で見つけた）

> 提出した英語の原文（[gem-agent-autocompact-restart.md](../../../en/work/issues/gem-agent-autocompact-restart.md)）の日本語訳。原本は英語。

## 何が起きるか

圧縮が `maxCompactFailures` 回続けて失敗すると、`maybeAutoCompact` が `SetAutoCompact(false)` で自動圧縮を切る（`internal/agent/compact.go:256`）。`/clear`（`Reset`）でも新しいセッション（`Restart`）でも、これは入に戻らない。`Restart` は失敗の数を消す（`internal/agent/agent.go:477`）が、切った状態は残す。`Reset` はどちらも残す。それ以後、運用者が新しく始めたセッションは自動圧縮なしで動く。設定のほうは、今も入と言っている。

## 意図したものに見えない理由

`Restart` のコメント（`internal/agent/agent.go:459-470`、レビューの 4 回目）は、終わるセッションに属するものは捨てると言い、その例に "the compaction failure count and its one-time warning"（圧縮の失敗の数と、1 回だけの警告）を挙げる。数は捨てるが、その失敗が切ったスイッチは新しいセッションに持ち越す。これはコメントと食い違う。gem-agent から移した lagent は、`/clear` と新しいセッションで設定の値に戻し（`internal/agent/agent.go:466`）、数も消す。これを `TestAutoCompactGivesUpAfterRepeatedFailures`（`internal/agent/compact_test.go:435`）で固定している。

## お願い

ADR-0006 が、プロセスが終わるまでスイッチを切ったままにするつもりかを確かめてほしい。そうでないなら、lagent と同じく、`/clear` のときと新しいセッションを始めるときに `[agent].auto_compact` に戻し、失敗の数を消してほしい。
