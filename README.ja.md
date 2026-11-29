# nagent

macOS で動くエージェントランタイム。Vertex AI Gemini と、OpenAI 互換の API で動くローカル LLM の両方を、1 つのコマンドで扱う。gem-agent と lagent がしていることを 1 つにまとめたもので、カーネルが強制するサンドボックスの中で、監査できるエージェントのループ（読む・編集する・シェル・MCP・承認）を動かす。承認の梯子には、リスクを評価するモデルの段がある。

設計は [docs/ja/INDEX.ja.md](docs/ja/INDEX.ja.md) にある。

## ビルド

```bash
make build
```

バイナリは `dist/nagent` に書かれる。`make check` は、vet、lint、テスト、文書の検査、リリースの門の自己試験を走らせる。

## 対応するプラットフォーム

Apple シリコン（arm64）の macOS だけ。サンドボックスは `sandbox-exec`（Seatbelt）で組み立てる。

## ライセンス

MIT — [LICENSE](LICENSE) を参照。
