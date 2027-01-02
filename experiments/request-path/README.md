# request-path: kube-apiserver が要求を受け取ってから etcd に書くまでの記録

[実験の記録 0031](../../docs/experiments/0031-apiserver-request-path.md)（Issue #1090）の道具です。

`main.go` は、動いている etcd、kube-apiserver、kube-controller-manager、kube-scheduler に、組み込みの観測する箇所を本番と同じ eBPF の実装で置き、コマンドを1つ実行します。そのあいだの記録を、製品と同じ処理（`usecase.Recorder`）で関連付けて分け、ステップを処理の流れの順に JSON で書き出します。

## 作り直す手順

前提: Linux、root（eBPF を読み込む）、`-gcflags='all=-N -l'` でビルドして動かしているコンポーネント、ビルドに使ったソースの git の作業ツリー。1台で、コンポーネントごとにプロセスは1つずつ動かします。リポジトリの直下で動かします。

```sh
mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing
go build -tags experiment -o /tmp/request-path ./experiments/request-path
/tmp/request-path -node -kubeconfig "$KUBECONFIG" &   # Node の模擬を動かし続ける
/tmp/request-path -k8s <Kubernetes のソース> -etcd <etcd のソース> -object default/web -out trace.json \
  kubectl create -f deployment.yaml
```

観測する箇所を足す前と比べるときは、足した ID を `-skip` に渡します。

```sh
-skip apiserver-request-body,apiserver-decode,apiserver-patch-apply,apiserver-admit,apiserver-validate-create,apiserver-validate-update,apiserver-admission-validate
```

## 書き出すもの

`trace.json` の1件が1つのステップです。`Class` は、空なら送信したデータに関係する処理、`uncorrelated` なら関連付けられなかった処理、`unrelated` なら関係しない処理を表します。`From` は、関連付けの元のステップの ID です。標準エラー出力の最後に、ステップの数、取りこぼした数、読めなかった値、置けなかった箇所を出します。
