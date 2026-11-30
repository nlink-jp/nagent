**タイトル:** ランタイムが auto_compact を切ったあとも、/settings がその値を設定によるものと示す

**リポジトリ:** nlink-jp/gem-agent（97eb24f で見つけた。0b5de93 でもまだ残っている。以下の行番号は 0b5de93 のもの）

> 提出した英語の原文（[gem-agent-settings-autocompact-source.md](../../../en/work/issues/gem-agent-settings-autocompact-source.md)）の日本語訳。原本は英語。

## 何が起きるか

圧縮の失敗が続くと、ランタイムは自動圧縮を切る（`giveUpAutoCompact`、`internal/agent/compact.go:262`）。すると `/settings` の `agent.auto_compact` の行は `false` を示す。だが出どころの列は、設定の値をどこから得たか（`config.toml` や `default` など）を挙げたままだ（`cmd/settings.go:247-248`）。この行は、設定が `false` と言っているかのように読める。ファイルは `true` と言っているか、何も言っていないのに、である。

この行は出どころを `settingSource` から取る。これが知っているのは、パネル自身の編集（`sessionEdits`）だけだ。`agent.auto_approve`・`agent.read_only`・`agent.read_only_auto` の行は、代わりに `liveSource` を使う（`cmd/settings.go:245`、`256`、`259`）。`liveSource` は、今の値と、パネルが起動時に読んだ値（`startValues`）を比べ、違えば `session` と答える。

## 意図したものに見えない理由

`startValues` のコメント（`cmd/settings.go:60-66`）は、上限について同じ誤りを書いている。パネルの外で動いた値が、起動時の出どころで示されていた。"a live "true" attributed to a config.toml that says false"（false と書いた config.toml のせいにされた、今の "true"）である。その直しが `liveSource` だった。だが `agent.auto_compact` もランタイムが動かせる値なのに、`settingSource` のまま残された。

gem-agent から移した lagent は、この場合を `TestSettingsCompactionRows`（lagent 8c9ad65 の `cmd/settings_test.go:379-388`）で固定している。ランタイムが切ったときは `session` と読める。

## お願い

`agent.auto_compact` を上限の行と同じに扱ってほしい。その値を `startValues` に記録し、行の出どころを `liveSource` から取る。パネルではなくランタイムで自動圧縮を切るテストで固定できる。行が `false` を、出どころ `session` で示すことを確かめる。
