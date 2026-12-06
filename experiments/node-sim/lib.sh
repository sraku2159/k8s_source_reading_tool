# shellcheck shell=bash
# 実験のスクリプトが共通で使う変数と関数。実験用の Linux マシンの中で source する。

K8S_DIR="${K8S_DIR:-$HOME/kubernetes}"
WORK="${WORK:-$HOME/node-sim}"
NODE_NAME="${NODE_NAME:-sim-node-0}"
KWOK_VERSION="${KWOK_VERSION:-v0.8.0}"
ARCH="$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)"
GO_OUT="$K8S_DIR/_output/local/bin/linux/$ARCH"
KUBECTL="$GO_OUT/kubectl"
# shellcheck disable=SC2034 # 10-prepare-cases.sh が使う。
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

export PATH="$HOME/.local/bin:$K8S_DIR/third_party/etcd:$PATH"
if [ -f "$K8S_DIR/.go-version" ] && command -v mise >/dev/null 2>&1; then
  # Mac のホームの設定ファイルを mise が拾わないよう、マシンのホームで実行する。
  PATH="$(cd "$HOME" && mise where "go@$(cat "$K8S_DIR/.go-version")")/bin:$PATH"
  export PATH
fi

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }

# 実行ごとのディレクトリ。証明書、ログ、監査ログ、結果をここに置く。
run_dir() { printf '%s/runs/%s' "$WORK" "$1"; }

kc() { "$KUBECTL" --kubeconfig="$RUN/certs/admin.kubeconfig" "$@"; }

now_ns() { date +%s.%N; }

# local-up-cluster.sh でコントロールプレーン（etcd、kube-apiserver、
# kube-controller-manager、kube-scheduler）だけを起動する。
# 待ち受けは localhost だけにする。
cluster_up() {
  mkdir -p "$RUN/logs" "$RUN/certs" "$RUN/tmp"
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

# この実験が起動したプロセスをすべて止める。etcd のデータは実行ごとのディレクトリにあり、
# run-case.sh が次の実行の前に消す。
cluster_down() {
  local p
  # etcd を先に止めると kube-apiserver の終了が止まるので、上流から順に止める。
  for p in kwok selfsim kubelet kube-scheduler kube-controller-manager kube-apiserver etcd; do
    sudo pkill -f "(^|/)$p( |$)" 2>/dev/null || true
    for _ in $(seq 1 30); do
      pgrep -f "(^|/)$p( |$)" >/dev/null || break
      sleep 0.5
    done
    sudo pkill -KILL -f "(^|/)$p( |$)" 2>/dev/null || true
  done
  sleep 1
}

# 監査ログから、送信の時刻以降のリクエストを userAgent、動詞、リソース、
# サブリソース、名前ごとに数える。
audit_summary() {
  local from="$1"
  jq -r --arg from "$from" '
    select(.stage == "ResponseComplete" and .requestReceivedTimestamp >= $from)
    | [(.userAgent | split(" ")[0]), .verb, .objectRef.resource, (.objectRef.subresource // "-"), (.objectRef.name // "-")]
    | @tsv' "$RUN/logs/kube-apiserver-audit.log" | sort | uniq -c | sort -rn
}

rss_kb() { ps -o rss= -p "$1" 2>/dev/null | tr -d ' ' || echo 0; }
