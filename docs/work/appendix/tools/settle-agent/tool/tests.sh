#!/bin/bash
# 再実行用: 正規化 → 宣言ごとの差 → テストの片側・同名異本体を一覧にする。
# usage: tests.sh <out-dir> <cli-series のチェックアウト>   （out-dir は空の新しいディレクトリ）
set -eu
OUT=${1:?usage: tests.sh <out dir> <cli-series checkout>}; ROOT=${2:?usage: tests.sh <out dir> <cli-series checkout>}; TOOL=$(cd "$(dirname "$0")" && pwd)
(cd "$TOOL" && go build -o normalise .)
for r in gem-agent lagent; do for p in agent session llm; do
  "$TOOL/normalise" "$OUT/norm/$r/$p" "$ROOT/$r/internal/$p"/*.go
done; done
cd "$OUT/norm"
for p in agent session llm; do
  echo "=== $p: 非テストの宣言の差"
  for f in $( (ls gem-agent/$p/decls; ls lagent/$p/decls) | grep -v '_test.go__' | sort -u); do
    a=gem-agent/$p/decls/$f; b=lagent/$p/decls/$f
    if [ -f "$a" ] && [ -f "$b" ]; then n=$(diff "$a" "$b" | grep -c '^[<>]' || true); [ "$n" -gt 0 ] && echo "DIFF $n $f"
    elif [ -f "$a" ]; then echo "GEM  $f"; else echo "LAG  $f"; fi
  done
  for r in gem-agent lagent; do
    for f in $r/$p/decls/*_test.go__Test*.go; do b=$(basename "$f"); fn=${b#*__}; echo "${fn%.go} $f"; done | sort -k1,1 > "$OUT/t_${r}_$p"
  done
  echo "=== $p: 同名で本体が違うテスト"
  join -j1 "$OUT/t_gem-agent_$p" "$OUT/t_lagent_$p" | while read -r n g l; do cmp -s "$g" "$l" || echo "  $n $(diff "$g" "$l" | grep -c '^[<>]' || true)"; done
  echo "=== $p: gem-agent だけのテスト"; join -v1 -j1 "$OUT/t_gem-agent_$p" "$OUT/t_lagent_$p" | awk '{print "  "$1}'
  echo "=== $p: lagent だけのテスト";   join -v2 -j1 "$OUT/t_gem-agent_$p" "$OUT/t_lagent_$p" | awk '{print "  "$1}'
done
