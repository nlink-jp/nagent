**タイトル:** 出力の上限に当たると、search_files / list_tree が資格情報を飛ばしたことのフッターを失う

**リポジトリ:** nlink-jp/gem-agent（97eb24f で見つけた）

> 提出した英語の原文（[gem-agent-footer-cap.md](../../../en/work/issues/gem-agent-footer-cap.md)）の日本語訳。原本は英語。

## 何が起きるか

`search_files` と `list_tree` は、本文にフッターを足してから、結果の全体を `OutputCap`（20,000 バイト）で切る（`internal/tools/nav.go:279` と `:522`）。フッターには、一致の要約、切った行、無視したものの数、資格情報を飛ばした行が載る。表示を 200 行に抑えた検索や、800 項目に抑えた木でも、上限を越えうる。そのとき切られるのはフッターのほうだ。モデルは切られた結果を完全なものとして読み、"credential files: N skipped" を失う。これは ADR-0085 §2 が防ぐためにある取りこぼし（偽陰性）そのものだ。

## 根拠

これらのツールを gem-agent から移した lagent は、同じ欠陥を 2026-09-13 に見つけ、e6e8f47 で直した（"fix(tools): the footers of search_files and list_tree ride after the output cap"、独立したレビューで見つかった）。この直しは gem-agent に戻されていない。どちらのリポも `OutputCap = 20_000` だ。

## 提案する変更

lagent の e6e8f47 を移す。本文だけを切り、そのあとにフッターを足す（`read_file` が窓の注記ですでに使っている形）。資格情報の数に並ぶ名前を並べ替え、実行のたびにフッターが同じに読めるようにする。テストの `TestFootersSurviveTheOutputCap` も移す。これは 60 ファイルの検索と 18×50 項目の木を上限の先まで作り、どちらもフッターを保つことを確かめる。
