# 0001 技術の選定

- 状態: 決定（2026-12-06）
- 関係する Issue: #1

## 決めること

骨組みを作る前に、次の5つを決める。

1. バックエンドの言語
2. UI の作り方
3. UI とバックエンドのあいだの通信
4. ビルドと起動の仕組み
5. トレースの保存先

あわせて、要件の「[実装方針](../requirements.md#実装方針)」に挙げた9つの拡張ごとに、中心のパッケージに置く interface の候補を「[拡張点ごとの interface の候補](#拡張点ごとの-interface-の候補)」にまとめる。interface そのものは、選定が決まったあとの `interface` の Issue で確定する。

この文書は、Kubernetes v1.36.0 のソースと各ツールの公式ドキュメントを読んで書いた。動かして確かめる点は、要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の `experiment` の Issue で扱う。

## 前提と制約

- 中心のパッケージが import するのは、標準ライブラリと中心のパッケージだけにする（`CLAUDE.md` の「構造の決まり」）。Delve、client-go、gopls の型は外側のパッケージで中心のパッケージの型に変換する。依存の向きは CI で検査する（[拡張性の受入条件](../requirements.md#拡張性の受入条件)）。
- 拡張ごとに、共通の契約テスト、フェイク実装、依存の向きのテストをそろえる（[実装方針](../requirements.md#実装方針)）。
- UI はブラウザで動くものを自作し、ルーティングはツリー構造にする。ツリーの途中にページを1つ足すときに変えるのは、足したページとルーティングの定義だけにする（[実装方針](../requirements.md#実装方針)、[拡張性の受入条件](../requirements.md#拡張性の受入条件)）。
- リアルタイムは、処理が起きてから1秒以内に画面に反映されることを指す（[受入条件で使う言葉](../requirements.md#受入条件で使う言葉)）。
- 追跡は Delve から始め、速度が足りなければフェーズ2で eBPF に切り替える（[フェーズ2](../requirements.md#フェーズ2)）。
- 受入条件は参照先を v1.36.0 にしたときと v1.37.0 にしたときの両方で通す（[拡張性の受入条件](../requirements.md#拡張性の受入条件)）。v1.36.0 は Go 1.26 でビルドする（[go.mod](https://github.com/kubernetes/kubernetes/blob/v1.36.0/go.mod?plain=1#L9)）。
- 追跡には `DBG=1` でビルドしたバイナリを使う。`DBG=1` では最適化とインライン化を無効にし（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L943)）、`-trimpath` は `DBG=1` でないときだけ付く（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L947)）。そのためデバッグ情報のファイルのパスはビルドしたマシンの絶対パスになり、permalink に使うにはリポジトリからの相対パスに直す。staging のパッケージは go.work で `staging/src/k8s.io/...` に解決されるので（[go.work](https://github.com/kubernetes/kubernetes/blob/v1.36.0/go.work?plain=1#L14)）、リポジトリの中のパスにそのまま対応する。
- フェーズ1の実行環境は OrbStack の Linux マシンで、UI を開くブラウザは Mac で動く（[フェーズ1](../requirements.md#フェーズ1)）。
- UI と API は localhost だけで待ち受ける（[実装方針](../requirements.md#実装方針)）。どの案でも、ほかのサイトのページからの要求を防ぐために Host と Origin のヘッダーを検査する。

## 案

### バックエンドの言語

バックエンドがやり取りする相手は次のとおり。

- Delve: `dlv --headless` のサーバーは JSON-RPC の API と DAP の両方を受け付ける（[Delve の DAP のドキュメント](https://github.com/go-delve/delve/blob/master/Documentation/api/dap/README.md)）。JSON-RPC の `Breakpoint` には `Tracepoint`、`Goroutine`、`Stacktrace`（取るフレームの数）、`LoadArgs`、`LoadLocals` があり、tracepoint として止めずにスタックと引数とローカル変数を受け取れる（[service/api の Breakpoint](https://pkg.go.dev/github.com/go-delve/delve/service/api#Breakpoint)）。Go からは `service/rpc2` の `RPCClient` で呼べる（[service/rpc2](https://pkg.go.dev/github.com/go-delve/delve/service/rpc2)）。DAP で同じ情報を取るには、止めてから `stackTrace`、`scopes`、`variables` を順に要求する。
- Kubernetes API: client-go の dynamic client（[dynamic/simple.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/dynamic/simple.go?plain=1#L79)）と discovery で、CRD を含む任意の種類を扱える。OpenAPI v3 のスキーマ（[openapi3/root.go](https://github.com/kubernetes/kubernetes/blob/v1.36.0/staging/src/k8s.io/client-go/openapi3/root.go?plain=1#L49)）から、フィールドの説明とテンプレートの元を得る。
- gopls: LSP（JSON-RPC）で話す。1つのプロセスを常駐させ、ほかから `-remote` でつなぐ使い方ができる（[gopls を daemon として動かす](https://tip.golang.org/gopls/daemon)）。
- KWOK: 別のプロセスとして kubeconfig を渡して動かす（[kwok out of Cluster](https://kwok.sigs.k8s.io/docs/user/kwok-out-cluster)）。言語には左右されない。

#### Go で書く

- 内容: バックエンドをすべて Go で書く。Delve は `service/rpc2` と `service/api` を adapter の中で使う。Kubernetes API は client-go の dynamic client、discovery、OpenAPI v3 を使う。gopls には LSP のクライアントを書いてつなぐ（使う要求は定義、実装、参照、呼び出し階層の数個）。
- 満たす要件:
  - [データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング): Delve の tracepoint の結果を、goroutine、スタック、変数の構造のまま受け取れる。
  - [データの送信](../requirements.md#データの送信): CRD を含む種類のスキーマと説明を client-go で取れる。
  - [ソースコードの閲覧と周辺情報](../requirements.md#ソースコードの閲覧と周辺情報): gopls で足りないときの「事前に索引を作っておく」案を、`go/packages` と `go/types` で書ける。
  - [拡張性の受入条件](../requirements.md#拡張性の受入条件): 依存の向きの検査を、`go list -deps` の出力を調べるテストとして標準ライブラリだけで書ける。
- 実装と保守の手間: Go は Kubernetes のビルドのために実行環境に入れるので、バックエンドのために増えるツールチェーンはない。1つのバイナリにまとめやすく、Mac 用と Linux 用をクロスコンパイルで作れる。UI を TypeScript で作る場合は、UI のビルドに Node.js が別に要る。
- リスク:
  - Delve の Go のパッケージは Delve の都合で変わりうる。Delve のバージョンは対象の Go のバージョンに合わせて上げるので、上げるたびに adapter を直す。変更は adapter の中に閉じる。
  - gopls の LSP の型は `gopls/internal` にあり、外から import できない。使う要求の型だけを自前で書くか、外部の LSP のライブラリを使う。

#### TypeScript（Node.js）で書く

- 内容: UI と同じ TypeScript でバックエンドを書く。Delve は JSON-RPC のクライアントと型を自前で書く。Kubernetes API は公式の JavaScript のクライアント（@kubernetes/client-node）を使う。gopls は vscode-jsonrpc などの LSP のライブラリを使う。
- 満たす要件: 機能の要件はどれも満たせる。UI とバックエンドで型を共有できるので、通信の型のずれが起きにくい。LSP のクライアントのライブラリは TypeScript が最も充実している。
- 実装と保守の手間: Delve の `Breakpoint`、`Stackframe`、`Variable` などの型を TypeScript にコピーして保守し、Delve のバージョンを上げるたびにコピーし直す。Kubernetes のビルドには Go が要るので、ツールチェーンは Go と Node.js の2つになる。依存の向きの検査は dependency-cruiser などの外部のツールで行う。
- リスク: client-node と client-go の機能の差（informer、OpenAPI v3 の扱いなど）を自前で補う場面が出る可能性がある。

#### Rust で書く

- 内容: Kubernetes API は kube-rs、LSP の型は lsp-types を使い、Delve の JSON-RPC のクライアントと型は自前で書く。
- 満たす要件: 機能の要件はどれも満たせる。中心のクレートを外側のクレートに依存させない形にすれば、依存の向きをコンパイルの時点で守れる。
- 実装と保守の手間: Delve の型をコピーする手間は TypeScript と同じ。ツールチェーンは Go、Rust、Node.js の3つになる。
- リスク: kube-rs は CNCF の sandbox のプロジェクトで、Kubernetes の公式のクライアントとは別に開発されている。保守する人に Rust の経験が要る。

| 観点 | Go | TypeScript | Rust |
| --- | --- | --- | --- |
| Delve | 公式の Go のクライアントと型をそのまま使う | JSON-RPC のクライアントと型を自前で書く | JSON-RPC のクライアントと型を自前で書く |
| Kubernetes API | client-go（公式） | client-node（公式） | kube-rs（CNCF sandbox） |
| gopls | LSP のクライアントを書く | LSP のライブラリが充実している | lsp-types を使う |
| KWOK | 別のプロセス | 別のプロセス | 別のプロセス |
| 依存の向きの検査 | `go list` を調べるテスト | 外部のツール | クレートの分け方 |
| ツールチェーン | Go（UI を別に作るなら Node.js） | Go と Node.js | Go、Rust、Node.js |

### UI の作り方

関係する要件は次のとおり。

- ツリー状のルーティングと、ページの追加（[実装方針](../requirements.md#実装方針)、[拡張性の受入条件](../requirements.md#拡張性の受入条件)）
- 全体図と状態のリアルタイムの表示、URL を開き直すと同じページが出ること（[クラスタの状態の俯瞰の受入条件](../requirements.md#クラスタの状態の俯瞰の受入条件)）
- YAML の編集、フォームとの同期、フィールドの説明（[データの送信の受入条件](../requirements.md#データの送信の受入条件)）
- コードの表示、定義へのジャンプ、実装と呼び出し元の一覧、関数の流れの折りたたみ、トレースの比較（[データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)、[ソースコードの閲覧と周辺情報の受入条件](../requirements.md#ソースコードの閲覧と周辺情報の受入条件)）

#### React と TypeScript で作る

- 内容: Vite でビルドし、ビルドした静的ファイルをバックエンドのバイナリに埋め込む。ルーティングは React Router のネストしたルート（親のページの中に子のページを表示する）でツリーにする。全体図は React Flow（xyflow）、コードと YAML の表示は Monaco Editor、YAML のフィールドの説明と補完は monaco-yaml に JSON Schema を渡して出す。フォームは JSON Schema からフォームを作るライブラリ（react-jsonschema-form など）を使い、YAML と同じオブジェクトを編集して同期させる。
- 満たす要件:
  - ルーティングの定義が1か所にまとまり、ページを足すときはページのモジュールと定義の1行を足す。
  - Monaco は定義へのジャンプと参照の一覧の UI を持ち、中身は provider を登録してバックエンドから渡す。差分の表示も持つので、トレースの比較のコードの部分に使える。
  - 全体図の強調表示は React Flow のノードとエッジの状態を変えて行う。
- 実装と保守の手間: 部品の多くを既存のライブラリでまかなえ、選択肢も最も多い。Node.js と npm を開発と CI に入れる。
- リスク:
  - Kubernetes の OpenAPI v3 を JSON Schema に直す変換（`x-kubernetes-int-or-string` などの拡張の扱い）を自前で書く。
  - Monaco は数 MB と大きいが、localhost から読むので許容できる。
  - 依存するライブラリの更新に追随する手間がかかる。

#### SvelteKit で作る

- 内容: 静的に書き出し（adapter-static）、SPA として使う。ディレクトリの構造がそのままルーティングのツリーになる。全体図は Svelte Flow（xyflow の Svelte バージョン）、コードは Monaco Editor か CodeMirror 6 を使う。
- 満たす要件: ツリーはファイルの配置で表すので、ページを足すときはディレクトリを1つ足す。そのほかは React の案と同じく満たせる。
- 実装と保守の手間: 状態の変化を画面に反映するコードは React より短い。Monaco や JSON Schema のフォームは React 向けの部品のほうが多く、自前で包む部分が出る。Node.js と npm が要るのは React と同じ。
- リスク: 部品の選択肢が少ないぶん、自作の部分が増える。

#### サーバー側で HTML を組み立てる（Go のテンプレートと htmx）

- 内容: バックエンドが HTML を返し、htmx で画面の一部を差し替える。リアルタイムの表示は htmx の SSE の拡張を使う。
- 満たす要件: ルーティングはバックエンドの URL のツリーで表せる。単純な一覧と詳細のページは満たせる。コードの表示とジャンプ、関数の流れの折りたたみ、全体図、YAML とフォームの同期は、ブラウザ側の JavaScript で作ることになる。
- 実装と保守の手間: ツールチェーンを Go だけにできる。操作の多い画面では、サーバー側のテンプレートとブラウザ側の JavaScript の2つの書き方が混ざる。
- リスク: 操作の多い画面ほど、状態がサーバーとブラウザに分かれて追いにくくなる。

### UI とバックエンドのあいだの通信

流れるものは3種類ある。

- 操作: クラスタの起動、ビルド、データの送信、ブレークポイントの設定と続きの実行。要求と応答の形になる。
- 配信: コンポーネントの状態、ビルドと実行のログ、トレースのステップ、処理が今通っている位置。バックエンドからブラウザへの一方向で、1秒以内に届ける（[クラスタの状態の俯瞰](../requirements.md#クラスタの状態の俯瞰)、[データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング)）。
- 問い合わせ: ソースコード、定義の位置、値の展開、周辺情報。要求と応答の形になる。

#### REST（JSON）と Server-Sent Events

- 内容: 操作と問い合わせは JSON の HTTP API にする。配信は Server-Sent Events（ブラウザの EventSource）にし、ブラウザのタブごとに1本の接続を張って、イベントの種類（状態、ログ、トレース）で分ける。
- 満たす要件: 配信は一方向なので SSE で足りる。EventSource は切れると自動でつなぎ直し、`Last-Event-ID` で続きから受け取れるので、取りこぼしを防げる。1秒以内の配信を満たせる。
- 実装と保守の手間: 最も少ない。Go なら標準ライブラリの `net/http` だけで書ける。中身を curl やブラウザの開発者ツールで確かめやすい。
- リスク:
  - HTTP/2 を使わないとき、SSE の同時接続はブラウザとドメインの組み合わせごとに6本まで（[MDN の EventSource](https://developer.mozilla.org/en-US/docs/Web/API/EventSource)）。上限はすべてのタブで共有され、Chrome と Firefox は直さないとしている。HTTP/2 なら同時のストリームの数は交渉で決まる（デフォルトは100）。localhost では TLS なしの HTTP/1.1 になりやすいので、タブごとに1本にまとめ、イベントの種類で分ける。
  - SSE そのものは非推奨ではない。非推奨になったのは MCP の「HTTP+SSE」トランスポートで、ブラウザの EventSource は Baseline（Widely available）のまま。
  - UI とバックエンドの型の共有は別に用意する（OpenAPI の定義から TypeScript の型を生成する、Go の構造体から TypeScript の型を生成するなど）。

#### WebSocket

- 内容: 1本の双方向の接続で、操作、問い合わせ、配信をすべて流す。
- 満たす要件: 1秒以内の配信を満たせる。ブレークポイントで止めた状態で値を続けて展開するような、対話の多い操作を同じ接続で扱える。
- 実装と保守の手間: Go では外部のライブラリ（coder/websocket など）を使う。再接続、取りこぼしの再送、要求と応答の対応付けを自前で書く。
- リスク: 要求と応答の対応付けを自前で持つぶん、HTTP の道具（キャッシュ、ステータスコード、開発者ツールの表示）が使いにくくなる。

#### Connect（Protocol Buffers のスキーマから生成）

- 内容: API を `.proto` で定義し、Go のサーバーと TypeScript のクライアントを生成する（connectrpc.com）。配信はサーバーからのストリーミングで行う。
- 満たす要件: 1秒以内の配信を満たせる。型が1つの定義から生成されるので、UI とバックエンドの型のずれが起きにくい。ブラウザから使えるのは要求と応答、サーバーからのストリーミングで、この用途ではそれで足りる。
- 実装と保守の手間: buf などの生成のツールと `.proto` の保守が増える。
- リスク: 生成した型が中心のパッケージに入り込まないよう、境界で中心の型に変換する。

### ビルドと起動の仕組み

関係する要件は「[クラスタの起動と設定](../requirements.md#クラスタの起動と設定)」と「[クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)」のすべての行と、[拡張性の受入条件](../requirements.md#拡張性の受入条件)の「試験用のコンポーネントを定義だけで追加する」行。特に、1つのコンポーネントだけをビルドし直して再起動し、ほかのコンポーネントは動かし続けることが要る。

hack/local-up-cluster.sh について分かっていることは次のとおり。

- ビルドは、起動の前に kubectl、kube-apiserver、kube-controller-manager、cloud-controller-manager、kube-scheduler をまとめて行う（[L272](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L272)）。
- etcd、kube-apiserver、kube-controller-manager、kube-scheduler の順に起動する（[L1489](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1489)）。
- スクリプトが終わると `cleanup` で全コンポーネントを止める（[L1481](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L1481)、[L448](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L448)）。etcd のデータは `PRESERVE_ETCD=true` のときだけ残る（[L106](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L106)）。
- Linux での `START_MODE` のデフォルトは kubelet と kube-proxy も起動する `all` で、`nokubelet,nokubeproxy` を指定してコントロールプレーンだけにする（[L137](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L137)）。
- leader election のデフォルトは無効（[L102](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L102)）。ブレークポイントで止めたときにリースが切れて落ちる心配を減らす設定の参考になる。
- `-d` を付けると、コマンドを実行せずに表示する（[L217](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L217)）。各コンポーネントの起動の引数を得る出発点に使える。
- 証明書と kubeconfig は `generate_certs`（[L565](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L565)）が hack/lib/util.sh の関数（[create_signing_certkey](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/util.sh?plain=1#L451)、[write_client_kubeconfig](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/util.sh?plain=1#L513)）で作る。
- kube-apiserver は監査ログを出す設定で起動する（[L698](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/local-up-cluster.sh?plain=1#L698)）。Audit-ID による関連付けで使える。

コンポーネント単位のビルドは `make WHAT=cmd/<名前> DBG=1` でできる（[build/root/Makefile](https://github.com/kubernetes/kubernetes/blob/v1.36.0/build/root/Makefile?plain=1#L79)）。make を通すと、バージョンの情報も ldflags で埋め込まれる（[hack/lib/golang.sh](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L936)）。

#### hack/local-up-cluster.sh をそのまま使う

- 内容: 環境変数（`START_MODE=nokubelet,nokubeproxy`、`DBG=1`、`PRESERVE_ETCD=true` など）を渡してスクリプトを動かし、ログのファイルを読む。
- 満たす要件: 起動ボタンで4つのコンポーネントを起動する行と、etcd を初期化して起動し直す行は満たせる。コンポーネント単位でビルドし直す行は、スクリプトがまとめてビルドしてまとめて止める作りなので、スクリプトの外でプロセスを差し替えることになり、スクリプトの管理と食い違う。KWOK や Delve をアタッチする場所もスクリプトの外に作ることになる。
- 実装と保守の手間: 最初の手間は最も少ない。
- リスク: スクリプトの中身は参照先ごとに変わる（v1.36.0 と v1.37.0）。スクリプトを書き換えて合わせると、Kubernetes のソースを手元のまま使う決まり（[実装方針](../requirements.md#実装方針)）と合わなくなる。

#### 自前で各コンポーネントを起動する

- 内容: hack/local-up-cluster.sh を参考に、コンポーネントごとの定義（ビルドの対象、起動の引数、起動の順番、準備ができたかを確かめる URL、要る証明書と kubeconfig、全体図でのつながり）を持つ。バックエンドの中のプロセスを管理する部分が、ビルド、起動、停止、再起動をコンポーネント単位で行う。ビルドは `make WHAT=cmd/<名前> DBG=1` で行う。起動の引数は `local-up-cluster.sh -d` の出力を出発点にする。証明書は Go の `crypto/x509` で作るか、hack/lib/util.sh の関数を呼ぶ。KWOK も定義を1つ足して同じ仕組みで起動する。
- 満たす要件:
  - [クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)のすべての行を対象にできる。etcd のデータのディレクトリを残したまま、kube-apiserver だけを再起動できる。
  - [拡張性の受入条件](../requirements.md#拡張性の受入条件)の「定義だけで追加する」行を、定義のファイルを1つ足す形で満たせる。
  - leader election やリースの期間など、ブレークポイントに向けた引数を定義で持てる。
- 実装と保守の手間: 証明書、kubeconfig、起動の順番、準備ができたかの確認を自前で書くので、最初の手間は最も大きい。そのあとはコンポーネントの定義を足すだけで広げられる。
- リスク: 参照先によって要る引数が変わる（フラグの削除など）。参照先ごとの差は定義の上書きで吸収し、起動に失敗したら「失敗」とログで原因を示す。

#### kwokctl の binary ランタイムを使う

- 内容: `kwokctl create cluster --runtime=binary` に、`DBG=1` でビルドしたバイナリを `--kube-apiserver-binary`、`--kube-controller-manager-binary`、`--kube-scheduler-binary`、`--etcd-binary` で渡す。設定は `--extra-args` と `--kube-feature-gates` で渡す（[kwokctl create cluster](https://kwok.sigs.k8s.io/docs/generated/kwokctl_create_cluster/)）。
- 満たす要件: 起動、証明書、Node の模擬が1つの道具でそろう。コンポーネント単位のビルドし直しと再起動は kwokctl の機能に頼ることになり、下調べの時点では確かめられていない。
- 実装と保守の手間: 最初の手間は小さい。
- リスク: kwokctl が決める引数とディレクトリの構成の上に乗るので、設定値の変更、起動時に読み込んだ値の確認、Delve をアタッチするためのプロセスの ID の取得が kwokctl のバージョンに左右される。Node の模擬の比較（[実装の前に確かめること](../requirements.md#実装の前に確かめること)）の結果とも絡む。

### トレースの保存先

関係する要件は、[データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング)の「送信ごとのトレースを保存し、あとから開けます」「2つのトレースを並べて比較できます」と、[拡張性の受入条件](../requirements.md#拡張性の受入条件)の「トレースの保存先をフェイク実装に差し替えて」行。[フェーズ1](../requirements.md#フェーズ1)の区切り2では、トレースを JSON などで確かめる。トレースには、ステップ、スタック、関連付けとその根拠、まとまったイベント、追跡の負荷の計測値、詳しく記録した関数の全フレームの値が入り、値の部分は大きくなりうる。

#### ファイルに保存する

- 内容: トレースごとに1つのディレクトリを作る。ステップは JSON Lines で順に追記し、値（引数とローカル変数）は別のファイルに分けて、開いたときに読む。一覧は各ディレクトリの要約のファイルから作る。
- 満たす要件: 保存、開き直し、比較を満たせる。区切り2の「トレースを JSON などで確認」にそのまま使える。記録の途中でバックエンドが落ちても、そこまでのステップが残る。
- 実装と保守の手間: 最も少ない。標準ライブラリだけで書ける。
- リスク: トレースが数百を超えると、一覧の絞り込みと検索が遅くなる。書き込みの途中のトレースを読むときの扱いを決めておく。

#### SQLite に保存する

- 内容: トレース、ステップ、関連付け、値をテーブルに分け、1つのファイルに保存する。Go なら cgo を使わない modernc.org/sqlite を使い、クロスコンパイルを保つ。
- 満たす要件: すべて満たせる。参照先、オブジェクトの種類、日時での絞り込みや、ステップの検索をインデックスで速くできる。
- 実装と保守の手間: スキーマとその移行を保守する。
- リスク: 値の木構造を列に分けるか JSON の列に入れるかの設計が要る。

#### OpenTelemetry の形式で外部のトレースの基盤に送る

- 内容: ステップを span として OTLP で Jaeger などに送り、そこから読み出す。
- 満たす要件: 保存と開き直しはできる。関連付けの根拠、まとまったイベント、値のツリーは span の属性に詰めることになり、UI で使うときに取り出し直す。
- 実装と保守の手間: 保存先のサービスを別に動かして運用する。
- リスク: データの形が span のモデルに縛られる。外部の道具でトレースを見たくなったときに、書き出しの実装として足すほうが合う。

## 拡張点ごとの interface の候補

言語に依存しない形で書く。名前は仮のもので、`interface` の Issue で確定する。やり取りするデータの型も中心のパッケージで定義し、Delve、client-go、gopls などの型は外側のパッケージで変換する。

| 拡張 | interface の候補 | 主なメソッド | やり取りするデータ |
| --- | --- | --- | --- |
| 追跡の方式の差し替え | `Tracer`（止めずに観測する） | `Attach(process)`、`SetProbes(probes)`、`Events()`（イベントのストリーム）、`Detach()` | 入力: プロセス（コンポーネント名、PID、バイナリのパス）、観測する箇所（関数、記録の詳しさ、条件）。出力: 観測イベント（コンポーネント、関数、goroutine の ID、時刻、スタックのフレーム、引数とローカル変数の値） |
| 追跡の方式の差し替え | `Debugger`（止めて調べる） | `SetBreakpoint(location)`、`ClearBreakpoint(id)`、`Stopped()`（止まったことの通知）、`Stack(goroutine)`、`LoadValue(reference)`、`Continue()` | 位置（ファイルと行、または関数）、スタックのフレーム、値（名前、型、具象型、子の値への参照）。ポインタの先は `LoadValue` で後から開く。eBPF は止める機能を持たないので `Tracer` だけを実装し、Delve は両方を実装する |
| コンポーネントの追加 | `ComponentCatalog` | `List()`、`Get(name)` | コンポーネントの定義（名前、ビルドの対象、起動の引数のひな形、依存するコンポーネント、準備の確認の URL、要る証明書、全体図でのつながり、観測する箇所の定義への参照） |
| 参照先のリポジトリの切り替え | `SourceRepository` | `Resolve(spec)`、`Fetch(resolved, destination)`、`ReadFile(path)`、`Permalink(path, line)`、`LineHistory(path, line)` | 入力: 参照先（ローカルのパスかリモートの URL、ブランチ、タグ、コミット）。出力: 解決した参照先（コミットのハッシュ、permalink に使うリモートの URL）、ファイルの中身、permalink、その行を変更したコミットの一覧 |
| 実行環境の追加 | `Environment` | `Provision(definition)`、`Destroy()`、`Status()`、`Exec(command)`、`CopyIn(local, remote)`、`ForwardPort(port)` | 入力: 用意の定義（どの実行環境でも同じもの。作るマシンの仕様、入れるツールとバージョン、取得するソースコード）、実行するコマンド（引数、環境変数、作業ディレクトリ）。出力: 環境の状態、プロセスの扱い（標準出力と標準エラーのストリーム、終了コード、PID）、Mac から開けるアドレス |
| 観測する箇所と関連付けのルールの追加 | `ProbeCatalog` | `ProbesFor(component, ref)` | 観測する箇所の定義（コンポーネント、関数のシンボル、取り出す値の式、ステップの種類）。定義はデータとして持ち、足すときは定義だけを足す |
| 観測する箇所と関連付けのルールの追加 | `CorrelationRule` | `Keys(event)`、`Links(from, to)`、`Merges(events)` | 入力: 観測イベント。出力: 関連付けのキー（種類: resourceVersion、workqueue のキー、goroutine、Audit-ID など。値）、ステップどうしのつながりとその根拠、1回の処理にまとまったイベントの組 |
| オブジェクトの種類の追加 | `ObjectTypeSource` | `ListKinds()`、`Schema(kind)`、`Template(kind)` | 種類（group、version、kind）、フィールドのツリー（名前、型、説明、選択肢、デフォルト値、必須かどうか）、テンプレートの YAML |
| オブジェクトの種類の追加 | `ObjectSubmitter` | `Submit(object, operation)` | 入力: オブジェクト（YAML か構造）、操作（作成、更新、削除）。出力: 結果（resourceVersion、Audit-ID、エラー） |
| 周辺情報の取得元の追加 | `LineInfoSource` | `ForLine(resolvedRef, path, line)` | PR（番号、題、URL、マージした日）、KEP（番号、題、URL）、公式ドキュメントへのリンク |
| 周辺情報の取得元の追加 | `FeatureGateSource` | `List(component, ref)`、`Get(name, ref)` | feature gate（名前、参照先でのデフォルト値、段階、関連する KEP） |
| 周辺情報の取得元の追加 | `FlagDocSource`、`Translator` | `Flags(component, ref)`、`Translate(text, from, to)` | 設定値の説明（名前、デフォルト値、説明、セクション）、翻訳した文と翻訳元の文 |
| トレースの保存先の差し替え | `TraceStore` | `Create(header)`、`AppendStep(traceID, step)`、`Finish(traceID, summary)`、`Get(traceID)`、`List(filter)`、`LoadValues(traceID, stepID)` | トレース（送信したオブジェクト、参照先のコミット、各コンポーネントの設定値、ステップ、関連付けとその根拠、まとまったイベント、関連付けられなかった処理、追跡の負荷の計測値）、トレースの要約 |
| UI のページの追加 | ルートの定義（UI 側） | 親のルート、パスの一部、ページの部品、データの読み込み、パンくずに出す名前 | ルーティングのツリー。ページを足すときは、ページの部品とルートの定義を1つずつ足す |

9つの拡張のほかに、中心のパッケージに次の interface を置く候補がある。

| 役割 | interface の候補 | 主なメソッド | やり取りするデータ |
| --- | --- | --- | --- |
| コンポーネントのビルドと起動 | `ComponentSupervisor` | `Build(component, settings)`、`Start(component)`、`Stop(component)`、`Restart(component)`、`States()`、`Logs(component, kind)` | 状態（ビルド中、初期化中、起動中、シャットダウン中、失敗）、ビルドのログと実行のログのストリーム、起動時に読み込んだ設定値 |
| 定義へのジャンプと一覧 | `CodeNavigator` | `Definition(position)`、`Implementations(position)`、`Callers(position)`、`References(position)` | 位置（ファイル、行、列）、位置の一覧。gopls をそのまま使う案と、事前に索引を作る案（[実装の前に確かめること](../requirements.md#実装の前に確かめること)）を同じ interface で比べる |
| UI への配信 | `EventPublisher` | `Publish(event)`、`Subscribe(filter)` | コンポーネントの状態、ログの行、トレースのステップ、処理の現在位置。中心のパッケージはイベントを出すだけにし、ブラウザへ届ける方式（SSE、のちに WebSocket など）は外側の実装にする。配信の方式ごとに契約テスト（イベントの順序、取りこぼしたときの続きからの受け取り、1秒以内の到達）をそろえる |

## 相談したい点

- バックエンドを動かす場所: Mac で動かして Linux マシンにはコマンドの実行とポートの転送で触るか、すべて Linux マシンの中で動かして UI のポートだけを Mac に転送するか。`Environment` の形（`Exec`、`CopyIn`、`ForwardPort` が要るかどうか）が変わる。
- UI のために Node.js と npm を開発と CI に入れてよいか。UI を React か SvelteKit で作る場合に要る。
- 証明書の作り方: hack/lib/util.sh の関数を呼ぶ（cfssl か openssl に依存し、参照先ごとに中身が変わりうる）か、Go の `crypto/x509` で作る（参照先から独立する）か。
- Delve の Go のパッケージに直接依存してよいか。Delve のバージョンは対象の Go のバージョンに合わせて上げ続ける。
- トレースの保存は最初ファイルで始め、一覧や検索が遅くなったら SQLite の実装を足す進め方でよいか。

## 下調べの時点での推し

ここに書くのは下調べをもとにした推しで、決定ではない。相談の結果を「決めたこと」に書く。

1. バックエンドの言語は Go を推す。Delve の tracepoint の結果を公式の Go のクライアントで構造のまま受け取れ、client-go の dynamic client と OpenAPI v3 で CRD を含む種類を扱える。gopls で足りないときの索引も `go/packages` で作れる。Go は Kubernetes のビルドのために必ず入るので、バックエンドのためのツールチェーンは増えず、依存の向きの検査も標準ライブラリで書ける。
2. UI は React と TypeScript を推す（Vite、React Router、React Flow、Monaco Editor、monaco-yaml）。コードの表示とジャンプ、YAML のフィールドの説明、全体図、差分の表示という要件の重い部分を、既存の部品でまかなえる。ルーティングの定義が1か所にまとまり、ページの追加の受入条件に合う。ビルドした静的ファイルは Go のバイナリに埋め込み、配るものを1つにする。
3. 通信は REST（JSON）と Server-Sent Events を推す。配信はバックエンドからの一方向なので SSE で足り、再接続と続きからの受け取りがブラウザに備わっている。Go の標準ライブラリだけで書ける。型の共有は OpenAPI の定義から TypeScript の型を生成して行う。ブレークポイントでの対話が SSE と REST で書きにくいと分かったら、その部分だけ WebSocket を足す。
4. ビルドと起動は、自前で各コンポーネントを起動する案を推す。コンポーネント単位のビルドし直しと「定義だけで追加」の受入条件を、下調べの範囲で確実に満たせるのはこの案になる。起動の引数は `local-up-cluster.sh -d` の出力を出発点にし、ビルドは `make WHAT=cmd/<名前> DBG=1` で行う。Delve は起動したプロセスに PID でアタッチし、プロセスの管理と追跡の方式を分けておく。
5. トレースの保存先は、ファイル（トレースごとのディレクトリと JSON Lines）を推す。区切り2の JSON での確認にそのまま使え、標準ライブラリだけで書ける。`TraceStore` の契約テストを用意しておき、一覧や検索が遅くなったら SQLite の実装を足す。

## 決めたこと

2026-12-06 に相談して決めた。下調べの時点での推しをすべて採用し、次の点を加えた。

1. バックエンドの言語は Go にする。
2. UI は React と TypeScript で作る（Vite、React Router、React Flow、Monaco Editor、monaco-yaml）。ビルドした静的ファイルは Go のバイナリに埋め込む。
3. 開発と CI のツールのバージョンは [mise](https://mise.jdx.dev/) でそろえる。リポジトリの直下の `mise.toml` に Go と Node.js のバージョンを書き、CI でも同じファイルから入れる。Kubernetes のビルドに使う Go のバージョンは参照先の `go.mod` に合わせる必要があるので、実行環境の用意の定義でも mise を使って参照先ごとに入れる。
4. 通信は、操作と問い合わせを REST（JSON）、配信を Server-Sent Events にする。SSE はブラウザのタブごとに1本にまとめ、イベントの種類で分ける。配信の方式はあとから WebSocket などに差し替えられるように、中心のパッケージの `EventPublisher` と外側の配信の実装に分け、配信の方式ごとに契約テストをそろえる。この項は [0012](0012-portable-formats.md) の順番の3で置き換えた（操作と問い合わせと配信を `api/ui/v1` の .proto と Connect にし、配信はサーバーからのストリームにした。続きの位置は、受け取った最後のイベントの id で渡す。タブごとに1本にまとめてイベントの種類で分けること、`EventPublisher` と配信の実装を分けることは変わらない）。
5. バックエンドは実行環境の Linux マシンの中で動かす。プロセスの管理と Delve のアタッチを同じマシンで行い、Mac には UI のポートだけを出す。`Environment` の役割は、マシンの用意、ツールの導入、ソースコードの取得、バックエンドの起動、UI のポートを Mac から開けるようにすることになる。ほかの実行環境（KubeVirt、クラウドの VM）でも同じ形にする。
6. ビルドと起動は、自前で各コンポーネントを起動する。ビルドは `make WHAT=cmd/<名前> DBG=1` で行い、起動の引数は `local-up-cluster.sh -d` の出力を出発点にする。
7. 証明書と kubeconfig は Go の `crypto/x509` で作る。参照先の中身に左右されず、cfssl や openssl を入れなくてよい。
8. Delve の Go のパッケージ（JSON-RPC のクライアント）に直接依存する。依存するのは追跡の実装のパッケージだけで、中心のパッケージは Delve を知らない。Delve のバージョンは、対象の Go のバージョンに合わせて上げ続ける。Delve のバージョンの決め方は、[0005 の「決めたこと」](0005-rebuild-tool-versions-delve.md#決めたこと)の2で置き換えた（コンポーネントごとに、追う対象の Go のバージョンから決める）。
9. トレースの保存先は、トレースごとのディレクトリと JSON Lines のファイルから始める。`TraceStore` の契約テストを用意し、一覧や検索が遅くなったら SQLite の実装を足す。
