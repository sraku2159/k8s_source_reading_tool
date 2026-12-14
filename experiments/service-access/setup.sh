#!/usr/bin/env bash
# 実験 #530 の環境を作る。開発用の Linux の VM（root）で動かす。
# - network namespace「node」を Node に見立て、kube-proxy をそこで動かす。
# - Pod の代わりに network namespace（pod-a、pod-b、pod-dns、pod-c）を作り、node と veth でつなぐ。
#   ブリッジを使わず、Pod ごとに /32 の経路を引く（Calico と同じ形。br_netfilter が要らない）。
# - etcd と kube-apiserver は VM の network namespace で動かす。kubelet、kube-controller-manager はない。
#   EndpointSlice は手で作る（kube-controller-manager の代わり）。
# 使い方: BIN=<バイナリの置き場> WORK=<作業用のディレクトリ> ./setup.sh
set -euo pipefail
BIN=${BIN:-/home/claude/bin}
WORK=${WORK:-/home/claude/svc-work}
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$WORK"/{etcd,certs,logs}

# --- ネットワーク ---
ip netns add node
ip netns exec node ip link set lo up
ip link add v-host type veth peer name v-node
ip link set v-node netns node
ip addr add 10.0.0.1/24 dev v-host && ip link set v-host up
ip netns exec node ip addr add 10.0.0.2/24 dev v-node
ip netns exec node ip link set v-node up
ip netns exec node ip route add default via 10.0.0.1
ip route add 10.244.0.0/24 via 10.0.0.2
ip netns exec node sysctl -qw net.ipv4.ip_forward=1
ip netns exec node sysctl -qw net.ipv4.conf.all.route_localnet=1

add_pod() { # 名前 IP
  local name=$1 ip=$2 short=${1#pod-}
  ip netns add "$name"
  ip netns exec "$name" ip link set lo up
  ip link add "c-$short" type veth peer name "h-$short"
  ip link set "c-$short" netns "$name"
  ip link set "h-$short" netns node
  ip netns exec "$name" ip addr add "$ip/32" dev "c-$short"
  ip netns exec "$name" ip link set "c-$short" up
  ip netns exec "$name" ip route add 169.254.1.1 dev "c-$short"
  ip netns exec "$name" ip route add default via 169.254.1.1 dev "c-$short"
  ip netns exec node ip link set "h-$short" up
  ip netns exec node sysctl -qw "net.ipv4.conf.h-$short.proxy_arp=1"
  ip netns exec node ip route add "$ip/32" dev "h-$short"
}
add_pod pod-a 10.244.0.11
add_pod pod-b 10.244.0.12
add_pod pod-dns 10.244.0.10
add_pod pod-c 10.244.0.20

# --- 証明書とトークン（実験の中だけで使う） ---
cd "$WORK/certs"
openssl genrsa -out sa.key 2048 2>/dev/null
openssl rsa -in sa.key -pubout -out sa.pub 2>/dev/null
TOKEN=$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n')
echo "$TOKEN,admin,admin,system:masters" > tokens.csv
cat > kubeconfig <<KC
apiVersion: v1
kind: Config
clusters: [{name: c, cluster: {server: "https://10.0.0.1:6443", insecure-skip-tls-verify: true}}]
users: [{name: u, user: {token: "$TOKEN"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
current-context: c
KC

# --- etcd と kube-apiserver ---
"$BIN/etcd" --data-dir "$WORK/etcd" --listen-client-urls http://127.0.0.1:2379 \
  --advertise-client-urls http://127.0.0.1:2379 > "$WORK/logs/etcd.log" 2>&1 &
sleep 2
"$BIN/kube-apiserver" --etcd-servers=http://127.0.0.1:2379 --bind-address=10.0.0.1 \
  --advertise-address=10.0.0.1 --secure-port=6443 --cert-dir="$WORK/certs/serving" \
  --token-auth-file="$WORK/certs/tokens.csv" --authorization-mode=RBAC \
  --service-cluster-ip-range=10.96.0.0/16 --service-account-issuer=https://kubernetes.default.svc \
  --service-account-key-file="$WORK/certs/sa.pub" --service-account-signing-key-file="$WORK/certs/sa.key" \
  > "$WORK/logs/kube-apiserver.log" 2>&1 &
for _ in $(seq 60); do
  curl -sk -H "Authorization: Bearer $TOKEN" https://10.0.0.1:6443/readyz >/dev/null 2>&1 && break; sleep 1
done
echo "apiserver ready"

# --- Pod の代わりのプロセス ---
for p in a b; do
  ip netns exec "pod-$p" python3 "$HERE/podserver.py" "pod-$p" 8080 > "$WORK/logs/pod-$p.log" 2>&1 &
done
sed "s|@KUBECONFIG@|$WORK/certs/kubeconfig|" "$HERE/Corefile" > "$WORK/Corefile"
ip netns exec pod-dns "$BIN/coredns" -conf "$WORK/Corefile" > "$WORK/logs/coredns.log" 2>&1 &

# --- オブジェクト（kube-controller-manager の代わりに EndpointSlice も作る） ---
"$HERE/kubectl.sh" "$WORK" apply -f "$HERE/objects.yaml"
echo "setup done. token in $WORK/certs/kubeconfig"
