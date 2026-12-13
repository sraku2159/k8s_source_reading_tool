# tracing-overhead-ebpf（実験 0015、Issue #5）

送信から binding の POST までの時間を、追跡なしと、このツールの eBPF の Tracer で4つのコンポーネントに組み込みの観測箇所を置いた状態で比べる。測り方は 0004 の共通の測り方に合わせた。記録は [docs/experiments/0015-tracing-overhead-ebpf.md](../../docs/experiments/0015-tracing-overhead-ebpf.md)。

## 使い方

root で、`experiments/breakpoint-lease/env.sh` の場所（既定 `/home/claude/exp6`）に `-N -l` のバイナリ（`bin-dbg/`）、ソース（`src/k8s`、`src/etcd`）、`secrets/` があること。

```sh
export GOTOOLCHAIN=go1.27.4 KAIDOKU_BINFO_GO_VERSIONS=go1.24.13,go1.26.2
./run.sh none none-1 30
REC_DUR=240 ./run.sh ebpf ebpf-1 30
```

- `REC_DUR` は Tracer を置いておく秒数。送っていない60秒と送信のあいだより長くする（Tracer は時間が来ると自分で外して終わる。途中で止めると tracefs に uprobe が残るので待つ）。
- `GAP`（既定 3）は1回の送信のあとにあける秒数。0 にすると kube-controller-manager の流量の上限で待たされる（`results/none-nogap`）。

## results/<名前>/ のファイル

- `summary.json`: analyze.py の結果（時間、CPU、メモリ、イベントの数）
- `audit.log`: Deployment の作成と binding の audit（Metadata）
- `proc.txt`: `/proc` から読んだ utime、stime、VmRSS、VmHWM（idle0/idle1 は送っていない60秒、send0/send1 は送信のあいだ）
- `sent.txt`: 送った Deployment と応答、そろった binding の数
- `events.jsonl`、`recorder.log`: eBPF の条件の記録と、置いた観測箇所
- `status.txt`、`lease.txt`: 終わったプロセスと Tracer の終わり方、リースを失ったログ
