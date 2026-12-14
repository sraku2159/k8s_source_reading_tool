# ebpf-delve-coexist（実験 0017）

同じプロセスの同じ関数に、eBPF の uprobe と Delve のブレークポイントを同時に置いたときの振る舞いを確かめる
（[docs/experiments/0017-ebpf-delve-coexist.md](../../docs/experiments/0017-ebpf-delve-coexist.md)、Issue #318）。

## 作り直す手順

テストは `internal/adapter/tracer/ebpf/coexist_experiment_linux_test.go`（build tag `experiment`）。root、tracefs、
対象をビルドする Go に合う版の dlv が要る。

```
mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing
KAIDOKU_DLV=$(command -v dlv) go test -tags experiment -run TestCoexistWithDelve -count=1 -v \
  ./internal/adapter/tracer/ebpf/ > experiments/ebpf-delve-coexist/results/run1.log 2>&1
```

`results/run1.log` は、2026-12-13 に Go 1.27.4、Delve v1.27.2、カーネル 6.18.44（x86_64）で動かした出力。

## 追記: 関数の名前で置く番地と入口の uprobe の番地（Issue #531）

`results/prologue-addrs.log` は、`internal/adapter/delve/testdata/prologue` を amd64 と arm64 向けにクロスビルドし、
DWARF の prologue_end（Delve が関数の名前で置く番地）と、eBPF の入口の uprobe の番地、置き直したあとの番地を並べた出力。
2026-12-14 に Go 1.27.4（linux/amd64 の上でクロスビルド）で作った。実機では動かしていない。

```
go test -count=1 -run TestEntryShiftsAvoidPrologueEnd -v ./internal/adapter/delve/ \
  > experiments/ebpf-delve-coexist/results/prologue-addrs.log 2>&1
```

各行の `prologue_end` が Delve の番地、`entry probes` の左が uprobe の番地で右が置き直す先、`breakpoint` が置き直したあとの番地。
