# source-edit: 読む画面でソースを書き換えて、そのコンポーネントだけビルドし直す

[実験の記録 0026](../../docs/experiments/0026-source-edit.md)（Issue #552）の道具とデータです。kaidoku-dev のクラスタは使わず、開発用の Linux の VM で Kubernetes v1.36.0 を `make WHAT=<対象> DBG=1` でビルドしました。

## 中身

| ファイル | 役割 |
| --- | --- |
| `measure-build.sh` | 1つのコンポーネントを書き換えてビルドし直す時間を測り、CSV に足す。キャッシュなし、変更なし、コンポーネントだけが使うファイルの書き換え、apimachinery の書き換え、`go build -overlay` で重ねる書き換え、別のディレクトリの作業ツリーの6通り。書き換えが入ったことは、ビルドしたバイナリのデバッグ情報の関数の入口の行で確かめる |
| `measure-many.sh` | 書き換えを何回も重ねたときのビルドの時間とビルドのキャッシュの増え方を測る（判断の記録 [0029](../../docs/decisions/0029-source-edit-versions.md)）。同じファイルを中身を変えて10回、前の書き換えに戻す、一度に重ねるファイルを1、5、20個にする |
| `dwarfline/` | ELF の DWARF から、関数の入口のファイル名と行を出す道具。独立した Go のモジュール |
| `linemap/` | `git diff -U0` の hunk の見出しから、書き換えの前と後の行を対応させる試作とテスト。`mutate.sh` は要の部分に変異を入れてテストが落ちることを確かめる。独立した Go のモジュール |
| `goplsoverlay/` | ディスクとは違う中身を gopls に渡したとき、定義へのジャンプが渡した中身の行を返すかを確かめる、最小の LSP のクライアント。独立した Go のモジュール |
| `sample/` | `-overlay` と gopls を確かめる小さなプログラム。`src/` がディスクの中身、`edits/main.go.edited` が書き換えたあとの中身（関数の前に3行足した）。`run.sh` で両方を確かめる |
| `results/` | このときの記録 |

## 作り直す手順

前提: Linux、git、make、bc、Go 1.24 以上（`GOTOOLCHAIN` で Kubernetes の `.go-version` の版を取りに行く）。gopls は v0.24.0（ビルドに Go 1.27 以上が要る）。

```sh
# Kubernetes のソースと道具
git clone --depth 1 --branch v1.36.0 https://github.com/kubernetes/kubernetes /path/to/k8s
(cd dwarfline && GOTOOLCHAIN=go1.26.2 go build -o /tmp/dwarfline .)

# 何回も書き換えたとき（kube-scheduler）
./measure-many.sh /path/to/k8s results/many-edits.csv

# ビルドの時間（kube-scheduler はデフォルトの書き換え先、kube-apiserver は書き換え先を渡す）
DWARFLINE=/tmp/dwarfline ./measure-build.sh /path/to/k8s cmd/kube-scheduler results/build-times.csv
LEAF=pkg/registry/core/pod/strategy.go \
LEAF_FUNC='func (podStrategy) PrepareForCreate(' \
LEAF_SYMBOL='k8s.io/kubernetes/pkg/registry/core/pod.podStrategy.PrepareForCreate' \
DWARFLINE=/tmp/dwarfline ./measure-build.sh /path/to/k8s cmd/kube-apiserver results/build-times.csv

# -overlay のデバッグ情報と gopls
GOTOOLCHAIN=go1.27.4 GOBIN=/tmp/bin go install golang.org/x/tools/gopls@v0.24.0
GOTOOLCHAIN=go1.26.2 sample/run.sh /tmp/bin/gopls

# 行の対応づけ
(cd linemap && GOTOOLCHAIN=go1.26.2 go test ./... && GOTOOLCHAIN=go1.26.2 ./mutate.sh)
```

`measure-build.sh` は、作業ツリーの中のビルドのキャッシュ（`_output/local/go/cache/build`）を最初に消します。モジュールのキャッシュ（GOTOOLCHAIN で取ってくる Go 本体が入る）は作業ツリーの外の `GOMODCACHE`（デフォルトは `~/.cache/kaidoku-source-edit/mod`）に固定し、測る前に取っておくので、Go 本体のダウンロードの時間は値に入りません。終わったとき（途中で失敗したときも）、書き換えた2つのファイルを `git checkout` で戻し、別のディレクトリの作業ツリーを `git worktree remove` で消します。
