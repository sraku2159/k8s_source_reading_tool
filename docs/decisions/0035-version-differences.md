# 0035 参照先のバージョンで分かれる所

- 状態: 決定（2026-12-22。本人の「サクッと直せるように拡張性をもたせるようには修正してほしい」を受けて決めた。古いバージョンへの対応そのものはあとで行う）
- 関係する Issue: #789、#790、#791、#801、#804、#833、#834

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

- バージョンの番号ではなく、参照先のファイル（`.go-version` があるか）、バイナリの節の名前（`.debug_frame` か `.zdebug_frame` か）、コンポーネントの答え（`/readyz` が 404 か 403 か）で分ける。
- 分かれる所ごとに、その実装の中に表を1つ置き、新しい書き方は表に1行足す。どこに足すかは下の一覧にまとめる。
- 作業ツリーでもバージョンを読まずに決まる。番号でしか分けられないもの（Delve が追える Go の範囲）だけ、番号の表にする。

## 決めたこと

案2にする。バージョンを読む方法が要らず、作業ツリーでも同じに動き、表が分かれる所の実装のそばにあるので、足す人が1か所を見れば済む。

### 分かれる所の一覧

| 分かれる所 | どこで分けるか（足す場所） | いまの表 | 古いバージョンで足すもの | 根拠 |
|---|---|---|---|---|
| ビルドに使う Go | `internal/adapter/sourceversion` の `goversion.yaml`（#790、#797、#829、#872） | `.go-version`、`build/build-image/cross/VERSION`（v1.26.0 などの古いバージョンは `.go-version` がない）、`go.mod`、`Makefile` の `GO_VERSION`（etcd v3.4.8 以前の `go.mod` には go の行がない） | なし（v1.23 は `go.mod` が go 1.16 で、ビルドの最低は go1.17.0、イメージは go1.17.3） | [v1.23.0 の go.mod](https://github.com/kubernetes/kubernetes/blob/v1.23.0/go.mod)、[v1.23.0 の cross/VERSION](https://github.com/kubernetes/kubernetes/blob/v1.23.0/build/build-image/cross/VERSION)、[v1.23.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh) |
| docs のバージョン（「使い方」タブ） | `internal/adapter/sourceversion` の `kubeversion.yaml`（#804、#829） | `DefaultKubeBinaryVersion`（v1.31 から）、`CHANGELOG/CHANGELOG-1.<N>.md`、直下の `CHANGELOG-1.<N>.md`（v1.17.0 などの古いタグ） | なし（v1.9.0 まで確かめた） | [v1.30.0 の CHANGELOG/](https://github.com/kubernetes/kubernetes/tree/v1.30.0/CHANGELOG)、[v1.17.0 の CHANGELOG-1.17.md](https://github.com/kubernetes/kubernetes/blob/v1.17.0/CHANGELOG-1.17.md) |
| docs のブランチとショートコードの名前（「使い方」タブ） | `internal/adapter/docsformat` の `docs.yaml`（#834。形は `api/catalog/v1/docs.proto`） | ブランチは `release-<バージョン>`、`dev-<バージョン>`、`main` の順。例のファイルを入れるショートコードは `code_sample` と、古いブランチの `codenew` | なし（release-1.36 と release-1.20 のすべてのページで確かめた）。新しい直し方が要るショートコードは、`domain` の `DocRender` に実装を足す | [release-1.20 の docs](https://github.com/kubernetes/website/tree/release-1.20/content/en/docs) |
| feature gate の定義のファイル | `internal/adapter/featuregatesource/source` の `layouts.yaml`（#834。形は `api/catalog/v1/featuregate.proto`） | `pkg/features/kube_features.go` があれば Kubernetes、`server/features/etcd_features.go` があれば etcd（3.6 から）。参照先にないファイルは飛ばす | なし（Kubernetes は v1.36.0・v1.30.0・v1.15.0、etcd は v3.6.0 で確かめた。etcd v3.5.0 には feature gate の定義がない） | [v1.15.0 の kube_features.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/pkg/features/kube_features.go)、[v3.6.0 の etcd_features.go](https://github.com/etcd-io/etcd/blob/v3.6.0/server/features/etcd_features.go) |
| DWARF の節の名前 | `internal/adapter/tracer/ebpf/binfo` の `binary.yaml` の `debugSections`（#789、#833、#877。形は `api/catalog/v1/binary.proto`） | `.debug_<名前>`、`.zdebug_<名前>` | なし（Go 1.18 以前の `.zdebug_` はこの表で読める。中身は標準ライブラリの `debug/elf` が展開して返すので、ここでは展開しない） | [go1.18 の dwarf.go](https://github.com/golang/go/blob/go1.18/src/cmd/link/internal/ld/dwarf.go) |
| 今の goroutine を指すレジスタ | `internal/adapter/tracer/ebpf/binfo` の `binary.yaml` の `goroutineRegisters`（#833） | amd64 は R14、arm64 は R28。Go のバージョンでは分けていない | amd64 の Go 1.16 以前は、レジスタでなく TLS に置く。読み方の実装が要る。いまは、値は記録できるが、goroutine の番号が 0 になり、スタックの値がヒープと表示される（arm64 は変わらない） | [go1.18 の abi-internal.md](https://github.com/golang/go/blob/go1.18/src/cmd/compile/abi-internal.md)、[go1.17 の abi-internal.md](https://github.com/golang/go/blob/go1.17/src/cmd/compile/abi-internal.md?plain=1#L411) |
| runtime の型と項目の名前（interface の中身の型を読む） | `internal/adapter/tracer/ebpf/binfo` の `binary.yaml` の `runtimeFields`（#833） | `internal/abi.ITab`・`internal/abi.Type`・`internal/abi.PtrType` と、前の名前の `runtime.itab`・`runtime._type`・`runtime.ptrtype`。上から順に DWARF で探す | なし | [go1.18 の type.go](https://github.com/golang/go/blob/go1.18/src/runtime/type.go)と [runtime2.go](https://github.com/golang/go/blob/go1.18/src/runtime/runtime2.go)、[go1.21.0 の internal/abi/type.go](https://github.com/golang/go/blob/go1.21.0/src/internal/abi/type.go)、[go1.23.0 の internal/abi/iface.go](https://github.com/golang/go/blob/go1.23.0/src/internal/abi/iface.go) |
| 準備の確認 | `domain.ComponentDefinition.ReadyFallbackURLs`（#791、#803） | `ReadyURL` が 404 か 403 なら予備を試す。kube-proxy の `/livez` がなければ `/healthz`、kube-apiserver の `/readyz` がなければ `/healthz`（v1.15 以前は認可で 403） | なし。ほかのコンポーネントも、口がないときは `readyFallbackUrls` に足す | [v1.27.0 の proxier_health.go:133](https://github.com/kubernetes/kubernetes/blob/v1.27.0/pkg/proxy/healthcheck/proxier_health.go#L133)（`/healthz` だけ）、[v1.28.0 の proxier_health.go:164](https://github.com/kubernetes/kubernetes/blob/v1.28.0/pkg/proxy/healthcheck/proxier_health.go#L164)（`/livez`）、[v1.15.0 の policy.go:220-222](https://github.com/kubernetes/kubernetes/blob/v1.15.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L220-L222)（匿名に `/healthz` と `/version` だけ） |
| Delve のバージョン | `internal/adapter/delve/delve.yaml` の `versions`（#831） | v1.27.2（Go 1.25〜1.27）、v1.26.3（Go 1.24〜1.26）、v1.25.0（Go 1.21〜1.24）、v1.22.1（Go 1.19〜1.22）、v1.21.0（Go 1.18〜1.21）、v1.7.3（Go 1.15〜1.17）、v1.5.0（Go 1.7〜1.15。公式の範囲は Go 1.12 からなので、`skipGoVersionCheck` で Delve の検査を外す。[0005](0005-rebuild-tool-versions-delve.md) の「決めたこと」の8）。v1.22.0 以前は Unix ドメインソケットで待ち受けられないので、`listen` を `tcp-localhost` にする（[0005](0005-rebuild-tool-versions-delve.md) の「決めたこと」の7）。v1.25.0 以前の契約テストは `contract-old.sh` で動かし、CI では arm64 のジョブ1つにまとめる（#800）。ブレークポイントとコアダンプの契約テストは、amd64 と arm64（QEMU の仮想マシン）で通した | Go 1.6 以前（Kubernetes v1.5 以前）に合う Delve。arm64 の Go 1.7 では、関数の途中で止まったときに呼び出し元のフレームを読めない。amd64 の Go 1.16 以前では、詳しく記録する関数の goroutine の番号が分からない（g がレジスタにない。arm64 では分かる）。Delve の Tracer（いまの構成では使わない）の戻りの観測は、v1.7.3 と、Go 1.14 の対象での v1.5.0 では引数と戻り値が空になる | [v1.22.1 の compat.go](https://github.com/go-delve/delve/blob/v1.22.1/pkg/goversion/compat.go)、[v1.22.1 の CHANGELOG](https://github.com/go-delve/delve/blob/v1.22.1/CHANGELOG.md) |
| ソースを読む（gopls）go コマンド | `codenavigator/gopls/gopls.yaml` の `oldestGo`（#805、#832） | 参照先の Go が 1.21 以降ならその Go、それより前ならバックエンドのイメージの Go（gopls をビルドしたもの） | なし。gopls のバージョンを上げるときに `oldestGo` を合わせる | [gopls v0.24.0 の Supported Go versions](https://github.com/golang/tools/blob/gopls/v0.24.0/gopls/doc/index.md)、[goversion.go](https://github.com/golang/tools/blob/gopls/v0.24.0/gopls/internal/util/goversion/goversion.go) |
| ソースの読ませ方（モジュールモードか GOPATH モードか） | `codenavigator/gopls/gopls.yaml` の `readings`（#805、#832） | `cmd/vendor`（etcd 3.3）、`go.work` がなく `vendor/` に staging へのリンクがあるか `## explicit` がない（Kubernetes v1.29 以前、etcd 3.4）は GOPATH モード。ほかはモジュールモード | なし（v1.25.0・v1.20.0・v1.15.0、etcd 3.5.4・3.4.13・3.3.10 で確かめた） | [v1.25.0 の hack/lib/init.sh](https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/init.sh#L25-L29)、[v3.3.10 の build](https://github.com/etcd-io/etcd/blob/v3.3.10/build#L47-L57) |
| etcd のバージョン | `dependencyreader/kubernetes` の `dependencies.yaml`（#799、#829） | `build/dependencies.yaml`、`hack/lib/etcd.sh` の `ETCD_VERSION`（v1.15 以前は `build/dependencies.yaml` がない） | なし | [v1.15.0 の etcd.sh](https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/etcd.sh?plain=1#L19) |
| Kubernetes のデバッグ用のビルド | `builder/kubernetes/kubernetes.yaml` の `debugVariants`（#796、#830） | `hack/lib/golang.sh` の書き方で選ぶ。v1.25 以降は `DBG=1`、v1.24 は `DBG=1` と `GOGCFLAGS=-trimpath=`、v1.15 から v1.23 は `GOLDFLAGS=` と `GOGCFLAGS=all=-N -l -D` | v1.14 以前は計画を誤りにする（v1.13 と v1.14 は `-s -w` が必ず付き、make の変数ではデバッグ情報を残せない）。`GOGCFLAGS=all=-N -l` を v1.25 以降に渡すと、`DBG=1` の `all=-N -l` と重なってコンパイルが失敗する | [v1.14.0](https://github.com/kubernetes/kubernetes/blob/v1.14.0/hack/lib/golang.sh?plain=1#L689-L691)、[v1.23.0](https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh?plain=1#L805-L807)、[v1.24.0](https://github.com/kubernetes/kubernetes/blob/v1.24.0/hack/lib/golang.sh?plain=1#L805-L808)、[v1.25.0](https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/golang.sh?plain=1#L840-L843) の hack/lib/golang.sh |
| etcd のビルド | `builder/etcd/etcd.yaml` の `layouts`（#798、#830） | `server/go.mod` があれば `server/`（etcd 3.5 から）、`go.mod` だけなら直下の main（etcd 3.4）。etcd v3.4.16 以前は `vendor/` があるのに `vendor/modules.txt` がなく、Go 1.14 以降の go build が止まるので、`modules: unlisted-vendor` で依存の読み方を変える（Go 1.14 以降は `go.mod` と `go.sum` のコピーを `-modfile` で使い、それより前は `-mod=vendor`）。コピーを使うビルド（v3.4.9 から v3.4.15）では、依存のソースのパスは `vendor/` でなくモジュールキャッシュになる。Go 1.15 以前では、書き換えたソースをビルドできない（`-overlay` は Go 1.16 から）。`go build -C`（Go 1.20 から）は使わないので、Go 1.16 を求める etcd 3.5.4 もビルドできる | etcd 3.3 以前（`go.mod` がない GOPATH の形）。いまは理由を出して止まる。`layouts` に候補を、`etcd.go` に GOPATH の形のビルドを足す | [go1.20 のリリースノート](https://github.com/golang/go/blob/go1.20/doc/go1.20.html)、[v3.3.10 の build](https://github.com/etcd-io/etcd/blob/v3.3.10/build#L48-L56) |
| バイナリに入れるバージョン | `builder/kubernetes` の `versionEnv`（分かれない） | 取り出したソースには `.git` がないので、`KUBE_GIT_COMMIT`・`KUBE_GIT_TREE_STATE` と、リリースのタグなら `KUBE_GIT_VERSION` を make に渡す。v1.15 から v1.36 まで同じ変数で効く | ブランチかコミットで指定したときは、コミットだけが入る（`git describe` の値を持っていないため） | [v1.15.0 の version.sh](https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/version.sh)、[v1.36.0 の version.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/version.sh) |
| 書き換えたソースのビルド | `builder/kubernetes/kubernetes.yaml` の `overlays`（#796、#830） | v1.30 以降は `GOFLAGS=-overlay=...`。v1.29 以前は計画を誤りにする | v1.29 以前の make は `_output/local/go/src/k8s.io/kubernetes` でビルドし、参照先の直下のパスで書いた overlay が黙って無視される。overlay をビルドの場所のパスでも書く（#814）。Go 1.15 以前には `-overlay` がない | [v1.29.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.29.0/hack/lib/golang.sh?plain=1#L451) |
| 観測する箇所の関数の名前、引数、型 | `probecatalog/builtin/probes.yaml` の `variants`（#801） | v1.36 の書き方と、v1.15 までの古い書き方。上から順に参照先のソースで確かめ、最初に置けた書き方を使う | 同じ処理をする関数がない定義は足さず、理由を付けて外す（どれが外れるかは `sourcecheck_test.go` の `missingUntil`） | [v1.30.0 の queue.go](https://github.com/kubernetes/kubernetes/blob/v1.30.0/staging/src/k8s.io/client-go/util/workqueue/queue.go) |
| 依存のパッケージの、バイナリの中の名前 | `internal/adapter/tracer/ebpf/binfo` の `unvendored`（#801） | リポジトリでの名前と、vendor の下の名前（`k8s.io/kubernetes/vendor/k8s.io/client-go/...`。v1.24 以前の GOPATH の形のビルド） | Delve の追跡とブレークポイント（`internal/adapter/delve`）は、まだ vendor の下の名前を直さない | [v1.20.0 の hack/lib/init.sh](https://github.com/kubernetes/kubernetes/blob/v1.20.0/hack/lib/init.sh) |
| デバッグ情報のソースのパス | `internal/adapter/internal/sourcepath` の `Tree`（#796） | リポジトリの直下からのパス（v1.30 以降）と、`_output/local/go/src/k8s.io/kubernetes` の下で、staging のモジュールが `vendor/k8s.io` のシンボリックリンクのパスになる形（v1.29 以前）。バージョンでなく、ルートの `vendor` のシンボリックリンクを読んで分ける。ルートは `.git`、`go.mod`、`Godeps`（v1.14 以前）の順に探す | なし（どの形でも、フレームと観測する箇所のパスは `staging/src/k8s.io/...` にそろう） | [v1.29.0 の vendor/k8s.io/client-go](https://github.com/kubernetes/kubernetes/blob/v1.29.0/vendor/k8s.io/client-go)、[v1.29.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.29.0/hack/lib/golang.sh?plain=1#L451) |
| 送信のテンプレートと項目の説明 | `objecttypesource/kubernetes` の `openAPIDocuments.get` | `/openapi/v3` があればその group と version の文書、なければ（404）`/openapi/v2` の文書 | なし（v1.20.15 の本物の kube-apiserver で確かめた）。`/openapi/v2` のない v1.9 以前は、`/swagger.json` を足す | [v1.23.0 の kube_features.go の OpenAPIV3](https://github.com/kubernetes/kubernetes/blob/v1.23.0/staging/src/k8s.io/apiserver/pkg/features/kube_features.go)、[v1.20.15 の swagger.json](https://github.com/kubernetes/kubernetes/blob/v1.20.15/api/openapi-spec/swagger.json) |
| `--help` の形 | `internal/adapter/flagdocsource/help` の `formats`（#835） | cobra の見出しごとの形、cobra を使わない pflag（Kubernetes v1.9 以前。標準エラーに出て、終了コード 2）、`--名前=値: 説明文` の古い pflag（v1.2 以前）、etcd 3.3 以前のタブの字下げ、etcd 3.4 以降の形 | なし | [v1.9.0 の apiserver.go](https://github.com/kubernetes/kubernetes/blob/v1.9.0/cmd/kube-apiserver/apiserver.go)、[v1.2.0 の pflag の flag.go:413-447](https://github.com/kubernetes/kubernetes/blob/v1.2.0/Godeps/_workspace/src/github.com/spf13/pflag/flag.go#L413-L447)、[etcd v3.3.10 の help.go:42](https://github.com/etcd-io/etcd/blob/v3.3.10/etcdmain/help.go#L42) |
| leader election のロック | `leaseremover/kubernetes` の `annotatedLocks`、`usecase/leaderloss.go` の `leaderLostExitCodes`（#802） | 起動する前に、Lease と、leader election の annotation が付いた Endpoints・ConfigMap のうち、クラスタにあるものを消す。リーダーを失って終わったとみなす終了コードは1と255（v1.23 以前の kube-controller-manager は `klog.Fatalf` で終わる） | v1.15 以前の kube-scheduler は、リーダーを失ったときに `lost master` とログに出し、`leaderElection` の `lostLog`（`leaderelection lost`）に合わないので、起動し直さない | [v1.15.0 の defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go)、[v1.17.0 の interface.go](https://github.com/kubernetes/kubernetes/blob/v1.17.0/staging/src/k8s.io/client-go/tools/leaderelection/resourcelock/interface.go)、[v1.15.0 の controllermanager.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/cmd/kube-controller-manager/app/controllermanager.go)、[v1.15.0 の server.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/cmd/kube-scheduler/app/server.go) |

Kubernetes の make は、v1.34 以前では `_output` へのバイナリの複製に rsync を使う（[v1.34.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.34.0/hack/lib/golang.sh?plain=1#L687)）。v1.35 からは cp を使う（[v1.35.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.35.0/hack/lib/golang.sh?plain=1#L677-L678)）。どのバージョンもビルドできるように、rsync をビルドのイメージ（`Dockerfile` の `build`）に入れる。

起動の引数（`components.yaml` の `args`）は、v1.15 でもすべてある。kube-controller-manager の 10257 と kube-scheduler の 10259 も v1.15 からの既定。docs の `release-1.<N>` のブランチは v1.15 まである。

### 古いソースの読み方（#805）

定義へのジャンプ、色分け、「関連」タブは、gopls がソースを読めれば古いバージョンでも動く。比べた案:

| 案 | 結果 |
|---|---|
| 参照先の Go のまま、gopls v0.24.0 で読む | v1.15.0（Go 1.12）は、go コマンドに `-buildvcs` がなく、どの問い合わせも答えない |
| 参照先の Go に合う古い gopls を選ぶ（Delve と同じ形） | 試していない。Go 1.12 向けは v0.7.5、Go 1.15 向けは v0.9.5 で、gopls のバージョンごとに設定と答えを確かめることになる |
| 新しい go コマンドで、モジュールモードで読む | v1.20.0 と etcd 3.4.13 は、`vendor/` が go.mod と合わないという誤りで読めない。v1.15.0 は読めるが、`Deployment` の参照が staging の中の 22 件だけになる |
| 新しい go コマンドで、GOPATH モードで読む | v1.15.0・v1.20.0・v1.25.0、etcd 3.3.10・3.4.13 のどれも読め、`Deployment` の参照がリポジトリ全体（361〜433 件）から出る |

決定: 4つ目。古い Kubernetes のビルドも GOPATH モード（`GO111MODULE=off`）なので、ビルドと同じ形で読むことになる。読むための Go はビルドに使う Go と分ける。GOPATH はバックエンドの作業用のディレクトリに作り、参照先のファイルは変えない。標準ライブラリは新しい Go のものを読むが、標準ライブラリの位置はもともと返さないので、画面には出ない。

### この決定で直さないもの

古いバージョンで動かすための直し（上の表の「古いバージョンで足すもの」）は、本人が範囲を決めてから行う。この決定で入れるのは、表を1か所にまとめる形と、足すと影響のないもの（`.zdebug_` の節、kube-proxy の `/healthz`）だけにする。
