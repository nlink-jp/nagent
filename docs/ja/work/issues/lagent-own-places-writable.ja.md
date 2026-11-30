> 英語の文面（[lagent-own-places-writable.md](../../../en/work/issues/lagent-own-places-writable.md)）が原本で、これはその日本語訳。

**題:** 自動承認のもとで、~/.config/lagent を含むプロジェクトのセッションが、lagent 自身の設定と状態を書き換えられる

**リポジトリ:** nlink-jp/lagent（414e0fe で見つけた）

## 起きること

対話のセッションのプロジェクトのディレクトリは `broadRoot`（`cmd/trust.go:23`）でしか判定されない。これは `/`・ホーム・ホームの祖先を断るだけで、lagent の設定のディレクトリ（`~/.config/lagent`）と状態のディレクトリ（`~/.local/state/lagent`）とは比べない。`RefuseRoot`（`internal/sandbox/roots.go`）は両方を知っているが、`--add-dir`・`/add-dir`・`request_directory` で足したディレクトリしか判定しない。

そのため、lagent を `~/.config`（よくある dotfiles のリポジトリ）、`~/.config/lagent` そのもの、`~/.local` で動かすと、lagent 自身の場所がプロジェクトの中に入る：

- 書き込みのレーンのプロファイルは、プロジェクト全体を許す（`LaneProfile`、`internal/sandbox/lane.go`）。`PersistentFiles` が名指すのは `AGENTS.md`・`.mcp.json` などのプロジェクトのファイルで、全体の設定は入らない。書き込みのレーンのシェルのコマンドが `config.toml` を書き換えられる。
- `risk.Classify` は、`lagent/config.toml` への `write_file`・`edit_file` を、プロジェクトの中の普通の編集（Safe）と判定する。`persistentTarget` はプロジェクトからの相対の名前しか見ないため。自動承認のもとでは尋ねずに動く。

通常の対話では、こうした書き込みは今も毎回尋ねられ、そこで起動して承認するのは運用者の選択である。抜けは、自動承認（`--auto`）と、a・p で道具を許したあとにある。そのとき、これらの書き込みは尋ねずに動く。プロジェクトの `AGENTS.md`・`.mcp.json` は、まさにこの理由で、自動承認でも OperatorOnly である（`internal/risk/risk.go` の `persistentTarget` が引く ADR-0072 の規則）。プロジェクトが全体の設定と状態のディレクトリを含むとき、それらだけがこの規則から抜けている。

全体の `config.toml` には、次の起動でサンドボックスの外で動く hook と MCP サーバーのコマンドがある。状態のディレクトリには、後のセッションが読むメモリと会話の記録がある。モデルを操るページやファイルが、次のセッションでサンドボックスの外で動く hook や MCP のコマンドを植えられる。

コードを読んで確かめた。nagent は同じコードを持ち、直す前は、そのようなプロジェクトで書き込みのレーンのコマンドが設定を書けた（プロジェクトに hard link を作って、そこから書くこともできた）。

## お願い

設定のディレクトリ、状態のディレクトリ、使っている設定ファイルを、プロジェクトが何を含んでも「守る場所」として扱ってほしい。書き込みと読み取りのレーンでその下への書き込みを断り（`subpath` の deny と、書けるディレクトリの中にある祖先ごとの `literal` の deny。親を動かして戻すことを防ぐ）、セッション自身の作業ディレクトリが状態のディレクトリの中にあれば再び許し、そこへのファイルの道具の書き込みを OperatorOnly にする。macOS では、そうすると、まだ無い場所の大文字小文字の違う作成と、その中のファイルへの hard link もカーネルが断る（nagent で測った）。nagent はこれを詳細設計 §12.7（G1）として行った。
