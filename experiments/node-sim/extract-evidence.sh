#!/usr/bin/env bash
# 記録（docs/experiments/0001-node-simulation.md）に書いた値の裏付けを、
# ~/node-sim/runs/ の監査ログとログから抜き出して results/ に置く。
# 実験用の Linux マシンの中で実行する。ログを読むだけで、クラスタには触らない。
# 証明書やトークンの中身は監査ログ（Metadata の水準）に含まれないが、念のため
# 抜き出すのは時刻、userAgent、動詞、リソース、名前、応答のコードだけにする。
#
#   bash extract-evidence.sh
set -euo pipefail
# shellcheck source=lib.sh
source "$(cd "$(dirname "$0")" && pwd)/lib.sh"

OUT="$SCRIPT_DIR/results"
RUNS="$WORK/runs"

ua='(.userAgent | split(" ")[0])'

# 1. Node の準備にかかる時間。Node の POST から probe の binding の POST まで（監査ログ）。
#    kubectl wait で測った値（result.txt の node_ready_seconds）も並べる。
{
  printf 'run\tnode_post\tprobe_binding\tnode_post_to_binding_s\tfirst_kubelet_request\tkubelet_first_request_to_binding_s\tkubectl_wait_s\n'
  for d in "$RUNS"/*/; do
    n="$(basename "$d")"
    [ -f "$d/readiness-breakdown.tsv" ] || continue
    post="$(awk -F'\t' '$3 == "create" && $4 == "nodes" && $6 == "201" {print $1}' "$d/readiness-breakdown.tsv" | sort | head -1)"
    bind="$(awk -F'\t' '$5 == "binding" && $6 == "201" {print $1}' "$d/readiness-breakdown.tsv" | sort | head -1)"
    kfirst="$(sed -n 's/^kubelet_first_request=//p' "$d/result.txt")"
    wait_s="$(sed -n 's/^node_ready_seconds=//p' "$d/result.txt")"
    python3 -I -c '
import sys, datetime as D
def t(s): return D.datetime.fromisoformat(s.replace("Z", "+00:00")) if s else None
n, post, bind, kfirst, wait_s = sys.argv[1:]
p, b, k = t(post), t(bind), t(kfirst)
d1 = "%.3f" % (b - p).total_seconds() if p and b else "-"
d2 = "%.3f" % (b - k).total_seconds() if k and b else "-"
w = "%.3f" % float(wait_s) if wait_s else "-"
print("\t".join([n, post or "-", bind or "-", d1, kfirst or "-", d2, w]))
' "$n" "$post" "$bind" "$kfirst" "$wait_s"
  done
} >"$OUT/readiness.tsv"

for d in "$RUNS"/*full*/; do
  n="$(basename "$d")"
  mkdir -p "$OUT/$n"
  # 2. 送信（Deployment の POST）と binding の POST の時刻。
  jq -r 'select(.stage == "ResponseComplete"
               and ((.verb == "create" and .objectRef.resource == "deployments") or .objectRef.subresource == "binding"))
         | [.requestReceivedTimestamp, '"$ua"', .verb, .objectRef.resource, (.objectRef.subresource // "-"), .objectRef.name, (.responseStatus.code | tostring)]
         | @tsv' "$d/logs/kube-apiserver-audit.log" | sort >"$OUT/$n/send-and-bindings.tsv"
  # 3. 模擬の処理（KWOK、kubelet）が Pod に出した書き込み。
  jq -r 'select(.stage == "ResponseComplete" and .objectRef.resource == "pods"
               and (.verb | test("create|update|patch|delete"))
               and (.userAgent | test("^(kwok|kubelet|kaidoku-node-sim)/?")))
         | [.requestReceivedTimestamp, '"$ua"', .verb, (.objectRef.subresource // "-"), .objectRef.name, (.responseStatus.code | tostring)]
         | @tsv' "$d/logs/kube-apiserver-audit.log" | sort >"$OUT/$n/simulator-pod-writes.tsv"
done

# 4. KwokConfiguration を先頭に置いて KWOK が起動しなかった回。
#    Node の作成と、kube-controller-manager が Node を Unknown にしたときのログ。
d="$RUNS/kwok-node-header-fail"
if [ -d "$d" ]; then
  mkdir -p "$OUT/kwok-node-header-fail"
  jq -r --arg node "$NODE_NAME" '
    select(.stage == "ResponseComplete" and .objectRef.resource == "nodes" and .objectRef.name == $node
           and (.verb | test("create|update|patch")))
    | [.requestReceivedTimestamp, '"$ua"', .verb, (.objectRef.subresource // "-"), (.responseStatus.code | tostring)] | @tsv' \
    "$d/logs/kube-apiserver-audit.log" | sort >"$OUT/kwok-node-header-fail/node-writes.tsv"
  grep -E "\"$NODE_NAME\"" "$d/logs/kube-controller-manager.log" \
    | grep -E 'never updated|unresponsive|NodeNotReady|disruption' \
    | cut -c1-300 >"$OUT/kwok-node-header-fail/kcm-node-health.log" || true
  grep -E '"level":"(WARN|ERROR)"' "$d/logs/kwok.log" | cut -c1-400 >"$OUT/kwok-node-header-fail/kwok.log" || true
fi

# 5. 自前で更新する案で Lease の更新を止めたあとの kube-controller-manager のログ。
d="$RUNS/self-full"
if [ -d "$d" ]; then
  grep -E "\"$NODE_NAME\"|disruption mode" "$d/logs/kube-controller-manager.log" \
    | grep -E 'unresponsive|NodeNotReady|disruption mode' \
    | cut -c1-300 >"$OUT/self-full/kcm-after-lease-stop.log" || true
fi

ls -l "$OUT/readiness.tsv"
