# snapshot-e2e（実験 0016、Issue #225）

4つのコンポーネント（`-N -l`）を、箱のエージェントと同じ順（Freeze → Dump → バイナリの複製 → Thaw）で止めてダンプを取り、動かしてから `delve.CoreOpener`（dlv core）で開く。記録は [docs/experiments/0016-snapshot-e2e.md](../../docs/experiments/0016-snapshot-e2e.md)。

## 使い方

root で、`experiments/breakpoint-lease/env.sh` の場所（既定 `/home/claude/exp6`）に `-N -l` のバイナリ（`bin-dbg/`）と `secrets/` があること。gcore（gdb）と Delve v1.27.2 が要る。

```sh
export GOTOOLCHAIN=go1.27.4
GOBIN=/tmp/dlv127 go install github.com/go-delve/delve/cmd/dlv@v1.27.2
KAIDOKU_DLV=/tmp/dlv127/dlv ./run.sh run1 2
python3 -I summarize.py results/run1
```

- 1回ごとに、止めているあいだに複製する `inside`（いまのエージェント）と、動かしてから複製する `after` をこの順に取る。スナップショットのあいだは 20 秒あける。
- ダンプは `$EXP/snapshots/` に置き、1回ごとに消す（results/ には置かない）。
- 道具は `internal/adapter/delve/snapshot_experiment_linux_test.go`（`-tags experiment`）。dlv は `KAIDOKU_DLV` の1つだけを使い、版の表が別の版を選ぶ etcd（Go 1.24、Delve v1.26.3）は開かない。

## results/

- `<回>-<inside|after>.json`: 止まっていた時間、プロセスごとのダンプと複製の時間、見かけの大きさ、ディスクの使用量（`st_blocks × 512`）、開くまでの時間、goroutine の数、目印の関数の goroutine。
- `<回>-<inside|after>.log`: 道具の出力。`status.txt`: 道具の終了コードと、落ちたプロセス。
- `after-snap.txt`: スナップショットのあとに送った Deployment の応答と binding の数。`lease.txt`: kube-controller-manager と kube-scheduler のリースを失ったログ（空なら失っていない）。
