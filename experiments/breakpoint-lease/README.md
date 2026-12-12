# ブレークポイントで止めたときのリース（#6）

記録: [docs/experiments/0005-breakpoint-lease.md](../../docs/experiments/0005-breakpoint-lease.md)

etcd と kube-apiserver を 127.0.0.1 だけで起動し、Node を1台模擬して（0001 で選んだ、Node と Lease を自前で更新する
[selfsim](../node-sim/selfsim/)）、kube-controller-manager か kube-scheduler を Delve の下で動かす。
Delve の JSON-RPC でブレークポイントに止め、決めた秒数止めたあと続きを実行し、プロセスが生き残ったか、
replicas: 3 の Deployment の Pod 3つが Node に割り当てられたか（トレースの最後のステップは binding の3回目）を記録する。

## 中身

| ファイル | 役割 |
| --- | --- |
| `env.sh`、`lib.sh` | 場所と版、クラスタの起動と停止、Delve の下での起動、ログの抜き出し |
| `dlvdrive.py` | Delve の JSON-RPC のクライアント。ブレークポイントに当たるたびにすぐ続きを実行し、新しく送った Deployment で最初に当たったときだけ止めておく。止めた時点で、リースの更新を回す goroutine のスタックを見て、更新のリクエストの最中か、次の更新を待っているかを記録する |
| `check_trace.py` | Deployment を1つ送り、Pod 3つが割り当てられるまでの秒数を出す |
| `node-status.sh` | 対策の確かめ用。Node の Ready が True でなくなったら、kubelet と同じく status で Ready=True を書き戻す |
| `run.sh` | 条件ごとにクラスタを起動し直し、`results/<条件>/` に記録を残す |
| `summarize.py` | `results/` から記録の表の値を作り直す |
| `audit-policy.yaml` | kube-system の Lease の get、update、create と、Pod の binding だけを残す監査ログのポリシー |
| `deploy.json` | 送る Deployment（`NAME` を試行ごとの名前に置き換える） |

## 条件

| 条件（`results/` の名前） | 起動の設定 | 止め方 |
| --- | --- | --- |
| `worst-c-kcm-11`、`worst-c-sched-11` | 既定（案C） | `tryAcquireOrRenew`（取得後の更新 `renew` の中）で11秒 |
| `worst-b-kcm-60`、`worst-b-kcm-11` | 案B（`--leader-elect-lease-duration=3600s --leader-elect-renew-deadline=3000s --leader-elect-retry-period=2s`） | 同じところで60秒、11秒 |
| `worst-a-kcm-11` | 案A（`--leader-elect=false`） | `tryAcquireOrRenew` に当たるかを30秒待つ |
| `apiserver-c-60`、`apiserver-a-120`、`apiserver-b-120` | 既定、案A、案B（kube-controller-manager と kube-scheduler の両方） | kube-apiserver を SIGSTOP で60秒か120秒止める（Delve で止めたときと同じく全スレッドが止まり、TCP はカーネルが受け付ける） |
| `b-restart` | 案B | kube-controller-manager を SIGTERM で終わらせて起動し直し、Lease を取るまでの秒数。Lease を消してから起動し直した場合も |
| `trials-c-sched` | 既定 | `(*Scheduler).schedulingCycle` で12秒を10回、60秒を2回 |
| `trials-c-kcm` | 既定 | `(*DeploymentController).syncDeployment` で12秒を40回、60秒を3回、300秒と900秒を1回 |
| `trials-c-kcm-nodefix` | 既定と `node-status.sh` | syncDeployment で60秒と300秒を1回 |

12秒は、既定の renew deadline（10秒）より長く、更新の途中で止めていれば必ず失敗する長さとして選んだ。
試行のあとに Node が Unknown のまま残ったときは、以降の試行に響くので、クラスタを作り直して続ける（`run.sh` の `run_trials`）。

## 作り直す手順

前提: `/home/claude/exp6`（`env.sh` の `EXP`）に、ソース、ビルドしたバイナリ、秘密を置く。秘密は results/ に入れない。

```sh
EXP=/home/claude/exp6
git clone --depth 1 --branch v3.6.8 https://github.com/etcd-io/etcd.git $EXP/src/etcd           # 4e814e2
git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes.git $EXP/src/k8s   # ecf6dece
(cd $EXP/src/etcd/server && GOTOOLCHAIN=go1.24.13 CGO_ENABLED=0 go build -gcflags='all=-N -l' -o $EXP/bin/etcd .)
(cd $EXP/src/k8s && GOTOOLCHAIN=go1.26.2 CGO_ENABLED=0 go build -mod=vendor -gcflags='all=-N -l' -o $EXP/bin/ \
  ./cmd/kube-apiserver ./cmd/kube-controller-manager ./cmd/kube-scheduler)
GOTOOLCHAIN=go1.27.4 GOBIN=$EXP/bin go install github.com/go-delve/delve/cmd/dlv@v1.27.2
(cd ../node-sim/selfsim && GOTOOLCHAIN=go1.26.2 go build -o $EXP/bin/selfsim .)
# 使い捨ての秘密（ServiceAccount の鍵、system:masters のトークン、それを使う kubeconfig）
mkdir -p $EXP/secrets && cd $EXP/secrets && openssl genrsa -out sa.key 2048 && openssl rsa -in sa.key -pubout -out sa.pub
T=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n'); echo "$T,admin,admin-uid,\"system:masters\"" > tokens.csv; echo -n "$T" > token
cat > kubeconfig <<EOF
apiVersion: v1
kind: Config
clusters: [{name: local, cluster: {server: "https://127.0.0.1:6443", insecure-skip-tls-verify: true}}]
users: [{name: admin, user: {token: "$T"}}]
contexts: [{name: local, context: {cluster: local, user: admin}}]
current-context: local
EOF
```

```sh
./run.sh worst2 apiserver brestart sched kcm nodefix   # worst2 は worst の案B、案A の分（案C の分は worst）
python3 summarize.py
```

## results/

- `result.jsonl`: 1行1件。`renew_phase` は止めた時点のリースの更新の goroutine の位置（`in-request` は `tryAcquireOrRenew` の中、`in-poll` は期限つきの再試行の待ち、`sleeping` は次の更新までの待ち）。`trace_done_s` は続きを実行してから Pod 3つが割り当てられるまでの秒数（180秒で届かなければ null）。
- `audit.tsv`（`trials-*/part-*/` と `worst-*/`）: 監査ログから、resource、subresource、namespace、name、verb、user、requestReceivedTimestamp、stageTimestamp、応答のコードだけを残したもの。
- `kcm-leader.log`、`sched-leader.log`: leader election に関係するログの行だけ。`leader-lines.log`（`apiserver-*`）: 更新の失敗と終了の行。
