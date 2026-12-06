#!/usr/bin/env bash
# 計測に使うコードに変異を1つずつ入れ、単体テストが落ちることを確かめる。Mac でも動く。
# 実験の実行中にソースを書き換えないよう、このディレクトリを一時ディレクトリに写してから変異を入れる。
#
#   ./mutate.sh
set -euo pipefail
SRC="$(cd "$(dirname "$0")" && pwd)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

# <ファイル>|<置き換える前>|<置き換えた後>|<説明>。置き換えは正規表現でなく文字列のまま行う。
MUTATIONS=(
  'internal/latency/latency.go|math.Ceil(0.95*float64(n))|math.Floor(0.95*float64(n))|95パーセンタイルを ceil でなく floor で選ぶ'
  'internal/latency/latency.go|strings.HasPrefix(e.Name, name+"-")|strings.HasPrefix(e.Name, name)|binding を名前の前置きだけで対応させる（-011 が -01 に混ざる）'
  'internal/latency/latency.go|s.End = e.Stage|s.End = e.Received|終わりを binding の stageTimestamp でなく requestReceivedTimestamp にする'
  'internal/latency/latency.go|s.Start = e.Received|s.Start = e.Stage|始まりを Deployment の requestReceivedTimestamp でなく stageTimestamp にする'
  'internal/latency/latency.go|s.Complete = created && s.Bindings == pods|s.Complete = created|binding がそろわない送信も数える'
  'internal/ebpfrec/ebpfrec.go|if i == 0 {|if i == -1 {|スタックにリンクレジスタ（すぐ上の呼び出し元）を入れない'
  'internal/sites/sites.go|!keep(c.Name, b.FileOf(c))|false|Kubernetes のリポジトリの外の関数も選ぶ'
  'internal/sites/sites.go|le.Address >= fn.Entry && le.PrologueEnd|le.Address >= fn.Entry|プロローグの後でなく関数の入口に置く'
  'internal/metrics/metrics.go|/ wall * 100|/ wall * 10|CPU 使用率の単位を間違える'
)

cp -R "$SRC/." "$TMP/"
rm -rf "$TMP/results"
cd "$TMP"
go test ./internal/... >/dev/null || { echo "tests fail without mutation"; exit 1; }

fail=0
for m in "${MUTATIONS[@]}"; do
  IFS='|' read -r file from to desc <<<"$m"
  cp "$SRC/$file" "$TMP/$file"
  # shellcheck disable=SC2016 # $ENV{...} は perl の変数。
  FROM="$from" TO="$to" perl -pi -e 's/\Q$ENV{FROM}\E/$ENV{TO}/' "$TMP/$file"
  if cmp -s "$SRC/$file" "$TMP/$file"; then
    echo "NOT APPLIED: $desc"
    fail=1
    continue
  fi
  if go test ./internal/... >/dev/null 2>&1; then
    echo "SURVIVED:    $desc"
    fail=1
  else
    echo "killed:      $desc"
  fi
  cp "$SRC/$file" "$TMP/$file"
done
exit "$fail"
