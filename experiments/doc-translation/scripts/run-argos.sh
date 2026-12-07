#!/usr/bin/env bash
# Argos Translate を、リポジトリの外の作業ディレクトリに入れて動かす。
# 作業ディレクトリには、Python の仮想環境、翻訳モデル、Argos のデータを置く。
#
#   scripts/run-argos.sh <work-dir> placeholder
#   scripts/run-argos.sh <work-dir> raw
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "usage: $0 <work-dir> <raw|placeholder>" >&2
  exit 2
fi
work=$1
mode=$2
here=$(cd "$(dirname "$0")/.." && pwd)

model_url=https://argos-net.com/v1/translate-en_ja-1_1.argosmodel
model=$work/translate-en_ja-1_1.argosmodel

mkdir -p "$work"
if [[ ! -x $work/venv/bin/python ]]; then
  uv venv -q -p 3.12 "$work/venv"
  VIRTUAL_ENV=$work/venv uv pip install -q argostranslate==1.11.0
fi
if [[ ! -f $model ]]; then
  curl -sSL -o "$model" "$model_url"
fi

# Argos はモデルを XDG_DATA_HOME の下に展開する。ホームの下を汚さないよう、作業ディレクトリに向ける。
export XDG_DATA_HOME=$work/data
export XDG_CACHE_HOME=$work/cache

/usr/bin/time -l "$work/venv/bin/python" -I "$here/argos/translate.py" \
  --model "$model" \
  --units "$here/results/units.json" \
  --out "$here/results/argos-$mode" \
  --mode "$mode"
