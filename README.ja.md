# nagent

macOS で動くエージェントランタイム。Vertex AI Gemini と、OpenAI 互換の API で動くローカル LLM の両方を、1 つのコマンドで扱う。gem-agent と lagent がしていることを 1 つにまとめたもので、カーネルが強制するサンドボックスの中で、監査できるエージェントのループ（読む・編集する・シェル・MCP・承認）を動かす。承認の梯子には、リスクを評価するモデルの段がある。

設計は [docs/ja/INDEX.ja.md](docs/ja/INDEX.ja.md) にある。

## バックエンド

`~/.config/nagent/config.toml` の `[backend.<name>]` のプロファイルが、つなぐ先のサーバを名指す。Vertex AI Gemini なら `kind = "vertex"`、OpenAI 互換のサーバ（LM Studio、mlx-serve、Ollama）なら `kind = "openai"`。用途（`[model.main]`・`[model.risk]`・`[model.summary]`・`[model.librarian]`）は、それぞれどれか 1 つで動く。[操作の手引きの 15.2〜15.3](docs/ja/manual.ja.md#152-backendname--接続先) と[設定のリファレンス](docs/ja/reference/configuration.ja.md#openai-互換のプロファイル)を参照。

kind=openai のプロファイルでは、`web_search` と `web_fetch` は登録しない（MCP サーバで補える）。PDF・音声・動画はモデルに渡せない。サーバが文脈の窓を答えなければ、窓は不明のままにする。

**設定ファイルに書いた API キーは、read レーンから読める。** 設定のディレクトリは、サンドボックスの read レーンのコマンドから読めるままなので、そこに書いた `[backend.<name>].api_key` は `cat` で読める。秘密にしたいキーは `NAGENT_API_KEY` で渡すこと。nagent はこれを読むが、子プロセスには渡さない。

## ビルド

```bash
make build
```

バイナリは `dist/nagent` に書かれる。`make check` は、vet、lint、テスト、文書の検査、リリースの門の自己試験を走らせる。

## 対応するプラットフォーム

Apple シリコン（arm64）の macOS だけ。サンドボックスは `sandbox-exec`（Seatbelt）で組み立てる。

## ライセンス

MIT — [LICENSE](LICENSE) を参照。
