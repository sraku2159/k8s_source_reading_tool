# detail-cost: 詳しく記録する関数を読む方式の負荷（#372）

[実験の記録 0019](../../docs/experiments/0019-detail-cost.md)と、判断の記録 [0019](../../docs/decisions/0019-detailed-functions.md)の材料です。

## 中身

| ファイル | 役割 |
| --- | --- |
| `dlvcost.py` | 案C。Delve の下の kube-controller-manager の syncDeployment にブレークポイントを置き、当たるたびにすべてのフレームを深さ N（Delve の `MaxVariableRecurse`）で読んで続ける。止まっていた時間、読んだ変数の数、応答の大きさ、1回の送信で当たった回数、Lease の更新の間隔を記録する |
| `run-c.sh` | 案C の測定。深さごとにクラスタを作り直して `dlvcost.py` を流す |
| `run-b.sh` | 案B の測定。kube-controller-manager（Delve なし）に `framerec -mode deep` を付けて、Deployment を送り続ける |
| `summarize.py` | `results/` から記録の表の値を作り直す |
| `../all-frames/framerec`（`-mode deep`、`deep.go`） | 案B の試作。0012 の kernel に、型の表に沿ってポインタを深さ N までカーネルの中でたどる読み方を足した |

## 作り直す手順

前提は [all-frames](../all-frames/README.md) と [breakpoint-lease](../breakpoint-lease/README.md) と同じ（Linux、root、clang、Kubernetes v1.36.0 の kube-controller-manager を Go 1.26.2 の `-N -l` でビルド、etcd v3.6.8 と kube-apiserver・kube-scheduler v1.36.0 は公式のバイナリ、Delve v1.27.2）。作業の場所は `EXP=/home/claude/exp372`（breakpoint-lease の `env.sh` の `EXP` を上書き）。秘密の作り方は breakpoint-lease の README のとおり。

```sh
export EXP=/home/claude/exp372
(cd ../all-frames/framerec && clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu -c bpf/frames.bpf.c -o frames.bpf.o \
  && GOTOOLCHAIN=go1.26.2 go build -o $EXP/bin/framerec .)

./run-c.sh $EXP/res/c 0 1 2 3 4
./run-b.sh $EXP/res/b/sync 'k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment' - 1 2 3 4 5
./run-b.sh $EXP/res/b/rolling 'k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).rolloutRolling' d.ObjectMeta.Name 1 3 5
python3 summarize.py
```

## results/

- `c/depth-N/`: 案C を深さ N に固定した記録。`hits.jsonl`（1回の当たり1行）、`summary.json`、`lease.jsonl`（renewTime が変わった時刻）、`leader-lost.txt`、`kcm-leader.log`。
- `c-mixed/`: 案C の一巡目（当たるたびに深さ 0〜5 を順に回した）。深さ5で leader を失ったので、後半は当たっていない。
- `b/<関数>-depth-N/`: 案B の `summary.json`（framerec の集計）、`check.json`（入口の引数 `d` から読んだ Deployment の名前を、送った名前と照らした数）、`sent.txt`。記録そのもの（events.jsonl）は、ヒープから読んだ文字列を含みうるので残していない。

トークン、証明書、kubeconfig は results/ に入れていない（Lease の holder の名前も落とした）。
