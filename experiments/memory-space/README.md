# memory-space: 記録した値がどの空間にあるかを決める

[実験の記録 0027](../../docs/experiments/0027-memory-space.md)（Issue #555）の道具とデータです。

## 中身

| ファイル | 役割 |
| --- | --- |
| `bench/` | 置かれる空間が言語の決まりとエスケープ解析で分かる値を作り、9つの引数をレジスタで受け取る `probe` に渡す。check では、同じ値をすべて unsafe.Pointer で受け取る `probePtr` も呼ぶ（eBPF の Tracer の受入テストが観測する。#568）。`check <回数>` は呼ぶたびに番地と正解を JSON で出し、`cost <秒数>` は1秒ごとに1回あたりの時間を出す |
| `spacerec/` | `probe` の入口に uprobe を付け、引数のレジスタの値がどの空間を指すかを決めて記録する。`-mode` は `entry`（写すだけ）、`stack`（案C）、`full`（案A）、`hybrid`（案B） |
| `spacerec/bpf/space.bpf.c` | BPF の側。`space.bpf.o` はこれを clang でビルドしたもので、Go に埋め込む |
| `verify.py` | bench の正解と spacerec の記録を、呼んだ順に照らす |
| `check.sh` | Go の版 × 読み方で bench と spacerec を動かし、`verify.py` で照らす。full のときは `l2check.py` でアリーナの表のページが触れられているかも見る |
| `mutate.sh` | 判定の要に変異を入れてビルドし直し、`verify.py` が落ちることを確かめる。`full`（案A）には BPF の `MUT_*`、`hybrid`（案B）には BPF の `MUT_*` と `arena.go` の `GO_*` を入れる。作業用の写しでビルドするので、元のファイルは変わらない |
| `cost.sh` | bench cost の時間と、カーネルの判定時間を、記録なし、entry、stack、full、hybrid で比べる |
| `dlvloc.sh` | Delve で、`probe` の引数そのものの場所（DWARF の場所の式）を入口と本体で出す |
| `summarize.py` | 記録の表の値を `results/` から作り直す |
| `tracer-cost.sh` | 実装した eBPF の Tracer で、g のスタックの範囲の読み方ごとに、bench cost の probe の1回あたりのカーネルの時間を比べる（#568） |
| `tracer-mutate.sh` | 実装した Tracer の空間の決め方の要に変異を入れ、受入テスト（`TestSpacesMatchBench`、`TestOldValuesHaveUnknownSpaces`）が落ちることを確かめる（#568） |

## 作り直す手順

前提: Linux（このときはカーネル 6.18.44、x86_64）、root、clang、Go（spacerec は Go 1.26.2 でビルド）、Delve。作業の場所は `/home/claude/exp555`（スクリプトのデフォルト。`REC` で spacerec の場所を変えられる）。

```sh
# spacerec
clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu -c spacerec/bpf/space.bpf.c -o spacerec/space.bpf.o
(cd spacerec && GOTOOLCHAIN=go1.26.2 go build -o /home/claude/exp555/bin/spacerec .)

# bench（版ごとに -N -l、opt は最適化した通常のビルド）
for v in 1.24.13 1.26.2 1.27.4; do
  (cd bench && GOTOOLCHAIN=go$v go build -gcflags='-N -l' -o /home/claude/exp555/bench/bench-go$v .)
done
(cd bench && GOTOOLCHAIN=go1.27.4 go build -o /home/claude/exp555/bench/bench-opt-go1.27.4 .)
(cd bench && GOTOOLCHAIN=go1.27.4 go build -gcflags='-m' -o /dev/null . 2>&1 | grep -v inlin | sed 's#^\./#bench/#' > ../results/escape.txt)

# 正しさ、変異、負荷、変数そのものの場所
./check.sh results/check /home/claude/exp555/bench 300
GOTOOLCHAIN=go1.26.2 ./mutate.sh results/mutate.jsonl /home/claude/exp555/bench/bench-go1.27.4
./cost.sh results/cost /home/claude/exp555/bench/bench-opt-go1.27.4 8
./dlvloc.sh results/dlv-locations.txt /home/claude/exp555/bench/bench-go1.27.4 /home/claude/exp555/bench/bench-opt-go1.27.4

python3 summarize.py
```

実装した Tracer での確かめ（0027 の「実装での確かめ」、#568）は、リポジトリの直下で root で動かす。Go の版を足すときは、
`KAIDOKU_BINFO_GO_VERSIONS`（初回はネットワークが要る）。

```sh
KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2 go test -count=1 -v -run TestSpacesMatchBench ./internal/adapter/tracer/ebpf/
experiments/memory-space/tracer-mutate.sh experiments/memory-space/results/tracer/mutate.jsonl
experiments/memory-space/tracer-cost.sh experiments/memory-space/results/tracer/cost 12
```

kube-apiserver（`results/apiserver/`）は、kaidoku-dev の `up` で作ったクラスタで、kube-apiserver のプロセス（ホストの PID を `P` とする）に付けた。ConfigMap は `kaidoku-dev kubeconfig` が書いた証明書で、`https://127.0.0.1:6443` に curl で 40 個作り、最後にラベルで消した。

```sh
SYM='k8s.io/apiserver/pkg/registry/generic/registry.(*Store).Create'
/home/claude/exp555/bin/spacerec -bin /proc/$P/exe -sym "$SYM" -mode full -pid $P -dur 8s -out apiserver-full.jsonl > results/apiserver/full-summary.json
# 同じ間に ConfigMap を作る。hybrid も同じ手順
```

`*-classes.json` は、記録をレジスタごとに数えたもの。`*-first3.jsonl` は記録の初めの3件。

## results/

| 場所 | 中身 |
| --- | --- |
| `check/<ビルド>-<読み方>/` | `summary.json`（spacerec の集計）、`verify.json`（照らした結果）、`events-first3.jsonl`、`truth-first3.jsonl`、`l2check.jsonl`（full だけ）、`spacerec.log` |
| `check/layout-<ビルド>.json` | DWARF から読んだランタイムの構造体の位置と、セクションの範囲 |
| `mutate.jsonl` | 読み方（`mode`）と変異ごとの照らし合わせの結果 |
| `cost/result.jsonl` | 読み方と周ごとの、1回の呼び出しの時間（中央値）とカーネルの判定時間 |
| `dlv-locations.txt` | Delve が出した、引数そのものの場所 |
| `escape.txt` | bench のエスケープ解析の出力 |
| `apiserver/` | kube-apiserver で動かした結果 |
| `tracer/mutate.jsonl` | Tracer の変異ごとの、受入テストの結果と最初の食い違い |
| `tracer/cost/runs.txt` | 周、読み方、1回あたりのカーネルの時間（ns） |
| `tracer/cost/summary.json` | 読み方ごとの中央値と、周ごとの「読まない」との差の中央値 |
