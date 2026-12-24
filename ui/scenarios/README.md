# 追加した機能を試すシナリオ（Playwright）

本物の kaidoku-dev を相手に、[受入条件](../../docs/requirements.md#受入条件)の行ごとに画面を操作して確かめる。
テストの名前は受入条件の行の「手順」の文と同じ。`e2e/`（偽のバックエンドで回すブラウザのテスト）とは別にしている。

自動で確かめられない行（手元のソースコードを書き換える、参照先を v1.37.0 に変える、偽の実装を使う Go のテストで済む、まだ main にない機能）は
`test.fixme` にして、理由と手で確かめる手順をコメントに書いた。一覧では skipped と出る。

## ファイル

| ファイル                         | 受入条件                                                                                                                        |
| -------------------------------- | ------------------------------------------------------------------------------------------------------------------------------- |
| `01-cluster.scenario.ts`         | クラスタの起動と設定                                                                                                            |
| `02-submit.scenario.ts`          | データの送信                                                                                                                    |
| `03-overview.scenario.ts`        | クラスタの状態の俯瞰                                                                                                            |
| `04-trace.scenario.ts`           | データの追跡（トレースの形、関連付け、比較など）                                                                                |
| `05-detail.scenario.ts`          | データの追跡（スタックと値、詳しく記録する関数、ブレークポイント、スナップショット、観測する箇所）                              |
| `06-source.scenario.ts`          | ソースコードの閲覧と周辺情報、フレームからソースへ                                                                              |
| `07-read.scenario.ts`            | 読む画面（今のフレームのソースと変数、定義のタブ、メニューの開閉、折り返し、画面の色）                                          |
| `08-edit.scenario.ts`            | 読む画面でソースを書き換え、版を残してビルドし直す（足したログが出る、トレースに版が残る、設定値を変えても版が残る）            |
| `09-goals.scenario.ts`           | ゴールの一覧とゴールのページ（サブゴール、保存、YAML の送信、ゴールの切り替え、ブレークポイントと観測する箇所の置き直し）       |
| `10-pages.scenario.ts`           | メニュー、操作の一覧、全体図のパネル、コンポーネントのページ、使える機能、ディスク                                              |
| `11-look.scenario.ts`            | すべてのページの写真（明るい色と暗い色、1440px と 390px）。横のはみ出しと、ブラウザの誤りも確かめる。見た目は人が写真で判断する |
| `12-submit-forms.scenario.ts`    | 送信のフォーム（要素を足す、消す、同期）、更新、scale を使えない種類、横のパネル                                                |
| `13-trace-pages.scenario.ts`     | トレースの一覧の絞り込み、比較、ステップの番号、くり返し、断られた送信のトレース                                                |
| `14-detail-more.scenario.ts`     | 詳しく記録する関数の回数、goroutine の絞り込み、観測する箇所と重なるブレークポイント、足す定義の説明                            |
| `15-code-edits.scenario.ts`      | ソースコードのページの移り方、書き換えの取り消し、行から観測する定義を書き始める                                                |
| `16-rebuild.scenario.ts`         | ビルドの失敗の理由、書き換えの一覧、リースの期間（ビルドし直す）                                                                |
| `17-restart.scenario.ts`         | 停止しているあいだの案内、起動の記録、起動のときのブレークポイント、バックエンドの再起動                                        |
| `18-start-dialog.scenario.ts`    | バージョンの選び方と、起動の前の確認（起動はしない）                                                                            |
| `19-while-recording.scenario.ts` | 記録の途中とブレークポイントで止まっているあいだの画面、設定値のモーダル、ディスクの確認（消さない）                            |
| `erase/`                         | etcd のデータを消すシナリオ。`KAIDOKU_ERASE_DATA=1` を指定したときだけ動く                                                      |
| `support/`                       | API の呼び出し、クラスタの起動待ち、kubectl、画面の操作などの部品                                                               |

## 前提

- [experiments/mac-up](../../experiments/mac-up/README.md) の手順 3 まで（`kaidoku-dev up`）が済み、UI が `http://127.0.0.1:8080/` で開ける。
- docker が使える（kubectl は `registry.k8s.io/kubectl` のイメージをコンテナと同じネットワークで動かす。ほかに `docker exec` と `docker cp` も使う）。
- クラスタはまだ起動していなくてよい。最初に起動し、4つが動くまで待つ（初回は 20 分ほど）。

## 回し方

`ui/` で回す。ブラウザは初めの1回だけ入れる。

```sh
npm ci
npx playwright install chromium
npx playwright test -c playwright.scenarios.config.ts
```

1つのファイルや1行だけ回すときは、ファイル名か `-g` で絞る。

```sh
npx playwright test -c playwright.scenarios.config.ts 04-trace
npx playwright test -c playwright.scenarios.config.ts -g "replicas: 3 の Deployment を送信する"
```

- クラスタは1つで、シナリオはその状態を変える（ビルドし直す、停止する、データを初期化する）ので、1つずつ順に回す。全部で数時間かかる。
- 設定値、feature gate、ブレークポイント、詳しく記録する関数、観測する箇所は、シナリオの終わりに元に戻す。
- シナリオが作るもの（Deployment、CRD、ゴール、足した観測する箇所）の名前は `check9-` で始め、終わりに消す。前からあるゴール、トレース、
  オブジェクトは変えない。トレースは消す API がないので残る。
- etcd のデータを消すシナリオは `erase/` に分けた。前からあるオブジェクトもすべて消えるので、バックアップを取ってから
  `KAIDOKU_ERASE_DATA=1 npx playwright test -c playwright.scenarios.config.ts` で回す（このときは `erase/` だけが動く）。
- 名前の先頭の `[番号]` は、画面と操作の一覧（2026-12-25 に作った251項目）の番号。
- 結果は `scenarios/report/`（`npx playwright show-report scenarios/report`、`results.json`）。失敗したシナリオのトレース、
  画面の写真、動画は `scenarios/results/` に残る。

## 変えられる値（環境変数）

| 変数                         | デフォルト                        | 意味                                                                                |
| ---------------------------- | --------------------------------- | ----------------------------------------------------------------------------------- |
| `KAIDOKU_URL`                | `http://127.0.0.1:8080`           | UI と API の URL                                                                    |
| `KAIDOKU_START_TIMEOUT_MS`   | 45 分                             | クラスタが動くまで待つ時間                                                          |
| `KAIDOKU_REBUILD_TIMEOUT_MS` | 20 分                             | ビルドし直しを待つ時間                                                              |
| `KAIDOKU_IDLE_TIMEOUT_MS`    | 10 分                             | 別の操作が終わるのを待つ時間                                                        |
| `KAIDOKU_NEW_LOG_TIMEOUT_MS` | 8 分                              | 新しいログの行を待つ時間                                                            |
| `KAIDOKU_OVERHEAD_RUNS`      | 15                                | 追跡のオーバーヘッドを測るとき、それぞれ送る回数（#396）                            |
| `KAIDOKU_KUBE_NETWORK`       | `kaidoku-kaidoku`                 | kubectl を動かすネットワーク                                                        |
| `KAIDOKU_KUBE_BOX`           | `kaidoku-backend`                 | admin の kubeconfig をコピーしてくるコンテナ                                        |
| `KAIDOKU_KUBECTL_IMAGE`      | `registry.k8s.io/kubectl:v1.36.0` | kubectl のイメージ                                                                  |
| `KAIDOKU_KUBERNETES_REF`     | `v1.36.0`                         | クラスタが動いていないときに起動するバージョン（06〜08 はこのバージョンの行を開く） |
| `KAIDOKU_NAME_PREFIX`        | `check9-`                         | シナリオが作るものの名前の頭                                                        |
| `KAIDOKU_ERASE_DATA`         | なし                              | `1` なら、etcd のデータを消すシナリオ（`erase/`）だけを動かす                       |
| `KAIDOKU_BUILD_BOX`          | `kaidoku-build`                   | ビルドのコンテナ                                                                    |
| `KAIDOKU_BOX_PREFIX`         | `kaidoku-`                        | コンポーネントのコンテナの名前の頭                                                  |
