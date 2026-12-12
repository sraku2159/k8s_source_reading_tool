#!/usr/bin/env bash
# results/ から、記録（docs/experiments/0009-apiserver-etcd-correlation.md）の値をまとめて表示する。
set -euo pipefail
cd "$(dirname "$0")"
A=${ANALYZE:-/home/claude/exp48/bin/analyze}
ev() { zcat "results/$1/events-$2.jsonl.gz"; }

echo "## 時間、CPU、メモリ、取り付けの時間"
for c in none none-tc0 a b c cmin cloop; do
  "$A" timing "results/$c" | grep -v $'\thits\t'
  [ -f "results/$c/attach.txt" ] && echo "$c	$(cat "results/$c/attach.txt")"
done
echo; echo "## 命中回数（待っているあいだは1分あたり、測った送信は1回の送信あたり）"
for c in a b c cmin cloop; do "$A" timing "results/$c" | grep $'\thits\t'; done

echo; echo "## 書き込みごとのつながり"
"$A" corr results/a keyrev
"$A" corr results/c keyrev
"$A" corr results/cmin keyrev
"$A" corr results/cloop keyrev
"$A" corr results/b traceparent
"$A" corr results/b-off traceparent
"$A" corr results/cross cross | grep -v '^# differ\|^# only' || true
echo "# cross: 一致しなかったものの内訳"
"$A" corr results/cross cross | grep '^# differ\|^# only' | sed 's/ [^ ]*\/[0-9]*\/[0-9]* / /' | cut -c1-200 | head -20 || true

echo; echo "## watch の関連付けを、キーと revision 以外の観測で確かめる"
for c in a c cmin cloop; do "$A" watchcheck "results/$c"; done

echo; echo "## 案B（設定なし）: etcd が受けたメタデータのキーごとの、値の種類の数"
ev b-off etcd | jq -r 'select(.point=="etcdUnaryMD") | .vars.md' |
  grep -o '"[^"]*": \["[^"]*"\]' | sort | uniq -c | awk '{c[$2]++; n[$2]+=$1} END {for (k in c) print k, "values="c[k], "seen="n[k]}' | sort

echo; echo "## watch のストリームのメタデータ（cross）: ストリームを開いた回数と、watch の通知の数"
echo "stream-md $(ev cross etcd | jq -r 'select(.point=="etcdStreamMD") | .vars["info.FullMethod"]' | sort | uniq -c | tr '\n' ' ')"
echo "stream-md-with-traceparent $(ev cross etcd | jq -r 'select(.point=="etcdStreamMD") | .vars.md' | grep -c traceparent || true)"
echo "etcd-notify $(ev cross etcd | jq -r 'select(.point=="etcdNotify") | .point' | wc -l)"

echo; echo "## 案C: イベントを含む Send の WatchId と、送った goroutine（gRPC のストリームごとの sendLoop）"
ev c etcd | jq -r 'select(.point=="etcdWatchSend" and .vars["len(m.Events)"] != "0") |
  [.vars["m.WatchId"], .gid, (.vars["string(m.Events[0].Kv.Key)"] | split("/")[2])] | @tsv' |
  sort | uniq -c | awk '{print "watchId="$2, "goroutine="$3, "resource="$4, "sends="$1}'
echo "sends-by-events $(ev c etcd | jq -r 'select(.point=="etcdWatchSend") | .vars["len(m.Events)"]' | sort | uniq -c | tr '\n' ' ')"

echo; echo "## 案B の変形（設定なし、クライアントが traceparent を付ける）"
if [ -d results/b-passthrough ]; then
  tp=$(cat results/b-passthrough/sent-traceparent.txt); tid=$(echo "$tp" | cut -d- -f2)
  echo "http codes: $(tr '\n' ' ' < results/b-passthrough/http-codes.txt)"
  echo "apiserver headers with the client trace id: $(ev b-passthrough apiserver | jq -r 'select(.point=="asGrpcHeader") | [.vars["callHdr.Method"], .vars.md] | @tsv' | grep "$tid" | cut -f1 | sort | uniq -c | tr '\n' ' ')"
  echo "etcd md with the client trace id: $(ev b-passthrough etcd | jq -r 'select(.point=="etcdUnaryMD") | [.vars["info.FullMethod"], .vars.md] | @tsv' | grep "$tid" | cut -f1 | sort | uniq -c | tr '\n' ' ')"
  echo "distinct traceparents with that trace id at etcd: $(ev b-passthrough etcd | jq -r 'select(.point=="etcdUnaryMD") | .vars.md' | grep -o "00-$tid-[0-9a-f]*-[0-9a-f]*" | sort -u | tr '\n' ' ')"
  echo "etcd md with any traceparent: $(ev b-passthrough etcd | jq -r 'select(.point=="etcdUnaryMD") | .vars.md' | grep -c traceparent || true)"
fi
