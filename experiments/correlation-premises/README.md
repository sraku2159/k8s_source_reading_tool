# 関連付けのルールの前提を実機で確かめる（実験 0013、Issue #97）

記録は [docs/experiments/0013-correlation-premises.md](../../docs/experiments/0013-correlation-premises.md)。

## 使うもの

- `breakpoint-lease/env.sh` と `lib.sh`（クラスタの起動と停止）。秘密と作業場所は `EXP`（既定 `/home/claude/exp6`）の下。
- `-N -l` でビルドした etcd v3.6.8、kube-apiserver v1.36.0、kube-scheduler v1.36.0 を `$EXP/bin-dbg` に置く（`DBG_BIN` で変えられる）。
- root と tracefs（eBPF の uprobe を付けるため）。
- 記録の道具はメインのモジュールのテスト `internal/adapter/tracer/ebpf/record_experiment_linux_test.go`（ビルドタグ `experiment`）。実験のモジュールからは internal/ を import できないため、ここに置いた。

## 手順

```sh
./run.sh <名前> 60            # クラスタを起動し、60秒記録しながら Pod を作り・変え・消す
./mutate.sh results/<名前>/events.jsonl   # 記録を壊すと解析が「一致しない」と言うかを確かめる
```

`run.sh` は `results/<名前>/` に次を残す。

- `events.jsonl`: 観測の1件を1行（観測箇所、コンポーネント、goroutine、時刻、取り出した値、取りこぼし）。
- `sent.txt`: 送った要求と HTTP の状態。
- `status.txt`: 記録の道具の終了コードと、終わったときに生きていたプロセス。
- `summary.json`: `analyze.py` の結果。各前提の `ok`。
- `recorder.log`: 置けた観測箇所と件数。
