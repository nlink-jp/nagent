#!/bin/bash
# 対応表を作り直す。リポジトリは読むだけ。
#   bash run.sh <gem-agent のパス> <lagent のパス>（測った版は gem-agent 97eb24f・lagent 8c9ad65）
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
GEM="${1:?usage: run.sh <gem-agent checkout> <lagent checkout>}"
LAG="${2:?usage: run.sh <gem-agent checkout> <lagent checkout>}"
mkdir -p "$here/raw"
cd "$here/extract"
for pair in "gem-agent:$GEM" "lagent:$LAG"; do
  name="${pair%%:*}"; repo="${pair#*:}"
  for m in flags commands toml defaults env envlit tools json slash telemetry paths records; do
    go run . "$repo" "$m" > "$here/raw/$name.$m.tsv"
  done
  git -C "$repo" rev-parse --short HEAD > "$here/raw/$name.commit"
done
python3 -I "$here/generate.py" "$GEM" "$LAG" > "$here/coverage-table.ja.md"
echo "wrote $here/coverage-table.ja.md"
