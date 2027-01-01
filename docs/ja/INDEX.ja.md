# nagent の文書

## 企画と設計

- [RFP](nagent-rfp.ja.md) — 仕様の正本
- [アーキテクチャ](architecture.ja.md) — 部品とその約束、判断
- [詳細設計](design.ja.md) — 設定とバックエンド、import、裁定表、テレメトリ、試験
- [開発計画](development-plan.ja.md) — 各段と完了の条件

作業資料（日本語が記録の原本。issue の文案は、提出した英語が原本）:

- [機能の対応表](work/appendix/coverage-table.ja.md)、[裁定表 agent・session・llm](work/appendix/settlement-agent-session-llm.ja.md)、[裁定表 tools・config・画面・cmd](work/appendix/settlement-tools-config-ui.ja.md)
- [テストの照合](work/test-reconciliation.ja.md)、[旧 2 本の修正の取り込み](work/upstream-fixes.ja.md)
- 検証の記録:
  - [agentkit](work/appendix/verification-agentkit-2026-11-29.ja.md)
  - [設計](work/appendix/verification-design-2026-11-30.ja.md)、[実装](work/verification-implementation-2026-11-30.ja.md)
  - [Phase 3 段 1 の設計](work/verification-phase3-step1-design-2026-11-30.ja.md)、[Phase 3 段 1 の実装](work/verification-phase3-step1-implementation-2026-11-30.ja.md)
  - [Phase 3 段 2 の設計](work/verification-phase3-step2-design-2026-11-30.ja.md)、[Phase 3 段 2 の実装](work/verification-phase3-step2-implementation-2026-11-30.ja.md)
  - [Phase 3 段 2b の設計](work/verification-phase3-step2b-design-2026-11-30.ja.md)
  - [v0.3.2](work/verification-v0.3.2-2026-12-01.ja.md)、[v0.3.3](work/verification-v0.3.3-2026-12-01.ja.md)
- [Phase 3 段 1 の実機の測定](work/measurements-phase3-step1.ja.md)
- [Phase 3 段 2 の実機の測定](work/measurements-phase3-step2.ja.md)
- [issue の文案](work/issues/README.ja.md)

## 取扱説明書

- [`manual.ja.md`](manual.ja.md) — 利用者が最初から順に読める 1 冊:
  導入、最初のセッション、画面と操作、添付、承認、承認の手間と安全のバランス、
  セッション、プロジェクト外のディレクトリ、単発実行、指示ファイルと信頼、
  MCP・スキル・フック、設定リファレンス、監査ログ、安全の仕組みと限界、
  自律実行の運用、付録（コマンド・ツール・ファイル・環境変数・困ったとき・用語集）。
  利用者に見える挙動が変わったら、同じコミットで更新する。
- [`migrating-to-v0.12.ja.md`](migrating-to-v0.12.ja.md) — v0.11 から v0.12 へ移る人が
  上から順に進める 1 枚の文書: 変わったこと、始める前に確認すること、手順、これまでのやり方の
  置き換え、表示される文とその対処、元に戻す方法。

## Reference（現状）

現在の挙動を書いた文書。コードが変わるたびに、同じファイルを更新する。

機能ごとの文書（README はここへリンクする。1 分野 1 ファイル）:

- [`reference/interface.ja.md`](reference/interface.ja.md) — TUI・プレーン
  REPL・単発実行・キー・スラッシュコマンド・補完・`/settings`・
  テーマと UI 言語
- [`reference/tools.ja.md`](reference/tools.ja.md) — すべての組み込みツールと、
  その設計判断
- [`reference/attachments.ja.md`](reference/attachments.ja.md) —
  @ 参照: ファイル・画像・文書・音声/動画・GCS 経由の添付
- [`reference/approval.ja.md`](reference/approval.ja.md) — MITL
  ゲート・自動承認・ツール別ポリシー・サンドボックス・起動時の安全機構・
  信頼できないコンテンツの隔離
- [`reference/sessions.ja.md`](reference/sessions.ja.md) — transcript・
  resume・状態ファイルの配置・圧縮・`/usage`・エージェントメモリ
- [`reference/integration.ja.md`](reference/integration.ja.md) —
  プロジェクト指示ファイル・MCP サーバー・スキル
- [`reference/configuration.ja.md`](reference/configuration.ja.md) —
  導入・設定ファイル・優先順位・フラグ・テレメトリ・コンテンツ
  フィルタ・エンドポイント
- [`reference/worker.ja.md`](reference/worker.ja.md) — 自律実行：
  worker と launchd・手順書セット・子プロセスの実行・台帳・取り込み時の評価・
  手順書の確認・予算・ブレーカー・通知・テレメトリ・ファイル・保護の仕組みと限界
- [`reference/worker-json.ja.md`](reference/worker-json.ja.md) — worker の
  状態をプログラムから読む：版の付いた JSON の応答、状況を表すコード、
  表示した内容をそのまま承認する方法

プロジェクト参照:

- [`reference/architecture.ja.md`](reference/architecture.ja.md) —
  パッケージ構成、ターンループ、2 つの隔離の境界、永続化、失敗したときの挙動の一覧

## アーキテクチャの決定の記録

- [`ADR-0001`](adr/0001-gem-agent-and-lagent-are-the-starting-points.ja.md) — gem-agent と lagent を出発点にし、出典をコミットで固定する（**Accepted**）
- [`ADR-0002`](adr/0002-the-worker-keeps-its-own-clock.ja.md) — worker は時刻を自分で決め、launchd には常駐だけを任せる（**Accepted**）
- [`ADR-0003`](adr/0003-declared-tools-are-the-childs-tool-set.ja.md) — 手順書が宣言したツールは子プロセスのツールの集合そのものにし、承認の判定手順は飛ばさない（**Accepted**）
- [`ADR-0004`](adr/0004-a-notice-turn-carries-no-operator-instruction.ja.md) — 通知で始まったターンでは、通知の中身を利用者の指示として扱わない（**Accepted**）
- [`ADR-0005`](adr/0005-the-two-risk-judgments-start-together.ja.md) — リスク評価の 2 回の判定は同時に始め、両方の結果を合わせて決める（**Accepted**）
- [`ADR-0006`](adr/0006-a-session-title-is-outside-text.ja.md) — セッションのタイトルは外から来た文として扱い、ウィンドウのタイトルは、空のタイトルを設定してから復元する（**Accepted**）
- [`ADR-0007`](adr/0007-a-call-from-outside-is-a-signal-the-worker-judges.ja.md) — 外部からの呼び出しは中身の無い合図で、受けるかは worker が決める。ADR-0002 を部分的に改める（**Accepted**）
- [`ADR-0008`](adr/0008-a-call-from-outside-can-carry-declared-inputs-as-data.ja.md) — 外部からの呼び出しは、宣言した入力をデータとして運べる。入力のある呼び出しについて ADR-0007 を改める（**Accepted**）
- [`ADR-0009`](adr/0009-a-conversation-moves-to-another-model-once-its-new-destinations-are-confirmed.ja.md) — 会話は、新しい送信先を確認したうえで、別のモデルに引き継げる。会話をモデルに固定する gem-agent ADR-0005 の決まりを、nagent について改める（**Accepted**）
- [`ADR-0010`](adr/0010-the-worker-answers-programs-in-a-versioned-json-form.ja.md) — worker は、版の付いた JSON でほかのプログラムに応答する。互換性を約束するのは `--json` の形式だけで、状態ディレクトリと文章の出力は約束しない（**Accepted**）
