#!/bin/bash
# 段 7（詳細設計 §7 の 1）: lagent の固定点のテストと nagent のテストを、全パッケージで突き合わせる。
# 製品名を揃え、コメントを除いて、テスト関数の本体を比べる。
# usage: run.sh <out-dir> <lagent 8c9ad65 のチェックアウト> <nagent のチェックアウト>
#   out-dir は空の新しいディレクトリ。結果は <out-dir>/report.tsv（package、名前、区分）
#   区分: LAGENT_ONLY（nagent の同じパッケージに同じ名前が無い）、DIFF n（同じ名前で本体が違う。n は差の行数）、SAME
set -eu
OUT=${1:?usage}; LAG=${2:?usage}; NAG=${3:?usage}
TOOL=$(cd "$(dirname "$0")" && pwd)
(cd "$TOOL" && go build -o "$OUT/normalise" .)
pkgs() { (cd "$1" && { ls -d cmd internal/*/ 2>/dev/null; } | sed 's#/$##'); }
for p in $( (pkgs "$LAG"; pkgs "$NAG") | sort -u); do
  for side in lagent:"$LAG" nagent:"$NAG"; do
    name=${side%%:*}; root=${side#*:}
    dir="$OUT/norm/$name/$p"; mkdir -p "$dir/decls"
    files=$(ls "$root/$p"/*_test.go 2>/dev/null || true)
    [ -n "$files" ] && "$OUT/normalise" "$dir" $files
    for f in "$dir"/decls/*_test.go__Test*.go; do
      [ -e "$f" ] || continue
      b=$(basename "$f"); fn=${b#*__}; echo "${fn%.go} $f"
    done | sort -k1,1 > "$OUT/t_${name}_${p//\//_}"
  done
  L="$OUT/t_lagent_${p//\//_}"; N="$OUT/t_nagent_${p//\//_}"
  join -v1 -j1 "$L" "$N" | awk -v p="$p" '{print p"\t"$1"\tLAGENT_ONLY"}'
  join -j1 "$L" "$N" | while read -r n l g; do
    if cmp -s "$l" "$g"; then printf '%s\t%s\tSAME\n' "$p" "$n"
    else printf '%s\t%s\tDIFF %s\n' "$p" "$n" "$(diff "$l" "$g" | grep -c '^[<>]' || true)"; fi
  done
done > "$OUT/report.tsv"
awk -F'\t' '{split($3,a," "); c[a[1]]++} END {for (k in c) print k, c[k]}' "$OUT/report.tsv" | sort
