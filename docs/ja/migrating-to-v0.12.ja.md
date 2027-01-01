# v0.11 から v0.12 へ移る

v0.12 は、モデルの設定の置き場所を変えました。v0.11 までの `config.toml` のままでは、
v0.12 は起動しません。この文書は、v0.11 を使っている人が上から順に進めれば
移行が終わるように書いています。

- 設定を移すのは `nagent migrate` です。ファイルを書く前に、用途ごとのモデルと送信先が
  移行前と変わらないことを確認します。
- 元のファイルは `config.toml.before-migrate` として残ります。
- セッションの記録、メモリ、承認の設定、MCP サーバーの定義、スキル、手順書セット、
  台帳は変わりません。確認済みの手順書のフィンガープリントも変わりません。

v0.11 より前の版から更新するときは、途中の版の変更も
[CHANGELOG](../../CHANGELOG.md) で確認してください。

## 1. 何が変わったか

| v0.11 まで | v0.12 | あなたがすること |
|---|---|---|
| モデルの設定（`[backend.<name>]`・`[model.<use>]`・`[models.<set>.<use>]` の表）を `config.toml` に書く | 隣のモデル設定ファイル `models/<name>.toml` に書く。`config.toml` は `[model]` の `set` でそのファイルを指定する | `nagent migrate` で移す（[3 章](#3-手順)） |
| `--model` で起動ごとにモデルを替える | フラグは無い。付けるとエラーで止まる | モデル設定ファイルを替える（[4.1](#41-モデルを替える)） |
| `NAGENT_MODEL` など 8 つの環境変数で、モデルの設定を与える | 読まない。どれかが設定されていると、どのコマンドもエラーで止まる | ファイルに書いて unset する（[4.2](#42-環境変数で与えていた値)） |
| `GOOGLE_CLOUD_PROJECT`・`GOOGLE_CLOUD_LOCATION` で、プロジェクトと場所を与える | 読まない（設定されていても止まらない） | `project` と `location` をファイルに書く（[4.2](#42-環境変数で与えていた値)） |
| Cloud Logging のプロジェクトは、モデルのプロファイルから決まる | `[telemetry.cloud_logging]` の `project` に書く。有効なのに書かれていないとエラーで止まる | `nagent migrate` が追記する |
| 空の値のフラグ（`-p ""` など）は、フラグが無いものとして扱う | エラーで止まる | スクリプトを直す（[4.4](#44-空の値のフラグ)） |

## 2. 始める前に確認すること

次の 4 つを確認します。下のコマンドは、変数の名前だけを表示し、値は表示しません。

**設定ファイルはいくつあるか。** `--config` で使い分けているファイルがあれば、
それぞれを移します。

**モデルの設定の環境変数があるか。**

```sh
env | grep -o '^NAGENT_[A-Z_]*'
grep -o 'NAGENT_[A-Z_]*' ~/.zshrc
```

[4.2](#42-環境変数で与えていた値) の表にある 8 つのどれかが表示されたら、unset が必要です。
ほかのシェルの設定ファイルを使っていれば、同じように調べます。表に無い変数
（`NAGENT_STATE_DIR` など）は、そのままで構いません。

**`--model` を使っている場所があるか。** シェルのエイリアス、スクリプト、ほかの
ツールの設定を調べます。

**worker を入れているか。**

```sh
nagent worker status
```

`worker: not registered` と表示されれば、入っていません。

確認が終わったら、**先に nagent を更新し、その後で設定を移します。** `nagent migrate` は
v0.12 のコマンドです。v0.11 は移した後の設定では起動せず、v0.12 は移す前の設定では
起動しません。そのため、更新してから移し終えるまで、nagent は起動しません。

worker を入れているときは、そのあいだ worker も何も起動しません。

- 承認済みのタスクは台帳に残ったまま待ち、試行の回数は減りません。
- 時刻で動く手順書も、そのあいだは実行されません。

## 3. 手順

### 3.1 更新する

```sh
brew upgrade nlink-jp/tap/nagent
nagent --version
```

`nagent version v0.12.0`、またはそれより新しい版が表示されれば、次へ進みます。

### 3.2 不要になった環境変数を削除する

2 章で見つけた 8 つの変数を unset し、シェルの設定ファイルからも消します。
設定されたままだと、`nagent migrate` も含めて、どのコマンドもエラーで止まります。

変数で与えていた値は、ファイルに書きます。この時点では、今の `config.toml` の
対応する表に書いてください（たとえば `NAGENT_PROJECT` の値は、`[backend.<name>]` の `project`）。
書いておけば、次の `nagent migrate` が、ほかの行と一緒にモデル設定ファイルへ移します。
書き忘れていても、`nagent migrate` は何も書かずに、足りない項目を表示します。

### 3.3 書くものを見る

```sh
nagent migrate --dry-run
```

ファイルには何も書かず、これから書くものの一覧を表示します。v0.11 のサンプルの `config.toml` では、
次のように表示されます。

```text
nagent migrate: ~/.config/nagent/config.toml

  write   ~/.config/nagent/models/gemini.toml
            the model settings file config.toml names
            [backend.gemini] [model.main] [model.risk] [model.summary] [model.librarian]
  copy    ~/.config/nagent/config.toml.before-migrate
            config.toml as it is now
  rewrite ~/.config/nagent/config.toml
            adds     [model] set = "gemini"
            removes  [backend.gemini] (line 15)
            removes  [model.main] (line 102)
            removes  [model.risk] (line 135)
            removes  [model.summary] (line 149)
            removes  [model.librarian] (line 155)
            every other line stays as it is

Checked: the new files load, and each use resolves to the same backend, model, thinking level and context window as config.toml gives it now. Approved runbook entries keep their fingerprints.

dry run: nothing was written
```

読み方は次のとおりです。

| 行 | 意味 |
|---|---|
| `write` | 新しく作るモデル設定ファイル。名前は、main が使うプロファイルの名前です |
| `copy` | 元のファイルのコピー |
| `rewrite` | 書き直す `config.toml`。追加する行と、取り除く表が並びます。ほかの行は変わりません |
| `keep` | すでにあり、内容も書こうとするものと同じなので、そのままにするファイル |
| `Checked:` | 新しいファイルが読み込めて、用途ごとの送信先が移行前と変わらないことを確認した、という報告 |

`Checked:` の行が出ず、理由を表示して止まったときは、何も書かれていません。表示された
理由に従って直し、もう一度実行します（[5 章](#5-表示されるメッセージと対処)）。

### 3.4 移す

```sh
nagent migrate
```

同じ一覧を表示し、確認を求めてから書きます。最後に `done: N file(s) written` と表示
されれば完了です。端末の無い環境では、`--yes` を付けたときだけ書きます。

### 3.5 ほかの設定ファイルも移す

`--config` で使い分けているファイルがあれば、1 つずつ移します。

```sh
nagent migrate --dry-run --config <パス>
nagent migrate --config <パス>
```

モデル設定ファイルは、その設定ファイルの隣の `models/` に作られます。名前は、main が
使うプロファイルの名前です。2 つの設定ファイルで同じ名前になり、内容が違うときは、
`nagent migrate` は置き換えずに止まります。そのときは `--set <名前>` で、別の名前を
付けます。

### 3.6 起動して確認する

```sh
nagent
```

起動時に `model settings <name> (<path>)` の行が表示され、その下に用途ごとの
`uses` の行が並びます。`uses` の行が v0.11 のときと同じなら、モデルと送信先は
変わっていません。

### 3.7 worker に読み込み直させる

worker を入れているときだけ行います。

```sh
nagent worker reload
nagent worker status
```

`reload` を実行すると、worker は移した後の設定で自動的に再起動します。実行中の
仕事があれば、終わるのを待ちます。`status` の 1 行目が `worker: starting` のあいだは、
数秒おいて状態をもう一度表示します。次の 3 つがそろえば完了です。

- 1 行目が `worker: running`
- `version:` が v0.12.0、またはそれより新しい版
- `notice:` の行に `the configuration does not load` が無い

worker を `nagent worker run` で手動で動かしているときは、自動では再起動しません。
止めてから、もう一度起動します。

## 4. これまでのやり方の置き換え

### 4.1 モデルを替える

`--model` はありません。モデルを替えるには、モデル設定ファイルを替えます。方法は
2 つあります。

**いつも使うモデルを替える。** `config.toml` の `set` を、別のモデル設定ファイルの
名前に書き換えます。

```toml
[model]
set = "local"
```

**起動ごとに使い分ける。** 設定ファイルを 2 つ持ち、それぞれで別のモデル設定ファイルを
指定します。どちらを使うかは、起動時に `--config` で選びます。

```text
~/.config/nagent/
  config.toml          [model] set = "gemini"
  local.toml           [model] set = "local"
  models/gemini.toml
  models/local.toml
```

```sh
nagent                                       # gemini のモデルで
nagent --config ~/.config/nagent/local.toml  # local のモデルで
```

設定ファイルごとに、MCP のプリロードや監査ログなど、モデル以外の設定も変えられます。
モデル設定ファイルのサンプルは、リポジトリの `examples/models/` にあります。

起動ごとに変えられるのは、main の思考レベルだけです（`--thinking`）。

### 4.2 環境変数で与えていた値

| 読まなくなった環境変数 | 代わりに書く項目（モデル設定ファイル） |
|---|---|
| `NAGENT_MODEL` | `[model.main]` の `name` |
| `NAGENT_PROJECT` | `[backend.<name>]` の `project` |
| `NAGENT_LOCATION` | `[backend.<name>]` の `location` |
| `NAGENT_PROVIDER` | `[backend.<name>]` の `provider` |
| `NAGENT_BASE_URL` | `[backend.<name>]` の `base_url` |
| `NAGENT_API_KEY` | `[backend.<name>]` の `api_key_file`（キーを入れた 0600 のファイルを指定する） |
| `NAGENT_LLM_TRACE` | `[backend.<name>]` の `trace` |
| `NAGENT_REASONING_EFFORT` | `[model.main]` の `thinking` |

- この 8 つのどれかが設定されていると、どのコマンドもエラーで止まります（`--help`・
  `--version`・`nagent help` と、シェルの補完は除きます）。変数で指定したのとは別のモデルや送信先で、
  利用者が気付かないまま動くのを防ぐためです。
- `GOOGLE_CLOUD_PROJECT` と `GOOGLE_CLOUD_LOCATION` は、ほかのツールも使う変数なので、
  設定されていても止まりません。ただし nagent は読まず、プロジェクトと場所には、
  プロファイルの `project` と `location` に書いた値を使います。これまでその変数の
  値で動いていたなら、移した後のモデル設定ファイルの値を確認してください。
- `GOOGLE_VERTEX_BASE_URL` が設定されていると、`vertex` のプロファイルに接続するときに
  エラーで止まります。unset してください。
- キーは環境変数に置かず、`~/.config/nagent/keys/` の下の 0600 のファイルに置いて、
  `api_key_file` で指定します。

### 4.3 手順書と観点の model_set

手順書の `model_set` は、これまでの名前のまま使えます。`[models.<set>.<use>]` のモデル設定は、
`nagent migrate` が名前ごとに `models/<set>.toml` へ移します。`model_set` を書いていないか
`default` と書いた手順書は、`config.toml` の `set` で指定したファイルのモデルで動きます。

移してもフィンガープリントは変わらないので、手順書の再確認や再承認は必要ありません。

### 4.4 空の値のフラグ

値を取るフラグに空の値を渡すと、エラーで止まります。v0.11 までは、フラグが無いものとして
扱っていました。たとえば `-p "$PROMPT"` は、変数が空だと、対話セッションが
始まっていました。

スクリプトで、空になり得る変数をフラグに渡しているなら、空のときはフラグごと
外します。

```sh
nagent ${ALLOW:+--allow} ${ALLOW:+"$ALLOW"} -p "$PROMPT"
```

この書き方は、sh・bash・zsh のどれでも動きます。`-p` のように必ず必要な値は、渡す前に
スクリプトで空でないことを確認します。

## 5. 表示されるメッセージと対処

| 表示される文（先頭部分） | 意味 | すること |
|---|---|---|
| `unknown key(s) in …config.toml: backend, …` で始まり、`nagent migrate` の案内で終わる | `config.toml` が v0.11 までの形 | `nagent migrate`（[3 章](#3-手順)） |
| `nagent no longer reads model settings from the environment, …` | 8 つの環境変数のどれかが設定されている。変数の名前と、代わりに書く項目も表示されます | ファイルに書いて unset（[4.2](#42-環境変数で与えていた値)） |
| `--model is no longer a flag: …` | `--model` を付けて起動した | フラグを外し、モデル設定ファイルを替える（[4.1](#41-モデルを替える)） |
| `-p was given an empty prompt: …`（ほかのフラグも同じ形） | フラグの値が空 | スクリプトを直す（[4.4](#44-空の値のフラグ)） |
| `[telemetry.cloud_logging] is enabled and names no project …` | Cloud Logging が有効で、プロジェクトが書かれていない | `[telemetry.cloud_logging]` に `project` を書く |
| `nothing to move: …` | その設定ファイルは、もう移してある | 何もしない |
| `nagent migrate` が、理由を表示し、何も書かずに止まる | 新しいファイルでは送信先が移行前と変わってしまう、同じ名前で内容の違うファイルがすでにある、そのままの文字列では移せない書き方がある、のどれか | 表示された理由に従って直し、もう一度実行する。移せない書き方のときは手で移す（[手引きの 2.8](manual.ja.md#28-v011-までの設定ファイルを移す)） |
| `nagent worker status` の `notice: the configuration does not load, …` | worker が、移す前の設定で起動している | `nagent migrate` の後で `nagent worker reload` |
| `nagent worker status` の `worker: starting` | worker が起動したばかり | 数秒おいて、もう一度実行する |

## 6. 元に戻す

設定を移す前に戻すには、コピーを元の名前に戻します。

```sh
cp ~/.config/nagent/config.toml.before-migrate ~/.config/nagent/config.toml
```

この形の設定で起動するのは、v0.11 までの nagent です。v0.12 はこの設定では起動せず、
`nagent migrate` を案内します。`models/` に作られたファイルは、v0.11 は読まないので、
残っていても動きは変わりません。

v0.11.0 そのものは、[リリースのページ](https://github.com/nlink-jp/nagent/releases/tag/v0.11.0)に
あります。

## 7. もっと詳しく

- [手引きの 2.8](manual.ja.md#28-v011-までの設定ファイルを移す) — `nagent migrate` が書くもの、
  手で移す手順
- [手引きの 2.4](manual.ja.md#24-設定ファイルを作る) — 2 つのファイルの形
- [手引きの 15.11](manual.ja.md#1511-モデルの設定は環境変数から読まない) — 読まなくなった環境変数
- [手引きの 18.11](manual.ja.md#1811-nagent-を更新したあと) — worker を入れた Mac での更新
- [設定のリファレンス](reference/configuration.ja.md) — すべての項目
- [CHANGELOG](../../CHANGELOG.md) — v0.12.0 の変更の一覧
