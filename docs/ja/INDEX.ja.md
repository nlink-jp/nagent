# nagent の文書

## 企画と設計

- [RFP](nagent-rfp.ja.md) — 正本の仕様
- [アーキテクチャ](architecture.ja.md) — 部品とその約束、判断
- [詳細設計](design.ja.md) — 設定とバックエンド、import、裁定表、テレメトリ、試験
- [開発計画](development-plan.ja.md) — 各段と完了の条件

日本語だけの作業資料（機能の対応表、裁定表、検証の記録、issue の文案）は [`../work/`](../work/appendix/coverage-table.ja.md) にあり、この対の文書には含めない。

## 取扱説明書

- [`manual.ja.md`](manual.ja.md) — 利用者が最初から順に読める 1 冊:
  導入、最初のセッション、画面と操作、添付、承認、承認と安全のつり合い、
  セッション、プロジェクト外のディレクトリ、単発実行、指示ファイルと信用、
  MCP・スキル・フック、設定リファレンス、監査ログ、安全の仕組みと限界、
  付録（コマンド・ツール・ファイル・環境変数・困ったとき・用語集）。
  操作者に見える挙動が変わったら、同じコミットで更新する。

## Reference（現状）

現在の挙動。evergreen でコードに追随して in-place 更新する。

機能分冊（README はここへリンクする。1 ドメイン 1 ファイル）:

- [`reference/interface.ja.md`](reference/interface.ja.md) — TUI・素の
  REPL・単発実行・キー・スラッシュコマンド・補完・`/settings`・
  テーマと UI 言語
- [`reference/tools.ja.md`](reference/tools.ja.md) — 全組み込みツールと
  背後の設計判断
- [`reference/attachments.ja.md`](reference/attachments.ja.md) —
  @ 参照: ファイル・画像・文書・音声/動画・GCS 経路
- [`reference/approval.ja.md`](reference/approval.ja.md) — MITL
  ゲート・自動承認・ツール別ポリシー・sandbox・起動時安全機構・
  非信頼コンテンツの隔離
- [`reference/sessions.ja.md`](reference/sessions.ja.md) — トランス
  クリプト・resume・状態配置・圧縮・`/usage`・エージェントメモリ
- [`reference/integration.ja.md`](reference/integration.ja.md) —
  プロジェクト指示ファイル・MCP サーバー・スキル
- [`reference/configuration.ja.md`](reference/configuration.ja.md) —
  導入・設定ファイル・優先順位・フラグ・テレメトリ・コンテンツ
  フィルタ・エンドポイント

プロジェクト参照:

- [`reference/architecture.ja.md`](reference/architecture.ja.md) —
  パッケージ構成、ターンループ、2 つの封じ込め境界、永続化、失敗時挙動の一覧

## アーキテクチャの決定の記録

- [`ADR-0001`](adr/0001-gem-agent-and-lagent-are-the-starting-points.ja.md) — gem-agent と lagent を出発点にし、出典をコミットで固定する（**Accepted**）
