# snapshot-e2e（実験 0016、Issue #225）

4つのコンポーネント（`-N -l`）を、箱のエージェントと同じ順（Freeze → Dump → バイナリの複製 → Thaw）で止めてダンプを取り、動かしてから `delve.CoreOpener`（dlv core）で開く。記録は [docs/experiments/0016-snapshot-e2e.md](../../docs/experiments/0016-snapshot-e2e.md)。

## 使い方

root で、`experiments/breakpoint-lease/env.sh` の場所（既定 `/home/claude/exp6`）に `-N -l` のバイナリ（`bin-dbg/`）と `secrets/` があること。gcore（gdb）と Delve v1.27.2 が要る（etcd を開くなら v1.26.3 も）。

```sh
export GOTOOLCHAIN=go1.27.4
GOBIN=/tmp/dlv127 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
GOBIN=/tmp/dlv126 go install github.com/go-delve/delve/cmd/dlv@v1.26.3
KAIDOKU_DLV=/tmp/dlv127/dlv KAIDOKU_DLV126=/tmp/dlv126/dlv ./run.sh run2 1
python3 -I summarize.py results/run1   # run2 も同じ
```

- 1回ごとに、止めているあいだに複製する `inside`（いまのエージェント）と、動かしてから複製する `after` をこの順に取る。スナップショットのあいだは 20 秒あける。
- ダンプは `$EXP/snapshots/` に置き、1回ごとに消す（results/ には置かない）。
- 道具は `internal/adapter/delve/snapshot_experiment_linux_test.go`（`-tags experiment`）。版の表が v1.27.2 を選ぶものは `KAIDOKU_DLV`、v1.26.3 を選ぶもの（etcd、Go 1.24）は `KAIDOKU_DLV126` で開く。`KAIDOKU_DLV126` がなければ etcd は開かない。

## results/

- `<回>-<inside|after>.json`: 止まっていた時間、プロセスごとのダンプと複製の時間、見かけの大きさ、ディスクの使用量（`st_blocks × 512`）、開くまでの時間、goroutine の数、目印の関数の goroutine。
- `<回>-<inside|after>.log`: 道具の出力。`status.txt`: 道具の終了コードと、落ちたプロセス。
- `after-snap.txt`: スナップショットのあとに送った Deployment の応答と binding の数。`lease.txt`: kube-controller-manager と kube-scheduler のリースを失ったログ（空なら失っていない）。
