# ADR-0001: gem-agent と lagent を出発点にし、出典をコミットで固定する

| Field | Value |
|-------|-------|
| Status | **Accepted** |
| Date | 2026-11-30 |
| Binds | nagent |
| Decision makers | nlink-jp maintainers |
| Triggered by | 承認された RFP と設計（docs/ja/nagent-rfp.ja.md・architecture.ja.md・design.ja.md）。nagent は gem-agent と lagent を 1 つの上位互換のランタイムに統合する。両者との関係を決めるまで、最初のコードを持ってこられない |

## Context

nagent は、いまの gem-agent（Vertex AI Gemini）と lagent（OpenAI 互換の API で動くローカル LLM）ができることを 1 つのランタイムで行い、そのうえに常駐するデジタルワーカーを足す（RFP §1）。2 つのランタイムは設計とコードの大半を共有している。lagent のパッケージは、出典のコミットを記録しながら gem-agent から移されたものである（lagent ADR-0001）。それ以来、片方で直したものは、手で移さなければもう片方に届かなかった。lagent は、出力の上限で資格情報の注記が消える問題を 2026-09-13 に e6e8f47 で直したが、gem-agent には届いていない。

企画の段で、3 つの形を比べた（RFP の Discussion Log）。

1. **両者が取り込む共有ライブラリ**（agentkit）。取り下げた。ライブラリの版を上げないランタイムには修正が届かず、同じ失敗が場所を変えて残るためである。
2. **gem-agent v1.0.0 と lagent v1.0.0 の一体開発**。見送った。中身が別物になるので、旧い名前を名乗る意味が薄い。
3. **両者から最初のコードを移す、1 つのモジュールの新しいプロダクト**。

## Decision

nagent は新しいリポジトリで、1 つの Go モジュールである。gem-agent と lagent は**出発点であり、上流ではない**。

- 出典は、設計が測ったコミットに固定する。gem-agent は **97eb24f**（v0.110.1）、lagent は **8c9ad65**。
- 土台は gem-agent である。2 つの挙動が違うところは、gem-agent の挙動を残す（利用者の判断、2026-11-29・2026-11-30）。例外は設計が名指したものに限る。lagent にしか無い機能、lagent が実測で足したモデルに見せる文の改善、読み比べで見つかった不具合、バックエンドそのものが求めるもの、である（詳細設計 §5）。
- 持ってきたパッケージは、doc コメントに出典のリポとコミットを書く。他のリポの ADR は、リポの名前を付けて参照する（「gem-agent ADR-0073」）。これを強制する lagent の archtest（TestADRCitationsResolve）も一緒に持ってくる（詳細設計 §7 の 8）。
- gem-agent と lagent のその後の変更を、自動では追わない。nagent を作っているあいだに両者で直された安全の修正は、`docs/ja/work/upstream-fixes.ja.md` で、入れたか入れなかったかを 1 件ずつ記録する（開発計画「依存」）。

## Consequences

- 共有のコードは `internal/` に置く。安全の修正は、1 回のコミットと 1 回のリリースで、どのバックエンドにも届く。
- 旧 2 本は、自分のリポジトリ、記録、リリースを持ち続ける。アーカイブ、記録の改訂（gem-agent の「1 つのバイナリに 1 つのバックエンド」、lagent ADR-0001）、不具合の修正は、それぞれの仕事である（ADR-025）。nagent は、利用者が文面を確かめた issue を出すだけにする。
- gem-agent と lagent がアーカイブされるまでは、基準のコミットのあとで、どちらかに修正が入ることがある。upstream-fixes の一覧は、そうした修正を 2 度目に失わないためのものである。

## Alternatives considered

- **共有ライブラリ（agentkit）**：上に書いた、版の上げ忘れの経路のため取り下げた。
- **両ランタイムの v1.0.0**：上に書いた、名前の理由で見送った。
- **gem-agent を上流として追う**：退けた。nagent の挙動は設計で意図して分かれる（バックエンドのプロファイル、統合の裁定）。gem-agent のその後の変更を取り込むには、1 件ずつ裁定をやり直すことになる。追うことのうち大事なのは安全の修正を取り込むことで、その一覧があれば足りる。

## References

- RFP：`docs/ja/nagent-rfp.ja.md`
- 設計：`docs/ja/architecture.ja.md`・`docs/ja/design.ja.md`・`docs/ja/development-plan.ja.md`
- lagent ADR-0001（lagent と gem-agent の関係を、同じ形で決めたもの）
