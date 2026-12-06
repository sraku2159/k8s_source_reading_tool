# shellcheck shell=bash
# 実験のスクリプトが共通で使う変数と関数。実験用の Linux マシン（OrbStack の kaidoku-exp）の中で source する。
# cluster_up と cluster_down は、Issue #2 のブランチ issue-2-node-sim の experiments/node-sim/lib.sh を写して、
# この実験に要らない Node の模擬を外したもの。

K8S_DIR="${K8S_DIR:-$HOME/kubernetes}"
WORK="${WORK:-$HOME/goroutine-corr}"
ARCH="$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)"
GO_OUT="$K8S_DIR/_output/local/bin/linux/$ARCH"
KUBECTL="$GO_OUT/kubectl"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DLV="${DLV:-$HOME/go/bin/dlv}"
DLV_ADDR="${DLV_ADDR:-127.0.0.1:2345}"

export PATH="$HOME/.local/bin:$K8S_DIR/third_party/etcd:$PATH"
if [ -f "$K8S_DIR/.go-version" ] && command -v mise >/dev/null 2>&1; then
  # Mac のホームの設定ファイルを mise が拾わないよう、マシンのホームで実行する。
  PATH="$(cd "$HOME" && mise where "go@$(cat "$K8S_DIR/.go-version")")/bin:$PATH"
  export PATH
fi

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }

# 実行ごとのディレクトリ。証明書、ログ、監査ログ、結果をここに置く。リポジトリの外に置く。
run_dir() { printf '%s/runs/%s' "$WORK" "$1"; }

kc() { "$KUBECTL" --kubeconfig="$RUN/certs/admin.kubeconfig" "$@"; }

# local-up-cluster.sh でコントロールプレーン（etcd、kube-apiserver、
# kube-controller-manager、kube-scheduler）だけを起動する。待ち受けは localhost だけにする。
# 監査ログは、Deployment、ReplicaSet、Pod の作成だけ RequestResponse にし、
# レスポンスの UID と resourceVersion を残す。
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
    LOG_DIR="$RUN/logs" \
    CERT_DIR="$RUN/certs" \
    CONTROLPLANE_SUDO="" \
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

# この実験が起動したプロセスをすべて止める。
cluster_down() {
  local p
  sudo pkill -f "(^|/)dlv( |$)" 2>/dev/null || true
  # etcd を先に止めると kube-apiserver の終了が止まるので、上流から順に止める。
  for p in kube-scheduler kube-controller-manager kube-apiserver etcd; do
    sudo pkill -f "(^|/)$p( |$)" 2>/dev/null || true
    for _ in $(seq 1 30); do
      pgrep -f "(^|/)$p( |$)" >/dev/null || break
      sleep 0.5
    done
    sudo pkill -KILL -f "(^|/)$p( |$)" 2>/dev/null || true
  done
  sleep 1
}

kcm_pid() { pgrep -f "(^|/)kube-controller-manager( |$)" | head -n1; }

rss_kb() { ps -o rss= -p "$1" 2>/dev/null | tr -d ' ' || echo 0; }

# kube-controller-manager に Delve を取り付け、localhost だけで待ち受ける。
# 取り付けたあとは止まったままにし、tracer が tracepoint を置いてから continue する。
# マシンの ptrace_scope が 1 なので、子でないプロセスに取り付けるには sudo が要る。
dlv_attach() {
  local pid="$1"
  # 待ち受けはループバックの TCP に限る。Delve は Linux では、ループバックの TCP の接続元の UID を
  # /proc/net/tcp で調べ、Delve を起動したユーザー（ここでは root）と違えば接続を閉じる。
  # ループバックでない待ち受けと Unix ソケットでは、この確かめが働かない。
  # --only-same-user は既定で true だが、既定が変わっても守られるように明示する。
  # 根拠（Delve v1.27.2）:
  #   https://github.com/go-delve/delve/blob/v1.27.2/service/internal/sameuser/sameuser_linux.go#L110-L131
  #   https://github.com/go-delve/delve/blob/v1.27.2/service/rpccommon/server.go#L149-L153
  #   https://github.com/go-delve/delve/blob/v1.27.2/cmd/dlv/cmds/commands.go#L163
  case "$DLV_ADDR" in
    127.0.0.1:*) ;;
    *) log "DLV_ADDR must be 127.0.0.1:<port>: $DLV_ADDR"; return 1 ;;
  esac
  # ログはこのユーザーで書けばよいので、リダイレクトに sudo は要らない。
  # shellcheck disable=SC2024
  sudo "$DLV" attach "$pid" --headless --listen="$DLV_ADDR" --api-version=2 \
    --accept-multiclient --only-same-user=true >"$RUN/logs/dlv.log" 2>&1 &
  for _ in $(seq 1 120); do
    grep -q "API server listening" "$RUN/logs/dlv.log" 2>/dev/null && return 0
    sleep 0.5
  done
  log "dlv did not start"; return 1
}

dlv_pid() { pgrep -x dlv | head -n1; }
