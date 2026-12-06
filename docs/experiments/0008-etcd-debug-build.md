# 0008 etcd をデバッガで追える形でビルドする

- 関係する Issue: #47（この結果を使う実装: #50）
- 状態: 試した（2026-12-06）。推奨は案B。Kubernetes を起動した状態での確認は未実施
- 試した環境: クラウドのコンテナ（Linux 6.18、x86_64、4 コア、メモリ 15GB）。ビルドは `go build` の単独実行で、ほかの重い作業とは同時に動かしていない。
  - etcd: v3.6.8（Kubernetes v1.36.0 の `build/dependencies.yaml` が指す版。コミット `4e814e204934c3c682d9e185db1dfb646d2510b3`、`.go-version` は 1.24.13）と v3.7.0（Kubernetes v1.37.0 が指す版。`.go-version` は 1.26.5）。どちらも `git clone --depth 1 --branch <タグ>` でリポジトリの外に取った。
  - Go: etcd の `.go-version` の版。mise は入っていないので、`GOTOOLCHAIN=go<版>` の自動取得で同じ版を使った（`mise exec go@<版> --` と同じ版の Go になる）。
  - Delve: v1.25.2、v1.27.2（v1.26.3 は入れたが使っていない）。
  - 手順とコード: [experiments/etcd-debug-build](../../experiments/etcd-debug-build/README.md)
- 下調べに使った資料: etcd v3.6.8 と v3.7.0 の `scripts/build_lib.sh`、`scripts/build.sh`、Kubernetes v1.36.0 と v1.37.0 の `build/dependencies.yaml`、[Delve の substitute-path](https://github.com/go-delve/delve/blob/master/Documentation/cli/substitutepath.md)

## 確かめること

要件の「[実装の前に確かめること](../requirements.md#実装の前に確かめること)」の「etcd をデバッガで追える形でビルドする方法」を確かめる。対象は、次の3つの受入条件と、要件の方針「各コンポーネントは、そのソースコードが指定する Go の版で、デバッガで追える形（最適化とインライン化を無効にし、デバッグ情報を残す）にビルドします」。

- [データの追跡とソースコードリーディングの受入条件](../requirements.md#データの追跡とソースコードリーディングの受入条件)の「ブラウザから etcd の `(*EtcdServer).Txn` にブレークポイントを設定して、Deployment を送信する」
- [クラスタの起動と設定の受入条件](../requirements.md#クラスタの起動と設定の受入条件)の「手元の etcd のソースコードにログを出す行を1行追加し、etcd をビルドし直す」

Issue #47 の確かめること（判定の定義）は次の4つで、すべての案に同じ手順で当てた。

1. `(*EtcdServer).Txn` で止まり、引数とローカル変数を読める。
2. スタックのフレームが、手元のソースコードの行と一致する。
3. 手元の変更（ログを1行足す）がビルドに入る。
4. etcd の版の `.go-version` の Go でビルドできる。

## 比べる基準

- 要件を満たすか: 上の4つに加えて、最適化とインライン化を無効にしてデバッグ情報を残していること。
- 計測した値: ビルドの時間、バイナリの大きさ、ビルドし直しの時間。
- 実装と保守の手間: `port.Builder`（#50）が組み立てるコマンドの複雑さ、etcd の版が変わったときの追従、Delve に渡す設定の量。

## 確かめ方

`verify-debug.sh` が、ビルドした `etcd` を Delve のヘッドレスで起動し、`(*EtcdServer).Txn` と、その最後の `return` の行にブレークポイントを置く。起動後に `etcdctl txn`（compare が1つ、success が `put`）を送り、止まったところで次を読む。

- 入口: スタックの8フレーム、`args`、`print *r`、`list`（`=>` の行）。
- フレーム 1、3、5 の `list`。フレーム 1 は etcd のサーバのモジュール、3 は etcd の `api` モジュール、5 は Go のモジュールキャッシュの依存（grpc）。
- 最後の `return` の行: `locals`、`args`、`print resp`、`print err`。

判定は `summarize-debug.sh` が Delve の出力から行う。

| 列 | OK の条件 |
| --- | --- |
| stop | ブレークポイントに当たった |
| args | 入口で `s`、`ctx`、`r` を読めた（`unreadable` でない） |
| src | `list` の `=>` の行が、手元のソースの `func (s *EtcdServer) Txn(` の行 |
| frame1、frame3、frame5 | `list` の `=>` の行が読めた（フレーム 1 は `s.kv.Txn(ctx, r)` の行と一致） |
| locals | 最後の `return` の行で `resp` と `err` を読めた |
| ctx200 | 同じ行で `ctx` が `nil` でない（`ctx` は 195 行で再代入されるので、最適化されると失われる） |
| optwarn | Delve が「最適化された関数をデバッグしている」と警告した |

この判定は、案を見分けられることを確かめるために、わざと外れる条件も入れてある。最適化ありの既定のビルド（`default`）は ctx200 が NG で optwarn が出る。`-s -w` を付けたビルドは src の列が NG になる。substitute-path を渡さない `-trimpath` のビルドは src と frame の列が NG になる。結果は次のとおりで、案どうしと外れる条件を見分けられている。

正しさの根拠は、Delve の出力（実行時の観測）と、手元のソースの行の文字列の突き合わせで、ビルドのフラグとは別の観測になっている。`etcdctl txn` は Kubernetes の kube-apiserver の代わりに Txn を送る確かめで、Kubernetes は起動していない。

## 案A: `scripts/build.sh` に `-gcflags=all=-N -l` を渡す

etcd の `scripts/build.sh` は `etcd`、`etcdutl`、`etcdctl` の3つを順にビルドし、`-trimpath` と `-installsuffix=cgo` を常に付ける。リリースの `-s -w` は付かない（`scripts/build-binary.sh` だけが付ける）。

### A1: `GO_BUILD_FLAGS='-gcflags=all=-N -l'`（Issue と要件に書いた形）

- 結果: v3.6.8 も v3.7.0 も失敗した。`build_lib.sh` が `$GO_BUILD_FLAGS` を引用符なしで展開するので、空白で割れて `go build '-gcflags=all=-N' '-l'` になり、`flag provided but not defined: -l` で止まる（results/build-A.log）。
- 空白を避ける方法を試した。
  - `GOFLAGS` に入れる: `GOFLAGS` は引用符も `\` も解釈しない（`unknown flag -l"`）。
  - `-gcflags=all=-N -gcflags=all=-l` と2回書く: 後ろだけが効き、`-N` が消える（results/ に記録なし。`go build -n` の出力で確認した）。
  - 空白の代わりに U+00A0 を使う: compile に `-N -l` の1つの引数として渡り、効かない（results/ に記録なし）。
  - `-gcflags=all=@ファイル`: compile が `invalid command-line argument @...` で失敗する（results/ に記録なし）。
- この形は、このまま使えない。

### A2: `GO_BUILD_FLAGS='-gcflags=all=-N'`（空白なし。-N だけ）（`A-N-only`）

- 結果: ビルドは通り、Txn で止まり、引数も読める。ただし `-l` がないのでインライン化が残る。Delve は止まるたびに「debugging optimized function」と警告する（optwarn あり）。v3.6.8 では `(*EtcdServer).raftRequest` のような小さな関数がインライン化され、ブレークポイントが 10 か所に展開された（results/inline-v3.6.8-A-N-only-substitute.txt）。v3.7.0 では同じ関数はインライン化されなかった（1 か所）。
- 要件の「最適化とインライン化を無効にする」を満たさない。

### A3: `go` コマンドの差し替え（`A-shim`）

- 内容: PATH の先頭に、`go build` のときだけ `-gcflags=all=-N -l` を足す `go` のスクリプトを置き、`build.sh` はそのまま動かす。
- 結果: 両方の版で、substitute-path を渡すと確かめる項目がすべて OK（optwarn なし）。substitute-path がないと src と frame が NG。

### A4: `-toolexec`（`A-toolexec`）

- 内容: `GO_BUILD_FLAGS='-toolexec=<スクリプト>'` を渡し、スクリプトが `compile` の呼び出しに `-N -l` を足す。空白を含まないので A1 の問題を避けられる。
- 結果: 両方の版で A3 と同じ結果。ビルドの時間は A3 より少し長い。

### A5: `GO_GCFLAGS='all=-N -l'`（`A-gcflags`）

- 内容: etcd v3.7.0 の `build_lib.sh` には `GO_GCFLAGS` があり、`-gcflags="${GO_GCFLAGS}"` と引用符つきで go に渡す（v3.6.8 にはない。`diff` で確認）。
- 結果（v3.7.0）: 確かめる項目がすべて OK（optwarn なし）。substitute-path が要る。
- 結果（v3.6.8）: 変数が無視されるので、フラグなしの最適化ありのビルドが「成功」する。バイナリの大きさは既定のビルドと同じ 38345825 bytes で、ctx200 が NG、optwarn が出る。エラーにならないので、版によって気づかずに追えないバイナリができる。

### A6: `-trimpath` を打ち消す（`A-trimpath-off`）

- 内容: `GO_BUILD_FLAGS` に `-trimpath=false` を足す。`build.sh` の `-trimpath` は `$GO_BUILD_FLAGS` の後ろにあるので、後ろが勝って `-trimpath` が有効なままになる。
- 結果: substitute-path なしでは src と frame が NG のまま。打ち消せない。

### A7: `GO_LDFLAGS='-s -w'`（`A-ldflags-sw`）

- 内容: リリースと同じく記号表とデバッグ情報を外す。
- 結果: v3.6.8 は関数名でブレークポイントを置けて止まるが、`could not find file ..., binary is stripped` になり、引数もソースの行も読めない。v3.7.0 は関数名のブレークポイントも置けない。デバッグ情報を残す必要がある。

## 案B: `go build` を直接呼ぶ

etcd のソースの `server` ディレクトリで、`CGO_ENABLED=0 go build -gcflags='all=-N -l' -ldflags='-X=go.etcd.io/etcd/api/v3/version.GitSHA=<短いコミット>' -o <出力先>/etcd .` を動かす。`-trimpath` は付けない。

- `B`（`-trimpath` なし）: 両方の版で、確かめる項目がすべて OK（optwarn なし）。substitute-path は要らない。バイナリのパスが手元の絶対パスで、依存もモジュールキャッシュの絶対パスなので、Delve はそのままソースを読める。
- `B-trimpath`（`-trimpath` あり）: 案A3 と同じ結果で、substitute-path が要る。バイナリの大きさは A3、A5（v3.7.0）と同じ。
- `B-root`（etcd のリポジトリのルートで `go build .`）: ルートの `main` は `dummy.go` で、51884 bytes（v3.6.8）と 54584 bytes（v3.7.0）の中身のないバイナリができる。対象は `server` のモジュールの `main` にする。ルートのモジュールの `main` は etcd ではない。
- v3.7.0 のリポジトリには `go.work` があるが、`server` のディレクトリで `go build` すれば、ワークスペースの中で動く（ビルドは通った）。
- `build.sh` が行う、GitSHA の記号がバイナリに入っているかの確認（`go tool nm`）は、`-s` がないときに限り動く。案Bでは動かしていない。`-X` が効いていることは、etcd の起動ログの `"git-sha":"4e814e2"` で確認した（results/ に記録なし）。

## 計測した値

単一の実行の値で、ビルドキャッシュを空にしてから測った（`go clean -cache`。モジュールのダウンロード済み）。コンテナの負荷の揺れがあり、数秒の差は誤差の範囲と見る。1つの案のビルドは1回ずつ（`results/build-times.tsv`）。ここに載せていない、最初に試した負荷の高い時期の値（既定のビルド 68.7 秒など）は results/ に記録がない。

| 案 | 何をビルドするか | v3.6.8 の時間 | v3.6.8 の大きさ | v3.7.0 の時間 | v3.7.0 の大きさ |
| --- | --- | --- | --- | --- | --- |
| `default`（etcd の既定の `build.sh`） | etcd、etcdutl、etcdctl | 26.5 秒 | 38345825 bytes | 36.7 秒 | 35738178 bytes |
| `plain`（`go build -trimpath`、最適化あり） | etcd だけ | 21.6 秒 | 38345825 bytes | 27.3 秒 | 35738178 bytes |
| A3 `A-shim` | 3つ | 21.6 秒 | 41819454 bytes | 29.0 秒 | 39049409 bytes |
| A4 `A-toolexec` | 3つ | 22.6 秒 | 41819342 bytes | 30.7 秒 | 39049233 bytes |
| A5 `A-gcflags` | 3つ | 27.9 秒（フラグなし） | 38345825 bytes | 29.0 秒 | 39049193 bytes |
| A2 `A-N-only` | 3つ | 27.8 秒 | 51380144 bytes | 36.0 秒 | 48075775 bytes |
| A7 `A-ldflags-sw` | 3つ | 22.5 秒 | 32583864 bytes | 22.8 秒 | 30306466 bytes |
| B `B` | etcd だけ | 17.0 秒 | 41937800 bytes | 18.7 秒 | 39171467 bytes |
| B `B-trimpath` | etcd だけ | 17.3 秒 | 41819454 bytes | 19.5 秒 | 39049193 bytes |

ログを1行足してビルドし直した時間（キャッシュあり。`results/rebuild-*.tsv`）。

| 案 | v3.6.8 | v3.7.0 |
| --- | --- | --- |
| `B-trimpath` | 2.4 秒 | 2.7 秒 |
| `A-shim`（v3.7.0 は `A-gcflags`） | 5.7 秒 | 6.1 秒 |

どちらの案も、足したログ行（`s.Logger().Info("kaidoku-experiment: Txn called")`）が、動かした etcd の出力に出た（`etcdserver/v3_server.go:162`、v3.7.0 は `:326`）。足した行を含むソースで Delve の確認も全項目 OK で、行番号が1つずれたソースでも `list` の行が手元のソースと一致した（`results/debug-*-patched.txt`）。

## 確かめる項目の結果

`results/debug-summary.tsv` から。`substitute` は Delve に substitute-path を渡した実行。

| 実行 | v3.6.8 | v3.7.0 |
| --- | --- | --- |
| `B` | 全項目 OK | 全項目 OK |
| `B-trimpath`、substitute あり | 全項目 OK | 全項目 OK |
| `B-trimpath`、substitute なし | stop、args、locals、ctx200 が OK。src と frame が NG | 同じ |
| `A-shim`、`A-toolexec`、substitute あり | 全項目 OK | 全項目 OK |
| `A-gcflags`、substitute あり | ctx200 が NG、optwarn あり（フラグが効いていない） | 全項目 OK |
| `A-N-only`、substitute あり | 全項目 OK だが optwarn あり（インライン化が残る） | 同じ |
| `default`、substitute あり | ctx200 が NG、optwarn あり | 同じ |
| `A-ldflags-sw` | args 以降が NG | stop も NG |

## substitute-path について（`-trimpath` を付ける案で要る）

- `-trimpath` のバイナリは、ファイルのパスを「モジュールのパス/ファイル」に置き換える。etcd 本体のモジュールは、v3.6.8 では `go.etcd.io/etcd/server/v3/...`（メインのモジュール）と `go.etcd.io/etcd/api/v3@v3.6.8/...`（`replace` で手元に向いたモジュール。バージョン付き）、v3.7.0 では `go.work` のおかげで `go.etcd.io/etcd/api/v3/...`（バージョンなし）になる。同じ規則では両方の版を対応づけられないので、バージョンありとなしの2つの規則を書いた。
- 依存（`github.com/...@v...`、`google.golang.org/...`）は、`<GOMODCACHE>/<モジュールのパス>@<版>/...` に対応づける。大文字を含むパスは、モジュールキャッシュで `!` に変わるので別の変換が要る見込み（試していない）。
- 標準ライブラリは、`runtime/proc.go` のようなパスになる。確かめでは `runtime`、`context`、`net`、`sync` の規則だけを書いた。標準ライブラリのパッケージごとに規則が要る見込みで、すべてを試してはいない。
- 案Bの `-trimpath` なしでは、この対応づけは要らない。

## Delve と Go の版

- Delve v1.27.2 は Go 1.24.13 のバイナリを `Go version go1.24.13 is too old for this version of Delve (minimum supported version 1.25 ...)` で拒む。etcd v3.6.8 には Delve v1.25.2 を使った（確かめは全項目 OK）。
- Delve v1.25.2 は Go 1.26.5 のバイナリを `maximum supported version 1.25` で拒む。etcd v3.7.0 には Delve v1.27.2 を使った。
- つまり Delve の版は、etcd の `.go-version` の Go に合わせて選ぶ必要がある。`--check-go-version=false` で回避する方法は、試していない。

## 選んだ案と理由

推奨は **案B（`server` のディレクトリで `go build -gcflags='all=-N -l'` を直接呼ぶ。`-trimpath` は付けない）**。

- 要件を満たす: 両方の版で、確かめる4つと「最適化とインライン化を無効にし、デバッグ情報を残す」をすべて満たした。`.go-version` の Go でビルドできた。
- 実装の手間が最も小さい: substitute-path が要らず、`port.Builder` はコマンドと環境変数だけを返せばよい。`build.sh` の引用符の問題（A1）、版による `GO_GCFLAGS` の有無（A5）、`go` の差し替えや `-toolexec` のスクリプトの生成（A3、A4）を避けられる。
- 計測した値: 一番速い（17〜19 秒。etcd だけをビルドする。ほかの案は etcdutl と etcdctl も含み 22〜30 秒）。ビルドし直しは 2〜3 秒。バイナリの大きさは A3、A5 と同じ。
- 保守の手間: `build.sh` が付ける `-installsuffix=cgo` と `GitSHA` の `-ldflags` は、案Bが自分で持つ（`CGO_ENABLED=0` と `-X=go.etcd.io/etcd/api/v3/version.GitSHA=<コミット>`）。etcd のビルドの手順が変わったときに追従が要る。ただし、案Aも版ごとに `build.sh` の中身が違う（A5）ので、追従の手間はどの案でも残る。

案Bを選ぶときの注意（#50 の実装に要る情報）。

- ビルドのコマンド: `cd <etcd のソース>/server && CGO_ENABLED=0 go build -gcflags='all=-N -l' -ldflags='-X=go.etcd.io/etcd/api/v3/version.GitSHA=<git rev-parse --short HEAD>' -o <出力先>/etcd .`。`-ldflags` に `-s`、`-w` を付けない。
- Go: etcd のソースの `.go-version` の版（`GOTOOLCHAIN=go<版>`、または `mise exec go@<版> --`）。v3.6.8 は 1.24.13、v3.7.0 は 1.26.5。
- 対象の `main`: `server` のモジュール。ルートで `go build .` するとダミーの小さなバイナリができる。
- 出力先: `-o` で決める。`build.sh` の `BINDIR` を使う案は、ソースのルートからの相対パスでしか渡せない（絶対パスだと `-o=..//abs/path` になって失敗する。results/ に記録なし。最初の試行で確認した）。
- `etcdctl` が要るときは、`etcdctl` のディレクトリで同じ形に `-o` を変えて動かす（案Bの `etcdctl` は試していない。確かめには `build.sh` で作った `etcdctl` を使った）。
- Delve: etcd の Go の版に合わせて選ぶ（上の節）。
- `-trimpath` を付ける案（B-trimpath、A3〜A5）を選ぶ場合は、上の substitute-path の規則を、ビルドの計画か定義に持たせる。

案Aを選ぶ余地: etcd のビルドの手順を自分で持ちたくない場合は、v3.7.0 以降に限り A5（`GO_GCFLAGS`）が使える。ただし、v3.6.8 では無視されてフラグなしのバイナリができるので、版の判定が要る。v3.6.8 と v3.7.0 の両方を扱う要件があるので、案Bより手間が増える。

## 試せなかったこと、未確認のこと

- Kubernetes（kube-apiserver）が etcd に送る Txn で止めること、ブラウザから Deployment を送る操作は、実施していない。`etcdctl txn` で代用した。kube-apiserver が実際に `(*EtcdServer).Txn` を呼ぶことは、この確かめでは見ていない。
- Mac（OrbStack の VM）での実行は、していない。この確かめは Linux x86_64 のコンテナで行った。arm64 でも手順は同じ見込みだが、確かめていない。
- Delve v1.26.3 は試していない。`--check-go-version=false` での回避も試していない。
- `etcdutl` と、案Bでの `etcdctl` のビルドは試していない。
- ビルドの時間は、各案1回の計測で、繰り返しの分散は測っていない。
- 標準ライブラリのすべてのパッケージの substitute-path、大文字を含むモジュールのパスは、試していない。
- `results/build-*.log` は、版ごとに上書きされるので、v3.7.0 のものだけが残っている。
