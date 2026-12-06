#!/usr/bin/env bash
# results/debug-*.txt から、確かめる項目ごとの結果の表（results/debug-summary.tsv）を作る。
# 項目:
#   stop      (*EtcdServer).Txn のブレークポイントで止まった
#   args      止まった位置で引数 s、ctx、r を読めた（unreadable や optimized away でない）
#   src       止まった行のソースコード（=> の行）が手元の v3_server.go の `func (s *EtcdServer) Txn` と一致した
#   frame1    フレーム 1 のソースコードの行が手元の key.go の `s.kv.Txn(ctx, r)` と一致した
#   frame3    フレーム 3（etcd の api モジュール）のソースコードの行を読めた
#   frame5    フレーム 5（モジュールキャッシュの依存）のソースコードの行を読めた
#   ctx200    2つ目のブレークポイントで ctx が nil でない（最適化では nil になる）
#   optwarn   Delve が「最適化された関数をデバッグしている」と警告した
#   locals    2つ目のブレークポイントでローカル変数 resp と err を読めた
set -uo pipefail
cd "$(dirname "$0")/results"
{
  printf 'file\tstop\targs\tsrc\tframe1\tframe3\tframe5\tlocals\tctx200\toptwarn\n'
  for f in debug-*.txt; do
    [ "$f" = debug-summary.tsv ] && continue
    stop=NG
    grep -q '(hits ' "$f" && stop=OK
    sec2=$(sed -n '/^"--- 2\./,/^"--- 3\./p' "$f")
    args=NG
    if grep -q '^s = ' <<<"$sec2" && grep -q '^ctx = ' <<<"$sec2" && grep -q '^r = ' <<<"$sec2" &&
      ! grep -E '^(s|ctx|r) = ' <<<"$sec2" | grep -Eq 'unreadable|optimized'; then args=OK; fi
    src=NG
    sec4=$(sed -n '/^"--- 4\./,/^"--- 5\./p' "$f")
    grep -q '^=> *[0-9]*:.*func (s \*EtcdServer) Txn(' <<<"$sec4" && src=OK
    frame1=NG
    sec6=$(sed -n '/^"--- 6\. /,/^"--- 6b/p' "$f")
    grep -q '^=> *[0-9]*:.*s.kv.Txn(ctx, r)' <<<"$sec6" && frame1=OK
    frame3=NG
    sec6b=$(sed -n '/^"--- 6b/,/^"--- 6c/p' "$f")
    grep -q '^=> *[0-9]*:' <<<"$sec6b" && frame3=OK
    frame5=NG
    sec6c=$(sed -n '/^"--- 6c/,/^"--- 7\./p' "$f")
    grep -q '^=> *[0-9]*:' <<<"$sec6c" && frame5=OK
    locals=NG
    sec8=$(sed -n '/^"--- 8\./,/^"--- 9\./p' "$f")
    if grep -q '^resp = ' <<<"$sec8" && grep -q '^err = ' <<<"$sec8" &&
      ! grep -E '^(resp|err) = ' <<<"$sec8" | grep -Eq 'unreadable|optimized'; then locals=OK; fi
    ctx200=NG
    { grep -E '^ctx = ' <<<"$sec8" | grep -vq ' nil$'; } && ctx200=OK
    optwarn=なし
    grep -q 'debugging optimized function' "$f" && optwarn=あり
    printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "${f%.txt}" "$stop" "$args" "$src" "$frame1" "$frame3" "$frame5" "$locals" "$ctx200" "$optwarn"
  done
} | tee debug-summary.tsv
