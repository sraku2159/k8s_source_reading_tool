# kaidoku-dev

K8s解読室の執筆者が Kubernetes のソースコードを読むための道具です。ブラウザからクラスタを起動してデータを送り、そのデータがコンポーネントをまたいでどう処理されたかを追いながら、同じ画面でソースコードを読みます。

- 要件と受入条件: [docs/requirements.md](docs/requirements.md)
- 作業の進め方: [docs/development/workflow.md](docs/development/workflow.md)
- レビューの流れ: [docs/development/review.md](docs/development/review.md)

## 使い方（フェーズ1）

Mac（OrbStack）で、リポジトリの直下から次を打ちます。コンテナがすべて起動すると UI の URL が出ます。

```sh
go build -o ~/kaidoku-up/kaidoku-dev ./cmd/kaidoku-dev
~/kaidoku-up/kaidoku-dev up     # コンテナを用意する（初回はイメージのビルドが入る）
~/kaidoku-up/kaidoku-dev down   # コンテナを消す（ボリュームと Kubernetes の認証局は残して次の up で使い回す。-data でボリュームも消す）
~/kaidoku-up/kaidoku-dev layout # up が作るコンテナの並べ方（構成の定義）を JSON で書き出す。何も作らない
```

### バージョンごとの違いを、ビルドし直さずに変える

ソースの取得元やコンポーネントの起動の引数は、デフォルトの定義で決まっています。Kubernetes のデフォルトのバージョンは、最新の正式リリースです（`latestRelease`、[0039](docs/decisions/0039-release-list-and-default.md)）。`kaidoku-dev up -definitions <ディレクトリ>` で渡すと、その定義を外のファイルで置き換えられます。たとえば、Kubernetes のデフォルトのバージョンを v1.30.0 に固定するには、次のファイルを `<ディレクトリ>/sources/kubernetes.yaml` に置きます。

```yaml
sources:
  - name: kubernetes
    default:
      location: https://github.com/kubernetes/kubernetes
      ref: v1.30.0
```

- 次の6つは、同じ名前の定義をまるごと置き換えるので、変えたい定義を、デフォルトの定義のファイルからコピーして直します。
  - `sources/`: ソースの取得元とバージョン（[デフォルトの定義](internal/adapter/sourcecatalog/builtin/sources.yaml)）
  - `components/`: コンポーネントの起動の引数など（[デフォルトの定義](internal/adapter/componentcatalog/builtin/components.yaml)）
  - `images/`: コンテナイメージ（[デフォルトの定義](internal/adapter/environment/container/images/images.yaml)）
  - `featuregates/`: feature gate の定義を読むファイル（[デフォルトの定義](internal/adapter/featuregatesource/source/layouts.yaml)）
  - `kind-definitions/`: Pod や Deployment などの種類の Go の型と、informer のディレクトリ（[デフォルトの定義](internal/adapter/kinddefinitionsource/source/layouts.yaml)）
  - `object-templates/`: 送信のページに出すテンプレート（[デフォルトの定義](internal/adapter/objecttypesource/kubernetes/templates.yaml)）
- 次の11個は、1つのファイルに全部を書きます。外のファイルは1つだけ置けて、デフォルトの定義をまるごと置き換えます。
  - `kubernetes-build/`: Kubernetes をデバッグ情報付きでビルドするときの make の変数（[デフォルトの定義](internal/adapter/builder/kubernetes/kubernetes.yaml)）
  - `etcd-build/`: etcd のビルドで使うディレクトリ（[デフォルトの定義](internal/adapter/builder/etcd/etcd.yaml)）
  - `go-version/`: ソースから、ビルドに使う Go のバージョンを読むファイル（[デフォルトの定義](internal/adapter/sourceversion/goversion.yaml)）
  - `kubernetes-version/`: ソースから、Kubernetes のバージョンを読む場所。「使い方」タブに出すドキュメントのバージョンなどを決める（[デフォルトの定義](internal/adapter/sourceversion/kubeversion.yaml)）
  - `dependencies/`: Kubernetes のソースから、合わせて使う etcd のバージョンを読む場所（[デフォルトの定義](internal/adapter/dependencyreader/kubernetes/dependencies.yaml)）
  - `version-skew/`: コンポーネントのバージョンの組み合わせの公式の範囲。外れる組み合わせを、起動の操作と全体図で知らせる（[デフォルトの定義](internal/adapter/versionskew/versionskew.yaml)）
  - `delve/`: Go のバージョンごとに使う Delve のバージョン（[デフォルトの定義](internal/adapter/delve/delve.yaml)）
  - `gopls/`: ソースを読む gopls の使い方（[デフォルトの定義](internal/adapter/codenavigator/gopls/gopls.yaml)）
  - `flag-definitions/`: 起動オプションの定義の行を探すとき、先に見るディレクトリと後に見るディレクトリ（[デフォルトの定義](internal/adapter/flagdefinitionsource/gitgrep/places.yaml)）
  - `docs/`: 公式ドキュメントのブランチの探し方と、ページの書き方の読み方（[デフォルトの定義](internal/adapter/docsformat/docs.yaml)）
  - `binary/`: 追跡でビルドしたバイナリを読むときの読み方。DWARF のセクションと runtime の型の名前など（[デフォルトの定義](internal/adapter/binfo/binary.yaml)）
- ファイルを直したら、画面からクラスタを起動し直すと反映されます。`up` をやり直すのは、`images/` を変えたときだけです。`components/`、`featuregates/`、`kind-definitions/`、`object-templates/`、`flag-definitions/`、`docs/`、`binary/` の変更は、コンポーネントを1つだけビルドし直したときにも反映されます（`sources/` の変更は、クラスタの起動し直しからです）。`gopls/` の変更は、読む画面でもう開いているソースには、バックエンドを起動し直すまで反映されません。
- エラーがあれば、その種類はデフォルトの定義のまま動きます。ファイルの名前、項目、理由は、`up` の出力と、バックエンドのログ（`docker logs kaidoku-backend`）に出ます。起動のときに読んだコンポーネントのコンテナのログにも出ます。
- 決まりと理由: [docs/decisions/0036-dynamic-capabilities.md](docs/decisions/0036-dynamic-capabilities.md) の「外部注入」

### ゴールとトレースを Mac のディレクトリに保存する

ゴール、トレース、ソースの書き換えは、ふだんはコンテナのボリュームに保存し、`down -data` を打つと消えます。Mac のディレクトリに保存するには、`up` で指定します。

```sh
~/kaidoku-up/kaidoku-dev up -records ~/kaidoku-data
```

- 指定したディレクトリの下に `kaidoku-records` ができます。初めて指定したときは、いまあるゴールとトレースをコピーします。元のものは消しません。コピーに失敗したときは、いままでどおりボリュームのものを使います。
- 次の `up` からは付けなくても同じディレクトリを使います。ディレクトリが見つからなければ、起動せずに知らせます。
- `down -data` を打っても、このディレクトリは消えません。
- 指定する前に戻すには、`up -records-in-volume` を打ちます。ボリュームに残っている、指定する前の記録を使います。
- トレースには、クラスタの認証情報が入ることがあります。iCloud などで同期するディレクトリは避けてください。
- スナップショットはいまもコンテナのボリュームに保存します。
- 決まりと理由: [docs/decisions/0041-records-directory.md](docs/decisions/0041-records-directory.md)

初めて試すときの手順と確かめ方: [experiments/mac-up/README.md](experiments/mac-up/README.md)
