# kube-controller-manager の組み込みの観測箇所を実機で確かめる（実験 0014、Issue #112）

記録は [docs/experiments/0014-kcm-probes.md](../../docs/experiments/0014-kcm-probes.md)。

## 使うもの

- `breakpoint-lease/env.sh` と `lib.sh`（クラスタの起動と停止）。秘密と作業場所は `EXP`（既定 `/home/claude/exp6`）の下。
- `-N -l` でビルドした etcd v3.6.8、kube-apiserver v1.36.0、kube-controller-manager v1.36.0 を `$EXP/bin-dbg` に置く（`DBG_BIN` で変えられる）。
- root と tracefs（eBPF の uprobe を付けるため）。
- 記録の道具は 0013 と同じ `internal/adapter/tracer/ebpf/record_experiment_linux_test.go`（ビルドタグ `experiment`）。

## 手順

```sh
./run.sh <名前> 90            # クラスタを起動し、90秒記録しながら Deployment を作り・変え・消す
./analyze.py results/<名前>   # 記録を照らし直す（run.sh も最後に呼ぶ）
./mutate.sh results/<名前>    # 記録を壊すと解析が見分けるかを確かめる
```

`run.sh` は `results/<名前>/` に次を残す。

- `events.jsonl`: 観測の1件を1行（観測箇所、コンポーネント、goroutine、時刻、取り出した値、取りこぼし）。
- `sent.txt`: 送った要求と HTTP の状態。
- `status.txt`: 記録の道具の終了コードと、終わったときに kube-controller-manager が生きていたか。
- `placed.txt`: 置けた観測箇所（置けなかったものがあれば、その理由）。
- `summary.json`: `analyze.py` の結果。
- `recorder.log`: 記録の道具のログ。
