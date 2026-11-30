**タイトル:** 引数が `null` のツールの呼び出しが、ツールの既定で動く

**リポジトリ:** nlink-jp/lagent（8c9ad65 で見つけた。10237de でもまだ残っている。以下の行番号は 10237de のもの）

> 提出した英語の原文（[lagent-null-arguments.md](../../../en/work/issues/lagent-null-arguments.md)）の日本語訳。原本は英語。

## 何が起きるか

`accumulator.response` は、各ツールの呼び出しの引数を `json.Unmarshal([]byte(raw), &args)` で `map[string]any` に読み込む（`internal/llm/openai.go:644`）。文が `null` のとき、`json.Unmarshal` はエラーを返さず、マップを nil のままにする。`ArgsError` は空のままで、`Args` は nil だ。そのため実行側は、引数なしで呼ばれたものとしてツールを動かす。つまり、ツールの既定で動く。

## 意図したものに見えない理由

ArgsError があるのは、引数が JSON のオブジェクトでない呼び出しを、理由を付けて断るためだ。推測の引数や既定の引数で動かすことは決してしない（lagent#2）。`null` はオブジェクトではないのに、呼び出しは断られない。隣の場合、つまり出力の上限で切られて始まりもしなかった引数は、同じ理由で `ArgsNotBegun` としてすでに断られる。

## お願い

読み込みが成功したのにマップが nil なら、ArgsError として扱ってほしい。例えば "arguments are null, not a JSON object"。引数が `null` のツールの呼び出しをストリームで流すテストで固定できる。呼び出しが ArgsError を持ち、Args を持たないことを確かめる。
