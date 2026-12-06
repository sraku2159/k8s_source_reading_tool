# shellcheck shell=bash
# 実験のスクリプトが共通で使う変数と関数。実験用の Linux マシン（OrbStack の kaidoku-exp）の中で source する。
# cluster_up、node_up、cluster_down は、Issue #4 のブランチ issue-4-scheduler-queue の
# experiments/scheduler-queue/lib.sh を写し、leader election を有効にする変更と、
# 監査ログのポリシーをこの実験のものにする変更を加えたもの。

K8S_DIR="${K8S_DIR:-$HOME/kubernetes}"
WORK="${WORK:-$HOME/tracing-overhead}"
NODE_NAME="${NODE_NAME:-sim-node-0}"
# Node の模擬は Issue #2 でビルドした selfsim を使う（experiments/node-sim/selfsim）。
SELFSIM="${SELFSIM:-$HOME/node-sim/bin/selfsim}"
ARCH="$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)"
GO_OUT="$K8S_DIR/_output/local/bin/linux/$ARCH"
KUBECTL="$GO_OUT/kubectl"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN="$WORK/bin"
DLV="${DLV:-$HOME/go/bin/dlv}"
# 追跡するプロセスと、案A で各プロセスの Delve が待ち受けるポート（localhost だけ）。
# shellcheck disable=SC2034 # run.sh と gen-funcs.sh が使う。
PROCS=(kube-apiserver kube-controller-manager kube-scheduler)
# shellcheck disable=SC2034 # run.sh が使う。
declare -A DLV_PORT=([kube-apiserver]=2345 [kube-controller-manager]=2346 [kube-scheduler]=2347)
export PATH="$HOME/.local/bin:$K8S_DIR/third_party/etcd:$PATH"
if [ -f "$K8S_DIR/.go-version" ] && command -v mise >/dev/null 2>&1; then
  # Mac のホームの設定ファイルを mise が拾わないよう、マシンのホームで実行する。
  PATH="$(cd "$HOME" && mise where "go@$(cat "$K8S_DIR/.go-version")")/bin:$PATH"
  export PATH
fi

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }

# 監査ログと比べる時刻（UTC、マイクロ秒まで）。
now_utc() { date -u +%Y-%m-%dT%H:%M:%S.%6NZ; }

build_tools() {
  mkdir -p "$BIN"
  (
    cd "$SCRIPT_DIR"
    go build -o "$BIN/sites" ./cmd/sites
    go build -o "$BIN/dlvtrace" ./cmd/dlvtrace
    go build -o "$BIN/ebpftrace" ./cmd/ebpftrace
    go build -o "$BIN/analyze" ./cmd/analyze
  )
}

kc() { "$KUBECTL" --kubeconfig="$RUN/certs/admin.kubeconfig" "$@"; }

# local-up-cluster.sh でコントロールプレーン（etcd、kube-apiserver、
# kube-controller-manager、kube-scheduler）だけを起動する。待ち受けは localhost だけにする。
# 追跡で処理が遅れたときにリースを失うかを見るため、leader election を有効にする
# （リースの期間15秒、更新の期限10秒のデフォルトのまま）。
cluster_up() {
  mkdir -p "$RUN/logs" "$RUN/certs" "$RUN/tmp"
  cp "$SCRIPT_DIR/audit-policy.yaml" "$RUN/audit-policy.yaml"
  (
    cd "$K8S_DIR" || exit 1
    START_MODE=nokubelet,nokubeproxy \
    ETCD_DIR="$RUN/etcd" \
    TMP_DIR="$RUN/tmp" \
    ENABLE_DAEMON=true \
    KUBE_ENABLE_CLUSTER_DNS=false \
    KUBE_DEFAULT_STORAGE_CLASS=false \
    API_BIND_ADDR=127.0.0.1 \
    API_HOST=127.0.0.1 \
    HOSTNAME_OVERRIDE="$NODE_NAME" \
    LOG_DIR="$RUN/logs" \
    CERT_DIR="$RUN/certs" \
    CONTROLPLANE_SUDO="" \
    LEADER_ELECT=true \
    AUDIT_POLICY_FILE="$RUN/audit-policy.yaml" \
    GO_OUT="$GO_OUT" \
      ./hack/local-up-cluster.sh -O >"$RUN/logs/local-up.log" 2>&1
  )
  # serviceaccount の controller が default の ServiceAccount を作るまで待つ。
  for _ in $(seq 1 60); do
    kc get serviceaccount default >/dev/null 2>&1 && return 0
    sleep 1
  done
  log "default ServiceAccount not created"; return 1
}

# Node と Lease を selfsim で用意し、Node が Ready になって taint が外れるまで待つ。
# kube-scheduler の待ち（初期値1秒）がトレースに入らないよう、Deployment より先に用意する。
node_up() {
  setsid "$SELFSIM" --kubeconfig="$RUN/certs/admin.kubeconfig" --node-name="$NODE_NAME" \
    >"$RUN/logs/selfsim.log" 2>&1 </dev/null &
  for _ in $(seq 1 60); do
    if [ "$(kc get node "$NODE_NAME" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}{.spec.taints}' 2>/dev/null)" = "True" ]; then
      return 0
    fi
    sleep 0.5
  done
  log "node $NODE_NAME not ready"; return 1
}

# この実験が起動したプロセスをすべて止める。
cluster_down() {
  local p
  sudo pkill -INT -x dlvtrace 2>/dev/null || true
  sudo pkill -INT -x ebpftrace 2>/dev/null || true
  sleep 1
  sudo pkill -x dlvtrace 2>/dev/null || true
  sudo pkill -x ebpftrace 2>/dev/null || true
  sudo pkill -f "(^|/)dlv( |$)" 2>/dev/null || true
  # etcd を先に止めると kube-apiserver の終了が止まるので、上流から順に止める。
  for p in selfsim kube-scheduler kube-controller-manager kube-apiserver etcd; do
    sudo pkill -f "(^|/)$p( |$)" 2>/dev/null || true
    for _ in $(seq 1 30); do
      pgrep -f "(^|/)$p( |$)" >/dev/null || break
      sleep 0.5
    done
    sudo pkill -KILL -f "(^|/)$p( |$)" 2>/dev/null || true
  done
  sleep 1
}

pid_of() { pgrep -f "(^|/)$1( |$)" | head -n1; }

# プロセスの CPU 時間とメモリを1行で書く。
#   <ラベル> <時刻> <名前> <pid> <utime> <stime> <VmRSS kB> <VmHWM kB>
# utime と stime は /proc/<pid>/stat の14番目と15番目の値（単位は CLK_TCK 分の1秒）。
# comm に空白が入ってもよいよう、最後の ")" の後ろから数える（3番目の state が1番目になる）。
proc_line() {
  local label="$1" t="$2" name="$3" pid="$4" stat rss hwm
  [ -n "$pid" ] && [ -r "/proc/$pid/stat" ] || { echo "$label $t $name - - - - -"; return; }
  stat="$(sed 's/.*) //' "/proc/$pid/stat" | awk '{print $12, $13}')"
  rss="$(awk '/^VmRSS:/{print $2}' "/proc/$pid/status")"
  hwm="$(awk '/^VmHWM:/{print $2}' "/proc/$pid/status")"
  echo "$label $t $name $pid $stat $rss $hwm"
}
