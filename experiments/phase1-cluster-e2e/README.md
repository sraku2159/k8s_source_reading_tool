# phase1-cluster-e2e（実験 0018、Issue #322）

`kaidoku-dev up` の6つの箱でクラスタを起動し、模擬の Node が Ready になるまでを、Linux の VM の docker で通した手順。記録は [docs/experiments/0018-phase1-cluster-e2e.md](../../docs/experiments/0018-phase1-cluster-e2e.md)。Mac で試すときは [experiments/mac-up](../mac-up/) を使う。

この VM の網ではリポジトリの Dockerfile の apt の段が通らないので、代わりの `Dockerfile`（golang の公式イメージから Go を外した土台、tini と mise の公式のバイナリ、網の代理の CA）を使った。`relay.py` は、箱から VM の網の代理に届くようにする中継で、この VM だけのもの。

## 使い方（この VM の場合）

```sh
export GOTOOLCHAIN=go1.27.4
E=/home/claude/e2e; mkdir -p $E/ctx
# kaidoku-dev（UI を埋め込む）と、代わりの Dockerfile が使うファイルを用意する
(cd ui && npm ci && npm run build)
CGO_ENABLED=0 go build -trimpath -o $E/ctx/kaidoku-dev ./cmd/kaidoku-dev
cp experiments/phase1-cluster-e2e/Dockerfile $E/ctx/
curl -fsSL -o $E/ctx/mise https://github.com/jdx/mise/releases/download/v2026.11.14/mise-v2026.11.14-linux-x64
curl -fsSL -o $E/ctx/tini https://github.com/krallin/tini/releases/download/v0.19.0/tini-static-amd64
chmod +x $E/ctx/mise $E/ctx/tini; cp /root/.ccr/ca-bundle.crt $E/ctx/proxy-ca.crt

# 箱に網の代理を渡す（docker の CLI の設定）。箱の名前は NO_PROXY に入れる
nohup python3 -I experiments/phase1-cluster-e2e/relay.py 172.17.0.1 &
#   ~/.docker/config.json の proxies.default に httpsProxy=http://172.17.0.1:40710 と、
#   noProxy=localhost,127.0.0.1,etcd-0,kube-apiserver-0,kube-scheduler-0,kube-controller-manager-0,build,backend を書く

mount -t tracefs nodev /sys/kernel/tracing   # eBPF の記録に要る
$E/ctx/kaidoku-dev up -context $E/ctx -state $E/state

# mise が dl.google.com に届かないので、Go を共有の置き場に置く
for v in 1.24.13 1.26.2; do
  GOTOOLCHAIN=go$v go version
  docker exec kaidoku-build mkdir -p /srv/kaidoku/mise/installs/go
  docker cp -q $(go env GOMODCACHE)/golang.org/toolchain@v0.0.1-go$v.linux-amd64 kaidoku-build:/srv/kaidoku/mise/installs/go/$v
done
docker exec kaidoku-build chmod -R u+w /srv/kaidoku/mise/installs/go

curl -sS -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/StartCluster
# GetStatus で4つとも running になるまで待つ（最初は約10分）
curl -sS -H 'Content-Type: application/json' -d @experiments/phase1-cluster-e2e/deployment.json \
  http://127.0.0.1:8080/api/kaidoku.ui.v1.ObjectService/SubmitObject

# Node と Pod はバックエンドの箱の admin の証明書で見る
docker exec kaidoku-backend sh -c 'cd /var/lib/kaidoku/kube; curl -sS --cacert ca.crt --cert admin.crt --key admin.key https://kube-apiserver-0:6443/api/v1/nodes'

$E/ctx/kaidoku-dev down -state $E/state
```

結果は `results/`（箱の一覧、`GetStatus`、Node と Pod と Lease、トレースのステップの数、箱ごとの権限とマウント、down のあとに残ったもの）。箱ごとの権限は `up` のあと次で取った。

```sh
for c in $(docker ps --format '{{.Names}}' | grep '^kaidoku-' | sort); do
  docker inspect $c --format '{{.Name}} caps={{.HostConfig.CapAdd}} privileged={{.HostConfig.Privileged}} ports={{json .HostConfig.PortBindings}} mounts={{range .Mounts}}{{.Source}}:{{.Destination}}:rw={{.RW}} {{end}}'
done
```

この手順は、この VM と同じ網の制約（apt と dl.google.com に届かない）がある環境のためのもので、docker の CLI の設定の書き換えと Go の手置きを含む。リポジトリの Dockerfile と mise による導入を含めた確かめは、[experiments/mac-up](../mac-up/) の手順で行う。
