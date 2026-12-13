# all-frames: すべてのフレームの引数とローカル変数を eBPF で読む

[実験の記録 0012](../../docs/experiments/0012-all-frames.md)（Issue #123）の道具とデータです。

## 中身

| ファイル | 役割 |
| --- | --- |
| `framerec/` | uprobe を付け、フレームポインタでフレームをたどって、各フレームの引数とローカル変数を DWARF の場所から読む記録の道具。読み方は `frames`（番地と CFA だけ）、`raw`（スタックを最大 64KB 写して、ユーザー空間で読み解く）、`kernel`（関数ごとの読む場所の表を BPF の map に入れ、カーネルの中で読む）、`entry`（当てるだけ、比べるため）。`-nowakeup` で ring buffer の読み手を起こさない（10 ミリ秒ごとに見に行く） |
| `framerec/deep.go` | `-mode deep`（#372 の試作。kernel に加え、型の表に沿ってポインタを `-depth` の深さまでカーネルの中でたどる）。使い方は [detail-cost](../detail-cost/README.md) |
| `framerec/bpf/frames.bpf.c` | BPF の側。`frames.bpf.o` はこれを clang でビルドしたもので、Go に埋め込む |
| `bench/` | 呼び出しの鎖が分かっている対象。`check <回数> <深さ> [grow]` は値を式で決め、`cost <秒数> <深さ>` は1回あたりの時間を測る。`grow` はスタックを先に伸ばす |
| `verify.py` | `check` の記録の値を、bench の式と照らす（`raw` は文字列の長さだけ） |
| `check.sh` | Go の版 × 読み方（raw、kernel）× スタックを先に伸ばすかどうかで `check` を動かし、`verify.py` で照らす |
| `mutate.sh` | framerec の規則の要に変異を入れて、`verify.py` が落ちることを確かめる。作業用の写しを変えるので、元のファイルは変わらない |
| `cost.sh` | `cost` の1回あたりの時間を、記録なし、entry、frames、raw、kernel で比べる。`WAKE=-nowakeup` で読み手を起こさない |
| `kcm.sh`、`kcm-all.sh`、`kcmcheck.py` | kube-controller-manager（`-N -l`）の関数に framerec を付けて Deployment を送り続け、値を送ったものと照らす |
| `summarize.py` | 記録の表の値を `results/` から作り直す |

## 作り直す手順

前提: Linux（このときはカーネル 6.18.44、x86_64）、root、clang、Go（framerec は Go 1.26.2 でビルド）。作業の場所は `/home/claude/exp123`（スクリプトの既定値。`REC` で framerec の場所を変えられる）。

```sh
# framerec
clang -O2 -g -target bpf -I/usr/include/x86_64-linux-gnu -c framerec/bpf/frames.bpf.c -o framerec/frames.bpf.o
(cd framerec && GOTOOLCHAIN=go1.26.2 go build -o /home/claude/exp123/bin/framerec .)

# bench（版ごと、-N -l。opt は最適化した通常ビルド）
for v in 1.24.13 1.26.2 1.27.4; do
  (cd bench && GOTOOLCHAIN=go$v go build -gcflags='all=-N -l' -o /home/claude/exp123/bench/bench-go$v .)
done
(cd bench && GOTOOLCHAIN=go1.26.2 go build -o /home/claude/exp123/bench/bench-opt-go1.26.2 .)

# 正しさ、変異、負荷
./check.sh results/check /home/claude/exp123/bench
./mutate.sh results/mutate.jsonl /home/claude/exp123/bench/bench-go1.26.2
./cost.sh results/cost /home/claude/exp123/bench/bench-go1.26.2
WAKE=-nowakeup ./cost.sh results/cost-nowakeup /home/claude/exp123/bench/bench-go1.26.2

# 最適化した通常ビルド（値は照らしていない。読めたかどうかの数だけ）
d=results/opt-build; mkdir -p $d; B=/home/claude/exp123/bench/bench-opt-go1.26.2
(sleep 0.5; $B check 20 3) & /home/claude/exp123/bin/framerec -bin $B -sym main.leaf -mode raw -dur 3s -out $d/events.jsonl > $d/summary.json 2>$d/framerec.log; wait
head -2 $d/events.jsonl > $d/events-first2.jsonl; rm $d/events.jsonl

# kube-controller-manager。../breakpoint-lease の env.sh と lib.sh を使い、EXP=/home/claude/exp123 にする。
# kube-controller-manager は v1.36.0 を Go 1.26.2 と -N -l でビルドしたもの、etcd と kube-apiserver は公式のバイナリ。
# framerec は $BIN/framerec に置く。
source ../breakpoint-lease/lib.sh; start_base; start_comp kcm plain
./kcm-all.sh results/kcm 40
stop_all

python3 summarize.py
```

## results/

| 場所 | 中身 |
| --- | --- |
| `check/<版>-<読み方>-<grow\|no>/` | `summary.json`（framerec の集計）、`verify.json`（照らした結果）、`events-first3.jsonl`（初めの3件）、`framerec.log` |
| `mutate.jsonl` | 変異ごとの、照らした数と合わなかった数 |
| `cost/`、`cost-nowakeup/` | `result.jsonl`（条件ごとの1回あたりの時間の中央値と framerec の集計）、`bench-*.txt`（bench の出力） |
| `kcm/<関数>-<読み方>/` | `summary.json`、`check.json`（rolloutRolling の raw と kernel だけ）、`sent.txt`（送った Deployment の名前）、`kcm.json`（終わったときに kube-controller-manager が動いていたか）、`events-first3.jsonl` |
| `opt-build/` | 最適化した通常ビルドの `summary.json` と初めの2件 |

記録そのもの（events.jsonl）は大きいので、初めの数件だけを残しました。results/ には、トークン、証明書、kubeconfig を入れていません（`kcm.sh` はトークンを読むだけで書き出さない）。
