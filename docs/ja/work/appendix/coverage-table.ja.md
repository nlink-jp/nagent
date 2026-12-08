# nagent 機能の対応表（gem-agent ⇄ lagent）

対象：gem-agent `97eb24f`・lagent `8c9ad65`。運用者から見える面を、README ではなくコードから機械的に一覧にした（nagent RFP §4 Phase 1「機能の対応表」）。

- 区分：**両方**＝同じ名前・同じ形。**gem-agent のみ**／**lagent のみ**。**形が違う**＝目的は同じで名前か形が違う（理由を書いた）。
  環境変数とファイルの名前の中の `GEMAGENT_`／`LAGENT_`・`gem-agent`／`lagent` の違いは、製品名の違いなので「両方」と数えた。
- 「nagent での扱い（案）」は提案。RFP に無い機能は足していない。決めきれないものは **要判断** とし、理由を 1 行書いた（末尾に一覧）。
- 出典の `file:line` は各リポの根からの相対パス。

## 件数

| 分類 | 行数 | 両方 | gem-agent のみ | lagent のみ | 形が違う | 要判断 |
|---|---:|---:|---:|---:|---:|---:|
| 1. CLI フラグ | 21 | 19 | 2 | 0 | 0 | 2 |
| 2. サブコマンド | 9 | 8 | 0 | 1 | 0 | 1 |
| 3. スラッシュコマンドと入力の記法 | 32 | 23 | 7 | 2 | 0 | 1 |
| 4. 設定キー | 74 | 52 | 13 | 4 | 5 | 8 |
| 5. 環境変数 | 27 | 15 | 6 | 5 | 1 | 10 |
| 6. モデルに見せる組み込みツール | 25 | 17 | 8 | 0 | 0 | 1 |
| 7. フックの契約 | 18 | 17 | 0 | 0 | 1 | 1 |
| 8. transcript・使用記録・テレメトリ | 93 | 43 | 39 | 3 | 8 | 2 |
| 9. 読み書きするファイルとディレクトリ | 25 | 22 | 2 | 1 | 0 | 6 |
| **計** | **324** | **216** | **77** | **16** | **15** | **32** |

テスト専用の環境変数（§5 の別表、件数に数えない）：6 群。

## 抽出の方法（作り直し方）

```
bash run.sh /path/to/gem-agent /path/to/lagent   # raw/*.tsv を作り、この表を書き直す
```

- `extract/main.go`：標準ライブラリの go/parser・go/ast だけで書いた抽出器。`go run . <repo> <mode>`。`_test.go`・`tools/`・`bench/`・`testdata/`・`docs/`・`scripts/`・`dist/` は読まない（運用者の面ではない）。定数は同じリポの中で名前まで解決する。
- `generate.py`：raw/*.tsv を突き合わせ、区分（両方／片方）を機械で決める。スラッシュコマンド・フック・ファイルの行は、分岐や定義の行を正規表現で探して出典を付けた（正規表現は generate.py の SLASH・HOOKS・FILES）。人が書いたのは「形が違う」の理由と案の列だけ。
- **1. CLI フラグ**：extract `flags`：`*.Flags()/PersistentFlags()` の上の `String|Bool|StringSlice|StringArray…[Var][P]` 呼び出しを go/ast で拾い、名前・短縮・型・既定値・属するコマンド変数を出す。cobra が自動で足す `--help`・`--version` は `rootCmd.Version =` の行を出典に手で 1 行ずつ足した。
- **2. サブコマンド**：extract `commands`：`&cobra.Command{…}` の `Use`・`Short`・`Hidden`・`Args` と `AddCommand(…)` を go/ast で拾う。cobra が自動で足す `help`・`completion` は `rootCmd` の定義行を出典に手で足した（どちらのリポも `CompletionOptions` を設定していない — `grep -n CompletionOptions cmd/*.go` が空）。
- **3. スラッシュコマンドと入力の記法**：extract `slash`：cmd/ と internal/tui/ の文字列リテラルのうち `/[a-z-]+…` の形のものを全部拾い（raw/*.slash.tsv）、補完の一覧 `slashCompletions` と `slashOutput`／`memorySlash`／`riskbookCmd`／TUI の横取り（`input == "/…"`）の 分岐を 1 つずつ行にした。出典は下の正規表現が最初に当たる行（generate.py の SLASH）。
- **4. 設定キー**：extract `toml`：`toml:"…"` タグを持つ構造体を go/ast で全部集め、どの構造体からも参照されない型を根として キーの道筋を組む（config.toml＝`Config`、プロジェクトの設定＝`ProjectConfig`、承認方針＝`PolicyFile`）。既定値は extract `defaults`：`defaults()` の中の複合リテラルをフィールド→タグで辿った値。載っていないキーの既定はゼロ値（空・false・0）。gem-agent の `internal/telemetry.Config` は `[telemetry]` の写しなので除いた。例示ファイル（config.example.toml・*.example.project.toml）は全キーが有効行かコメント行で現れることを確かめた。
- **5. 環境変数**：extract `env`：`os.Getenv|LookupEnv|Setenv|Unsetenv` の呼び出し（引数は定数まで解決）。extract `envlit`：環境変数の形（`[A-Z]+_[A-Z0-9_]+`）をした文字列リテラルを全部拾う — 設定の上書き表（applyEnv）・子へ渡す表（runtimeOwnEnv／childExportEnv）・端末の判定（termimg の `env("…")`）はこちらで当たる。`MAX_TOKENS`（終了理由）は環境変数ではないので除いた。`_` の無い名前（LANG・TERM・TMUX）と SDK が読むもの（OTEL_EXPORTER_OTLP_HEADERS）は grep で足した。テスト専用は `_test.go` の `os.Getenv("…")` と `char*Env` 定数から別表にした。
- **6. モデルに見せる組み込みツール**：extract `tools`：`Tool{…}` の複合リテラルのうち `Parameters` を持つもの（本番の `registry.Register` と `Registry` の組み込み一覧に渡るもの。_test.go は読まない）を go/ast で拾い、`Name`（定数まで解決）・`Mutating`・`MutatesWith`・`WaitsOnOperator`・`properties` のキーと型・`required` を出す。パラメータの差は機械で比べた。
- **7. フックの契約**：extract `json`：`json:"…"` タグの構造体（`internal/hooks` の `*Payload`・`verdict`）を go/ast で拾い、イベント名・source／reason の値・終了コード・既定のタイムアウト・文脈の上限・ツール名の別名は下の正規表現の行（generate.py の HOOKS）。`internal/hooks/hooks.go` を 2 つのリポで diff し、違いは `Pre` と `interpret`・`parseVerdict` の JSON の扱いだけと確かめた。
- **8. transcript・使用記録・テレメトリ**：extract `records`：`X.Log(kind, data)`・`log(…)`・`logRecord(…)`・`record(…)` の 2 引数の呼び出しを go/ast で拾い、kind（定数まで解決）と data のキー（map の複合リテラル、同じ関数の中で束ねた map 変数とその `m["k"] =`、構造体なら型名）を出す。構造体の項目は extract `json`。使用記録の source の値は `internal/session` の `Usage* =` 定数。テレメトリは extract `telemetry`：`emit("name", attribute.X("key", …))` と `attribute.*`／`semconv.*` の呼び出し。`"ceiling_" + outcome` は 同じ関数の `record("refused")`・`record("lifted")` から 2 つに開いた。
- **9. 読み書きするファイルとディレクトリ**：extract `paths`：`filepath.Join(…)` のうち文字列の部分を含むもの（定数まで解決）と、ファイル名らしい文字列リテラルを拾い（raw/*.paths.tsv）、`statedir.Root()`・`config.DefaultPath()` の利用箇所と `OpenFile|WriteFile|Create|MkdirAll` の呼び出しを grep で突き合わせて行にした。`<A>` は gem-agent か lagent、`<esc>` は `statedir.EscapeProject(プロジェクトのパス)`。

## 1. CLI フラグ

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| （ルート） `--config` | `--config（String、既定 ""）` | cmd/root.go:95 | `--config（String、既定 ""）` | cmd/root.go:94 | 両方 | 同名で持つ（既定を `~/.config/nagent/config.toml` に） |
| （ルート） `--model` | `--model（String、既定 ""）` | cmd/root.go:96 | `--model（String、既定 ""）` | cmd/root.go:95 | 両方 | **要判断**：プロファイル化した後、どの用途のどのプロファイルのモデルを上書きするかを詳細設計で決める（主モデルの用途が自然）。**追補 F でやめた**：定義だけを残し、付けた起動を案内つきで断る（詳細設計 §23.5） |
| （ルート） `--thinking` | `--thinking（String、既定 ""）` | cmd/root.go:97 | — |  | gem-agent のみ | **要判断**：gem-agent の段階語（minimal…xhigh・default）と lagent の reasoning_effort は語彙が違う。kind=openai のプロファイルで何に写すか決める |
| （ルート） `--mcp` | `--mcp（String、既定 ""）` | cmd/root.go:98 | `--mcp（String、既定 ""）` | cmd/root.go:96 | 両方 | 同名で持つ |
| （ルート） `--no-sandbox` | `--no-sandbox（Bool、既定 false）` | cmd/root.go:99 | `--no-sandbox（Bool、既定 false）` | cmd/root.go:97 | 両方 | 同名で持つ |
| （ルート） `--prompt` | `--prompt / -p（String、既定 ""）` | cmd/root.go:100 | `--prompt / -p（String、既定 ""）` | cmd/root.go:98 | 両方 | 同名で持つ |
| （ルート） `--auto` | `--auto（Bool、既定 false）` | cmd/root.go:101 | `--auto（Bool、既定 false）` | cmd/root.go:99 | 両方 | 同名で持つ |
| （ルート） `--allow` | `--allow（StringSlice、既定 nil）` | cmd/root.go:102 | `--allow（StringSlice、既定 nil）` | cmd/root.go:100 | 両方 | 同名で持つ（説明文の差＝lagent は資格情報の読み取りも必ず聞く。挙動の差は裁定表へ。gem-agent を正とすると緩む） |
| （ルート） `--writable` | `--writable（Bool、既定 false）` | cmd/root.go:103 | `--writable（Bool、既定 false）` | cmd/root.go:101 | 両方 | 同名で持つ |
| （ルート） `--read-only` | `--read-only（Bool、既定 false）` | cmd/root.go:104 | `--read-only（Bool、既定 false）` | cmd/root.go:102 | 両方 | 同名で持つ |
| （ルート） `--auto-read-only` | `--auto-read-only（Bool、既定 false）` | cmd/root.go:105 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| （ルート） `--add-dir` | `--add-dir（StringArray、既定 nil）` | cmd/root.go:106 | `--add-dir（StringArray、既定 nil）` | cmd/root.go:103 | 両方 | 同名で持つ |
| （ルート） `--read-dir` | `--read-dir（StringArray、既定 nil）` | cmd/root.go:107 | `--read-dir（StringArray、既定 nil）` | cmd/root.go:104 | 両方 | 同名で持つ |
| （ルート） `--continue` | `--continue / -c（Bool、既定 false）` | cmd/root.go:108 | `--continue / -c（Bool、既定 false）` | cmd/root.go:105 | 両方 | 同名で持つ（nagent の transcript だけが対象。旧 transcript は再開しない — RFP） |
| （ルート） `--resume` | `--resume（String、既定 ""）` | cmd/root.go:109 | `--resume（String、既定 ""）` | cmd/root.go:106 | 両方 | 同名で持つ（同上） |
| sessions `--all` | `--all（Bool、既定 false）` | cmd/sessions.go:33 | `--all（Bool、既定 false）` | cmd/sessions.go:33 | 両方 | 同名で持つ |
| trust `--accept` | `--accept（Bool、既定 false）` | cmd/trustcmd.go:31 | `--accept（Bool、既定 false）` | cmd/trustcmd.go:31 | 両方 | 同名で持つ |
| trust `--config` | `--config（String、既定 ""）` | cmd/trustcmd.go:34 | `--config（String、既定 ""）` | cmd/trustcmd.go:34 | 両方 | 同名で持つ（既定を `~/.config/nagent/config.toml` に） |
| workdirs clean `--yes` | `--yes（Bool、既定 false）` | cmd/workdirs.go:56 | `--yes（Bool、既定 false）` | cmd/workdirs.go:56 | 両方 | 同名で持つ |
| （ルート） `--help / -h（cobra 自動）` | `--help / -h` | cmd/root.go:65 | `--help / -h` | cmd/root.go:64 | 両方 | 同名で持つ |
| （ルート） `--version / -v（cobra 自動）` | `--version / -v` | cmd/root.go:65 | `--version / -v` | cmd/root.go:64 | 両方 | 同名で持つ |

- `--config`・`--resume` の説明文は既定パスとコマンド名だけが違う（両方）。

## 2. サブコマンド

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| `__file-read` | __file-read — internal: run one file-tool read inside the sandbox（隠し） | cmd/filechild.go:121 | __file-read — internal: run one file-tool read inside the sandbox（隠し） | cmd/filechild.go:124 | 両方 | 同名で持つ（隠し・内部用。サンドボックスの中でファイルを読む子プロセス） |
| `（ルート） [first message]` | gem-agent [first message] — Minimal, sandboxed CLI agent runtime backed by Vertex AI Gemini | cmd/root.go:71 | lagent [first message] — Sandboxed CLI agent runtime on a local LLM (OpenAI-compatible API) | cmd/root.go:70 | 両方 | 同名で持つ（`nagent [first message]`） |
| `sessions` | sessions — List resumable sessions for this project | cmd/sessions.go:19 | sessions — List resumable sessions for this project | cmd/sessions.go:19 | 両方 | 同名で持つ |
| `trust` | trust — Show this project's trust state and trusted files | cmd/trustcmd.go:19 | trust — Show this project's trust state and trusted files | cmd/trustcmd.go:19 | 両方 | 同名で持つ |
| `workdirs` | workdirs — List this project's session work directories | cmd/workdirs.go:28 | workdirs — List this project's session work directories | cmd/workdirs.go:28 | 両方 | 同名で持つ |
| `workdirs clean` | clean [session-id\|prefix]... — Delete session work directories (asks first) | cmd/workdirs.go:41 | clean [session-id\|prefix]... — Delete session work directories (asks first) | cmd/workdirs.go:41 | 両方 | 同名で持つ |
| `version` | — |  | version — Print the version | cmd/version.go:13 | lagent のみ | 同名で持つ（lagent のみ。gem-agent では `gem-agent version` が最初のメッセージとして会話に流れる — ルートが `MaximumNArgs(1)`） |
| `help` | help（cobra 自動） | cmd/root.go:71 | help（cobra 自動） | cmd/root.go:70 | 両方 | 同名で持つ（cobra 既定） |
| `completion` | completion（cobra 自動） | cmd/root.go:71 | completion（cobra 自動） | cmd/root.go:70 | 両方 | **要判断**：cobra が黙って足す。持つなら明示し、要らないなら `CompletionOptions.DisableDefaultCmd` で外す |

- RFP が挙げる「clean」は単独のサブコマンドではなく `workdirs clean`。`nagent import` はどちらにも無い新設なので行に数えない。

## 3. スラッシュコマンドと入力の記法

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| `/help` | あり | cmd/root.go:1059 | あり | cmd/root.go:1006 | 両方 | 同名で持つ |
| `/tools` | あり | cmd/root.go:1063 | あり | cmd/root.go:1012 | 両方 | 同名で持つ |
| `/auto [on\|off]` | あり | cmd/root.go:1095 | あり | cmd/root.go:1035 | 両方 | 同名で持つ |
| `/readonly [on\|off]` | あり | cmd/root.go:1117 | あり | cmd/root.go:1070 | 両方 | 同名で持つ |
| `/readonly auto [on\|off]` | あり | cmd/root.go:1144 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| `/add-dir <path>` | あり | cmd/root.go:1176 | あり | cmd/root.go:1057 | 両方 | 同名で持つ |
| `/read-dir <path>` | あり | cmd/root.go:1176 | あり | cmd/root.go:1057 | 両方 | 同名で持つ |
| `/dirs` | あり | cmd/root.go:1176 | あり | cmd/root.go:1057 | 両方 | 同名で持つ |
| `/thinking [level\|default]` | あり | cmd/root.go:1189 | — |  | gem-agent のみ | **要判断**：`--thinking` と同じ（kind=openai での語彙） |
| `/usage` | あり | cmd/root.go:1196 | あり | cmd/root.go:1106 | 両方 | 同名で持つ |
| `/version` | あり | cmd/root.go:1198 | あり | cmd/root.go:1108 | 両方 | 同名で持つ |
| `/memory` | あり | cmd/root.go:1200 | あり | cmd/memory.go:129 | 両方 | 同名で持つ |
| `/remember [global] <name> <fact>` | — |  | あり | cmd/memory.go:131 | lagent のみ | 同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる） |
| `/forget [global] <name>` | — |  | あり | cmd/memory.go:131 | lagent のみ | 同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる） |
| `/skills` | あり | cmd/root.go:1202 | あり | cmd/root.go:1010 | 両方 | 同名で持つ |
| `/skills reload` | あり | cmd/root.go:1029 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| `/skill <name> [args]` | あり | cmd/skills.go:115 | あり | cmd/skills.go:136 | 両方 | 同名で持つ |
| `/clear` | あり | cmd/root.go:1204 | あり | cmd/root.go:1110 | 両方 | 同名で持つ |
| `/quit・/exit` | あり | cmd/root.go:1215 | あり | cmd/root.go:1121 | 両方 | 同名で持つ |
| `/mcp` | あり | cmd/root.go:1217 | あり | cmd/root.go:1123 | 両方 | 同名で持つ |
| `/mcp reload` | あり | cmd/root.go:1031 | あり | cmd/root.go:982 | 両方 | 同名で持つ |
| `/mcp load <server>` | あり | cmd/root.go:1022 | あり | cmd/root.go:972 | 両方 | 同名で持つ |
| `/show <path>` | あり | cmd/root.go:1044 | あり | cmd/root.go:991 | 両方 | 同名で持つ |
| `/settings` | あり | internal/tui/model.go:1862 | あり | internal/tui/model.go:1820 | 両方 | 同名で持つ（RFP：どの用途がどのバックエンドを使うかをここに出す） |
| `/compact` | あり | internal/tui/model.go:1911 | あり | internal/tui/model.go:1842 | 両方 | 同名で持つ |
| `/riskbook [show]` | あり | cmd/riskbook.go:164 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| `/riskbook reload` | あり | cmd/riskbook.go:166 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| `/riskbook clear` | あり | cmd/riskbook.go:175 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| `/riskbook learn` | あり | internal/tui/model.go:1924 | — |  | gem-agent のみ | 同名で持つ（学習の下書きに使うモデルの用途・プロファイルは詳細設計。既定は主モデル） |
| `!<command>`（シェルの直接実行） | あり | cmd/frontends.go:286 | あり | cmd/frontends.go:284 | 両方 | 同名で持つ |
| `@<path>`（添付） | あり | internal/mention/mention.go:202 | あり | internal/mention/mention.go:206 | 両方 | 同名で持つ |
| Tab 補完（コマンド名と /skill の後のスキル名） | あり | cmd/root.go:877 | あり | cmd/root.go:833 | 両方 | 同名で持つ |

- 補完の一覧の文字列は gem-agent 21 個（cmd/root.go:879）、lagent 21 個（cmd/root.go:835）。`/quit` と `/exit` を 1 つと数えると各 20 個。和集合は 23 個（22 個）で、RFP の「20 個」はどちらか片方の数に当たる。
- TUI は `/auto`・`/clear`・`/settings`・`/compact`・`/riskbook learn` を `slashOutput` より前で横取りする（フッタの表示を古くしないため）。lagent の `/skills reload` は分岐が無く、`/skills` の一覧として扱われる（`sub` を見ない）。

## 4. 設定キー

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| config.toml：`gcp.project` | `gcp.project（string）` | internal/config/config.go:322 | — |  | gem-agent のみ | [backend.<name>] へ移す（kind=vertex） |
| config.toml：`gcp.location` | `gcp.location（string、既定 "global"）` | internal/config/config.go:323 | — |  | gem-agent のみ | [backend.<name>] へ移す（kind=vertex、既定 "global"） |
| config.toml：`gcp.bucket` | `gcp.bucket（string）` | internal/config/config.go:327 | — |  | gem-agent のみ | **要判断**：添付の GCS 中継。Vertex のプロファイルの項目にするか、用途をまたぐ共通の表に残すか |
| config.toml：`model.name` | `model.name（string）` | internal/config/config.go:334 | `llm.model（string）` | internal/config/config.go:316 | 形が違う：表とキーの名前が違う（lagent は [llm] にエンドポイントとモデルをまとめる） | [backend.<name>] へ移す（プロファイルのモデル名） |
| config.toml：`model.context_window` | `model.context_window（int）` | internal/config/config.go:337 | `model.context_window（int）` | internal/config/config.go:342 | 両方 | [backend.<name>] へ移す（lagent は provider から自動で測り、openai では必須） |
| config.toml：`model.summary` | `model.summary（string）` | internal/config/config.go:341 | — |  | gem-agent のみ | [backend.<name>] へ移す（用途「要約」が使うプロファイルの指定に — RFP） |
| config.toml：`model.safety` | `model.safety（string、既定 "default"）` | internal/config/config.go:348 | — |  | gem-agent のみ | Vertex プロファイルでのみ |
| config.toml：`model.thinking` | `model.thinking（string）` | internal/config/config.go:353 | `llm.reasoning_effort（string）` | internal/config/config.go:328 | 形が違う：語彙が違う（gem-agent：minimal\|low\|medium\|high\|xhigh、lagent：サーバに渡す reasoning_effort） | **要判断**：プロファイルの項目にするのは確かだが、kind ごとの語彙をどう揃えるか |
| config.toml：`model.risk` | `model.risk（string）` | internal/config/config.go:357 | `llm.risk_model（string）` | internal/config/config.go:331 | 形が違う：表とキーの名前が違う | [backend.<name>] へ移す（用途「リスク評価」が使うプロファイルの指定に） |
| config.toml：`model.risk_thinking` | `model.risk_thinking（string）` | internal/config/config.go:363 | `llm.risk_reasoning_effort（string、既定 "none"）` | internal/config/config.go:335 | 形が違う：名前と語彙が違う。lagent は既定 "none" | **要判断**：思考の段階を用途の側に置くかプロファイルの側に置くか（語彙の差もある） |
| config.toml：`model.librarian` | `model.librarian（string）` | internal/config/config.go:367 | — |  | gem-agent のみ | [backend.<name>] へ移す（用途「ツールの検索役」が使うプロファイルの指定に） |
| config.toml：`model.librarian_thinking` | `model.librarian_thinking（string）` | internal/config/config.go:370 | — |  | gem-agent のみ | **要判断**：model.risk_thinking と同じ |
| config.toml：`sandbox.enabled` | `sandbox.enabled（bool、既定 true）` | internal/config/config.go:429 | `sandbox.enabled（bool、既定 true）` | internal/config/config.go:347 | 両方 | 同名で持つ |
| config.toml：`sandbox.read_lane_deny_exec` | `sandbox.read_lane_deny_exec（[]string）` | internal/config/config.go:432 | `sandbox.read_lane_deny_exec（[]string）` | internal/config/config.go:350 | 両方 | 同名で持つ |
| config.toml：`sandbox.read_lane_prompts` | `sandbox.read_lane_prompts（bool）` | internal/config/config.go:436 | `sandbox.read_lane_prompts（bool）` | internal/config/config.go:354 | 両方 | 同名で持つ |
| config.toml：`sandbox.scratch_caches` | `sandbox.scratch_caches（map[string]string、既定 map[string]string{"GOCACHE": "go-build"}）` | internal/config/config.go:447 | `sandbox.scratch_caches（map[string]string、既定 map[string]string{"GOCACHE": "go-build"}）` | internal/config/config.go:366 | 両方 | 同名で持つ |
| config.toml：`agent.max_turns` | `agent.max_turns（int、既定 50）` | internal/config/config.go:488 | `agent.max_turns（int、既定 50）` | internal/config/config.go:407 | 両方 | 同名で持つ |
| config.toml：`agent.shell_timeout_sec` | `agent.shell_timeout_sec（int、既定 120）` | internal/config/config.go:489 | `agent.shell_timeout_sec（int、既定 120）` | internal/config/config.go:408 | 両方 | 同名で持つ |
| config.toml：`agent.auto_approve` | `agent.auto_approve（bool）` | internal/config/config.go:492 | `agent.auto_approve（bool）` | internal/config/config.go:411 | 両方 | 同名で持つ |
| config.toml：`agent.auto_compact` | `agent.auto_compact（bool、既定 true）` | internal/config/config.go:496 | `agent.auto_compact（bool、既定 true）` | internal/config/config.go:419 | 両方 | 同名で持つ |
| config.toml：`agent.compact_at_pct` | `agent.compact_at_pct（int、既定 80）` | internal/config/config.go:499 | `agent.compact_at_pct（int、既定 80）` | internal/config/config.go:422 | 両方 | 同名で持つ |
| config.toml：`agent.read_only` | `agent.read_only（bool）` | internal/config/config.go:503 | `agent.read_only（bool）` | internal/config/config.go:415 | 両方 | 同名で持つ |
| config.toml：`agent.read_only_auto` | `agent.read_only_auto（bool）` | internal/config/config.go:507 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| config.toml：`mcp.enabled` | `mcp.enabled（bool、既定 true）` | internal/config/config.go:285 | `mcp.enabled（bool、既定 true）` | internal/config/config.go:277 | 両方 | 同名で持つ |
| config.toml：`mcp.call_timeout_sec` | `mcp.call_timeout_sec（int、既定 60）` | internal/config/config.go:286 | `mcp.call_timeout_sec（int、既定 60）` | internal/config/config.go:278 | 両方 | 同名で持つ |
| config.toml：`mcp.startup_timeout_sec` | `mcp.startup_timeout_sec（int、既定 30）` | internal/config/config.go:297 | `mcp.startup_timeout_sec（int、既定 30）` | internal/config/config.go:289 | 両方 | 同名で持つ |
| config.toml：`mcp.exclude` | `mcp.exclude（[]string）` | internal/config/config.go:303 | `mcp.exclude（[]string）` | internal/config/config.go:295 | 両方 | 同名で持つ |
| config.toml：`mcp.advertise` | `mcp.advertise（string、既定 "all"）` | internal/config/config.go:309 | `mcp.advertise（string、既定 "deferred"）` | internal/config/config.go:300 | 形が違う：既定値が違う（"all" / "deferred"） | **要判断**：語彙と既定が違う（gem-agent：all\|on-request・既定 all、lagent：deferred\|all・既定 deferred）。gem-agent を正とすると lagent の利用者は既定が変わる。import で deferred→on-request に写すか |
| config.toml：`mcp.preload` | `mcp.preload（[]string）` | internal/config/config.go:313 | `mcp.preload（[]string）` | internal/config/config.go:303 | 両方 | 同名で持つ |
| config.toml：`tui.theme` | `tui.theme（string、既定 "auto"）` | internal/config/config.go:213 | `tui.theme（string、既定 "auto"）` | internal/config/config.go:219 | 両方 | 同名で持つ |
| config.toml：`tui.language` | `tui.language（string、既定 "auto"）` | internal/config/config.go:217 | `tui.language（string、既定 "auto"）` | internal/config/config.go:223 | 両方 | 同名で持つ |
| config.toml：`tui.show_thoughts` | `tui.show_thoughts（bool、既定 true）` | internal/config/config.go:220 | `tui.show_thoughts（bool、既定 true）` | internal/config/config.go:227 | 両方 | 同名で持つ |
| config.toml：`tui.images` | `tui.images（string、既定 "auto"）` | internal/config/config.go:228 | `tui.images（string、既定 "auto"）` | internal/config/config.go:235 | 両方 | 同名で持つ |
| config.toml：`tui.notify` | `tui.notify（string、既定 "bell"）` | internal/config/config.go:233 | `tui.notify（string、既定 "bell"）` | internal/config/config.go:240 | 両方 | 同名で持つ |
| config.toml：`tui.diagram.font` | `tui.diagram.font（string）` | internal/config/config.go:247 | `tui.diagram.font（string）` | internal/config/config.go:254 | 両方 | 同名で持つ |
| config.toml：`tui.diagram.font_name` | `tui.diagram.font_name（string）` | internal/config/config.go:248 | `tui.diagram.font_name（string）` | internal/config/config.go:255 | 両方 | 同名で持つ |
| config.toml：`tui.diagram.bold_font` | `tui.diagram.bold_font（string）` | internal/config/config.go:251 | `tui.diagram.bold_font（string）` | internal/config/config.go:258 | 両方 | 同名で持つ |
| config.toml：`tui.diagram.bold_font_name` | `tui.diagram.bold_font_name（string）` | internal/config/config.go:252 | `tui.diagram.bold_font_name（string）` | internal/config/config.go:259 | 両方 | 同名で持つ |
| config.toml：`telemetry.enabled` | `telemetry.enabled（bool）` | internal/config/config.go:270 | — |  | gem-agent のみ | **要判断**：RFP は送り先（OTLP・Cloud Logging・ローカルのログ）ごとに有効にする形。いまの 1 つの enabled＋backend から形を変える |
| config.toml：`telemetry.backend` | `telemetry.backend（string、既定 "gcp"）` | internal/config/config.go:273 | — |  | gem-agent のみ | **要判断**：同上（gcp は Cloud Logging の送り先に当たる） |
| config.toml：`telemetry.endpoint` | `telemetry.endpoint（string、既定 "localhost:4317"）` | internal/config/config.go:274 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| config.toml：`telemetry.insecure` | `telemetry.insecure（bool）` | internal/config/config.go:275 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| config.toml：`telemetry.headers_file` | `telemetry.headers_file（string）` | internal/config/config.go:278 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| config.toml：`approval.tools` | `approval.tools（map[string]string）` | internal/config/config.go:69 | `approval.tools（map[string]string）` | internal/config/config.go:69 | 両方 | 同名で持つ |
| config.toml：`approval.trusted_projects` | `approval.trusted_projects（[]string）` | internal/config/config.go:75 | `approval.trusted_projects（[]string）` | internal/config/config.go:75 | 両方 | 同名で持つ |
| config.toml：`approval.pin_trusted_files` | `approval.pin_trusted_files（bool、既定 true）` | internal/config/config.go:81 | `approval.pin_trusted_files（bool、既定 true）` | internal/config/config.go:81 | 両方 | 同名で持つ |
| config.toml：`hooks.pre_tool_use[].matcher` | `hooks.pre_tool_use[].matcher（string）` | internal/config/config.go:528 | `hooks.pre_tool_use[].matcher（string）` | internal/config/config.go:575 | 両方 | 同名で持つ |
| config.toml：`hooks.pre_tool_use[].command` | `hooks.pre_tool_use[].command（string）` | internal/config/config.go:529 | `hooks.pre_tool_use[].command（string）` | internal/config/config.go:576 | 両方 | 同名で持つ |
| config.toml：`hooks.pre_tool_use[].timeout_sec` | `hooks.pre_tool_use[].timeout_sec（int）` | internal/config/config.go:530 | `hooks.pre_tool_use[].timeout_sec（int）` | internal/config/config.go:577 | 両方 | 同名で持つ |
| config.toml：`hooks.session_start[].matcher` | `hooks.session_start[].matcher（string）` | internal/config/config.go:528 | `hooks.session_start[].matcher（string）` | internal/config/config.go:575 | 両方 | 同名で持つ |
| config.toml：`hooks.session_start[].command` | `hooks.session_start[].command（string）` | internal/config/config.go:529 | `hooks.session_start[].command（string）` | internal/config/config.go:576 | 両方 | 同名で持つ |
| config.toml：`hooks.session_start[].timeout_sec` | `hooks.session_start[].timeout_sec（int）` | internal/config/config.go:530 | `hooks.session_start[].timeout_sec（int）` | internal/config/config.go:577 | 両方 | 同名で持つ |
| config.toml：`hooks.user_prompt_submit[].matcher` | `hooks.user_prompt_submit[].matcher（string）` | internal/config/config.go:528 | `hooks.user_prompt_submit[].matcher（string）` | internal/config/config.go:575 | 両方 | 同名で持つ（構造体にはあるが、検証で拒否される — 値を書くと起動しない） |
| config.toml：`hooks.user_prompt_submit[].command` | `hooks.user_prompt_submit[].command（string）` | internal/config/config.go:529 | `hooks.user_prompt_submit[].command（string）` | internal/config/config.go:576 | 両方 | 同名で持つ |
| config.toml：`hooks.user_prompt_submit[].timeout_sec` | `hooks.user_prompt_submit[].timeout_sec（int）` | internal/config/config.go:530 | `hooks.user_prompt_submit[].timeout_sec（int）` | internal/config/config.go:577 | 両方 | 同名で持つ |
| config.toml：`hooks.session_end[].matcher` | `hooks.session_end[].matcher（string）` | internal/config/config.go:528 | `hooks.session_end[].matcher（string）` | internal/config/config.go:575 | 両方 | 同名で持つ（同上） |
| config.toml：`hooks.session_end[].command` | `hooks.session_end[].command（string）` | internal/config/config.go:529 | `hooks.session_end[].command（string）` | internal/config/config.go:576 | 両方 | 同名で持つ |
| config.toml：`hooks.session_end[].timeout_sec` | `hooks.session_end[].timeout_sec（int）` | internal/config/config.go:530 | `hooks.session_end[].timeout_sec（int）` | internal/config/config.go:577 | 両方 | 同名で持つ |
| config.toml：`directories.write` | `directories.write（[]string）` | internal/config/config.go:192 | `directories.write（[]string）` | internal/config/config.go:187 | 両方 | 同名で持つ |
| config.toml：`directories.read` | `directories.read（[]string）` | internal/config/config.go:193 | `directories.read（[]string）` | internal/config/config.go:188 | 両方 | 同名で持つ |
| policy.toml：`tools` | `tools（map[string]string）` | internal/config/policyfile.go:45 | `tools（map[string]string）` | internal/config/policyfile.go:45 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`projects.<name>.trust` | `projects.<name>.trust（string）` | internal/config/policyfile.go:80 | `projects.<name>.trust（string）` | internal/config/policyfile.go:80 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`projects.<name>.tools` | `projects.<name>.tools（map[string]string）` | internal/config/policyfile.go:81 | `projects.<name>.tools（map[string]string）` | internal/config/policyfile.go:81 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`projects.<name>.pins` | `projects.<name>.pins（map[string]string）` | internal/config/policyfile.go:87 | `projects.<name>.pins（map[string]string）` | internal/config/policyfile.go:87 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`projects.<name>.pinned_at` | `projects.<name>.pinned_at（string）` | internal/config/policyfile.go:88 | `projects.<name>.pinned_at（string）` | internal/config/policyfile.go:88 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`projects.<name>.commands` | `projects.<name>.commands（map[string]string）` | internal/config/policyfile.go:93 | `projects.<name>.commands（map[string]string）` | internal/config/policyfile.go:93 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`mcp.decided` | `mcp.decided（[]string）` | internal/config/policyfile.go:65 | `mcp.decided（[]string）` | internal/config/policyfile.go:65 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| policy.toml：`mcp.exclude` | `mcp.exclude（[]string）` | internal/config/policyfile.go:66 | `mcp.exclude（[]string）` | internal/config/policyfile.go:66 | 両方 | import で写す（~/.config/nagent/policy.toml へ。承認方針・信頼・固定 — RFP） |
| .gem-agent.toml / .lagent.toml：`approval.tools` | `approval.tools（map[string]string）` | internal/config/config.go:103 | `approval.tools（map[string]string）` | internal/config/config.go:109 | 両方 | 同名で持つ（`.nagent.toml` で。旧い名前のファイルは読まない — 要確認は §9） |
| .gem-agent.toml / .lagent.toml：`mcp.exclude` | `mcp.exclude（[]string）` | internal/config/config.go:98 | `mcp.exclude（[]string）` | internal/config/config.go:104 | 両方 | 同名で持つ（`.nagent.toml` で。旧い名前のファイルは読まない — 要確認は §9） |
| config.toml：`llm.provider` | — |  | `llm.provider（string、既定 "lmstudio"）` | internal/config/config.go:312 | lagent のみ | [backend.<name>] へ移す（kind=openai の項目。文脈長をどこへ聞くかだけを選ぶ） |
| config.toml：`llm.base_url` | — |  | `llm.base_url（string、既定 "http://localhost:1234/v1"）` | internal/config/config.go:313 | lagent のみ | [backend.<name>] へ移す（kind=openai） |
| config.toml：`llm.api_key` | — |  | `llm.api_key（string）` | internal/config/config.go:319 | lagent のみ | [backend.<name>] へ移す（kind=openai。秘密を設定ファイルに置く形は引き継ぐ） |
| config.toml：`approval.model_tier` | — |  | `approval.model_tier（string、既定 "off"）` | internal/config/config.go:87 | lagent のみ | **要判断**：lagent だけの自動承認のモデルの段の切り替え（off\|shell）。gem-agent の自動承認のモデルの段との対応を裁定表で決める |


## 5. 環境変数

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| プロジェクト（Vertex） | `GEMAGENT_PROJECT` | internal/config/config.go:690 | — |  | gem-agent のみ | **要判断**：Vertex のプロファイルが複数あり得る。NAGENT_PROJECT がどのプロファイルに効くか決める。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| プロジェクト（Google 標準） | `GOOGLE_CLOUD_PROJECT` | internal/config/config.go:688 | — |  | gem-agent のみ | **要判断**：同上（標準の名前なので名前は残す。効き先を決める）。**追補 F でやめた**：読まない。設定されていても起動は止めない（詳細設計 §23.5） |
| ロケーション（Vertex） | `GEMAGENT_LOCATION` | internal/config/config.go:691 | — |  | gem-agent のみ | **要判断**：GEMAGENT_PROJECT と同じ。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| ロケーション（Google 標準） | `GOOGLE_CLOUD_LOCATION` | internal/config/config.go:689 | — |  | gem-agent のみ | **要判断**：同上。**追補 F でやめた**：読まない。設定されていても起動は止めない（詳細設計 §23.5） |
| モデル名 | `GEMAGENT_MODEL` | internal/config/config.go:692 | `LAGENT_MODEL` | internal/config/config.go:546 | 形が違う：効き先のキーが違う（model.name / llm.model） | **要判断**：NAGENT_MODEL に改名。どのプロファイルに効くかは --model と同じ判断。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| OpenAI 互換の provider | — |  | `LAGENT_PROVIDER` | internal/config/config.go:544 | lagent のみ | **要判断**：プロファイル単位の値を 1 つの環境変数で上書きする形を決める（NAGENT_ に改名は確か）。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| OpenAI 互換の base_url | — |  | `LAGENT_BASE_URL` | internal/config/config.go:545 | lagent のみ | **要判断**：同上。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| OpenAI 互換の api_key | — |  | `LAGENT_API_KEY` | internal/config/config.go:547 | lagent のみ | **要判断**：同上。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| reasoning_effort | — |  | `LAGENT_REASONING_EFFORT` | internal/config/config.go:548 | lagent のみ | **要判断**：同上（--thinking の語彙の判断にも依る）。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| 状態のディレクトリ | `GEMAGENT_STATE_DIR` | internal/statedir/statedir.go:30 | `LAGENT_STATE_DIR` | internal/statedir/statedir.go:32 | 両方 | NAGENT_ に改名（NAGENT_STATE_DIR） |
| MCP サーバの stderr の扱い | `GEMAGENT_MCP_STDERR` | internal/mcp/client.go:181 | `LAGENT_MCP_STDERR` | internal/mcp/client.go:212 | 両方 | NAGENT_ に改名 |
| LLM の要求・応答の記録先 | — |  | `LAGENT_LLM_TRACE` | internal/llm/openai.go:116 | lagent のみ | **要判断**：NAGENT_LLM_TRACE に改名するとして、kind=vertex で何を書くか（いまは OpenAI 互換の要求 JSON と SSE だけ）。**追補 F でやめた**：読まない。設定されていれば起動を止め、モデル設定ファイルの鍵を案内する（詳細設計 §23.5） |
| 子へ渡す：セッションの作業ディレクトリ | `GEMAGENT_WORK_DIR` | cmd/root.go:1256 | `LAGENT_WORK_DIR` | cmd/root.go:1150 | 両方 | NAGENT_ に改名（子・フック・スクリプトの読み手には名前の変更になる） |
| 子へ渡す：セッション ID | `GEMAGENT_SESSION_ID` | internal/session/session.go:161 | `LAGENT_SESSION_ID` | internal/session/session.go:164 | 両方 | NAGENT_ に改名（同上） |
| 子へ渡す：プロジェクトのディレクトリ | `GEMAGENT_PROJECT_DIR` | cmd/startup.go:397 | `LAGENT_PROJECT_DIR` | cmd/startup.go:389 | 両方 | NAGENT_ に改名（同上） |
| GCS の課金先（一時的に設定して戻す） | `GOOGLE_CLOUD_QUOTA_PROJECT` | internal/mediastore/mediastore.go:56 | — |  | gem-agent のみ | Vertex プロファイルでのみ（gcp.bucket の判断に従う） |
| OTLP の認証ヘッダ（SDK が読む） | `OTEL_EXPORTER_OTLP_HEADERS` | internal/telemetry/telemetry.go:45 | — |  | gem-agent のみ | 同名で持つ（telemetry.headers_file が無いときの代わり） |
| East Asian Width | `RUNEWIDTH_EASTASIAN` | internal/tui/model.go:508 | `RUNEWIDTH_EASTASIAN` | internal/tui/model.go:488 | 両方 | 同名で持つ |
| 表示の言語 | `LC_ALL` | internal/uitext/uitext.go:48 | `LC_ALL` | internal/uitext/uitext.go:50 | 両方 | 同名で持つ |
| 表示の言語 | `LC_MESSAGES` | internal/uitext/uitext.go:48 | `LC_MESSAGES` | internal/uitext/uitext.go:50 | 両方 | 同名で持つ |
| 表示の言語 | `LANG` | internal/uitext/uitext.go:48 | `LANG` | internal/uitext/uitext.go:50 | 両方 | 同名で持つ |
| 端末の画像の判定 | `TERM` | internal/termimg/detect.go:68 | `TERM` | internal/termimg/detect.go:68 | 両方 | 同名で持つ |
| 端末の画像の判定 | `TERM_PROGRAM` | internal/termimg/detect.go:75 | `TERM_PROGRAM` | internal/termimg/detect.go:75 | 両方 | 同名で持つ |
| 端末の画像の判定 | `TMUX` | internal/termimg/detect.go:68 | `TMUX` | internal/termimg/detect.go:68 | 両方 | 同名で持つ |
| 端末の画像の判定 | `KITTY_WINDOW_ID` | internal/termimg/detect.go:71 | `KITTY_WINDOW_ID` | internal/termimg/detect.go:71 | 両方 | 同名で持つ |
| 端末の画像の判定 | `GHOSTTY_RESOURCES_DIR` | internal/termimg/detect.go:71 | `GHOSTTY_RESOURCES_DIR` | internal/termimg/detect.go:71 | 両方 | 同名で持つ |
| `.mcp.json`／mcp.json の `${VAR}` 展開（運用者の任意の変数） | `${VAR}` | internal/mcp/config.go:120 | `${VAR}` | internal/mcp/config.go:124 | 両方 | 同名で持つ（Claude Code の形のまま — RFP） |

- 取りこぼしの検査：抽出に当たって表に無い名前 = なし。
- `sandbox.scratch_caches` が拒む名前（PATH・HOME・TMPDIR・TMP・TEMP・SHELL・USER）は読む変数ではなく、子の環境に書かせない名前の一覧なので行にしていない。

**テスト専用（運用者の面ではない。件数に数えない）**

| 名前 | リポ | 出典 |
|---|---|---|
| GEMAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/EXIT/MODEL_FAILS | gem-agent | cmd/characterize_test.go:42 |
| LAGENT_CHARACTERIZE_CHILD/SCRIPT/RECORD/ARGS/MODEL_FAILS、CHARACTERIZE_LAGENT_EXIT | lagent | cmd/characterize_test.go:42 |
| GEM_TEST_PROJECT・GEM_TEST_MODEL・GEM_TEST_PDF・GEM_TEST_LEVELS・GEM_TEST_SWITCH・GEM_TEST_CORPUS_BYTES（実機の Vertex を叩く試験） | gem-agent | _test.go 各所 |
| RISKBENCH_REPS・RISKBENCH_CONFIGS・RISKBENCH_CALL_TIMEOUT・LIB_TASKS・MCP_DUMP・MCP_DUMP_OUT | gem-agent | _test.go 各所 |
| LAGENT_LIVE_BASE_URL・LAGENT_LIVE_MODEL・LAGENT_LIVE_PROVIDER・LAGENT_LIVE_REPS・LAGENT_LIVE_RULEBOOK | lagent | _test.go 各所 |
| GODEBUG（テストが読むだけ） | gem-agent | _test.go |

## 6. モデルに見せる組み込みツール

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| `agentic_file_search` | 変更=false；引数 question:string；必須 question | cmd/agentsearch.go:114 | — |  | gem-agent のみ | 同名で持つ（主モデルのプロファイルで動く子のループ） |
| `ask_user` | 変更=false（運用者の入力を待つ）；引数 question:string,options:array；必須 question,options | cmd/ask.go:34 | 変更=false（運用者の入力を待つ）；引数 question:string,options:array；必須 question,options | cmd/ask.go:34 | 両方 | 同名で持つ |
| `request_directory` | 変更=true；引数 path:string,access:string,reason:string；必須 path,access,reason | cmd/grant.go:447 | 変更=true；引数 path:string,access:string,reason:string；必須 path,access,reason | cmd/grant.go:442 | 両方 | 同名で持つ |
| `agent_info` | 変更=false；引数 （なし）；必須 （なし） | cmd/info.go:176 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。報告に用途ごとのバックエンドを足すかは詳細設計） |
| `find_tools` | 変更=false；引数 task:string；必須 task | cmd/librarian.go:152 | — |  | gem-agent のみ | 同名で持つ（用途「ツールの検索役」のプロファイルで動く。mcp.advertise=on-request のときだけ登録） |
| `mcp__<server>__<tool>` | 変更=true；引数 サーバの inputSchema のまま；必須 サーバの指定のまま | cmd/mcp.go:80 | 変更=true；引数 サーバの inputSchema のまま；必須 サーバの指定のまま | cmd/mcp.go:82 | 両方 | 同名で持つ（MCP サーバのツール。名前の作り方は同じ） |
| `mcp_load` | 変更=false；引数 server:string；必須 server | cmd/mcpadvertise.go:505 | 変更=false；引数 server:string；必須 server | cmd/mcpload.go:197 | 両方 | 同名で持つ（登録の条件が違う：gem-agent は mcp.advertise=on-request のときだけ、lagent は常に — §4 の mcp.advertise の判断に従う） |
| `save_memory` | 変更=true；引数 scope:,name:string,content:string；必須 scope,name,content | cmd/memory.go:22 | 変更=true；引数 scope:,name:string,content:string；必須 scope,name,content | cmd/memory.go:49 | 両方 | 同名で持つ |
| `delete_memory` | 変更=true；引数 scope:,name:string；必須 scope,name | cmd/memory.go:58 | 変更=true；引数 scope:,name:string；必須 scope,name | cmd/memory.go:89 | 両方 | 同名で持つ |
| `load_skill` | 変更=false；引数 name:string,file:string；必須 name | cmd/skills.go:69 | 変更=false；引数 name:string,file:string；必須 name | cmd/skills.go:89 | 両方 | 同名で持つ |
| `summarize_file` | 変更=false；引数 path:string,focus:string；必須 path | cmd/summarize.go:28 | — |  | gem-agent のみ | 同名で持つ（用途「要約」のプロファイルで動く — RFP） |
| `web_search` | 変更=true；引数 query:string；必須 query | cmd/web.go:44 | — |  | gem-agent のみ | Vertex プロファイルでのみ（OpenAI 互換では MCP の brave-search で補う — RFP） |
| `web_fetch` | 変更=true；引数 url:string,focus:string；必須 url | cmd/web.go:94 | — |  | gem-agent のみ | Vertex プロファイルでのみ（同上、MCP の web-fetch） |
| `datetime` | 変更=false；引数 op:string,date:string,base:string,a:string,b:string,time:string,years:integer,months:integer,days:integer,hours:integer,minutes:integer,tz:string,to:string,from:string；必須 （なし） | internal/tools/datetime.go:20 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。手元の計算だけ） |
| `read_document` | 変更=false；引数 path:string；必須 path | internal/tools/doc.go:74 | — |  | gem-agent のみ | **要判断**：PDF はそのまま会話に添付してモデルが読む（Vertex の機能）。kind=openai で PDF をどうするか（Office は手元で抽出するので問題ない） |
| `edit_file` | 変更=true；引数 path:string,old_string:string,new_string:string,replace_all:boolean,edits:array；必須 path | internal/tools/edit.go:39 | 変更=true；引数 path:string,old_string:string,new_string:string,replace_all:boolean,edits:array；必須 path | internal/tools/edit.go:39 | 両方 | 同名で持つ |
| `file_info` | 変更=false；引数 path:string,paths:array；必須 （なし） | internal/tools/fileinfo.go:37 | 変更=false；引数 path:string,paths:array；必須 （なし） | internal/tools/fileinfo.go:37 | 両方 | 同名で持つ |
| `list_tree` | 変更=false；引数 path:string,depth:integer,dirs_only:boolean,include_ignored:boolean；必須 （なし） | internal/tools/nav.go:98 | 変更=false；引数 path:string,depth:integer,dirs_only:boolean,include_ignored:boolean；必須 （なし） | internal/tools/nav.go:98 | 両方 | 同名で持つ |
| `search_files` | 変更=false；引数 pattern:string,path:string,literal:boolean,include:string,mode:string,include_ignored:boolean；必須 pattern | internal/tools/nav.go:301 | 変更=false；引数 pattern:string,path:string,literal:boolean,include:string,mode:string,include_ignored:boolean；必須 pattern | internal/tools/nav.go:299 | 両方 | 同名で持つ |
| `view_image` | 変更=false；引数 path:string；必須 path | internal/tools/tools.go:1097 | 変更=false；引数 path:string；必須 path | internal/tools/tools.go:1115 | 両方 | 同名で持つ |
| `show_image` | 変更=false；引数 path:string；必須 path | internal/tools/tools.go:1157 | 変更=false；引数 path:string；必須 path | internal/tools/tools.go:1173 | 両方 | 同名で持つ |
| `list_files` | 変更=false；引数 path:string；必須 （なし） | internal/tools/tools.go:1467 | 変更=false；引数 path:string；必須 （なし） | internal/tools/tools.go:1498 | 両方 | 同名で持つ |
| `read_file` | 変更=false；引数 path:string,start_line:integer,end_line:integer,offset:integer,length:integer；必須 path | internal/tools/tools.go:1529 | 変更=false；引数 path:string,start_line:integer,end_line:integer,offset:integer,length:integer；必須 path | internal/tools/tools.go:1568 | 両方 | 同名で持つ |
| `write_file` | 変更=true；引数 path:string,content:string,from:string,allow_shrink:boolean；必須 path | internal/tools/tools.go:1644 | 変更=true；引数 path:string,content:string,from:string,allow_shrink:boolean；必須 path | internal/tools/tools.go:1690 | 両方 | 同名で持つ |
| `shell_exec` | 変更=true・呼び出しごと；引数 command:string,access:string；必須 command | internal/tools/tools.go:1884 | 変更=true・呼び出しごと；引数 command:string,access:string；必須 command | internal/tools/tools.go:1930 | 両方 | 同名で持つ |

- `scope` の型が空なのは enum（`memory.ScopeGlobal`／`ScopeProject` の定数）で型の語が無いため。`変更=` が空欄のツールは false（ゼロ値）。
- `shell_exec` は両方とも `MutatesWith` を持ち、変更するかを呼び出しごと（読み取りのレーンか）に決める — RFP の裁定表の項目。gem-agent の `web_search`／`web_fetch` は `Mutating: true`（外への送信なので承認を求める）。

## 7. フックの契約

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| イベント PreToolUse（入力 JSON：hook_event_name, session_id, transcript_path, tool_name, tool_input, cwd） | あり | internal/hooks/hooks.go:287 | あり | internal/hooks/hooks.go:284 | 両方 | 同名で持つ（Claude Code の形のまま） |
| イベント SessionStart（入力 JSON：hook_event_name, session_id, transcript_path, cwd, source） | あり | internal/hooks/hooks.go:322 | あり | internal/hooks/hooks.go:343 | 両方 | 同名で持つ（Claude Code の形のまま） |
| イベント UserPromptSubmit（入力 JSON：hook_event_name, session_id, transcript_path, cwd, prompt） | あり | internal/hooks/hooks.go:348 | あり | internal/hooks/hooks.go:369 | 両方 | 同名で持つ（Claude Code の形のまま） |
| イベント SessionEnd（入力 JSON：hook_event_name, session_id, transcript_path, cwd, reason） | あり | internal/hooks/hooks.go:372 | あり | internal/hooks/hooks.go:393 | 両方 | 同名で持つ（Claude Code の形のまま） |
| SessionStart の source：startup \| resume \| clear（matcher は source に当てる） | あり | cmd/startup.go:1201 | あり | cmd/startup.go:931 | 両方 | 同名で持つ（Claude Code の形のまま） |
| SessionEnd の reason：clear \| exit | あり | internal/hooks/hooks.go:369 | あり | internal/hooks/hooks.go:390 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 出力：`decision: "block"` ＋ `reason` | あり | internal/hooks/hooks.go:432 | あり | internal/hooks/hooks.go:506 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 出力：`hookSpecificOutput.permissionDecision: "deny"` ＋ `permissionDecisionReason` | あり | internal/hooks/hooks.go:429 | あり | internal/hooks/hooks.go:503 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 出力：`hookSpecificOutput.additionalContext`（SessionStart・UserPromptSubmit で文脈に足す） | あり | internal/hooks/hooks.go:410 | あり | internal/hooks/hooks.go:437 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 終了コード 2：止める（stderr が理由）。SessionStart では止められず通知だけ | あり | internal/hooks/hooks.go:265 | あり | internal/hooks/hooks.go:270 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 終了コード 0・出力なし：通す | あり | internal/hooks/hooks.go:281 | あり | internal/hooks/hooks.go:278 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 終了コード 0・ただの文字列：文脈のフックでは文脈、PreToolUse では通知して通す | あり | internal/hooks/hooks.go:405 | あり | internal/hooks/hooks.go:426 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 終了コード 0・判定ではない JSON（契約のキーも値も無い） | あり | internal/hooks/hooks.go:300 | あり | internal/hooks/hooks.go:469 | 形が違う：gem-agent は判定として読み（止めない）黙って通す。lagent は `stray` として通知して通す（値の語彙 approve\|block・allow\|deny も確かめる） | **要判断**：裁定表で決める（RFP 既定は gem-agent を正。gem-agent の挙動は ADR-0044 の仕様で、lagent より緩い — 緩むことを表に書く） |
| その他の終了コード・起動失敗：通知して通す（fail open） | あり | internal/hooks/hooks.go:297 | あり | internal/hooks/hooks.go:294 | 両方 | 同名で持つ（Claude Code の形のまま） |
| タイムアウト：既定 10 秒、超えたら通す | あり | internal/hooks/hooks.go:36 | あり | internal/hooks/hooks.go:38 | 両方 | 同名で持つ（Claude Code の形のまま） |
| 注入する文脈の上限 8000 文字（超えた分は切って印を付ける） | あり | internal/hooks/hooks.go:41 | あり | internal/hooks/hooks.go:43 | 両方 | 同名で持つ（Claude Code の形のまま） |
| ツール名の別名：shell_exec→Bash、write_file→Write、edit_file→Edit、read_file→Read（matcher はどちらの名でも当たる） | あり | internal/hooks/hooks.go:79 | あり | internal/hooks/hooks.go:81 | 両方 | 同名で持つ（Claude Code の形のまま） |
| フックは機械の設定だけ（プロジェクトの設定には無い） | あり | internal/config/config.go:31 | あり | internal/config/config.go:31 | 両方 | 同名で持つ（Claude Code の形のまま） |


## 8. transcript・使用記録・テレメトリ

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| 記録 kind=`persistent_changes` | added,changed,cut,reason,removed,root | cmd/addedwatch.go:126 | added,changed,cut,reason,removed,root | cmd/addedwatch.go:127 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`agentic_search_usage` | model,question,rounds | cmd/agentsearch.go:193 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`library_log` | line | cmd/frontends.go:236 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`added_directories` | absorbed,granted | cmd/grant.go:321 | absorbed,granted | cmd/grant.go:325 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`librarian` | flagged,loaded,model,note,unknown | cmd/librarian.go:191 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`mcp_reload` | server,servers,tools | cmd/live.go:227 | server,servers,tools | cmd/live.go:256 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`skills_reload` | count | cmd/live.go:329 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`mcp_advertise` | servers,tools | cmd/mcpadvertise.go:261 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`model_retry` | attempt,cause,delay_ms,max,model,source,status | cmd/retrylog.go:47 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`riskbook_update` | action,decisions,in_force,runes,sessions | cmd/riskbook.go:115 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`resumed` | version | cmd/sessions.go:168 | version | cmd/sessions.go:169 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`session` | location,model,project,schema,version | cmd/sessions.go:175 | model,project,schema,version | cmd/sessions.go:176 | 形が違う：項目が違う：gem-agent だけ location | **要判断**：見出しに用途ごとのバックエンド（プロファイル名・kind）を足すか。location は kind=vertex のときだけ |
| 記録 kind=`summary_usage` | model,path | cmd/summarize.go:81 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`usage` | cached,model,output,prompt,source,thoughts,tool_prompt,total | cmd/usage.go:75 | cached,model,output,prompt,source,thoughts,tool_prompt,total | cmd/usage.go:27 | 両方 | **要判断**：model に加えてどのプロファイルか（名前・kind）を足すか。読む側（gem-usage-lens・agent-report）の手直しの量が決まる |
| 記録 kind=`web_search` | query,sources | cmd/web.go:72 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`web_fetch` | model,status,url | cmd/web.go:128 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`clear` | messages | internal/agent/agent.go:456 | messages | internal/agent/agent.go:471 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`mode_start` | auto_approve,read_only,read_only_auto | internal/agent/agent.go:705 | auto_approve,read_only | internal/agent/agent.go:650 | 形が違う：項目が違う：gem-agent だけ read_only_auto | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`mode_change` | by,setting,to | internal/agent/agent.go:723 | by,setting,to | internal/agent/agent.go:667 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`connection_lost` | error,round | internal/agent/agent.go:934 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`assistant_empty` | block_reason,finish_reason,output_tokens,prompt_tokens,round,thought_tokens | internal/agent/agent.go:973 | finish_reason,output_tokens,prompt_tokens,retried,round,thought_tokens | internal/agent/agent.go:927 | 形が違う：項目が違う：gem-agent だけ block_reason／lagent だけ retried | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`message` | attachments,content,denial,role,runtime_note,saved,text_part_sig,thought_part_sigs,tool_call_id,tool_calls,tool_name | internal/agent/agent.go:1196 | attachments,content,denial,role,runtime_note,saved,tool_call_id,tool_calls,tool_name | internal/agent/agent.go:1123 | 形が違う：項目が違う：gem-agent だけ text_part_sig,thought_part_sigs | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`tool_excluded` | name | internal/agent/agent.go:1423 | name | internal/agent/agent.go:1307 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`tool_not_advertised` | name | internal/agent/agent.go:1432 | name | internal/agent/agent.go:1315 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`hook_denied` | name,reason | internal/agent/agent.go:1444 | name,reason | internal/agent/agent.go:1326 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`ceiling_refused` | auto,ceiling,lane,name,reason | internal/agent/agent.go:1486 | ceiling,lane,name,reason | internal/agent/agent.go:1367 | 形が違う：項目が違う：gem-agent だけ auto | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`ceiling_lifted` | auto,ceiling,lane,name,reason | internal/agent/agent.go:1486 | ceiling,lane,name,reason | internal/agent/agent.go:1367 | 形が違う：項目が違う：gem-agent だけ auto | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`auto_decision` | approved,confidence,evaluator_model,key,lane,min_confidence,model,name,reason,tier | internal/agent/agent.go:1614 | approved,confidence,evaluator_model,key,lane,min_confidence,model,name,reason,tier | internal/agent/agent.go:1481 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`gate_decision` | credential_read,decision,deny_reason,detail,key,lane,must_prompt,name,no_standing,source | internal/agent/agent.go:1700 | credential_read,decision,deny_reason,detail,key,lane,must_prompt,name,no_standing,source | internal/agent/agent.go:1556 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`tool_late_return` | bytes,duration_ms,mutating,name,outcome | internal/agent/agent.go:1860 | bytes,duration_ms,mutating,name,outcome | internal/agent/agent.go:1712 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`notice` | message | internal/agent/agent.go:2080 | message | internal/agent/agent.go:1923 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`ceiling_auto` | quote | internal/agent/autoceiling.go:58 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 記録 kind=`compaction` | message,replaced | internal/agent/compact.go:92 | before,message,replaced | internal/agent/compact.go:159 | 形が違う：項目が違う：lagent だけ before | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`mcp_fault` | count,error,kind,round,sent,server,tool | internal/agent/remotefault.go:52 | count,error,kind,round,sent,server,tool | internal/agent/remotefault.go:52 | 両方 | 同名で持つ（gem-agent の形を土台に — RFP） |
| 記録 kind=`round_intervention` | cap,confidence,decision,detail,limit,progressing,reason,review_err,round,source,trigger | internal/agent/roundlimit.go:189 | cap,decision,detail,limit,round,source,trigger | internal/agent/roundlimit.go:94 | 形が違う：項目が違う：gem-agent だけ confidence,progressing,reason,review_err | 同名で持つ（項目は和集合。gem-agent の形を土台に — RFP） |
| 記録 kind=`tool_skipped` | — |  | detail,name,purpose | internal/agent/agent.go:1020 | lagent のみ | 同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる） |
| 記録 kind=`window_full` | — |  | round | internal/agent/agent.go:1075 | lagent のみ | 同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる） |
| 記録の封筒 `ts` | あり | internal/session/session.go:106 | あり | internal/session/session.go:105 | 両方 | 同名で持つ |
| 記録の封筒 `kind` | あり | internal/session/session.go:107 | あり | internal/session/session.go:106 | 両方 | 同名で持つ |
| 記録の封筒 `data` | あり | internal/session/session.go:108 | あり | internal/session/session.go:107 | 両方 | 同名で持つ |
| message の項目 `role` | あり | internal/llm/types.go:58 | あり | internal/llm/types.go:58 | 両方 | 同名で持つ |
| message の項目 `content` | あり | internal/llm/types.go:59 | あり | internal/llm/types.go:59 | 両方 | 同名で持つ |
| message の項目 `attachments` | あり | internal/llm/types.go:61 | あり | internal/llm/types.go:61 | 両方 | 同名で持つ |
| message の項目 `tool_calls` | あり | internal/llm/types.go:64 | あり | internal/llm/types.go:64 | 両方 | 同名で持つ |
| message の項目 `thought_part_sigs` | あり | internal/llm/types.go:67 | — |  | gem-agent のみ | Vertex プロファイルでのみ（Gemini の思考の署名の往復） |
| message の項目 `text_part_sig` | あり | internal/llm/types.go:69 | — |  | gem-agent のみ | Vertex プロファイルでのみ（Gemini の思考の署名の往復） |
| message の項目 `tool_name` | あり | internal/llm/types.go:72 | あり | internal/llm/types.go:67 | 両方 | 同名で持つ |
| message の項目 `tool_call_id` | あり | internal/llm/types.go:73 | あり | internal/llm/types.go:68 | 両方 | 同名で持つ |
| message の項目 `denial` | あり | internal/llm/types.go:81 | あり | internal/llm/types.go:74 | 両方 | 同名で持つ |
| message の項目 `runtime_note` | あり | internal/llm/types.go:89 | あり | internal/llm/types.go:80 | 両方 | 同名で持つ |
| message の項目 `saved` | あり | internal/llm/types.go:97 | あり | internal/llm/types.go:88 | 両方 | 同名で持つ |
| tool_calls[] の項目 `id` | あり | internal/llm/types.go:26 | あり | internal/llm/types.go:31 | 両方 | 同名で持つ |
| tool_calls[] の項目 `name` | あり | internal/llm/types.go:27 | あり | internal/llm/types.go:32 | 両方 | 同名で持つ |
| tool_calls[] の項目 `args` | あり | internal/llm/types.go:28 | あり | internal/llm/types.go:33 | 両方 | 同名で持つ |
| tool_calls[] の項目 `thought_signature` | あり | internal/llm/types.go:33 | — |  | gem-agent のみ | Vertex プロファイルでのみ（Gemini の思考の署名の往復） |
| tool_calls[] の項目 `args_error` | — |  | あり | internal/llm/types.go:39 | lagent のみ | 同名で持つ（lagent のみ。gem-agent の結果を変えないので入れる） |
| attachments[] の項目 `ref` | あり | internal/llm/types.go:40 | あり | internal/llm/types.go:46 | 両方 | 同名で持つ |
| attachments[] の項目 `kind` | あり | internal/llm/types.go:41 | あり | internal/llm/types.go:47 | 両方 | 同名で持つ |
| attachments[] の項目 `content` | あり | internal/llm/types.go:42 | あり | internal/llm/types.go:48 | 両方 | 同名で持つ |
| attachments[] の項目 `data` | あり | internal/llm/types.go:47 | あり | internal/llm/types.go:52 | 両方 | 同名で持つ |
| attachments[] の項目 `mime` | あり | internal/llm/types.go:48 | あり | internal/llm/types.go:53 | 両方 | 同名で持つ |
| attachments[] の項目 `uri` | あり | internal/llm/types.go:53 | — |  | gem-agent のみ | Vertex プロファイルでのみ（GCS に上げた添付の URI） |
| saved[] の項目 `path` | あり | internal/llm/types.go:102 | あり | internal/llm/types.go:93 | 両方 | 同名で持つ |
| saved[] の項目 `bytes` | あり | internal/llm/types.go:103 | あり | internal/llm/types.go:94 | 両方 | 同名で持つ |
| saved[] の項目 `sha256` | あり | internal/llm/types.go:104 | あり | internal/llm/types.go:95 | 両方 | 同名で持つ |
| saved[] の項目 `error` | あり | internal/llm/types.go:106 | あり | internal/llm/types.go:97 | 両方 | 同名で持つ |
| 使用記録 source=`main` | あり | internal/session/session.go:60 | あり | internal/session/session.go:61 | 両方 | 同名で持つ |
| 使用記録 source=`risk` | あり | internal/session/session.go:61 | あり | internal/session/session.go:62 | 両方 | 同名で持つ |
| 使用記録 source=`progress_review` | あり | internal/session/session.go:62 | あり | internal/session/session.go:63 | 両方 | 同名で持つ |
| 使用記録 source=`compact` | あり | internal/session/session.go:63 | あり | internal/session/session.go:64 | 両方 | 同名で持つ |
| 使用記録 source=`summarize_file` | あり | internal/session/session.go:64 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 使用記録 source=`web_search` | あり | internal/session/session.go:65 | — |  | gem-agent のみ | Vertex プロファイルでのみ |
| 使用記録 source=`web_fetch` | あり | internal/session/session.go:66 | — |  | gem-agent のみ | Vertex プロファイルでのみ |
| 使用記録 source=`agentic_file_search` | あり | internal/session/session.go:67 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 使用記録 source=`riskbook_learn` | あり | internal/session/session.go:68 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| 使用記録 source=`librarian` | あり | internal/session/session.go:70 | — |  | gem-agent のみ | 同名で持つ（gem-agent のみ。上位互換として入れる） |
| テレメトリ event=`session.start` | model:String,sandbox:Bool,auto_approve:Bool,mcp_servers:Int | internal/telemetry/telemetry.go:285 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`session.end` | （属性なし） | internal/telemetry/telemetry.go:292 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`turn.end` | rounds:Int,duration_ms:Int64,outcome:String | internal/telemetry/telemetry.go:295 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`tool.call` | tool:String,mutating:Bool,detail:String,purpose:String,duration_ms:Int64,outcome:String,lane:String | internal/telemetry/telemetry.go:324 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`tool.late_return` | tool:String,mutating:Bool,duration_ms:Int64,outcome:String,origin_session_id:String | internal/telemetry/telemetry.go:337 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`approval.decision` | tool:String,decision:String,source:String,must_prompt:Bool,reason:String,lane:String | internal/telemetry/telemetry.go:359 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`mode.change` | setting:String,to:String,by:String | internal/telemetry/telemetry.go:370 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`model.usage` | prompt_tokens:Int,output_tokens:Int,thought_tokens:Int,cached_tokens:Int,tool_prompt_tokens:Int,total_tokens:Int | internal/telemetry/telemetry.go:384 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`integration.reload` | kind:String,servers:Int,tools:Int | internal/telemetry/telemetry.go:397 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`compaction` | messages_summarised:Int,messages_kept:Int | internal/telemetry/telemetry.go:404 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリ event=`media.upload` | bytes:Int64,uri:String | internal/telemetry/telemetry.go:410 | — |  | gem-agent のみ | 同名で持つ（3 つの送り先で同じ形。lagent にはテレメトリが無いので lagent の利用者には新しく増える — RFP） |
| テレメトリの共通属性 `ServiceName` | semconv.ServiceName | internal/telemetry/telemetry.go:207 | — |  | gem-agent のみ | nagent に改名（service.name） |
| テレメトリの共通属性 `ServiceVersion` | semconv.ServiceVersion | internal/telemetry/telemetry.go:208 | — |  | gem-agent のみ | 同名で持つ |
| テレメトリの共通属性 `session.id` | attribute.String | internal/telemetry/telemetry.go:209 | — |  | gem-agent のみ | 同名で持つ |
| テレメトリの共通属性 `project.dir` | attribute.String | internal/telemetry/telemetry.go:210 | — |  | gem-agent のみ | 同名で持つ |
| テレメトリの共通属性 `agent` | attribute.String | internal/telemetry/telemetry.go:276 | — |  | gem-agent のみ | 同名で持つ（子のループの印） |
| Cloud Logging の logName `gem-agent` | あり | internal/telemetry/gcp.go:25 | — |  | gem-agent のみ | nagent に改名（Logs Explorer の問い合わせが変わる） |

- transcript の形式番号 `SchemaVersion = 2` は両方同じ（gem-agent internal/session/session.go:40、lagent internal/session/session.go:41）。

## 9. 読み書きするファイルとディレクトリ

| 項目 | gem-agent | 出典 | lagent | 出典 | 区分 | nagent での扱い（案） |
|---|---|---|---|---|---|---|
| `~/.config/<A>/config.toml` — 機械の設定 | あり | internal/config/config.go:539 | あり | internal/config/config.go:431 | 両方 | import で写す（~/.config/nagent/config.toml へ。表の形を変える — §4） |
| `~/.config/<A>/policy.toml` — 承認方針・プロジェクトの信頼・固定（pins）・コマンドの判定・MCP の除外（ランタイムが書く） | あり | internal/config/policyfile.go:166 | あり | internal/config/policyfile.go:166 | 両方 | import で写す（RFP：信頼の固定・承認方針） |
| `~/.config/<A>/mcp.json` — 機械の MCP サーバの一覧（Claude Code の形） | あり | internal/mcp/config.go:39 | あり | internal/mcp/config.go:43 | 両方 | import で写す（設定として） |
| `~/.config/<A>/risk-rules.md` — リスクの規則の基層（運用者が手で書く。ランタイムは読むだけ） | あり | internal/riskbook/store.go:18 | あり | internal/config/rulebook.go:17 | 両方 | import で写す（RFP：リスクの規則） |
| `~/.config/<A>/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md` — 機械の指示（全プロジェクトに効く） | あり | internal/instructions/instructions.go:112 | あり | internal/instructions/instructions.go:114 | 両方 | **要判断**：RFP の import の対象（設定・メモリ・信頼の固定・承認方針・リスクの規則）に明記が無い。設定として写すか |
| `~/.config/<A>/skills/<name>/SKILL.md` — 機械のスキル | あり | cmd/skills.go:24 | あり | cmd/skills.go:24 | 両方 | **要判断**：同上（写すならディレクトリごと複写。リンクにしない — ADR-0076） |
| `~/.local/state/<A>/` — 状態の根（<A>_STATE_DIR で変えられる） | あり | internal/statedir/statedir.go:37 | あり | internal/statedir/statedir.go:39 | 両方 | nagent の場所へ（~/.local/state/nagent） |
| `<state>/memory/global/<name>.md` — 機械全体のメモリ | あり | internal/memory/memory.go:73 | あり | internal/memory/memory.go:82 | 両方 | import で写す（RFP：メモリ） |
| `<state>/memory/projects/<esc>/<name>.md` — プロジェクトのメモリ | あり | internal/memory/memory.go:75 | あり | internal/memory/memory.go:84 | 両方 | import で写す（同上） |
| `<state>/sessions/projects/<esc>/<id>.jsonl` — transcript（使用記録もここ） | あり | internal/session/session.go:187 | あり | internal/session/session.go:190 | 両方 | 旧い場所に残す（import しない。nagent では再開しない — RFP） |
| `<state>/<esc>/.project` — プロジェクトのディレクトリの印（どのパスのものか） | あり | internal/statedir/statedir.go:48 | あり | internal/statedir/statedir.go:50 | 両方 | nagent の場所で新しく作る |
| `<state>/<esc>/work/<session-id>/（と scratch/）` — セッションの作業ディレクトリ（workdirs が一覧・削除） | あり | internal/workdir/workdir.go:115 | あり | internal/workdir/workdir.go:117 | 両方 | 写さない（セッションのもの）。`workdirs` は nagent の場所だけを見る |
| `<state>/<esc>/approved-cache/<session-id>/` — 承認したレーンのツールチェーンのキャッシュ | あり | internal/workdir/workdir.go:120 | あり | internal/workdir/workdir.go:122 | 両方 | 写さない |
| `<state>/<esc>/persistent.json` — 前のセッションの永続ファイルの写し（変化の検出） | あり | cmd/pins.go:385 | あり | cmd/pins.go:385 | 両方 | **要判断**：信頼の固定そのもの（pins）は policy.toml にある。これを写さないと初回に「変化あり」が出るか確かめて決める |
| `<state>/<esc>/added-persistent.json` — --add-dir 側の永続ファイルの写し | あり | cmd/addedwatch.go:70 | あり | cmd/addedwatch.go:72 | 両方 | **要判断**：persistent.json と同じ |
| `<state>/risk-rules/projects/<esc>/rules.md` — プロジェクトのリスクの規則（/riskbook learn が書く） | あり | internal/riskbook/store.go:39 | — |  | gem-agent のみ | import で写す（RFP：リスクの規則） |
| `プロジェクト/.gem-agent.toml・.lagent.toml` — プロジェクトの設定（信頼したときだけ読む） | あり | internal/config/config.go:107 | あり | internal/config/config.go:113 | 両方 | **要判断**：nagent は `.nagent.toml` を読む（RFP）。旧い名前を読まないとプロジェクトの承認の上書きが黙って消える。import はプロジェクトに書かないので、気づかせる手段を決める |
| `プロジェクト（と home までの祖先）/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md` — プロジェクトの指示 | あり | internal/instructions/instructions.go:25 | あり | internal/instructions/instructions.go:27 | 両方 | 同名で持つ（Claude Code の形のまま — RFP） |
| `プロジェクト/.mcp.json` — プロジェクトの MCP サーバ | あり | cmd/mcp.go:409 | あり | cmd/mcp.go:475 | 両方 | 同名で持つ（同上） |
| `プロジェクト/.claude/skills/<name>/SKILL.md` — プロジェクトのスキル | あり | cmd/trust.go:88 | あり | cmd/trust.go:88 | 両方 | 同名で持つ（同上） |
| `プロジェクト/.gitignore など` — 無視の規則（list_tree・search_files の [ignored]） | あり | internal/ignore/ignore.go:83 | あり | internal/ignore/ignore.go:85 | 両方 | 同名で持つ |
| `プロジェクト・/private/tmp・~ の '.<A>-lane-probe-*'` — 起動時のレーンの実測で作って消す一時ファイル | あり | internal/sandbox/lane.go:767 | あり | internal/sandbox/lane.go:763 | 両方 | nagent に改名（`.nagent-lane-probe-*`） |
| `$TMPDIR/<A>-clipboard-*.png` — 貼り付けた画像の一時ファイル | あり | cmd/clipboard.go:19 | あり | cmd/clipboard.go:19 | 両方 | nagent に改名 |
| `[telemetry].headers_file が指すファイル（0600 の JSON）` — OTLP の認証ヘッダ | あり | internal/config/config.go:278 | — |  | gem-agent のみ | 同名で持つ |
| `<LAGENT_LLM_TRACE>/<stamp>-request.json・-response.sse` — LLM の要求と応答の記録 | — |  | あり | internal/llm/openai.go:130 | lagent のみ | **要判断**：§5 の LAGENT_LLM_TRACE と同じ |

- RFP で新設の `~/.local/state/nagent/telemetry/`（0600 の JSONL、日ごと）はどちらにも無いので行に数えない。
- GCS（gcp.bucket）に上げる添付は機械の外の書き込み。gem-agent だけ（`internal/mediastore`）。

## 要判断の一覧

1. [1. CLI フラグ] （ルート） `--model` — プロファイル化した後、どの用途のどのプロファイルのモデルを上書きするかを詳細設計で決める（主モデルの用途が自然）
2. [1. CLI フラグ] （ルート） `--thinking` — gem-agent の段階語（minimal…xhigh・default）と lagent の reasoning_effort は語彙が違う。kind=openai のプロファイルで何に写すか決める
3. [2. サブコマンド] `completion` — cobra が黙って足す。持つなら明示し、要らないなら `CompletionOptions.DisableDefaultCmd` で外す
4. [3. スラッシュコマンドと入力の記法] `/thinking [level\|default]` — `--thinking` と同じ（kind=openai での語彙）
5. [4. 設定キー] config.toml：`gcp.bucket` — 添付の GCS 中継。Vertex のプロファイルの項目にするか、用途をまたぐ共通の表に残すか
6. [4. 設定キー] config.toml：`model.thinking` — プロファイルの項目にするのは確かだが、kind ごとの語彙をどう揃えるか
7. [4. 設定キー] config.toml：`model.risk_thinking` — 思考の段階を用途の側に置くかプロファイルの側に置くか（語彙の差もある）
8. [4. 設定キー] config.toml：`model.librarian_thinking` — model.risk_thinking と同じ
9. [4. 設定キー] config.toml：`mcp.advertise` — 語彙と既定が違う（gem-agent：all\|on-request・既定 all、lagent：deferred\|all・既定 deferred）。gem-agent を正とすると lagent の利用者は既定が変わる。import で deferred→on-request に写すか
10. [4. 設定キー] config.toml：`telemetry.enabled` — RFP は送り先（OTLP・Cloud Logging・ローカルのログ）ごとに有効にする形。いまの 1 つの enabled＋backend から形を変える
11. [4. 設定キー] config.toml：`telemetry.backend` — 同上（gcp は Cloud Logging の送り先に当たる）
12. [4. 設定キー] config.toml：`approval.model_tier` — lagent だけの自動承認のモデルの段の切り替え（off\|shell）。gem-agent の自動承認のモデルの段との対応を裁定表で決める
13. [5. 環境変数] プロジェクト（Vertex） — Vertex のプロファイルが複数あり得る。NAGENT_PROJECT がどのプロファイルに効くか決める
14. [5. 環境変数] プロジェクト（Google 標準） — 同上（標準の名前なので名前は残す。効き先を決める）
15. [5. 環境変数] ロケーション（Vertex） — GEMAGENT_PROJECT と同じ
16. [5. 環境変数] ロケーション（Google 標準） — 同上
17. [5. 環境変数] モデル名 — NAGENT_MODEL に改名。どのプロファイルに効くかは --model と同じ判断
18. [5. 環境変数] OpenAI 互換の provider — プロファイル単位の値を 1 つの環境変数で上書きする形を決める（NAGENT_ に改名は確か）
19. [5. 環境変数] OpenAI 互換の base_url — 同上
20. [5. 環境変数] OpenAI 互換の api_key — 同上
21. [5. 環境変数] reasoning_effort — 同上（--thinking の語彙の判断にも依る）
22. [5. 環境変数] LLM の要求・応答の記録先 — NAGENT_LLM_TRACE に改名するとして、kind=vertex で何を書くか（いまは OpenAI 互換の要求 JSON と SSE だけ）
23. [6. モデルに見せる組み込みツール] `read_document` — PDF はそのまま会話に添付してモデルが読む（Vertex の機能）。kind=openai で PDF をどうするか（Office は手元で抽出するので問題ない）
24. [7. フックの契約] 終了コード 0・判定ではない JSON（契約のキーも値も無い） — 裁定表で決める（RFP 既定は gem-agent を正。gem-agent の挙動は ADR-0044 の仕様で、lagent より緩い — 緩むことを表に書く）
25. [8. transcript・使用記録・テレメトリ] 記録 kind=`session` — 見出しに用途ごとのバックエンド（プロファイル名・kind）を足すか。location は kind=vertex のときだけ
26. [8. transcript・使用記録・テレメトリ] 記録 kind=`usage` — model に加えてどのプロファイルか（名前・kind）を足すか。読む側（gem-usage-lens・agent-report）の手直しの量が決まる
27. [9. 読み書きするファイルとディレクトリ] `~/.config/<A>/AGENTS.md・AGENT.md・CLAUDE.md・GEMINI.md` — 機械の指示（全プロジェクトに効く） — RFP の import の対象（設定・メモリ・信頼の固定・承認方針・リスクの規則）に明記が無い。設定として写すか
28. [9. 読み書きするファイルとディレクトリ] `~/.config/<A>/skills/<name>/SKILL.md` — 機械のスキル — 同上（写すならディレクトリごと複写。リンクにしない — ADR-0076）
29. [9. 読み書きするファイルとディレクトリ] `<state>/<esc>/persistent.json` — 前のセッションの永続ファイルの写し（変化の検出） — 信頼の固定そのもの（pins）は policy.toml にある。これを写さないと初回に「変化あり」が出るか確かめて決める
30. [9. 読み書きするファイルとディレクトリ] `<state>/<esc>/added-persistent.json` — --add-dir 側の永続ファイルの写し — persistent.json と同じ
31. [9. 読み書きするファイルとディレクトリ] `プロジェクト/.gem-agent.toml・.lagent.toml` — プロジェクトの設定（信頼したときだけ読む） — nagent は `.nagent.toml` を読む（RFP）。旧い名前を読まないとプロジェクトの承認の上書きが黙って消える。import はプロジェクトに書かないので、気づかせる手段を決める
32. [9. 読み書きするファイルとディレクトリ] `<LAGENT_LLM_TRACE>/<stamp>-request.json・-response.sse` — LLM の要求と応答の記録 — §5 の LAGENT_LLM_TRACE と同じ

## 気づいたこと

- RFP §2 の「サブコマンド（clean・sessions・trust・workdirs・version）」のうち `version` は lagent にしか無い。gem-agent では `gem-agent version` が サブコマンドにならず、最初のメッセージ「version」としてモデルに送られる（`--version` フラグは両方にある）。
- RFP の「スラッシュコマンド（20 個）」は片方の数。和集合は 22 個（`/quit`・`/exit` を 1 つと数えて）で、さらに `/mcp reload`・`/mcp load`・`/skills reload`・`/readonly auto`・`/riskbook show|reload|clear|learn` の下位の形がある。
- lagent には datetime・read_document・summarize_file・web_search・web_fetch・agentic_file_search・find_tools・agent_info が無い。逆に lagent にだけあるツールは無い。lagent にだけある運用者の面は `/remember`・`/forget`・`version`・`approval.model_tier`・`LAGENT_LLM_TRACE` と [llm] の表（バックエンドの指定）。
- lagent にはテレメトリ（OTLP・Cloud Logging）が全く無い。nagent でテレメトリを既定で有効にするローカルのログ（RFP）は、lagent の利用者には新しい書き込みになる。
- 同じ名前の `mcp.advertise` で語彙も既定も違う（all|on-request／deferred|all）。lagent の設定をそのまま読むと `deferred` が検証で拒まれる。
- フックの PreToolUse で、判定ではない JSON を lagent は通知し gem-agent は黙って通す。RFP の裁定表の項目と一致した（gem-agent は ADR-0044 の仕様）。
- `hooks.user_prompt_submit[].matcher` と `hooks.session_end[].matcher` は構造体にあるが、両方とも検証で拒む（書くと起動しない）。キーの一覧だけを見ると在るように見える。
- 環境変数で子へ渡す 3 つ（*_WORK_DIR・*_SESSION_ID・*_PROJECT_DIR）は、フックやスクリプトが読む契約。NAGENT_ への改名は運用者のスクリプトの書き換えを要する。
