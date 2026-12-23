# 0005 動いている最中のビルドし直し、外部のツールの版、Delve の通信と待ち受け

- 状態: 決定（2026-12-12、#28 と #61 で相談。「決めたこと」の7は 2026-12-22 に #800 で足した）
- 関係する Issue: #26、#28、#29、#30、#59、#61、#800

## 決めること

1. 動いているコンポーネントをビルドし直したとき、次の Restart で新しいバイナリを起動する方法（#28）
2. Delve の版を、マシン全体で1つにするか、コンポーネントごとにするか
3. バックエンドが Delve と話すプロトコル（JSON-RPC か DAP か）と、版をまたいだ互換性の確かめ方
4. ツール自身が使う CLI（git、make、bash、mise、OrbStack）の版の扱い
5. git の全体設定（global と system）の切り離し方
6. Delve のヘッドレスサーバーの待ち受け方（#61）

## 前提と制約

- [クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)には、Deployment を作成したあと kube-apiserver をビルドし直す行がある。`port.BuildRunner` の契約は、動いているコンポーネントを止めずにビルドし直し、次の Restart で新しい結果を使い、失敗したビルドは使わないと決めている（`internal/core/port/component.go`）。
- Kubernetes の `make` は、最後に `cp -p` でバイナリを `_output/local/bin/<os>/<arch>/` に上書きする（[hack/lib/golang.sh L679-L682](https://github.com/kubernetes/kubernetes/blob/v1.36.0/hack/lib/golang.sh?plain=1#L679-L682)）。実行中のファイルへの `cp` は `Text file busy`（ETXTBSY）で失敗するが、`make` の終了コードは 0 になる（#28 のコメント、PR #64 の `TestRebuildWhileRunning`）。
- Delve は、追える Go の版を3世代ほどに限り、範囲の外では起動を拒む。[v1.26.3](https://github.com/go-delve/delve/blob/v1.26.3/pkg/goversion/compat.go) は Go 1.24〜1.26、[v1.27.2](https://github.com/go-delve/delve/blob/v1.27.2/pkg/goversion/compat.go) は Go 1.25〜1.27 を追える。`--check-go-version=false` で検査を外せるが、Delve 自身が undefined behavior と書いている。Kubernetes v1.36.0 は Go 1.26.2、etcd v3.6.8 は Go 1.24.13 でビルドする。#47 では、v1.27.2 が Go 1.24 のバイナリを拒んだ。
- Delve の JSON-RPC の API は v2 だけで、版をまたいだ互換性についての記述はない（[json-rpc の README](https://github.com/go-delve/delve/blob/master/Documentation/api/json-rpc/README.md)）。
- DAP の logpoint（`SourceBreakpoint` の `logMessage`）は、止めずに文字列を出すだけである（[DAP の仕様](https://microsoft.github.io/debug-adapter-protocol/specification)）。スタックや変数を構造のまま取るには、止めてから `stackTrace`、`scopes`、`variables` を要求する（[0001](0001-tech-stack.md)）。
- 追跡は止めずに行い、負荷は #5 の実験で確かめる（[データの追跡とソースコードリーディング](../requirements.md#データの追跡とソースコードリーディング)）。
- git の全体設定の `safe.bareRepository=explicit` 1つで、#59 のテストが8つ落ちた。
- `dlv` の `--listen` は、`unix:` を付けると Unix ドメインソケットで待ち受ける。`--accept-multiclient` は、複数のクライアントの接続を受け付ける（[dlv exec](https://github.com/go-delve/delve/blob/master/Documentation/usage/dlv_exec.md)）。Delve の API には認証がなく、関数の呼び出しや変数の書き換えができる（#61 のセキュリティレビュー）。
- `domain.MachineSpec.Distro` は、今は `ubuntu` のように名前だけを持つ。

## 案

### 動いている最中のビルドし直し

#### 案A: 動いていたら止めてからビルドする

- 内容: Build の前に、動いているコンポーネントを止める。
- 要件を満たすか: 満たす。ただし、`port.BuildRunner` の「止めずにビルドし直す」という契約を変える。
- 実装と保守の手間: 小さい。中心のパッケージの契約の変更になる。

#### 案B: ビルドの前に計画のバイナリを退避する

- 内容: 計画のコマンドを実行する前に、`plan.Binary` の実体を `mv` で退避する。成功したら退避したものを消し、失敗したら戻す。
- 要件を満たすか: 満たす。rename は実行中でも成功し、`cp` は新しい inode を作る（実機で確かめた）。
- 実装と保守の手間: `make` の `cp` が新しいファイルを作るという今の動きに頼るので、Builder が増えるたびに確かめ直す。戻す処理が要る。

#### 案C: ビルドごとに出力先を変える

- 内容: `make` の出力先をビルドごとに変える。
- 要件を満たすか: 満たす。
- 実装と保守の手間: `_output/bin` のリンクがなくなり、古い出力の片付けが要る。

#### 案D: 成功したビルドの結果を起動用に複製する

- 内容: ビルドが成功したら、`plan.Binary` をツールの置き場（コンポーネントとビルドごとの場所）に複製する。Start と Restart は、その複製を起動する。前に成功したビルドの複製を残す。
- 要件を満たすか: 満たす。Builder の書き方（`cp`、`go build -o`）によらず、ビルドの出力と動いているファイルが衝突しない。失敗したビルドを使わない契約も、前の複製を起動すれば満たせる。
- 実装と保守の手間: 複製の時間（数秒）と、`DBG=1` のバイナリ2世代分のディスクを使う。`port.BuildRunner` の doc の「計画の Binary を起動する」を書き換える。

### Delve の版

#### 案A: マシン全体で1つにする

- 内容: 今のとおり、`ProvisionDefinition.Tools` に書いた1つの版を使う。
- 要件を満たすか: 今は v1.26.3 で Kubernetes と etcd を両方追える。Kubernetes が Go 1.27 に上がり、etcd が Go 1.24 のままだと、両方は追えなくなる。

#### 案B: コンポーネントごとに、バイナリの Go の版から決める

- 内容: 追う対象の Go の版から Delve の版を決め、`mise exec go:github.com/go-delve/delve/cmd/dlv@<版> --` で使う。ビルドに使う Go と同じ扱いにする（[0002 の「Go の導入と版」](0002-provisioning-and-cluster.md#go-の導入と版)）。
- 要件を満たすか: 満たす。
- 実装と保守の手間: 版を決める処理が adapter に入る。

### Delve と話すプロトコル

#### 案A: JSON-RPC と、使う版ごとの契約テスト

- 内容: 0001 のとおり `service/rpc2` を使う。1つの版のクライアントが、複数の版の `dlv` と話す。互換性は、build tag で分けた契約テストを、使う Delve の版ごとに回して確かめる。
- 要件を満たすか: 満たす。止めずに、スタック、引数、ローカル変数を構造のまま受け取れる。
- 実装と保守の手間: 同時に使う版は2つほどなので、契約テストの手間は小さい。

#### 案B: DAP

- 内容: 標準のプロトコルの DAP で話す。
- 要件を満たすか: 止めずに構造のまま値を受け取れない。止める追跡は負荷を増やす。
- 実装と保守の手間: プロトコルは決まっているが、Delve の DAP の実装の動きは版で変わりうるので、版ごとの確かめは残る。

### ツール自身が使う CLI の版

#### 案A: 使う機能から最小の版を決め、CI で最小と最新の両方を試す

- 内容: adapter ごとに最小の版を定数で持ち、起動のときに `--version` で確かめる。CI では最小と最新の版でテストする。
- 実装と保守の手間: CI に古い git などを用意する手間が要る。

#### 案B: マシンの OS の版を固定する

- 内容: `MachineSpec.Distro` に版まで書く（例: `ubuntu:noble`）。git、make、bash の版は OS の版で実質決まり、テストはその版で行う。起動のときに版の下限を確かめ、足りなければ分かりやすく失敗させる。OS の版を上げるときにテストし直す。
- 実装と保守の手間: 小さい。OrbStack が版つきの指定を受け付けるかは #26 で確かめる。

### git の全体設定

#### 案A: 切り離さない

- 要件を満たすか: #59 と同じ壊れ方が残る。

#### 案B: キャッシュ用のクローンだけ切り離す

- 内容: 取得のためのクローンでは、`GIT_CONFIG_GLOBAL=/dev/null` と `GIT_CONFIG_NOSYSTEM=1` で全体設定を外す。執筆者の作業ツリーは、執筆者の設定のまま読む。テストも全体設定を外して動かす。
- 実装と保守の手間: credential helper も効かなくなるので、非公開の参照先には必要な設定を個別に渡す。

#### 案C: すべて切り離す

- 要件を満たすか: 作業ツリーの見え方が執筆者の git とずれることがあり、「手元のリポジトリの内容のまま使う」という要件とぶつかりうる。

### Delve の待ち受け

#### 案A: 今のまま（localhost の TCP と `--accept-multiclient`）

- 要件を満たすか: 同じマシンの別のユーザーがポートを探してつなぐと、Delve を動かしたユーザーの権限でコードを動かせる。

#### 案B: `--accept-multiclient` だけ外す

- 要件を満たすか: こちらのクライアントがつなぐまでは、ポートが開いている。

#### 案C: Unix ドメインソケットで待ち受ける

- 内容: 権限 700 のディレクトリの下のソケットで待ち受ける。ほかのユーザーはソケットにつなげないので、`--accept-multiclient` を付けても同じユーザーのクライアントしか入れない。
- 実装と保守の手間: `--accept-multiclient` は、切断したあとも対象を動かし続けるとき（`exit -c` は `--accept-multiclient` で起動したときだけ使える。[Delve の exit の説明](https://github.com/go-delve/delve/blob/master/Documentation/cli/README.md#exit)）に要る。
- 要件を満たすか: 満たす。バックエンドはマシンの中で動くので（[0001 の「決めたこと」](0001-tech-stack.md#決めたこと)の5）、ソケットで届く。

## 決めたこと

1. 動いている最中のビルドし直しは案D にする。`port.BuildRunner` の契約テストに「動いている最中にビルドし直すと、次の Restart で新しいバイナリが起動する」を足し、本物で確かめる側は build tag で分ける。interface の型は変えず、doc を直す。doc と契約テストの変更は中心のパッケージの変更なので、#28 の実装の PR より先に出す。
2. Delve の版は案B（コンポーネントごと）にする。0002 で `ProvisionDefinition.Tools` に書いていた Delve は、ビルドに使う Go と同じく、追う対象から版を決める扱いに移す。[0001 の「決めたこと」](0001-tech-stack.md#決めたこと)の8の「Delve の版は、対象の Go の版に合わせて上げ続ける」は、この形で置き換える。
3. Delve と話すプロトコルは案A（JSON-RPC と、使う版ごとの契約テスト）にする。契約テストで互換性が壊れたと分かったら、必要なフィールドだけを読む小さなクライアントを自前で持つことを検討する。
4. ツール自身が使う CLI は案B（OS の版を固定）にする。Mac の側の OrbStack と mise は、起動のときに最小の版を確かめるだけにする。
5. git の全体設定は案B（キャッシュ用のクローンだけ切り離す）にする。
6. Delve の待ち受けは案C（Unix ドメインソケット）にする。`--accept-multiclient` は、切断したあとも対象を動かし続けるときなど、要るときだけ付ける。#61 の実験のスクリプトも同じ形に直した（`exit -c` を使うので `--accept-multiclient` は残す）。
7. 6 の例外として、Unix ドメインソケットで待ち受けられない古い Delve（v1.22.0 以前。Go 1.18 以前の対象に使う）だけ、127.0.0.1 の TCP の空いているポートで待ち受ける。新しい Delve では使わない。待ち受け方は、`internal/adapter/delve/delve.yaml` の表に Delve のバージョンごとに書く（`unix` か `tcp-localhost`）。
   - 範囲: コンポーネントのコンテナは自分のネットワーク名前空間を持つ（[0006](0006-runtime-topology.md)）ので、127.0.0.1 にはそのコンテナの中からしか届かない。Mac にも、ほかのコンテナにも出ない。
   - ほかのユーザー: Delve は `--only-same-user`（Linux）で、待ち受けたユーザーと違うユーザーの接続を切る。案A と案B で挙げた問題（こちらのクライアントがつなぐまで、同じマシンの別のユーザーがつなげる）はこれで防ぐ。v1.5.0、v1.7.3、v1.21.0 で、別のユーザーの接続が切られ、そのあとで同じユーザーがつなげることを `TestTCPListenIsLimitedToThisUser` で確かめた。v1.5.0 は、接続元のポートだけで持ち主を調べるので、同じポートを使い終えた接続が残っていると、同じユーザーの接続も断ることがある（[v1.7.1 で直った](https://github.com/go-delve/delve/pull/2642)、#880）。断ったあとも待ち受けは続くので、こちらがつなぎ直す。
   - `--accept-multiclient` は付けない。こちらのクライアントがつないだあとは、dlv はほかの接続を受け付けない。
   - 残る違い: 同じコンテナの同じユーザー（と root）のプロセスは、こちらのクライアントがつなぐまでのあいだ、つなげる。ソケットの場合も同じユーザーは入れるので、新しい危険ではない。
8. Delve の Go のバージョンの検査は、v1.5.0 だけ `--check-go-version=false` で外し、公式の範囲（Go 1.12〜1.15）より古い Go 1.7〜1.11（Kubernetes v1.6〜v1.13）のバイナリにも使う。ほかの Delve では外さない。
   - 理由: 本人が、対応する範囲を v1.6 からと決めた（2026-12-23、#800）。linux/arm64 に対応した Delve は v1.4.0 からで、その公式の範囲は Go 1.11 からなので、Go 1.10 以前を公式に追える arm64 の Delve はない。v1.4.0 には arm64 のコアダンプもない（v1.4.1 から）。
   - 危険: Delve は、検査を外した使い方の動作を保証していない。確かめた範囲だけを表に入れる。
   - 確かめたこと: v1.5.0 で、Go 1.7.6・1.8.7・1.9.7・1.10.8・1.11.13 の対象（amd64 と、1.7.6 を除く arm64）の契約テストがすべて通った。Kubernetes v1.6.13（Go 1.7.6 と 1.8.7）と v1.9.11（Go 1.9.7）の kube-scheduler では、関数と行のブレークポイント、引数の値、コアダンプの goroutine の一覧を読めた（arm64 は Go 1.8.7 の v1.6.13 だけ）。
   - 残る制限: arm64 の Go 1.7 のバイナリでは、関数の途中で止まったときに、呼び出し元のフレームを読めない。Go 1.7 には linux/arm64 の配布物がないので、arm64 で v1.6 を動かすときは Go 1.8 以降でビルドする。
   - dlv のビルド: 古い Go では Delve をビルドできないので、参照先の Go が表の `minBuildGo`（1.12.17）より古ければ、その Go でビルドする。
