**タイトル:** OpenAI のクライアントが ArgsError を設定するが誰も読まず、ツールが nil の引数で動く

**リポジトリ:** nlink-jp/lagent（8c9ad65 で見つけた）

> 提出した英語の原文（[lagent-argserror.md](../../../en/work/issues/lagent-argserror.md)）の日本語訳。原本は英語。

## 何が起きるか

モデルのツールの呼び出しの引数が JSON のオブジェクトでないとき、OpenAI 互換のクライアントは `ToolCall.Args = nil` とし、理由を `ToolCall.ArgsError` に記録する（`internal/llm/openai.go:636`）。このフィールドのコメントが約束を述べている。実行側は理由をモデルに返し、ツールを動かさない（`internal/llm/types.go:34-39`）。

`internal/llm` とセッションのテストの外に、`ArgsError` を読むコードは無い。エージェントは呼び出しをいつもどおり先へ渡す。そのため承認の段とツールには、引数の無い呼び出しが届く。

## 根拠

```
$ grep -rn ArgsError --include='*.go' . | grep -v _test.go
internal/llm/types.go:34:	// ArgsError is set when the model's arguments were not a JSON
internal/llm/types.go:39:	ArgsError string `json:"args_error,omitempty"`
internal/llm/openai.go:636:			tc.ArgsError = fmt.Sprintf("arguments are not a JSON object: %v", err)
```

## 提案する変更

実行側で、承認の段の前に `ArgsError` を読む。それを持つ呼び出しでは、理由をツールの結果としてモデルに返し、transcript に記録し、承認もツールも動かさない。この 3 つを固定するテストを足す。
