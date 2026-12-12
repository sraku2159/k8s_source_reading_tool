# eBPF（uprobe）で止めずに記録し、コアダンプで瞬間を見る（#96）

記録: [docs/experiments/0010-ebpf-uprobe.md](../../docs/experiments/0010-ebpf-uprobe.md)

クラスタは [breakpoint-lease](../breakpoint-lease/) と同じものを使う（`env.sh`、`lib.sh`、`deploy.json`、`dlvdrive.py`、
Node を模擬する [selfsim](../node-sim/selfsim/)）。kube-controller-manager の関数に uprobe を付けて、止めずに入口と引数を記録し、
Deployment を送ってトレースの時間とリースを見る。瞬間を見る方は、gcore でコアダンプを取り、`dlv core` で読む。

## 中身

| ファイル | 役割 |
| --- | --- |
| `uprobe-rec/` | 記録の道具（Go と cilium/ebpf）。関数の入口と、RET 命令の位置に uprobe を付ける。入口で、DWARF から引いた道筋で構造体のフィールドを読み、呼び出しのスタックを取って関数名と行に直す。`bpf/rec.bpf.c` が BPF のプログラムで、`rec.bpf.o` はそれを clang でビルドしたもの（`go:embed` で埋め込む） |
| `bench/` | 1回あたりの負荷と、スタックの移動と、引数のレジスタを確かめる小さなプログラム（`bench N`、`bench rec 深さ`、`bench mixed 回数`） |
| `rets.py` | `go tool objdump` から、関数の RET 命令の位置（関数の先頭からのバイト数）をカンマ区切りで出す |
| `dwarfloc.py` | llvm-dwarfdump で、関数の引数の入口のレジスタと、入口、途中、RET の各位置で位置が書かれている変数の数を出す |
| `send.py` | 名前を決めて Deployment を1つ送り、Pod 3つが割り当てられるまでの秒数を出す（`../breakpoint-lease/check_trace.py` と同じ測り方） |
| `lease.sh` | 決めた秒数のあいだ Deployment を送り続け、kube-controller-manager が生きているかとリースの持ち主を記録する |
| `vers.sh` | Go の版の違う bench に、同じ記録の定義を当てる。レジスタと構造体の位置は毎回そのバイナリの DWARF から引く |
| `core.sh` | gcore で1つのプロセスのコアダンプを取り、かかった時間（止まっていた時間）を測る |
| `snap.sh` | クラスタの全部のプロセスのコアダンプを、ほぼ同じ瞬間にそろえて取る（`stop` は SIGSTOP でまとめて止めてから取る、`parallel` は止めずに同時に取る） |
| `summarize.py` | `results/` から記録の値を作り直す |

## 作り直す手順

前提は [breakpoint-lease の README](../breakpoint-lease/README.md#作り直す手順) と同じ（`/home/claude/exp6` にソース、バイナリ、秘密）。
加えて、clang、llvm-dwarfdump、gdb（gcore）、root の権限（CAP_BPF）が要る。秘密とコアダンプは results/ に入れない。

```sh
EXP=/home/claude/exp6
# 通常のビルドの kube-controller-manager（-N -l の方は breakpoint-lease の手順でビルドしたもの）
(cd $EXP/src/k8s && GOTOOLCHAIN=go1.26.2 CGO_ENABLED=0 go build -mod=vendor -o $EXP/bin/kube-controller-manager-opt ./cmd/kube-controller-manager)
# 記録の道具と bench
(cd uprobe-rec && clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu -c bpf/rec.bpf.c -o rec.bpf.o && go build -o $EXP/bin/uprobe-rec .)
(cd bench && go build -o $EXP/bin/bench .)
# Go の版の違う bench（go.mod の go の行を下げてビルドする）
for v in 1.24.13 1.26.2 1.27.4; do rm -rf /tmp/bv && cp -r bench /tmp/bv && sed -i 's/^go 1.26.0/go 1.22/' /tmp/bv/go.mod \
  && (cd /tmp/bv && GOTOOLCHAIN=go$v go build -o $EXP/benchver/bench-go$v .); done
mount -t tracefs nodev /sys/kernel/tracing 2>/dev/null
source ../breakpoint-lease/env.sh; source ../breakpoint-lease/lib.sh
start_base; start_comp sched plain; start_comp kcm plain      # 通常のビルドで試すときは、kcm の代わりに -opt を setsid で起動する
```

条件ごとのコマンドの形（`KP` は kube-controller-manager の pid、`S` は関数の記号名）:

```sh
REC=$EXP/bin/uprobe-rec
S='k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment'
# 入口と RET の位置（nl-entry-ret、opt-entry-ret）。uretprobe で落ちるのを見るときは -uretprobe（opt-uretprobe）
$REC -bin $BIN/kube-controller-manager -sym "$S" -keystr -rets $(python3 rets.py $BIN/kube-controller-manager 'DeploymentController\)\.syncDeployment$') -dur 60s -out events.jsonl
# 構造体の中身（nl-fields、nl-fields-deep、opt-fields）。レジスタは dwarfloc.py の entry_regs から
$REC -bin ... -sym '...rolloutRolling' -field 'd_name=di:*k8s.io/api/apps/v1.Deployment:.ObjectMeta.Name' \
  -field 'rs0_name=si:[]*k8s.io/api/apps/v1.ReplicaSet:[0].ObjectMeta.Name' ...
# 1回あたりの負荷（cost-bench）: bench 30 を動かしたまま、途中で記録を付けて外す
$EXP/bin/bench 30 & $REC -bin $EXP/bin/bench -sym main.target -dur 10s
# 範囲を広げる（cost-scale）: -match に正規表現（deployment のパッケージ、client-go の cache、apimachinery の runtime、pkg/controller 全部）
$REC -bin $BIN/kube-controller-manager -match '^k8s.io/kubernetes/pkg/controller/deployment\.' -pid $KP -dur 40s
# 呼び出しのスタック（lease-1 の rec-stack、opt-stack）と、スタックの移動（stack-move: bench rec 40 に main.leaf で -stack）
$REC -bin ... -sym '...rolloutRolling' -stack
# リース（lease-1、lease-2）: 記録を2つ付けたまま
./lease.sh results/lease-1 170 2
# インライン（opt-inline）: 本体の入口と、DWARF の DW_TAG_inlined_subroutine の位置（syncDeployment+0x4b9）
$REC -bin $BIN/kube-controller-manager-opt -sym 'k8s.io/api/apps/v1.(*Deployment).DeepCopy' -stack -pid $KP
$REC -bin $BIN/kube-controller-manager-opt -sym "$S" -keystr -rets 1209 -pid $KP
# 最適化で消える値（dwarf-coverage）
llvm-dwarfdump --statistics $BIN/kube-controller-manager-opt
python3 dwarfloc.py $BIN/kube-controller-manager-opt '...rolloutRolling' $(python3 rets.py ...)
# Go の版（go-versions）
./vers.sh results/go-versions $EXP/benchver/bench-go*
# コアダンプ（core-kcm、core-all、core-dlv）
./lease.sh results/core-kcm 60 2 & ./core.sh results/core-kcm $EXP/cores kcm1=$KP
./lease.sh results/core-all 70 2 & ./snap.sh results/core-all $EXP/cores stop etcd=... apiserver=... kcm=... sched=... selfsim=...
$DLV core --allow-non-terminal-interactive=true $BIN/kube-controller-manager-opt $EXP/cores/kcmd.$KP < results/core-dlv/commands.txt
python3 summarize.py
```

## results/

- `*/summary.json`: uprobe-rec の集計。`enter` は入口に当たった回数、`ret` は RET の位置に当たった回数、`field_read_errors` は読めなかったフィールドの数（空のリストの `[0]` など）、`stack_depths` は取れたスタックの段の数（入口で [RSP] から補った1段は含まない）。
- `*/events.jsonl`、`*-events.jsonl`: 1行1回の記録。`stack-move/events-first20.jsonl` は、2000件のうち最初の20件だけ残した。
- `cost-scale/result.jsonl`: `trace_s` は5回送った秒数、`kcm_cpu_ticks_25s` は25秒のあいだの kube-controller-manager の CPU 時間（`/proc/<pid>/stat` の utime と stime の差、1は10ミリ秒）。`controller-all` の CPU は、pid の取り方を誤って測れていない（0）。
- `*/sends.jsonl`: `lease.sh` の記録。`trace_s` は送信から Pod 3つが割り当てられるまでの秒数、`lease` はリースの持ち主と交代の回数。
- `opt-uretprobe/kcm-crash.txt`: uretprobe を付けて落ちたときのログの抜粋。
- `core-*/gcore.jsonl`、`core-all/snap.jsonl`: コアダンプにかかった時間と大きさ。コアダンプそのものは残していない。
- `rr/output.txt`: rr が動かなかったときの出力。
