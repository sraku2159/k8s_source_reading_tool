# 0029 v1.15 より前の Kubernetes でツールがどこまで動くか

- 関係する Issue: #796〜#806。このあとに対応したものは「7. このあとに対応したもの」
- 状態: 調べた（2026-12-22）。案を比べて選ぶ実験ではなく、どのバージョンで何が動くかを調べた記録なので、「比べる基準」と「選んだ案と理由」のセクションはない。選んだ案は [ADR 0036](../decisions/0036-dynamic-capabilities.md) に書いた。
- 試した環境: クラウドの作業環境（linux/amd64、カーネル 6.18）。arm64 では試していない。
- 道具とデータ: results/ に記録なし。この記録の「試した」の値は、どれも動かした出力を残していない。

v1.15 から v1.36 までの調査（ADR 0035）の続き。ツールのコードは main 5d7120c を読んだ。
「試した」はクラウドの作業環境（linux/amd64、カーネル 6.18）で動かして分かったこと（results/ に記録なし）、「見込み」はソースを読んだだけのこと。

## 1. 一番最初のバージョン

一番古いタグは [v0.2](https://github.com/kubernetes/kubernetes/tree/v0.2)（2014-09-08）。v0.1 のタグはない。最初の正式リリースは [v1.0.0](https://github.com/kubernetes/kubernetes/tree/v1.0.0)（2015-07-10）。

| | v0.2 | v1.0.0 |
|---|---|---|
| ビルド（amd64、Go 1.4） | 試した: 通る | 試した: 通る |
| ビルド（arm64） | 試した: Go 1.6.4、1.7.6、1.9.7、1.27.5 のどれでもソースの変更なしで通る | 試した: kube-apiserver だけ通らない。依存のコード2か所を直すと Go 1.6.4 で通る（下） |
| 起動 | 試した: Go 1.4、1.6.4、1.7.6 のバイナリで、etcd 3.5.21 に `--enable-v2` を付けて動く。Go 1.27.5 のバイナリは起動時に落ちる | 試した: Go 1.6.4（amd64、上の直しを入れたもの）で動く |
| つながり | 試した: ReplicationController を送ると Pod が2つでき、scheduler が Node に割り当てた（kubelet は /healthz に ok を返すだけの代役） | 試した: 同じ |
| arm64 での実行 | 試した: qemu で Pod の割り当てまで動く（Go 1.7.6 に qemu 用の変更を1つ入れた）。実機は未確認 | 未確認（ビルドだけ） |
| 観測 | 試した: ツールの Tracer を変更せずに使い、`(*binder).Bind` の入口で Pod の ID と Node の名前を取り出せた（amd64、Go 1.4 と 1.6.4） | 関数と引数の場所を読む所は v0.2 と同じ形なので動く見込み |
| 定義を読む（gopls v0.24.0） | 試した: `GO111MODULE=off` と `GOPATH` で定義へ移動できる | 試した: 同じ。GOPATH がないと依存の型が invalid type になる |
| Deployment、ReplicaSet | ない（ReplicationController だけ） | ない（ReplicationController だけ） |
| ツールの観測する定義 | 名前が合う関数は0。`scheduleOne`、`syncReplicationController`、`createReplica`、`(*EtcdHelper).CreateObj` などで作り直しになる | 同じ |
| オブジェクトの送信と watch（client-go 0.36） | 見込み: 使えない。API が v1beta1 の別の形で、discovery もない | 試した: list、作成、strategic merge patch は動く。discovery は 404。watch は Go 1.6.4 のサーバーだと失敗。Pod の status の PATCH は 405 |
| 認証と TLS | ない。`--address` と `--port` の http だけ（[local-up-cluster.sh](https://github.com/kubernetes/kubernetes/blob/v0.2/hack/local-up-cluster.sh)） | client-ca-file と tls-cert-file はある。RBAC はない |
| パッケージの名前 | `github.com/GoogleCloudPlatform/kubernetes` | 同じ（v1.1 から `k8s.io/kubernetes`） |

### v1.0.0 の kube-apiserver を arm64 でビルドするのに要る直し
- `Godeps/_workspace/src/github.com/elazarl/go-bindata-assetfs/assetfs.go`: Go 1.5 で `bytes.Reader` に `Size` が増え、`AssetFile.Size is ambiguous` になる。`Size` のメソッドを1つ足す。
- `Godeps/_workspace/src/github.com/kr/pty`: arm64 用の型のファイルがない。`ztypes_arm64.go` を足す（v1.1.0 も同じ。v1.2.0 では要らない）。
- Go 1.6 では `GO15VENDOREXPERIMENT=0` が要る（依存の import のパスに `vendor` の文字がある）。Go 1.7 以上ではこの設定が使えない。

## 2. 当時の Go と arm64

- 当時の Go: v0.2 は 1.2 か 1.3（[.travis.yml](https://github.com/kubernetes/kubernetes/blob/v0.2/.travis.yml)）、v1.0 は 1.4（[cross/Dockerfile](https://github.com/kubernetes/kubernetes/blob/v1.0.0/build/build-image/cross/Dockerfile)）。linux/arm64 の移植は Go 1.5 からなので（[Go 1.5 のリリースノート](https://github.com/golang/go/blob/go1.9/doc/go1.5.html)）、v1.2 以前は当時の Go では arm64 のバイナリを作れない。
- Kubernetes がサーバーの linux/arm64 を公式にビルドするのは [v1.3](https://github.com/kubernetes/kubernetes/blob/v1.3.0/hack/lib/golang.sh) から。
- 試した: v1.4 以前には Go 1.7.6 が合う。
  - 新しすぎると起動しない。v0.2 は Go 1.27.5 だと `127.0.0.1:8080` を URL として読めず落ちる。この制限は Go 1.8 で入った（[go1.8 の url.go](https://github.com/golang/go/blob/go1.8/src/net/url/url.go)）。v1.2.0 は Go 1.27 だとビルドは通るが、依存の codec が起動時に panic する。
  - 古すぎると watch が使えない。Go 1.6 以前のサーバーは `Transfer-Encoding: chunked` を2回返し、今の client-go が受け付けない。v1.2.0 を Go 1.7.6 でビルドし直すと watch が動いた。
  - 例外は v1.0 と v1.1 で、v1.0 は上の `vendor` の理由で Go 1.7 以上では依存の import も直すことになる。
- arm64 の Go の配布物: Go のモジュールプロキシ（golang.org/toolchain）にある linux-arm64 は 1.8.5 が一番古い。Go 1.7 以前は、ソースからビルドするか、amd64 の Go でクロスコンパイルする（今回はクロスコンパイル）。go.dev はこの環境から見られず、mise で入るかは未確認。
- `-N -l`: Go 1.9 以前は `-gcflags="-N -l"`（`all=` は 1.10 から）。arm64 では runtime まで `-N -l` でビルドすると、リンクで失敗するか（1.6〜1.8）、起動時に落ちる（1.9.7）。先に標準ライブラリを普通にビルドしておくと避けられる。make が kube-apiserver などを `CGO_ENABLED=0` で作るときに標準ライブラリを作り直す場合があり、ここは未確認。

## 3. 観測（DWARF と eBPF）

- セクションの名前は、Go 1.4、1.6、1.9 とも `.debug_*` で、`.zdebug_*` への対応は要らない（`.zdebug_*` は Go 1.11〜1.18 の範囲）。
- 引数は全部スタックで渡され、場所の一覧（location list）もないので、`binfo` は変更なしで読めた（試した: Go 1.4 の amd64、1.6.4 と 1.9.7 の arm64）。
- 直しが要るもの:
  - 埋め込みのフィールドの名前。Go 1.8 以前は `ObjectMeta` でなく型のパス全体（例: `main.Meta`）になる。`pod.ObjectMeta.UID` の式が v1.8 以前で失敗する（試した: 1.4・1.6.4・1.7.6・1.8.7 は型のパス、1.9.7 は短い名前）。
  - goroutine の番号。amd64 では R14 を読むので、Go 1.16 以前は 0 になる（試した）。arm64 の R28 は昔から同じなので、Mac では取れる見込み。
  - `runtime.curg.parentGoid` を使う定義。`parentGoid` は Go 1.21 からなので、v1.27 以前で使えない。
  - Go 1.6 以前は、関数の中で参照される値渡しの引数が DWARF に出ないことがある（試した: v0.2 の `syncReplicationController` の `controllerSpec`）。

## 4. v1.15 までに作りが変わった所

| バージョン | 変わったこと | 根拠 |
|---|---|---|
| v1.13 | etcd v2 の保存がなくなる。kube-scheduler の 10259 と `--authentication-kubeconfig` | [factory.go](https://github.com/kubernetes/kubernetes/blob/v1.13.0/staging/src/k8s.io/apiserver/pkg/storage/storagebackend/factory/factory.go)、[ports.go](https://github.com/kubernetes/kubernetes/blob/v1.13.0/pkg/master/ports/ports.go) |
| v1.12 | kube-controller-manager の 10257。それより前は http の 10252 と 10251 の `/healthz` | [ports.go](https://github.com/kubernetes/kubernetes/blob/v1.12.0/pkg/master/ports/ports.go) |
| v1.10 | `--service-account-issuer` と `--service-account-signing-key-file`。scheduler が `plugin/` から `cmd/` と `pkg/` へ。公式ドキュメントが `content/en/docs` の形になる | [v1.10.0](https://github.com/kubernetes/kubernetes/tree/v1.10.0/cmd/kube-scheduler)、[website release-1.10](https://github.com/kubernetes/website/tree/release-1.10/content/en/docs) |
| v1.7 | 認可の `Node`。Go 1.8 | [modes.go](https://github.com/kubernetes/kubernetes/blob/v1.7.0/pkg/kubeapiserver/authorizer/modes/modes.go) |
| v1.6 | 保存のデフォルトが etcd3。client-go と apiserver のコードが今と同じ `staging/src/k8s.io/` に入る | [factory.go](https://github.com/kubernetes/kubernetes/blob/v1.6.0/staging/src/k8s.io/apiserver/pkg/storage/storagebackend/factory/factory.go) |
| v1.4 | 生成コードの一部がリポジトリになく、`make` で作る | [Makefile](https://github.com/kubernetes/kubernetes/blob/v1.4.0/Makefile) |
| v1.3 | RBAC と `--storage-backend=etcd3` を選べる。Pod の status の PATCH（見込み）。`vendor/` に移る | [authz.go](https://github.com/kubernetes/kubernetes/blob/v1.3.0/pkg/apiserver/authz.go) |
| v1.2 | Deployment と ReplicaSet のコントローラー、leader election。API の discovery が今の client-go で読める（試した。v1.1 は未確認） | [deployment_controller.go](https://github.com/kubernetes/kubernetes/blob/v1.2.0/pkg/controller/deployment/deployment_controller.go) |
| v1.1 | kube-proxy の iptables モード（試験的） | [server.go](https://github.com/kubernetes/kubernetes/blob/v1.1.0/cmd/kube-proxy/app/server.go) |

観測する定義のうち Kubernetes の関数26個で、名前が残っている数: v1.15 と v1.14 は13、v1.12 と v1.10 は12、v1.8 と v1.6 は10、v1.2 は7。

公式ドキュメントのタブ: website のブランチは release-1.4 から。1.9 以前は `docs/` の下で場所が違う。1.3 以前はリポジトリの中の `docs/` を読むことになる。

## 5. 対応の区切りと要る直し

1. **v1.10**: http の 10252・10251 の `/healthz`、`--authentication-kubeconfig` などの引数を外す、Go 1.9 の `-gcflags`。etcd は 3.1〜3.3。
2. **v1.6**: 埋め込みのフィールドの名前（Go 1.8 以前）、scheduler のパッケージの場所、`--service-account-issuer` と認可の `Node` を外す、ドキュメントの場所。v1.6 だけ Go 1.7 が要る（arm64 の配布物がない）。
3. **v1.2**: etcd v2 の API で保存する定義を別に作る（v1.3〜v1.5 は `--storage-backend=etcd3` を選べば避けられる）、RBAC なしの起動、Go 1.7.6 でビルドする仕組み、Pod の status の更新を PATCH 以外にする（v1.2）。
4. **v1.0**: 依存の2か所の直し、ReplicationController を中心にした定義とゴール、discovery なしの送信。
5. **v0.2**: 起動の引数、API の形、オブジェクトの表示、定義を全部作り直す。

## 6. まだ確かめていないこと

- Mac（OrbStack の arm64 の VM）での実行と eBPF の記録。
- v1.3〜v1.14 の起動。v1.9.0 は Go 1.9.7 と rsync で `make WHAT=plugin/cmd/kube-scheduler` が通ることだけ試した。
- kube-proxy の起動、Delve（v1.6.1 が追えるのは Go 1.14 から）、画面を通した操作。

## 7. このあとに対応したもの（2026-12-23）

1〜6 は、調べたときのままにしてある。そのあと、本人が範囲を v1.6 までと決め、#800 と #906〜#914 で次のことができるようになった。いまの状態は [ADR 0035](../decisions/0035-version-differences.md) の一覧にある。

- 5 の区切りの 1（v1.10）と 2（v1.6）は対応した。3（v1.2）より前は対応していない。
- v1.6 には Go 1.7 が要ると見込んでいたが、Go 1.8.7 でビルドして動いた。v1.6〜v1.8 と、etcd 3.0 と 3.1 の一部は、ソースに書かれた Go の代わりに 1.8.7 を使う（#906）。
- 2 の「未確認」だった、make が標準ライブラリを作り直すことは、v1.10 以前で起きる。共有の Go のインストール先に書くので、ソースごとに用意した GOROOT でビルドする（#907）。
- `-N -l` の runtime が arm64 で落ちるのは、Go 1.10 でも起きた（v1.11 と v1.12、etcd 3.3）。runtime だけをふつうの引数でビルドすると動く（#907・#908）。Go 1.11.2 と 1.12.1 では起きなかった（どれも QEMU で実行）。
- 6 の「v1.3〜v1.14 の起動」のうち、v1.6.0・v1.8.0・v1.10.0・v1.12.0・v1.14.0 は、このツールの引数でビルドした kube-apiserver、kube-controller-manager、kube-scheduler を、同じくビルドした etcd（3.0.17・3.0.17・3.1.12・3.2.24・3.3.10）と一緒に起動し、ConfigMap を作れた（linux/amd64。results/ に記録なし）。
- 6 のうち、Mac（OrbStack の arm64 の VM）での実行と eBPF の記録、v1.5 以前の起動は、まだ確かめていない。
