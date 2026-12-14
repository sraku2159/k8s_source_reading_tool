# detail-cost: 詳しく記録する関数を読む方式の負荷（#372）

[実験の記録 0024](../../docs/experiments/0024-detail-cost.md)と、判断の記録 [0019](../../docs/decisions/0019-detailed-functions.md)の材料です。

## 中身

| ファイル | 役割 |
| --- | --- |
| `dlvcost.py` | 案C。Delve の下の kube-controller-manager の syncDeployment にブレークポイントを置き、当たるたびにすべてのフレームを深さ N（Delve の `MaxVariableRecurse`）で読んで続ける。止まっていた時間、読んだ変数の数、応答の大きさ、1回の送信で当たった回数、Lease の更新の間隔を記録する |
| `run-c.sh` | 案C の測定。深さごとにクラスタを作り直して `dlvcost.py` を流す |
| `run-b.sh` | 案B の測定。kube-controller-manager（Delve なし）に `framerec -mode deep` を付けて、Deployment を送り続ける |
| `run-dump.sh` | 案F（コアダンプ）。当たるたびに Delve の `DumpStart` でコアダンプを書いて続ける（`dlvcost.py --depths -1`）。最初の数個のコアだけ残す |
| `coreread.py` | 残したコアを `dlv core` で開き、当たったゴルーチンのすべてのフレームを深さごとに一度に読む時間 |
| `corelazy.py` | 残したコアから、開いた所だけを1段ずつ降りて読むときの1回の時間 |
| `forksnap/` | 案G の道具（Go、amd64 の Linux）。当たったスレッドだけを止めて fork を差し込み、写しを止めたまま切り離す |
| `compress.sh` | 残した写しのコアダンプを zstd・lz4・gzip で縮めた大きさと時間、続けて取った写し同士の差分の大きさを測る（#372 の残す上限の既定のため） |
| `forkcost.py`、`run-fork.sh` | 案G の測定。Delve なしの kube-controller-manager に forksnap を付け、元が止まった時間、写しのメモリ、写しを `dlv attach` で読めるか（と、`DUMPDIR` を付けると写しをコアダンプにする時間）、Lease を記録する |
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

# 案F（コアダンプ）と、残したコアを後で読む
./run-dump.sh results/dump $EXP/cores
python3 -I coreread.py --bin $EXP/bin/kube-controller-manager --core $EXP/cores/core-0 --gid <hits.jsonl の gid> --depths 1,3,5,6 --out results/dump/coreread.json
python3 -I corelazy.py --bin $EXP/bin/kube-controller-manager --core $EXP/cores/core-0 --gid <同じ> --walks 40 --out results/dump/corelazy.json

# 案G（fork）。BPADDR は Delve が syncDeployment に置く番地（CreateBreakpoint の addr。v1.36.0 の -N -l ビルドで 0x28d6156）
(cd forksnap && go build -o $EXP/bin/forksnap .)
BPADDR=0x28d6156 SENDS=4 MAX=4 DEPTHS=1,3,5 MEMAT=0,1,5,15 ./run-fork.sh results/fork-serial
BPADDR=0x28d6156 SENDS=2 MAX=3 DEPTHS=1 MEMAT=0,1 DUMPDIR=$EXP/cores ./run-fork.sh results/fork-dump
# 写しのコアダンプの圧縮と、写し同士の重なり。KEEP=1 で写しを残し、クラスタが止まってから compress.sh が縮めて測り、写しを消す
BPADDR=0x28d6156 SENDS=2 MAX=3 DEPTHS=1 MEMAT=0,1 DUMPDIR=$EXP/cores KEEP=1 ./run-fork.sh results/compress
./compress.sh $EXP/cores results/compress
```

## results/

- `c/depth-N/`: 案C を深さ N に固定した記録。`hits.jsonl`（1回の当たり1行）、`summary.json`、`lease.jsonl`（renewTime が変わった時刻）、`leader-lost.txt`、`kcm-leader.log`。
- `c-mixed/`: 案C の一巡目（当たるたびに深さ 0〜5 を順に回した）。深さ5で19秒止めたあと、当たりも Lease の更新も記録されていない（leader を失ったと見ているが、kube-controller-manager のログは残していない）。
- `b/<関数>-depth-N/`: 案B の `summary.json`（framerec の集計）、`check.json`（入口の引数 `d` から読んだ Deployment の名前を、送った名前と照らした数）、`sent.txt`。記録そのもの（events.jsonl）は、ヒープから読んだ文字列を含みうるので残していない。

- `dump/`: 案F。`hits.jsonl`、`summary.json`、`lease.jsonl`、`coreread.json`（深さ 8 は 10 分で終わらず止めた）、`corelazy.json`。コアダンプ（約 230 MB）は残していない。
- `fork/`: 案G で、写しを4つ同時に深さ 5 まで読んだ記録（CPU を取り合い、Lease の間隔が 9.6 秒に開いた）。`fork-serial/`: 写しを1つずつ低い優先度で読んだ記録。`fork-dump/`: 写しをコアダンプにした時間。どれも `hits.jsonl`、`children.jsonl`、`lease.jsonl`、`parent_mem.jsonl`、`summary.json`、`forksnap.err`。

- `compress/`: 写しのコアダンプの圧縮。`compress.jsonl`（写しと方式ごとに1行）、`overlap.jsonl`（続けて取った写し同士の差分）。差分は2回目の実行で測った（`overlap-run/` にその `summary.json`、`hits.jsonl`、`lease.jsonl`。2回目の実行では差分を手で測ったので、2つ目の差分は戻す時間、同じページとゼロのページの割合を記録していない。いまの `compress.sh` はすべて記録する）。コアダンプは残していない。

トークン、証明書、kubeconfig は results/ に入れていない（Lease の holder の名前も落とした）。
