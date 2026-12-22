# start-hold: 起動してすぐ終わるプログラムに、最初の命令の前から取り付ける

[実験の記録 0030](../../docs/experiments/0030-hold-at-start.md)（Issue #820）の道具とデータです。

## 中身

| ファイル | 役割 |
| --- | --- |
| `target/` | パッケージの変数の初期化、`init`、`main` で1つずつ関数を呼び、終了コード 3 で終わるプログラム |
| `main.go` | `target` を方法ごとに起動し、eBPF の Tracer と Delve の Debugger（どちらも本番と同じ実装）を付けて、届いたイベント、止まった関数、終了コードを数える |
| `results/amd64.txt` | x86_64 での結果（20 回ずつ） |
| `arm64-qemu.sh`、`arm64-init/` | arm64 のカーネルを QEMU で動かし、その中で `hold` パッケージのテストと `start-hold` を動かす |
| `results/arm64-qemu.txt` | `arm64-qemu.sh` の結果（`start-hold` は 3 回ずつ） |
| `results/tests-amd64.txt` | `hold` パッケージのテストの結果（x86_64。位置独立と動的リンクの実行ファイルを含む） |
| `results/unprivileged-amd64.txt` | `hold` パッケージのテストを、capability のないユーザーで動かした結果（x86_64） |

## 作り直す手順

前提: Linux、root（eBPF を読み込む）、Go、対象の Go のバージョンに合う dlv。リポジトリの直下で動かす。

```sh
mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing
go build -gcflags='all=-N -l' -o /tmp/hold-target ./experiments/start-hold/target
go build -o /tmp/start-hold ./experiments/start-hold
/tmp/start-hold -target /tmp/hold-target -dlv "$(command -v dlv)" -n 20
go test -count=1 -v ./internal/adapter/componentruntime/process/hold
```

`-methods`（`plain`、`sigstop`、`waitcode`）と `-what`（`ebpf`、`ebpf-tracefs`、`delve`、`both`）で条件を絞れる。

arm64。カーネルは Ubuntu の `linux-image-unsigned-6.8.0-71-generic`（arm64）の `boot/vmlinuz-*`、dlv は `GOOS=linux GOARCH=arm64 go install` で作ったもの。

```sh
./experiments/start-hold/arm64-qemu.sh <vmlinuz> <dlv>
```

capability のないユーザー。`go` コマンドのない環境でも動くよう、対象のバイナリを `KAIDOKU_HOLD_TARGET` で渡す。

```sh
mkdir -p /tmp/lp
go test -c -o /tmp/lp/hold.test ./internal/adapter/componentruntime/process/hold
go build -o /tmp/lp/target ./internal/adapter/componentruntime/process/hold/testdata/target
KAIDOKU_HOLD_TARGET=/tmp/lp/target unshare -pf --mount-proc \
  setpriv --reuid 65534 --regid 65534 --clear-groups --inh-caps=-all --bounding-set=-all --no-new-privs \
  /tmp/lp/hold.test -test.v
```
