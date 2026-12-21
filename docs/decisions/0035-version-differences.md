# 0035 参照先のバージョンで分かれる所

- 状態: 決定（2026-12-22。本人の「サクッと直せるように拡張性をもたせるようには修正してほしい」を受けて決めた。古いバージョンへの対応そのものはあとで行う）
- 関係する Issue: #789、#790、#791

## 決めること

参照先（Kubernetes と etcd）のバージョンによって、ビルド、起動、観測、Delve の扱いが分かれる所を、あとで1か所を足すだけで直せる形にする方法。

## 前提と制約

- 2026-12-22 に、v1.35・v1.33・v1.30・v1.25・v1.20・v1.15 で何が動くかを一次ソースで調べた（調べた内容は「分かれる所の一覧」の根拠の列）。v1.30 まではいまのコードでビルドと起動の見込みがあり、v1.25 以前は下の一覧の直しが要る。
- 要件の「[実装方針](../requirements.md#実装方針)」の拡張点と、`CLAUDE.md` の構造の決まり（中心のパッケージの interface を変える PR を分ける）に従う。

## 案

### 案1: 参照先のバージョンの番号で分ける

- 参照先のバージョン（例: 1.25）を読み、バージョンの範囲ごとの表で、ビルドの引数、準備の確認の URL などを決める。
- バージョンを読む方法が参照先ごとに要る（`DefaultKubeBinaryVersion` は v1.31 から。それより前は git のタグを読む）。作業ツリーでタグがないと決まらない。
- 表が1つに集まるが、Kubernetes の make、etcd の go build、プロセスの準備の確認など、別々の実装が同じ表を読むことになる。

### 案2: 参照先やバイナリにあるもので分け、分かれる所ごとに表を1つ持つ

- バージョンの番号ではなく、参照先のファイル（`.go-version` があるか）、バイナリの節の名前（`.debug_frame` か `.zdebug_frame` か）、コンポーネントの答え（`/readyz` が 404 か）で分ける。
- 分かれる所ごとに、その実装の中に表を1つ置き、新しい書き方は表に1行足す。どこに足すかは下の一覧にまとめる。
- 作業ツリーでもバージョンを読まずに決まる。番号でしか分けられないもの（Delve が追える Go の範囲）だけ、番号の表にする。

## 決めたこと

案2にする。バージョンを読む方法が要らず、作業ツリーでも同じに動き、表が分かれる所の実装のそばにあるので、足す人が1か所を見れば済む。

### 分かれる所の一覧

| 分かれる所 | どこで分けるか（足す場所） | いまの表 | 古いバージョンで足すもの | 根拠 |
|---|---|---|---|---|
| ビルドに使う Go | `domain` の `goVersionFiles`（#790、#797） | `.go-version`、`build/build-image/cross/VERSION`（v1.26.0 などの古いバージョンは `.go-version` がない）、`go.mod` | なし（v1.23 は `go.mod` が go 1.16 で、ビルドの最低は go1.17.0、イメージは go1.17.3） | [v1.23.0 の go.mod](https://github.com/kubernetes/kubernetes/blob/v1.23.0/go.mod)、[v1.23.0 の cross/VERSION](https://github.com/kubernetes/kubernetes/blob/v1.23.0/build/build-image/cross/VERSION)、[v1.23.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh) |
| DWARF の節の名前 | `internal/adapter/tracer/ebpf/binfo` の `sectionAliases`（#789） | `.debug_<名前>`、`.zdebug_<名前>` | なし（Go 1.18 以前の `.zdebug_` はこの表で読める） | [go1.18 の dwarf.go](https://github.com/golang/go/blob/go1.18/src/cmd/link/internal/ld/dwarf.go) |
| 準備の確認 | `domain.ComponentDefinition.ReadyFallbackURLs`（#791） | kube-proxy の `/livez` がなければ `/healthz` | kube-apiserver の `/readyz`（v1.16 から）。v1.15 で `/readyz` に何が返るか（404 か、認可の 403 か）を確かめてから足す | [v1.27.0 の proxier_health.go:133](https://github.com/kubernetes/kubernetes/blob/v1.27.0/pkg/proxy/healthcheck/proxier_health.go#L133)（`/healthz` だけ）、[v1.28.0 の proxier_health.go:164](https://github.com/kubernetes/kubernetes/blob/v1.28.0/pkg/proxy/healthcheck/proxier_health.go#L164)（`/livez`） |
| Delve のバージョン | `internal/adapter/delve` の `delveVersions` | v1.27.2（Go 1.25〜1.27）、v1.26.3（Go 1.24〜1.26） | v1.25.0（Go 1.21〜1.24）、v1.21.0（Go 1.18〜1.21）など。古い dlv との RPC の互換と arm64 のコアダンプを確かめる | [v1.25.0 の compat.go](https://github.com/go-delve/delve/blob/v1.25.0/pkg/goversion/compat.go) |
| etcd のバージョン | `dependencyreader/kubernetes` の `files`（#799） | `build/dependencies.yaml`、`hack/lib/etcd.sh` の `ETCD_VERSION`（v1.15 以前は `build/dependencies.yaml` がない） | なし | [v1.15.0 の etcd.sh](https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/etcd.sh?plain=1#L19) |
| Kubernetes のデバッグ用のビルド | `builder/kubernetes` の `debugVariants`（#796） | `hack/lib/golang.sh` の書き方で選ぶ。v1.25 以降は `DBG=1`、v1.24 は `DBG=1` と `GOGCFLAGS=-trimpath=`、v1.15 から v1.23 は `GOLDFLAGS=` と `GOGCFLAGS=all=-N -l -D` | v1.14 以前は計画を誤りにする（v1.13 と v1.14 は `-s -w` が必ず付き、make の変数ではデバッグ情報を残せない）。`GOGCFLAGS=all=-N -l` を v1.25 以降に渡すと、`DBG=1` の `all=-N -l` と重なってコンパイルが失敗する | [v1.14.0](https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/golang.sh?plain=1#L689-L691)、[v1.23.0](https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh?plain=1#L805-L807)、[v1.24.0](https://github.com/kubernetes/kubernetes/blob/v1.24.0/hack/lib/golang.sh?plain=1#L805-L808)、[v1.25.0](https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/golang.sh?plain=1#L840-L843) の hack/lib/golang.sh |
| デバッグ情報のソースのパス | `internal/adapter/internal/sourcepath` の `Tree`（#796） | リポジトリの直下からのパス（v1.30 以降）と、`_output/local/go/src/k8s.io/kubernetes` の下で、staging のモジュールが `vendor/k8s.io` のシンボリックリンクのパスになる形（v1.29 以前）。バージョンでなく、ルートの `vendor` のシンボリックリンクを読んで分ける | なし（どの形でも、フレームと観測する箇所のパスは `staging/src/k8s.io/...` にそろう）。関数の名前は別で、v1.24 以前は `k8s.io/kubernetes/vendor/k8s.io/client-go/...` のように頭に `k8s.io/kubernetes/vendor/` が付く（#801） | [v1.29.0 の vendor/k8s.io/client-go](https://github.com/kubernetes/kubernetes/blob/v1.29.0/vendor/k8s.io/client-go)、[v1.29.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.29.0/hack/lib/golang.sh?plain=1#L451) |
| 書き換えたソースのビルド | `builder/kubernetes` の `gopathMarker`（#796） | v1.30 以降は `GOFLAGS=-overlay=...`。v1.29 以前は計画を誤りにする | v1.29 以前の make は `_output/local/go/src/k8s.io/kubernetes` でビルドし、参照先の直下のパスで書いた overlay が黙って無視される。overlay をビルドの場所のパスでも書く。Go 1.15 以前には `-overlay` がない | [v1.29.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.29.0/hack/lib/golang.sh?plain=1#L451) |
| etcd のビルド | `builder/etcd` の Plan | `go build -C server`（Go 1.20 から、etcd 3.5 から） | etcd 3.5 で Go が 1.20 より古いときと、3.4 以前（`server/` がない）。計画は `Command.Dir` を参照先の直下にする決まりなので、計画のコマンドの中で分けるか、契約を変える | [go1.20 のリリースノート](https://github.com/golang/go/blob/go1.20/doc/go1.20.html) |
| 観測する箇所の関数の名前 | `probecatalog/builtin/probes.yaml` | v1.36.0 と v1.37.0 の名前 | workqueue は v1.31 から `Typed[T]`、それより前は `Type`。etcd 3.5 の mvcc は `server/v3/mvcc`。行の定義と同じく、名前もバージョンごとに持つ形にする | [v1.30.0 の queue.go](https://github.com/kubernetes/kubernetes/blob/v1.30.0/staging/src/k8s.io/client-go/util/workqueue/queue.go) |
| leader election の Lease | `componentcatalog/builtin/components.yaml` の `leaderElection` | どのバージョンも Lease | v1.16 以前は既定のロックが endpoints で Lease がない | [v1.15.0 の defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go) |

Kubernetes の make は、v1.34 以前では `_output` へのバイナリの複製に rsync を使う（[v1.34.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.34.0/hack/lib/golang.sh?plain=1#L687)）。どのバージョンでも要るものとして、ビルドのイメージ（`Dockerfile` の `build`）に入れる。

起動の引数（`components.yaml` の `args`）は、v1.15 でもすべてある。kube-controller-manager の 10257 と kube-scheduler の 10259 も v1.15 からの既定。docs の `release-1.<N>` のブランチは v1.15 まである。

### この決定で直さないもの

古いバージョンで動かすための直し（上の表の「古いバージョンで足すもの」）は、本人が範囲を決めてから行う。この決定で入れるのは、表を1か所にまとめる形と、足すと影響のないもの（`.zdebug_` の節、kube-proxy の `/healthz`）だけにする。
