# nagent

macOS で動くエージェントランタイム。Vertex AI Gemini と、OpenAI 互換の API で動くローカル LLM の両方を、1 つのコマンドで扱う。gem-agent と lagent がしていることを 1 つにまとめたもので、カーネルが強制するサンドボックスの中で、監査できるエージェントのループ（読む・編集する・シェル・MCP・承認）を動かす。承認の梯子には、リスクを評価するモデルの段がある。

設計は [docs/ja/INDEX.ja.md](docs/ja/INDEX.ja.md) にある。

## バックエンド

`~/.config/nagent/config.toml` の `[backend.<name>]` のプロファイルが、つなぐ先のサーバを名指す。Vertex AI Gemini なら `kind = "vertex"`、OpenAI 互換のサーバ（LM Studio、mlx-serve、Ollama）なら `kind = "openai"`。用途（`[model.main]`・`[model.risk]`・`[model.summary]`・`[model.librarian]`）は、それぞれどれか 1 つで動く。[操作の手引きの 15.2〜15.3](docs/ja/manual.ja.md#152-backendname--接続先) と[設定のリファレンス](docs/ja/reference/configuration.ja.md#openai-互換のプロファイル)を参照。

kind=openai のプロファイルでは、`web_search` と `web_fetch` は登録しない（MCP サーバで補える）。PDF・音声・動画はモデルに渡せない。サーバが文脈の窓を答えなければ、窓は不明のままにする。

**音声と動画を GCS のバケットで中継するとき。** vertex のプロファイルに `bucket` を書いたら、nagent を動かす資格情報に、バケットへの `roles/storage.objectCreator` と `roles/storage.objectViewer`（オブジェクトを作り、あるかを確かめる。消すことも上書きすることもしない）、プロジェクトへの `roles/serviceusage.serviceUsageConsumer` を、`roles/aiplatform.user` と並べて付ける。ストレージの呼び出しが、設定のプロジェクトを課金先に名指すためである。オブジェクトは Vertex が自分のサービスエージェントで読むので、同じプロジェクトのバケットなら追加は要らない。これらのロールだけを持つサービスアカウントで実測した。別のプロジェクトのバケットは測っていない。

**設定ファイルに書いた API キーは、read レーンから読める。** 設定のディレクトリは、サンドボックスの read レーンのコマンドから読めるままなので、そこに書いた `[backend.<name>].api_key` は `cat` で読める。秘密にしたいキーは `NAGENT_API_KEY` で渡すこと。nagent はこれを読むが、子プロセスには渡さない。

## MCP サーバーが多いとき

MCP サーバーが多いときは、`[mcp].advertise = "on-request"` にすると、そのツールをモデルへの宣言に入れない。system プロンプトはサーバーを挙げ、プリロードしたツールの書式を見せる。それ以外は、課題に要るときにモデルがロードし（`find_tools` は司書のモデルに尋ね、`mcp_load` はサーバーを名指す）、MCP のツールはすべて `mcp_call` で呼ぶ。宣言はセッションの間変わらないので、ロードしてもプロンプトキャッシュは捨てられない。承認・リスク評価・フック・記録は、本物のサーバーとツールを見る。メインがローカルのモデルなら、既定の `"all"` のままにする。[操作の手引きの 12.5](docs/ja/manual.ja.md#125-ツールが多いとき) を参照。

## 監査ログ

nagent は既定で、この機械に監査ログを書く。出来事（セッション、ツールの呼び出しとその結果、承認の判定、トークンの使用）ごとに 1 行の JSON を、`~/.local/state/nagent/telemetry/YYYY-MM-DD.jsonl` に書く。依頼の文、答え、ファイルの中身、思考は書かないが、**ツールの呼び出しの詳細と申告された目的は 300 文字まで書く。シェルコマンドなら、そのコマンド行が残る。** ディレクトリは本人だけが読める（0700、ファイルは 0600）。30 日より古いファイルは起動のときに消す。`[telemetry.local]` の `enabled = false` で止まる。`[telemetry.otlp]` と `[telemetry.cloud_logging]` で、同じ出来事を外にも送れる。[操作の手引きの 16 章](docs/ja/manual.ja.md#16-監査ログ)を参照。

## 常駐の worker

```bash
nagent worker install
```

で nagent を launchd に登録すると、ログインしているあいだ、裏で動き続ける。`nagent worker status`・`pause`・`resume`・`stop` で、どの状態からでも操作でき、`uninstall` で外す。worker は予定を自分で持ち、眠っていたあいだや止めていたあいだに逃したものを記録する。動かすのは、手順書セット（`~/.config/nagent/runbooks`、または設定の `[worker].runbooks` が名指すもの）の手順書である。発見の手順書は時刻で、アイドルの手順書はほかにすることが無いときに、タスクの手順書は台帳のタスクごとに、子のプロセスで 1 つずつ動かし、タスクは 1 件ごとに新しいプロセスで動かす。手順書は何をしてよいかを宣言し（`read_project`・`run_read_commands` のような決まった言葉か、道具ごとに）、子はそれ以外の道具を持たない。それでも書き込みと MCP の呼び出しは毎回承認の梯子を通り、人に尋ねる段に上がったものは、誰もいないので断る。発見したタスクは、動く前に 5 つの評価器が審査する。評価器は観点（注入・手順書の範囲・持ち出し・取り返しのつかなさ・出どころ）ごとに 1 つで、受け取る手順書の risk のモデルで判定し、1 つでも拒否すれば却下する。その後にあなたの審査を挟むことも（`[intake] operator_review`）、却下を覆すこともできる（`nagent worker ledger approve --overrule`、またはセッションの `/ledger`）。子がしたモデルの呼び出しはすべて数え、1 回の実行は `tokens_per_run` で止まり、その日の `daily_tokens` を越えては何も起こさず、タスクはその日の残りが 1 回分あるときだけ起こす（1 回分が 1 日の上限より大きいタスクの手順書は、決して始まらないので警告する）。1 本の手順書が 3 回続けて失敗すると、worker は `nagent worker resume` まで止まる。止めたことと覆せる拒否は、通知センターと、名指せばあなたのコマンドで知らせる。端末で動くセッションで仕事を頼むと、モデルが手順書を下書きし、nagent はそれを平易に書き出して、あなたが「保存する」と答えたときだけ保存する（以前の版も残す）。手順書は、`[models.<組>.<用途>]` と書いたモデルの組を名指して（`model_set`）、セッションとは別のモデル（たとえばローカルのサーバ）で動かせる。データの行き先も承認するものに含まれ、その後で組が別の行き先に変わった実行は仕事を始めない。時刻や状態で動く手順書は、あなたが最後に確かめた形 — 保存したか、手で書き換えた後や権限・送り先が変わった後に `/runbook confirm` で確かめた形 — でだけ動く。`/runbook`・`/ledger` と TUI の `/worker` の画面で、手順書セット・台帳・worker を扱える。誰も答えない許可の確認は worker を止めてしまうので、`install` は、worker が使うディレクトリへの許可を、あなたがいるあいだに macOS に尋ねる。launchd の下には `NAGENT_API_KEY` が無い。OpenAI 互換のサーバのキーは、`~/.config/nagent/keys/` の下の 0600 のファイルに置き、`api_key_file` で名指す。手順は[操作の手引きの 18 章](docs/ja/manual.ja.md#18-自律実行を運用する)、`[worker]` の表は [15.13](docs/ja/manual.ja.md#1513-worker--常駐の-worker)、すべてのキー・状態・上限は[自律実行のリファレンス](docs/ja/reference/worker.ja.md)を参照。

### 手順書ごとに要る権限

worker の子が MCP でできることは、その MCP サーバーの資格情報が許すことそのものである。nagent はそれ以上に絞れない。手順書ごとに、その仕事に要るものだけを渡す。

- **仕事の種類ごとに 1 つのトークン。** issue にラベルを付ける手順書には、そのリポジトリの issue の読み書きだけができるトークン。
- **読むサーバーと書くサーバーを分ける。** 同じ MCP サーバーを資格情報を変えて 2 つ登録する（たとえば読むだけのトークンの `github-read` と、ラベルを付けるトークンの `github-write`）。発見の手順書には `mcp__github-read__…` の関数だけを、タスクの手順書には `mcp__github-write__…` の関数を書く。発見の手順書は読み取り専用で動くが、MCP の呼び出しはサンドボックスの外なので、書かせないのはトークンである。
- **できるだけサーバー全体ではなく関数を名指す。** `mcp__<server>__*` は、そのサーバーのすべてを手順書に渡す（発見の手順書では使えない）。
- 手順書セットのディレクトリや nagent の設定を書ける資格情報を、**決して** MCP サーバーに渡さない。手順書は worker の唯一の指示である。

モデルは、どのセッションからも、手順書セット・nagent の設定・状態を自分だけでは書けない。それらを含むディレクトリで始めたセッションでも、自動承認でも同じで、サンドボックスが `read`・`write` レーンからの書き込みを断り、ファイルを書くツールは `AGENTS.md` と同じく毎回あなたに尋ねる。例外は、状態のディレクトリの中にあって書けるままの、そのセッション自身の作業ディレクトリと、それらの場所の 2 段以上奥（設定のディレクトリの `skills` は 3 段以上奥）にあるリンクで、後者の先は守られず、書ける（[説明書 6.4](docs/ja/manual.ja.md#64-シェルコマンドの-3-つのレーン)）。MCP サーバーはサンドボックスの外で動くので、その資格情報が要になる。gem-agent と lagent は `~/.config/nagent` と nagent の状態をそれぞれのモデルから守るが、別の場所に置いた手順書セットは守らない。nagent は、それらの場所を自分のモデルから守らない（[設計 §12.7](docs/ja/design.ja.md)）。手順書セットは既定の場所に置くとよい。

## gem-agent か lagent から移る

```bash
nagent import gem-agent --dry-run
```

nagent の場所に写すもの（設定はプロファイルと用途の形に変換する。MCP サーバ、指示ファイル、スキル、リスクの規則、承認の方針、メモリー、永続ファイルの写し）を一覧にして、何も書かない。`--dry-run` を外すと写す。旧い側のディレクトリは読むだけで、nagent の側にすでにあるファイルは置き換えない。続けて `nagent import lagent` を打つと、lagent のサーバが 2 つ目のプロファイルとして足される。プロジェクトでは、`nagent import --project` が `.gem-agent.toml` か `.lagent.toml` を `.nagent.toml` に写す。[設定のリファレンス](docs/ja/reference/configuration.ja.md#gem-agent-か-lagent-から取り込む)を参照。

## ビルド

```bash
make build
```

バイナリは `dist/nagent` に書かれる。`make check` は、vet、lint、テスト、文書の検査、リリースの門の自己試験を走らせる。

## 対応するプラットフォーム

Apple シリコン（arm64）の macOS だけ。サンドボックスは `sandbox-exec`（Seatbelt）で組み立てる。

## ライセンス

MIT — [LICENSE](LICENSE) を参照。
