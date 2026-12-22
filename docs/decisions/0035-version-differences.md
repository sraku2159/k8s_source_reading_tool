# 0035 参照先のバージョンで分かれる所

- 状態: 決定（2026-12-22。本人の「サクッと直せるように拡張性をもたせるようには修正してほしい」を受けて決めた。古いバージョンへの対応そのものはあとで行う）
- 関係する Issue: #789、#790、#791、#804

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
| ビルドに使う Go | `domain.GoVersionFiles`（#790） | `.go-version`、`go.mod` | `build/build-image/cross/VERSION`（v1.26 以前は `.go-version` がなく、`go.mod` の go の行はビルドの最低の Go より古い。v1.23 は go 1.16 だが最低は go1.17.0） | [v1.23.0 の go.mod](https://github.com/kubernetes/kubernetes/blob/v1.23.0/go.mod)、[v1.23.0 の hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.23.0/hack/lib/golang.sh) |
| docs のバージョン（「使い方」タブ） | `internal/core/domain` の `kubeVersionRules`（#804） | `DefaultKubeBinaryVersion`（v1.31 から）、`CHANGELOG/CHANGELOG-1.<N>.md`、直下の `CHANGELOG-1.<N>.md`（v1.17.0 などの古いタグ） | なし（v1.9.0 まで確かめた） | [v1.30.0 の CHANGELOG/](https://github.com/kubernetes/kubernetes/tree/v1.30.0/CHANGELOG)、[v1.17.0 の CHANGELOG-1.17.md](https://github.com/kubernetes/kubernetes/blob/v1.17.0/CHANGELOG-1.17.md) |
| DWARF の節の名前 | `internal/adapter/tracer/ebpf/binfo` の `sectionAliases`（#789） | `.debug_<名前>`、`.zdebug_<名前>` | なし（Go 1.18 以前の `.zdebug_` はこの表で読める） | [go1.18 の dwarf.go](https://github.com/golang/go/blob/go1.18/src/cmd/link/internal/ld/dwarf.go) |
| 準備の確認 | `domain.ComponentDefinition.ReadyFallbackURLs`（#791、#803） | `ReadyURL` が 404 か 403 なら予備を試す。kube-proxy の `/livez` がなければ `/healthz`、kube-apiserver の `/readyz` がなければ `/healthz`（v1.15 以前は認可で 403） | なし。ほかのコンポーネントも、口がないときは `readyFallbackUrls` に足す | [v1.27.0 の proxier_health.go:133](https://github.com/kubernetes/kubernetes/blob/v1.27.0/pkg/proxy/healthcheck/proxier_health.go#L133)（`/healthz` だけ）、[v1.28.0 の proxier_health.go:164](https://github.com/kubernetes/kubernetes/blob/v1.28.0/pkg/proxy/healthcheck/proxier_health.go#L164)（`/livez`）、[v1.15.0 の policy.go:220-222](https://github.com/kubernetes/kubernetes/blob/v1.15.0/plugin/pkg/auth/authorizer/rbac/bootstrappolicy/policy.go#L220-L222)（匿名に `/healthz` と `/version` だけ） |
| Delve のバージョン | `internal/adapter/delve` の `delveVersions` | v1.27.2（Go 1.25〜1.27）、v1.26.3（Go 1.24〜1.26） | v1.25.0（Go 1.21〜1.24）、v1.21.0（Go 1.18〜1.21）など。古い dlv との RPC の互換と arm64 のコアダンプを確かめる | [v1.25.0 の compat.go](https://github.com/go-delve/delve/blob/v1.25.0/pkg/goversion/compat.go) |
| ソースを読む（gopls）go コマンド | `cmd/kaidoku-dev` の `goplsGoRoot`（#805） | 参照先の Go が 1.21 以降ならその Go、それより前ならバックエンドのイメージの Go（gopls をビルドしたもの） | なし。gopls のバージョンを上げるときに `gopls.OldestGo` を合わせる | [gopls v0.24.0 の Supported Go versions](https://github.com/golang/tools/blob/gopls/v0.24.0/gopls/doc/index.md)、[goversion.go](https://github.com/golang/tools/blob/gopls/v0.24.0/gopls/internal/util/goversion/goversion.go) |
| ソースの読ませ方（モジュールモードか GOPATH モードか） | `internal/adapter/codenavigator/gopls` の `gopathRules`（#805） | `cmd/vendor`（etcd 3.3）、`go.work` がなく `vendor/` に staging へのリンクがあるか `## explicit` がない（Kubernetes v1.29 以前、etcd 3.4）は GOPATH モード。ほかはモジュールモード | なし（v1.25.0・v1.20.0・v1.15.0、etcd 3.5.4・3.4.13・3.3.10 で確かめた） | [v1.25.0 の hack/lib/init.sh](https://github.com/kubernetes/kubernetes/blob/v1.25.0/hack/lib/init.sh#L25-L29)、[v3.3.10 の build](https://github.com/etcd-io/etcd/blob/v3.3.10/build#L47-L57) |
| etcd のバージョン | `dependencyreader/kubernetes` | `build/dependencies.yaml` | v1.15 以前は `hack/lib/etcd.sh` の `ETCD_VERSION` | [v1.15.0 の etcd.sh](https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/etcd.sh) |
| Kubernetes のデバッグ用のビルド | `builder/kubernetes` の Plan の make の引数 | `DBG=1` | v1.23 以前は `DBG` がないので `GOLDFLAGS=` と `GOGCFLAGS=all=-N -l` | [v1.23.0 の build/root/Makefile](https://github.com/kubernetes/kubernetes/blob/v1.23.0/build/root/Makefile) |
| etcd のビルド | `builder/etcd` の `buildScript`（#798） | `server/go.mod` があれば `server/`（etcd 3.5 から）、`go.mod` だけなら直下の main（etcd 3.4）。`go build -C`（Go 1.20 から）は使わないので、Go 1.16 を求める etcd 3.5.4 もビルドできる | etcd 3.3 以前（`go.mod` がない GOPATH の形）。いまは理由を出して止まる。`buildScript` に分岐を足す | [go1.20 のリリースノート](https://github.com/golang/go/blob/go1.20/doc/go1.20.html)、[v3.3.10 の build](https://github.com/etcd-io/etcd/blob/v3.3.10/build#L48-L56) |
| 観測する箇所の関数の名前 | `probecatalog/builtin/probes.yaml` | v1.36.0 と v1.37.0 の名前 | workqueue は v1.31 から `Typed[T]`、それより前は `Type`。etcd 3.5 の mvcc は `server/v3/mvcc`。行の定義と同じく、名前もバージョンごとに持つ形にする | [v1.30.0 の queue.go](https://github.com/kubernetes/kubernetes/blob/v1.30.0/staging/src/k8s.io/client-go/util/workqueue/queue.go) |
| leader election の Lease | `componentcatalog/builtin/components.yaml` の `leaderElection` | どのバージョンも Lease | v1.16 以前は既定のロックが endpoints で Lease がない | [v1.15.0 の defaults.go](https://github.com/kubernetes/kubernetes/blob/v1.15.0/staging/src/k8s.io/component-base/config/v1alpha1/defaults.go) |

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
