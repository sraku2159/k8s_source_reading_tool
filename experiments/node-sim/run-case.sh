#!/usr/bin/env bash
# 1つの案を1回試す。実験用の Linux マシンの中で実行する。
#
#   bash run-case.sh <案> <回> [full]
#
# 案: kwok-node（KWOK、Node の Stage だけ）、kwok-fast（KWOK、fast の Stage）、
#     self（Node と Lease を自前で更新する。selfsim）、kubelet（kubelet を動かす）
# 回: 結果のディレクトリの名前に使う（1、2、... や full）。
# full を付けると、Node の準備の時間を測ったあとに、Deployment の送信、
# 10分間の放置、4つ目の Pod の割り当て、API リクエストの集計まで行う。
#
# 毎回コントロールプレーンを新しい etcd のデータで起動し、終わったら止める。
set -euo pipefail
# shellcheck source=lib.sh
source "$(cd "$(dirname "$0")" && pwd)/lib.sh"

CASE="$1"
TRIAL="$2"
MODE="${3:-}"
SOAK_SECONDS="${SOAK_SECONDS:-600}"
RUN="$(run_dir "$CASE-$TRIAL")"
rm -rf "$RUN"
mkdir -p "$RUN"
RESULT="$RUN/result.txt"
: >"$RESULT"
record() { echo "$*" | tee -a "$RESULT" >&2; }

SIM_PID=""

start_kwok() {
  local config="$1"
  setsid "$WORK/kwok/kwok" --kubeconfig="$RUN/certs/admin.kubeconfig" --config="$config" \
    --manage-single-node="$NODE_NAME" \
    --node-lease-duration-seconds=40 \
    --node-ip=10.0.0.1 --cidr=10.0.0.0/24 \
    >"$RUN/logs/kwok.log" 2>&1 &
  SIM_PID=$!
  # KWOK が起動して Node の informer を張るまで待つ（Node の作成を見落とさないように）。
  sleep 3
  grep -iE 'warn|stage' "$RUN/logs/kwok.log" | head -20 >"$RUN/kwok-startup.txt" || true
}

create_bare_node() {
  kc create -f - <<EOF
apiVersion: v1
kind: Node
metadata:
  name: $NODE_NAME
  labels:
    kubernetes.io/hostname: $NODE_NAME
    kubernetes.io/os: linux
    kubernetes.io/arch: $ARCH
EOF
}

# Node の用意。KWOK はプロセスを先に起動しておき、T0 から Node を作る。
prepare_before_t0() {
  case "$CASE" in
    kwok-node) start_kwok "$WORK/kwok/kwok-node-only.yaml" ;;
    kwok-fast) start_kwok "$WORK/kwok/kwok-fast.yaml" ;;
    self|kubelet) ;;
    *) echo "unknown case: $CASE" >&2; exit 2 ;;
  esac
}

provide_node() {
  case "$CASE" in
    kwok-node|kwok-fast) create_bare_node >/dev/null ;;
    self)
      setsid "$WORK/bin/selfsim" --kubeconfig="$RUN/certs/admin.kubeconfig" --node-name="$NODE_NAME" \
        >"$RUN/logs/selfsim.log" 2>&1 &
      SIM_PID=$!
      ;;
    kubelet)
      mkdir -p "$RUN/tmp-kubelet"
      (
        cd "$K8S_DIR"
        START_MODE=kubeletonly \
        ENABLE_DAEMON=true \
        KUBE_ENABLE_CLUSTER_DNS=false \
        KUBE_DEFAULT_STORAGE_CLASS=false \
        API_HOST=127.0.0.1 \
        HOSTNAME_OVERRIDE="$NODE_NAME" \
        LOG_DIR="$RUN/logs" \
        CERT_DIR="$RUN/certs" \
        TMP_DIR="$RUN/tmp-kubelet" \
        CONTROLPLANE_SUDO="" \
        GO_OUT="$GO_OUT" \
          ./hack/local-up-cluster.sh -O >"$RUN/logs/local-up-kubelet.log" 2>&1
      )
      SIM_PID="$(pgrep -f "(^|/)kubelet " | head -1 || true)"
      ;;
  esac
}

sim_rss() {
  case "$CASE" in
    kubelet)
      local total=0 pid
      for pid in $(pgrep -f '(^|/)(kubelet|containerd|containerd-shim-runc-v2) ' || true); do
        total=$((total + $(rss_kb "$pid")))
      done
      echo "$total"
      ;;
    *) rss_kb "$SIM_PID" ;;
  esac
}

controlplane_rss() {
  local p
  for p in etcd kube-apiserver kube-controller-manager kube-scheduler; do
    printf '%s=%s ' "$p" "$(rss_kb "$(pgrep -f "(^|/)$p " | head -1)")"
  done
}

node_state() {
  kc get node "$NODE_NAME" -o jsonpath='taints={.spec.taints} ready={.status.conditions[?(@.type=="Ready")].status}{"\n"}'
}

# 監査ログから、Node の作成から probe の binding までの書き込みを時刻順に並べる。
readiness_breakdown() {
  jq -r --arg node "$NODE_NAME" '
    select(.stage == "ResponseComplete")
    | select(
        (.objectRef.resource == "nodes" and .objectRef.name == $node and (.verb | test("create|update|patch")))
        or (.objectRef.resource == "leases" and .objectRef.name == $node and .verb == "create")
        or (.objectRef.resource == "pods" and .objectRef.name == "probe" and .objectRef.subresource == "binding"))
    | [.requestReceivedTimestamp, (.userAgent | split(" ")[0]), .verb, .objectRef.resource, (.objectRef.subresource // "-"), (.responseStatus.code | tostring)]
    | @tsv' "$RUN/logs/kube-apiserver-audit.log"
}

cleanup() {
  if [ "$CASE" = kubelet ]; then
    kc delete deployment sim-check --ignore-not-found --wait=false >/dev/null 2>&1 || true
    kc delete pod --all --grace-period=0 --force >/dev/null 2>&1 || true
    sleep 5
    sudo ctr -n k8s.io tasks ls -q 2>/dev/null | xargs -r -n1 sudo ctr -n k8s.io tasks kill -s KILL >/dev/null 2>&1 || true
    sleep 1
    sudo ctr -n k8s.io containers ls -q 2>/dev/null | xargs -r sudo ctr -n k8s.io containers rm >/dev/null 2>&1 || true
  fi
  cluster_down
}
trap cleanup EXIT

log "[$CASE-$TRIAL] cluster up"
cluster_down
t_up0=$(now_ns)
cluster_up
record "cluster_up_seconds=$(echo "$(now_ns) - $t_up0" | bc)"

prepare_before_t0

# Node を用意する前に Pod を1つ作っておく。
kc run probe --image=registry.k8s.io/pause:3.10 --restart=Never >/dev/null
for _ in $(seq 1 30); do
  [ "$(kc get pod probe -o jsonpath='{.status.conditions[?(@.type=="PodScheduled")].reason}')" = Unschedulable ] && break
  sleep 0.5
done

T0=$(now_ns)
# t0 の文字列は、計算に使う T0 と同じ値から作る（別々に date を呼ぶと、kwok-fast-full の
# 回で Node の POST より後の時刻が記録された）。
record "t0=$(date -u -d "@$T0" +%Y-%m-%dT%H:%M:%S.%6NZ)"
provide_node
kc wait --for=jsonpath='{.spec.nodeName}'="$NODE_NAME" pod/probe --timeout=300s >/dev/null
T1=$(now_ns)
record "node_ready_seconds=$(echo "$T1 - $T0" | bc)"
record "node_state_after_probe: $(node_state)"
sleep 1
readiness_breakdown >"$RUN/readiness-breakdown.tsv"
if [ "$CASE" = kubelet ]; then
  # local-up-cluster.sh の準備（証明書の作成など）を除くため、kubelet の最初のリクエストの時刻も残す。
  record "kubelet_first_request=$(jq -r 'select(.userAgent | startswith("kubelet/")) | .requestReceivedTimestamp' "$RUN/logs/kube-apiserver-audit.log" | sort | head -1)"
fi

if [ "$MODE" != full ]; then
  exit 0
fi

kc delete pod probe --wait=false >/dev/null
if [ "$CASE" = kubelet ]; then
  sleep 10
fi
record "rss_kb_before_send sim=$(sim_rss) $(controlplane_rss)"

# 監査ログの requestReceivedTimestamp と文字列で比べるので、マイクロ秒まで残す。
T_SEND=$(date -u +%Y-%m-%dT%H:%M:%S.%6NZ)
record "t_send=$T_SEND"
kc apply -f - >/dev/null <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: sim-check
spec:
  replicas: 3
  selector:
    matchLabels: {app: sim-check}
  template:
    metadata:
      labels: {app: sim-check}
    spec:
      containers:
      - name: pause
        image: registry.k8s.io/pause:3.10
EOF
for _ in $(seq 1 60); do
  n=$(kc get pods -l app=sim-check -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}' | grep -c "^$NODE_NAME$" || true)
  [ "$n" -ge 3 ] && break
  sleep 1
done
record "assigned_after_send=$n"
kc get pods -l app=sim-check -o wide >"$RUN/pods-after-send.txt"
sleep 20
kc get pods -l app=sim-check -o wide >"$RUN/pods-after-send-20s.txt"

log "[$CASE-$TRIAL] soak ${SOAK_SECONDS}s"
sleep "$SOAK_SECONDS"

record "node_state_after_soak: $(node_state)"
kc get pods -l app=sim-check -o wide >"$RUN/pods-after-soak.txt"
record "pods_after_soak=$(kc get pods -l app=sim-check --no-headers | wc -l)"
record "nodenotready_events=$(kc get events -A --field-selector reason=NodeNotReady --no-headers 2>/dev/null | wc -l)"
record "kcm_unhealthy_logs=$(grep -cE 'Node is unresponsive|Node is NotReady|Entering master disruption mode' "$RUN/logs/kube-controller-manager.log" || true)"
record "rss_kb_after_soak sim=$(sim_rss) $(controlplane_rss)"

kc scale deployment sim-check --replicas=4 >/dev/null
for _ in $(seq 1 30); do
  n=$(kc get pods -l app=sim-check -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}' | grep -c "^$NODE_NAME$" || true)
  [ "$n" -ge 4 ] && break
  sleep 1
done
record "assigned_after_scale=$n"

T_END=$(date -u +%Y-%m-%dT%H:%M:%S.%6NZ)
record "t_end=$T_END"
bash "$SCRIPT_DIR/summarize.sh" "$CASE-$TRIAL" >"$RUN/audit-summary.txt"
kc get node "$NODE_NAME" -o yaml >"$RUN/node.yaml"

# 自前で更新する案だけ、Lease の更新を止めたときの動きも確かめる。
if [ "$CASE" = self ]; then
  T_STOP=$(now_ns)
  kill "$SIM_PID"
  record "lease_stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  for _ in $(seq 1 120); do
    ready=$(kc get node "$NODE_NAME" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}')
    [ "$ready" = Unknown ] && break
    sleep 1
  done
  record "ready_unknown_after_seconds=$(echo "$(now_ns) - $T_STOP" | bc)"
  sleep 10
  record "node_state_after_lease_stop: $(node_state)"
  record "kcm_disruption_logs=$(grep -c 'Entering master disruption mode' "$RUN/logs/kube-controller-manager.log" || true)"
fi
log "[$CASE-$TRIAL] done"
