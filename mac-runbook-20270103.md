# Mac で流す手順: 今夜の PR をまとめて確かめる（2027-01-03）

このファイルと `mac-verify/` は確認のためだけのもので、main には入れない。このブランチは、次の11本を main に合わせたもの。

| PR | 内容 |
| --- | --- |
| #1063 | 起動の進み具合と操作のログ |
| #1065 | 引数なしの `kaidoku-dev` で使い方を出す |
| #1071 | 「ツールの設定」とトレースを残す日数 |
| #1072 | トレースをまとめて消す |
| #1074 | 送信の「種類」と「フィールドを足す」を説明を読みながら選ぶ |
| #1075 | etcd v3.7 のソースを開く |
| #1078 | ソースコードの文字とペインの大きさ |
| #1079 | 依存の更新（Go 1.27.5、Mantine、React Router など） |
| #1082 | GitHub Actions の SHA の指定と docs（Mac で見ることはない） |
| #1083 | 行番号の左でブレークポイントを置いて外す |
| #1084 | GitHub のトークンを画面で保存する |

確かめるコミットは、コミットのメッセージに `mac-run-20270103-ready` が入った、`verify-20270103` の先頭。そのコミットだけを使い、あとから新しいコミットが出ても移らない。

## しないこと
- **etcd のデータを消さない。** `erase/` のシナリオ、「データを初期化」、「消して起動」、`kaidoku-dev down -data`、`KAIDOKU_ERASE_DATA` を使わない。
- 前からあるゴール、トレース、スナップショット、書き換え、Deployment を消さない、変えない。**溜まったトレースは数えるだけで、消さない**（6 の番号）。
- コードを直さない。commit、push、PR、Issue、マージをしない。落ちたものは直さず、報告に書いて次へ進む。
- Mac に新しいソフトを入れない（`mise install`、`brew`、`npx playwright install` もしない）。足りないものがあれば、その項目を「見られなかった」と書く。`kaidoku-dev up` がコンテナのイメージを作ることと、`ui/` の `npm ci` は行ってよい。
- クラスタの起動は1回だけ。もう一度起動してよいのは、下の「止まったとき」だけ。
- Mac のネットワークを切らない（この確認のセッションも切れるため）。
- `docker system prune` などの、まとめて消すコマンドを使わない。

## 記録のしかたと、続きから始める方法
- 記録は `~/kaidoku-verify-20270103/`（`report.md`、`shots/`、`scenarios/`、`state/`、`backup/`、`logs/`）。
- **途中で Mac がスリープするかもしれない。** 大事なものから順に並べてある。1項目終わるごとに、`report.md` に「番号、結果（動いた／違った／見られなかった）、見たこと、画像の名前」を書く。
- 再開するときは `report.md` を読み、書いていない最初の番号から始める。シナリオは `mac-verify/run.sh` で流す。終わった番号は自分で飛ばすので、同じコマンドをもう一度打てばよい。
- 同じことが3回うまくいかなければ、分かったことを書いて次へ進む。

### 止まったとき（スリープのあとなど）
次を、上から順に確かめる。
1. `docker ps --filter name='^kaidoku-'` に、`kaidoku-backend`、`kaidoku-build` と、コンポーネントの5つのコンテナがあるか。docker につながらなければ、OrbStack が動くまで待つ。
2. `kaidoku-dev up` の途中だった: 2-3 の `up` をもう一度打つ。終わった分は使い回される。
3. クラスタの起動の途中だった: 画面の「クラスタの操作」と `node mac-verify/state.mjs --running` を見る。`operation` が `start` なら、進むのを待つ。**30分、手順も操作のログも変わらなければ**、理由を書いて「失敗」として報告し、`docker restart kaidoku-backend` のあと「残して起動」をもう一度押す。失敗で終わっていたら、失敗の文とログを残してから「残して起動」を押す。ビルドが済んだものは使い回される。
4. 起動が終わったあとだった: `--running` が 1 で終わるときは、10分待つ（リーダーを失ったコンポーネントは、ツールが自動で起動し直す）。それでも動かないものがあれば、状態とログを残し、「残して起動」を1回だけ押す。
5. シナリオの途中だった: 時刻と、スリープで落ちたと思うことを書く。`$KD_OUT/scenarios/<番号>` を `<番号>-sleep` に名前を変えて、同じ番号をもう一度流す。`node mac-verify/state.mjs` で、`check9-` で始まるゴール、ブレークポイント、詳しく記録する関数が残っていないかを見て、残っていれば画面で外す。

## 0. 準備（クラスタはまだ止めない）
作業は、いまの作業ツリーを変えずに、別の worktree で行う。リポジトリのフォルダーで:
```sh
export KD_OUT=~/kaidoku-verify-20270103
mkdir -p $KD_OUT/{shots,scenarios,state,backup,logs,bin}
git fetch origin verify-20270103
git log -1 --format='%H %B' origin/verify-20270103          # mac-run-20270103-ready があるか
git worktree add --detach .claude/worktrees/verify-20270103 origin/verify-20270103
cd .claude/worktrees/verify-20270103
export KD=$KD_OUT/bin/kaidoku-dev
export MISE_NOT_FOUND_AUTO_INSTALL=0 MISE_EXEC_AUTO_INSTALL=0
```
このブランチの `mise.toml` は、Mac に入っていない Node.js と Go を指定している。入れずに、前からある Node.js を直接使う。
```sh
N=$(cd ~ && mise where node@26.13.1); export PATH="$N/bin:$PATH"; node --version   # v26.13.1
```
`mise where` が失敗したら、`ls ~/.local/share/mise/installs/node` で前からあるバージョンを探し、その `bin` を `PATH` の先頭に足す（入れ直さない）。新しいシェルを開くたびに、`cd`、`export`、この行を打ち直す。

1. 始めた時刻、`df -h ~`、`docker system df`、`node mac-verify/state.mjs > $KD_OUT/state/before.json` を残す。ゴールの数、トレースの数、置いてあるブレークポイント、Kubernetes のバージョンを `report.md` に書く。UI が開かなければ、そのことを書いて進む（数は、起動のあとに読む）。空きが 30 GB より少なければ、始めずに報告する。
2. ゴールとトレースをバックアップする。
   ```sh
   docker exec kaidoku-backend sh -c 'cd /srv/kaidoku && tar czf - */goals */traces' > $KD_OUT/backup/goals-traces.tgz
   tar tzf $KD_OUT/backup/goals-traces.tgz | wc -l
   ```
   ファイルの数が 0 なら、`docker exec kaidoku-backend ls /srv/kaidoku` で場所を確かめる。バックアップができるまで先へ進まない。
3. 前の画像を撮る（いまの画面が開くときだけ。幅 1440px、明るい色）: `/submit` で「種類」を開いたところ、Deployment のフォームで `spec.template.spec` の「フィールドを足す」を開いたところ、`/traces`、読む画面（syncDeployment のステップ）。名前は `before-*.png`。
4. 前からあるトレースのうち、etcd のステップと syncDeployment のステップがあるものを1件選び、ID を書く（4-4 と 4-5 で使う）。

## 1. 引数なしの使い方（#1065。数分、クラスタに触らない）
Go を Mac に入れないように、`up` でも使う Go のイメージでビルドする。
```sh
docker run --rm -v "$PWD":/src:ro -v "$KD_OUT/bin":/out -w /src -e CGO_ENABLED=0 -e GOOS=darwin -e GOARCH=arm64 \
  golang:1.27.5-trixie go build -buildvcs=false -trimpath -o /out/kaidoku-dev ./cmd/kaidoku-dev
```
1. `$KD`: サブコマンドの一覧と「ふだんは、このツールのリポジトリの直下で kaidoku-dev up を実行します。」が出て、すぐ終わるか。
2. `$KD -listen 127.0.0.1:18080`: 起動せず、`up` か `local` を付けるように知らせるエラーになるか。
3. `$KD up -h` と `$KD local -h`: オプションの一覧が出るか。

## 2. 作り直して、1回だけ起動する（#1063、#1079、#1083）
1. 記録中でなく、進行中の操作がないことを確かめ、画面の「クラスタを停止」で止める。
2. `time $KD up 2>&1 | tee $KD_OUT/logs/up.txt`。3つのイメージの作成が終わり、最後に UI の URL が出るか（#1079）。失敗したら、出力の最後の50行を書く。ここを通れないと残りは見られない。
3. `docker ps --filter name='^kaidoku-'` の結果を残す。
4. **クラスタを起動する前に**、コンポーネントのページから kube-controller-manager の「ソースコード」で `pkg/controller/deployment/rollback.go` を開き、`func (dc *DeploymentController) rollback(` の次の、文のある行の左を押す（この関数は、ふつうの起動と送信では呼ばれない）。輪と「起動したときに置きます」という説明が出るか（#1083）。画像を撮る。
5. 「クラスタの操作」で、バージョンの入力が `before.json` のバージョンと同じことを確かめ、「クラスタを起動」→「残して起動」を押す。**違うときや空のときは、`before.json` のバージョンを入れてから押す。** 下げると、etcd のデータを読めなくなることがある。
6. 起動のあいだに見て、画像を撮る（明るい色と暗い色。#1063）:
   - 手順の名前、「この手順の経過時間: …」、「操作のログ」が出て、行が増えるか。
   - 「ビルドのログを見る」が出て、そのコンポーネントのビルドのログが開くか。
   - 途中で別のページに移って戻る。ブラウザを読み込み直す。どちらでも、いまの手順とログが出るか。
   - 操作のログを上にスクロールして読んでいるあいだ、位置が動かないか。
   - リポジトリの履歴のダウンロードの割合は、もう履歴があるので出ないか、すぐ終わる。見えたときだけ書く（見えなければ「見られなかった」）。
7. `node mac-verify/state.mjs --running` が 0 で終わるか。起動が終わったあとも操作のログが残るか。かかった時間を書く。
8. 4 で押した行が、塗った丸に替わったか。もう一度押して外す。
9. `node mac-verify/state.mjs > $KD_OUT/state/started.json`。ゴールの数が `before.json` と同じか。トレースは、前からの決まり（使わなくなったバージョンの、ゴールに結んでいないものは7日で消える）で減ることがある。減っていれば、`docker logs kaidoku-backend 2>&1 | grep 'pruned old traces'` を残す。それで説明できない減り方なら、**ここで止めて報告する。**
10. `docker run --rm --entrypoint dpkg-query kaidoku-dev-backend:local -W openssl libssl3t64 libc6 git` の結果を残す（合否には使わない）。

## 3. 新しい動きのシナリオ（大事なものから）
```sh
(cd ui && npm ci)
mac-verify/run.sh 31-delete 22-delete-traces
mac-verify/run.sh 32-submit 02-submit 12-submit-forms
mac-verify/run.sh 33-gutter-read 19-while-recording -g "行番号の左|\[180\]"
mac-verify/run.sh 34-gutter-code 14-detail-more -g "行番号の左|\[214\]"
mac-verify/run.sh 35-settings 10-pages -g "ツールの設定|\[1\]\[5\]"
mac-verify/run.sh 36-read 06-source 07-read
mac-verify/run.sh 37-goals 09-goals
```
- 1つ終わるごとに、通過、失敗、スキップの数と、落ちたものの名前と文を `report.md` に書く。
- 落ちたものがあれば、次のコマンドの前に `mac-verify/run.sh <番号>-retry --last-failed` で1回だけ流し直す。2回目に通っても「1回目に落ちた」と書く。
- 31 のあとで、トレースの数が `started.json` と同じか見る（シナリオは自分で作ったトレースだけを消す）。前からあるトレースが減っていたら、**残りをやめて報告する。**
- 35 の「トレースを残す日数」は、7日のデフォルトから 3650日に変えて戻す。画面に 7日（デフォルト）と出ていなければ、35 を流さずに報告する。終わったあとに 7日（デフォルト）へ戻っているかを見る。

## 4. 手で見るもの（出た文と画像を残す）
画像は、番号を付けて `shots/` に置く（例: `4-1-light.png`）。明るい色と暗い色の両方を撮る。

1. **送信（#1074）**: 「種類」を開く。名前がすぐ並び、少しあとに説明が入るか（秒数を書く）。`declarative updates` と打つと Deployment などに絞られ、横に説明の全文が出るか。上下の矢印キー、Enter、Esc が動くか。Deployment を選び、`replicas` を変えてから同じ Deployment を選び直すと、値が残るか。`spec.template.spec` の「フィールドを足す」を、画面の高さ 700px でも開き、一覧が画面からはみ出さないか。フォームの説明が1行で出て、「すべて読む」で全文が出るか。フォームが読みにくくなっていないかも、見たまま書く。
2. **行番号の左（#1083）**: 読む画面で行番号の左にマウスを重ねると薄い丸、押すと塗った丸になるか。置いた行で Deployment を送って止め、矢印と行の色と「ここで止まっています」が出るか。もう一度押すと外れて動き出すか。横のパネルの「ブレークポイント」の一覧と同じになるか。空行とコメントの行は、置かずに理由が出るか。F9（fn と F9）で置いて外せるか。
3. **行番号の左と文字の大きさ（#1078 と #1083 を合わせたところ。ほかでは確かめていない）**: 読む画面と、スタックから開くソースの両方で、文字を 20px と 10px にする。丸と行番号が重ならず、丸が行の高さに合っているか。「画面いっぱいに広げる」のあとも、行番号の左を押して置いて外せるか。広げたとき、コードの上の説明が見えるか。終わったら 12px に戻す。
4. **etcd のソース（#1075）**: 0-4 で選んだ前のトレースの etcd のステップから `server/etcdserver/v3_server.go` が開き、行が合うか。新しく Deployment を送り、etcd のステップのスタックのパスが `server/etcdserver/...` になり、`api/` の関数が折りたたまれていないか。`v3_server.go` の Txn の中の行の左を押してブレークポイントを置き、送信して止まるか。「続ける」を押して外す。kube-apiserver のソースも開けるか。
5. **ソースの大きさ（#1078）**: 読む画面で「画面いっぱいに広げる」を押し、ヘッダーと左のメニューが隠れて広がるか（前と後の画像）。Esc で戻るか。広げたまま J と K で移れるか。広げたまま Cmd を押しながら識別子を押すと、元の大きさに戻って横のパネルに定義が出るか。トレースのページの「ステップの幅を広げる」で左の一覧が読めるか（幅 1200px と 1440px、前と後の画像）。
6. **トレースをまとめて消す（#1072）**: `/traces` で、絞り込みなしで「表示中の N 件をすべて選ぶ」→「消す前の確認を開く」。**「N 件を消す」は押さない。** 確認が出るまでの秒数、消える件数、残すものの理由を書いて撮り、「消さない」で閉じる。トレースの数が変わっていないか。2つだけ選ぶと「選んだ2つを比較する」を押せるか。幅 390px でも1枚撮る。
7. **ツールの設定（#1071、#1084）**: `/settings` を撮る。`docker exec kaidoku-build ls /var/lib/kaidoku/secrets` と `docker exec kaidoku-kube-apiserver-0 ls /var/lib/kaidoku/secrets` が、どちらも「ない」になるか。本物のトークンは入れない。
8. **依存の更新（#1079）**: 前からあるスナップショットか、関数の入口のスナップショットを1つ開き、変数が読めるか（なければ、詳しく記録する関数で1つ取り、開いて読み、画面で消す）。送信のエディタで、入力、補完、ホバーが動くか。モーダル、メニュー、ブラウザの「戻る」が前と同じか。定義へ移動と、呼び出し元の一覧が出るか。

## 5. 前からあるシナリオ（上から順に。時間がなければ途中まででよい）
```sh
mac-verify/run.sh 51-trace 04-trace 13-trace-pages 21-failures
mac-verify/run.sh 52-breakpoints 05-detail -g "ブレークポイントを設定|ステップを開く|関数の流れ|スナップショットを UI から消す"
mac-verify/run.sh 53-look 11-look
mac-verify/run.sh 54-pages 10-pages --grep-invert "ツールの設定|\[1\]\[5\]|\[83\]"
mac-verify/run.sh 55-recording 19-while-recording --grep-invert "行番号の左|\[180\]|ビルドし直したコンポーネント|1つ終わっていても"
mac-verify/run.sh 56-detail 14-detail-more --grep-invert "行番号の左|\[214\]"
mac-verify/run.sh 57-code 15-code-edits 18-start-dialog
```
クラスタかコンポーネントを起動し直すシナリオ（01、03、08、16、17、20、10 の [83]、19 の2件）と `erase/` は流さない。

最後に、`ui/` で `npm run test:e2e` を流し、数と落ちたものを書く。これはフェイクのバックエンドで動くので、**本物のクラスタの結果とは分けて書き、通った数に足さない**。見るのは、ブラウザの大きさと重なりを確かめる `sourceSize` と `submit`。

## 6. 溜まったトレースを数えて止まる（消さない）
記録中でないことを確かめて、`node mac-verify/count.mjs | tee $KD_OUT/state/count.txt`。**出力の全文を報告に貼って止まる。** 消すのは、本人が件数を見て返事をしたあとに、別に頼む。

## 7. 片付けと報告
1. この確認で増えたものだけを消す: 名前が `check9-` で始まる Deployment とゴール、自分で置いたブレークポイント、詳しく記録する関数、自分で取ったスナップショット。自分が送った Deployment のトレースは、名前で絞り込み、件数と名前を見てから「消す前の確認を開く」で消してよい。**前からあるものか分からないものは残して、報告に書く。**
2. `docker images` に、この確認で名前が外れた古い `kaidoku-dev-*` のイメージがあれば、ID を1つずつ指定して消す。動画と `trace.zip` は、落ちたシナリオのものだけを残す。
3. クラスタは動かしたままにする。`node mac-verify/state.mjs > $KD_OUT/state/after.json`。`before.json` と比べ、ゴール、ブレークポイント、詳しく記録する関数が同じか。すべてのコンポーネントが動き、止まったままのものがないか。前後の空きも書く。
4. 報告（`report.md` と会話の両方）:
   - 確かめたコミットと、Kubernetes のバージョン。
   - **PR ごとの判定**: 通った／落ちた／見られなかった項目がある（どれか）。
   - シナリオの番号ごとの、通過、失敗、スキップの数と、落ちたものの名前と文。
   - 手で見た番号ごとの結果と、画像の名前。
   - 6 の出力の全文。
   - ほかに気づいたこと。
