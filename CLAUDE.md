# kaidoku-dev

K8s解読室の執筆者が Kubernetes のソースコードを読むための道具です。ブラウザからクラスタを起動してデータを送り、コンポーネントをまたいだ処理を追いながら、同じ画面でソースコードを読みます。

## 最初に読むもの

- 要件、受入条件、実装方針: `docs/requirements.md`。作業を始める前に、担当する部分に関係するセクションを読む。ここに書いた機能を実装の対象にする。
- 作業の進め方と並行作業の決まり: `docs/development/workflow.md`
- レビューの流れ: `docs/development/review.md`
- 設計の判断の記録: `docs/decisions/`。案の比較の記録: `docs/experiments/`
- コードの書き方（関数型寄り、参照透過性、SOLID を Go でどう書くか）: `docs/development/code-style.md`。新しいコードとリファクタはこれに従う。

## 作業の単位

- 作業は GitHub の Issue 1つを単位にする。1つの Issue に1つのブランチ、1つの worktree、1つの PR を対応させる。
- 1つのセッションで扱う Issue は1つにする。別の Issue に移るときは、新しいセッションにするか `/clear` する。
- PR の差分は、テストとドキュメントを除いて 600 行ほどまでを目安にする。超えそうなら、Issue を分けることを提案する。
- `docs/requirements.md` は全体を読まず、見出しを検索して担当する部分に関係するセクションだけを読む。
- Issue を選んでから PR がマージされるまでの手順は `/cycle` スキルに従う。並行して進められる Issue をまとめて片付けるときは `/parallel` スキルに従う。
- フェーズ1の区切りの受入条件は、要件の「マイルストーン」の順に確かめる。実装は interface と契約テストを境にして並行に進め、次の区切りの実装を先に始めてもよい（`docs/development/workflow.md`）。
- 判断が分かれる設計は、`docs/decisions/` に案と理由を書き、Issue に `needs-decision` ラベルを付けて相談する。相談の答えを待つあいだは、ほかの `ready` の Issue を進める。
- 試してみるまで分からない点は、案を複数試し、`docs/experiments/` に記録してから選ぶ。1つの案がうまくいかなくても残りの案を試す。
- 要件と合わない実装が必要になったら、実装を進める前に `docs/requirements.md` の変更を PR で提案する。

## 構造の決まり

- 中心のパッケージ（ドメインとユースケース）が import するのは、標準ライブラリと中心のパッケージだけにする。Delve、eBPF、OrbStack、GitHub などの個々の実装は外側のパッケージに置き、中心のパッケージが定義した interface を満たす形にする。
- 拡張点（要件の「実装方針」に挙げた拡張）ごとに、共通の契約テスト、フェイク実装、依存の向きのテストの3つをそろえる。拡張点を新しく足すときも3つをそろえる。
- 1つの interface には1つの責務だけを持たせる。1つの責務とは、同じ状態（保持するデータ、プロセス、マシン、保存先など）を共有し、同じライフタイムを持つメソッドの集まりを指す（`docs/decisions/0004-single-responsibility.md`）。
  - 状態を共有するメソッドは、一部だけを別の実装に差し替えられないので、1つの interface にまとめる。
  - 状態を共有しないメソッドは、別々に差し替えられるので、interface を分ける。小さな interface が数多く増えることはよしとする。
  - 1つの責務の中でも、使う側が一部だけに依存したいときは、interface を分けてから埋め込みで集約してよい（例: `port.ComponentRuntime`）。実装、フェイク実装、契約テストの入力は集約ごとに1つにし、置き場所は集約の名前で決める。
- 中心のパッケージの interface を変える PR と、個々の実装を足す PR は分ける。interface の PR を先にマージする。
- 新しい実装は、実装のパッケージと登録の定義だけを足して組み込める形にする。
- UI は1ページに1つの責務を持たせ、ルーティングはツリー構造にする。
- 各コンポーネント（Kubernetes、etcd など）のソースコードは手元のリポジトリの内容のまま使い、追跡はビルドしたバイナリに外からアタッチする。
- UI と API は localhost だけで待ち受ける。認証情報は設定から渡し、リポジトリの外に置く。

## 検証

ツールのバージョンはリポジトリの直下の `mise.toml` で決め（Go、Node.js、buf と .proto のプラグイン）、コマンドは `mise.toml` のタスクにまとめる。CI（`.github/workflows/ci.yml`）も同じタスクを動かす。PR を出す前にすべて実行し、出力を PR の「テスト」に貼る。

- 準備（最初と `ui/package-lock.json` が変わったとき）: `mise install` と `mise run ui:install`（`npm ci`）
- フォーマットと lint: `mise run lint`（gofmt、`go vet ./...`、ESLint、Prettier、`buf lint` と生成したコードの差の検査）
- .proto を変えたとき: `mise run proto`（`api/` の .proto から `internal/gen` に Go の、`ui/src/gen` に UI の TypeScript のコードを生成する。UI のプラグインを使うので、先に `mise run ui:install`。生成したコードもコミットする）
- 型の検査: `mise run typecheck`（UI の `tsc`。Go の型の検査はビルドと `go vet` に含む）
- ビルド: `mise run build`（`go build ./...` と UI の `vite build`）
- 単体テストと契約テスト: `mise run test`（`go test -race ./...` と UI の `vitest run`）
- ブラウザのテスト（手動。通常の CI では回さない）: `ui/` で `npx playwright install chromium webkit`（初めの1回）と `npm run test:e2e`（Playwright の Chromium と WebKit で送信ページのエディタを確かめる。`ui/e2e/README.md`）
- 依存の向きの検査: `mise run deps`（`internal/archtest`。中心のパッケージの import と、拡張点ごとに契約テストとフェイク実装がそろっているかを確かめる）
- 受入テスト（区切りごと）: まだない。区切り1の Issue で足す

パッケージの配置は次のとおり。

- 中心のパッケージ: `internal/core/domain`（型）、`internal/core/docsite`（公式ドキュメントのページを画面で読める形に直す計算）、`internal/core/port`（拡張点の interface）、`internal/core/contract`（拡張点ごとの契約テスト `Run<interface 名>`）、`internal/core/usecase`（port を組み合わせて要件の機能を実現するユースケース）
- 個々の実装: `internal/adapter/<interface 名を小文字にしたもの>/<実装名>`。フェイク実装は `<実装名>` を `fake` にする。集約の interface では、集約の名前を使う
- フェイク実装を組み合わせたユースケースのテスト: `internal/usecasetest`。中心のパッケージはテストのファイルも中心の外を import できないので（`internal/archtest`）、フェイク実装を使うテストは中心の外のここに置く
- UI: `ui/`。ルーティングのツリーは `ui/src/routes.tsx`、UI のページの追加の契約テストは `ui/src/testing/routeContract.tsx`

## GitHub の操作

- このリポジトリのセッションでは GitHub の GraphQL が使えない。`gh issue list` や `gh pr create` の代わりに、REST の `gh api repos/sraku2159/k8s_source_reading_tool/...` を使う。
- PR は `gh api repos/sraku2159/k8s_source_reading_tool/pulls -f title=... -f head=... -f base=main -f body=...` で作る。本文は `.github/pull_request_template.md` の見出しをすべて埋める。

## レビューへの対応

- Claude のレビューの指摘は、直すか、理由を書いてスレッドを解決する。
- 直したら PR に `/re-review` とコメントして再レビューを頼む。再レビューは最初のレビューを含めて3ラウンドまで。3ラウンドで収まらないときは、直し続けずにアプローチを見直し、Issue に `needs-decision` を付けて相談する。
- 同じ種類の指摘が繰り返し出るときは、lint のルール、テスト、この CLAUDE.md、`REVIEW.md` のどれかに決まりを足して、元から防ぐ。

## 人間の承認が要る変更

`.github/`、`.claude/`、`CLAUDE.md`、`REVIEW.md`、`docs/requirements.md` の変更と、中心のパッケージの interface の変更は、人間が確認してからマージする（`.github/CODEOWNERS`）。
