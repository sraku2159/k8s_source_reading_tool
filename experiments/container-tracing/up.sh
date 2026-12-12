#!/usr/bin/env bash
# 0006 のフェーズ1の形（コンポーネントごとのコンテナ、箱ごとに boxagent）でクラスタを起動する。
# 箱: etcd、apiserver、kcm、sched、selfsim と、送る側（バックエンドの代役）の backend。
# 使い方: up.sh [down]
# 前提: kaidoku-box:exp、$KBIN（ビルドしたバイナリ）、$KSECRETS/cluster（sa.key、sa.pub、tokens.csv、token、kubeconfig、agent-token）、
#       $KSRC（ソース。ビルドの箱と同じ /src に置く）、$KCORES（コアダンプの共有の置き場）。
set -eu
KBIN=${KBIN:-/work/bin}; KSEC=${KSECRETS:-/work/secrets}/cluster; KSRC=${KSRC:-/work/src}; KCORES=${KCORES:-/work/cores}
NET=kaidoku; HERE=$(cd "$(dirname "$0")" && pwd)
BOXES="etcd apiserver kcm sched selfsim backend"
for b in $BOXES; do docker rm -f "k-$b" >/dev/null 2>&1 || true; done
[ "${1:-}" = down ] && exit 0
docker network inspect $NET >/dev/null 2>&1 || docker network create --subnet 172.30.0.0/24 $NET >/dev/null
mkdir -p "$KCORES"
# 箱ごとの権限: コンポーネントの箱は Docker の既定（Delve とコアダンプはこれで足りた）に、
# eBPF の記録のための CAP_BPF、CAP_PERFMON と tracefs（matrix.py の tracefs_bpf_perfmon）を足す。
COMMON=(--network $NET -v "$KBIN:/opt/kaidoku/bin:ro" -v "$KSEC/agent-token:/run/secrets/agent-token:ro"
        -v "$KCORES:/cores" -v "$KSRC:/src:ro"
        --cap-add BPF --cap-add PERFMON -v /sys/kernel/tracing:/sys/kernel/tracing)
AG=(/opt/kaidoku/bin/boxagent)
run() { local name=$1 ip=$2; shift 2; docker run -d --name "k-$name" --hostname "$name" --network-alias "$name" --ip "$ip" "${COMMON[@]}" "$@" >/dev/null; }
run etcd 172.30.0.10 --tmpfs /var/lib/etcd kaidoku-box:exp "${AG[@]}" -name etcd -- /opt/kaidoku/bin/etcd \
  --data-dir /var/lib/etcd/data --listen-client-urls http://0.0.0.0:2379 --advertise-client-urls http://etcd:2379 \
  --listen-peer-urls http://127.0.0.1:2380 --initial-advertise-peer-urls http://127.0.0.1:2380 \
  --initial-cluster default=http://127.0.0.1:2380 --log-level warn
sleep 2
run apiserver 172.30.0.11 -v "$KSEC:/secrets:ro" --tmpfs /var/run/kubernetes kaidoku-box:exp "${AG[@]}" -name apiserver -- \
  /opt/kaidoku/bin/kube-apiserver --etcd-servers http://etcd:2379 --bind-address 0.0.0.0 --advertise-address 172.30.0.11 \
  --secure-port 6443 --cert-dir /var/run/kubernetes --service-account-issuer https://kubernetes.default.svc \
  --service-account-key-file /secrets/sa.pub --service-account-signing-key-file /secrets/sa.key \
  --token-auth-file /secrets/tokens.csv --authorization-mode AlwaysAllow --service-cluster-ip-range 10.0.0.0/24 \
  --disable-admission-plugins ServiceAccount --v=1
for _ in $(seq 300); do
  docker exec k-apiserver curl -skf -H "Authorization: Bearer $(cat "$KSEC/token")" https://127.0.0.1:6443/readyz >/dev/null 2>&1 && break
  sleep 0.5
done
run selfsim 172.30.0.14 -v "$KSEC:/secrets:ro" kaidoku-box:exp "${AG[@]}" -name selfsim -- /opt/kaidoku/bin/selfsim --kubeconfig /secrets/kubeconfig
run kcm 172.30.0.12 -v "$KSEC:/secrets:ro" kaidoku-box:exp "${AG[@]}" -name kcm -- /opt/kaidoku/bin/kube-controller-manager \
  --kubeconfig /secrets/kubeconfig --v=2
run sched 172.30.0.13 -v "$KSEC:/secrets:ro" kaidoku-box:exp "${AG[@]}" -name sched -- /opt/kaidoku/bin/kube-scheduler \
  --kubeconfig /secrets/kubeconfig --v=2
# 送る側。権限は足さない。ソースは同じ /src、コアダンプは読むだけ。
docker run -d --name k-backend --hostname backend --network $NET --ip 172.30.0.20 -v "$KBIN:/opt/kaidoku/bin:ro" \
  -v "$KSEC:/secrets:ro" -v "$KCORES:/cores:ro" -v "$KSRC:/src:ro" -v "$HERE:/exp:ro" kaidoku-box:exp sleep infinity >/dev/null
echo up
