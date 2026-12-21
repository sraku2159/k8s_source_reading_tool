# main cdccab2 の確認（2026-12-21）

Mac（Apple Silicon、OrbStack）。kaidoku-dev は cdccab2 でビルドし直して `up`（箱を作り直し）。root の Go のテストは OrbStack のマシン `kaidoku-exp`（Linux 7.2.12-orbstack、arm64、Go 1.27.4）で動かした。/mnt/project-files は使っていない。

## 1. eBPF の Tracer のテスト（root）

- `go test -count=1 -run 'TestSpacesMatchBench|TestStackRangeIsOneRead' ./internal/adapter/tracer/ebpf/...`: 通った（`results/1a-run.txt`）。
- `go test -race -count=1 ./internal/adapter/tracer/ebpf/...`: `uprobe` の `TestRecordsMatchExpressions` の4つ（optimized=false/true × pmu/tracefs）だけ落ちた。ほかは通った（`results/1b-race.txt`）。
  - `-race` なしでも同じように落ちる（`results/1c-uprobe-isolate.txt`）。d4f284d、3a7f569、cf87916 でも落ちる（`results/1d-bisect.txt`）。今回の差分で入ったものではない。
  - 落ちる場所は `record ... does not match a probe`（`uprobe_linux_test.go:175`）。記録の PID が 3383733 のように大きく、VM の中の PID（1万台）と合わない。推測: OrbStack のマシンは独自の PID の名前空間で動き、`bpf_get_current_pid_tgid`（`uprobe/bpf/probe.bpf.c:269`）はカーネルの大元の名前空間の PID を返す。テストはそれを `cmd.Process.Pid` と比べている。

## 2. clock-skew.sh（root、3回）

3回とも通った。範囲外 0 件。ずれは -14.3 µs〜4.4 µs のうちにある（`results/clock-skew/summary.txt`）。

## 3. UI のテスト

- `npm run test:e2e`: 52 件通り、6 件落ちた。落ちたのは `navigation.e2e.ts` の3つで、Chromium と WebKit の両方で落ちた（`results/3a-e2e.txt`）。メニューの「スナップショット」がない（#699 で外した）、Cmd+K の一覧に「スナップショットを開く」がない、全体図からコンポーネントのページの案内が出ない（#712 で、ノードを押すと右のパネルを出すようにした）。どれもテストが今の画面に追いついていない。
- `05-detail`: 通過 6、失敗 3、fixme 1（1.5時間。`results/3b-05-detail.txt`、`results/3b-05-failures/`）。
  - 「kube-controller-manager で Deployment を処理したステップを開く」: ステップの URL を開いても、見出し「ステップ s34」が出ず、トレースのページになる。
  - 「etcd の `(*EtcdServer).Txn` にブレークポイント」: 止める、見る、続けるは通った。最後の確かめで、コンソールに 400（Bad Request）が1件あって落ちた。
  - 「追跡を有効にした状態と無効にした状態で、同じデータを送信する」: 送信のページに「追跡のオーバーヘッドを測る」のフォームがない（送信を3つの手順に分けた #710 のあと）。

## 4. 04-trace と workqueue-touch

- `04-trace`: 通過 4、失敗 4、fixme 2（`results/4-04-trace.txt`、`results/4-04-failures/`）。replicas: 3、etcd での保存、kubectl apply の3つは、送信のページで「送信」のボタンが見つからずに落ちた（#710）。「送信の直後に全体図を見る」は、処理が通ったつながりが強調されずに落ちた。
- workqueue-touch: 04 で作ったトレース 10 件のうち1件（scn-related、20261221T064445.355Z-a68c0962f215）に1回出た。関係する処理に絞っても残る。05 で作った9件では0回（`results/4-workqueue-touch.txt`）。

## 5. スクショ（`dark/`、`light/`。1440×900、deviceScaleFactor 2）

ゴール goal-8「Deployment が Pod になるまでを読む」を API で作り、そのゴールで replicas: 2 の Deployment を送った（トレース 20261221T070751.854Z-fa94c2141adb）。

| ファイル | 中身 |
| --- | --- |
| `01-goal-draft-tools` | ゴールのページの「トレースから下書きする」 |
| `02-goal-draft-list`（`-full` は全体） | 下書きの一覧（このトレースでは1件） |
| `03-goal-range-modal` | 下書き1の範囲のモーダル |
| `04-goal-subgoal-read` | サブゴールの「読む」 |
| `05-read-header-start` | サブゴール2の「読む」で開いた読む画面のヘッダー（s19、「kube-controller-manager: Deployment から ReplicaSet を作る」） |
| `06-read-header-after-k` | K を1回で s18 へ。今のサブゴールが「kube-apiserver → etcd: Deployment を保存する」に変わる |
| `07-read-header-after-j` | J を1回で s19 に戻り、サブゴール2に戻る |
| `08-traces-goal-select`（`-section` は記録の欄だけ） | /traces の「トレースを入れるゴール」 |
| `09-trace-loss-row`、`09-trace-loss-top` | トレース画面の「取りこぼし」の行 |
| `10-submit-side-panel` | /submit の横のパネル（種類を選ぶ前） |
| `10-submit-side-panel-deployment`、`-definition`、`-fields` | apps/v1 Deployment を選んだあとの概要、定義、フィールドのタブ |
| `11-settings-modal-overview`、`12-settings-modal-definition` | kube-controller-manager の `--concurrent-deployment-syncs` のモーダルの「概要」と「定義」のタブ |

写すために手を入れたところ:

- 下書きは1件なので、J・K でサブゴールが変わるところを写せない。そこで、サブゴールを3つ（s13〜s18、s19〜s30、s31〜s304）、API（UpdateGoal）で入れた。
- 保存済みのトレースには取りこぼしのあるものがなかった。そこで、記録の途中に kube-apiserver の `runtime.mallocgc` に観測する箇所（`shot-loss-mallocgc`）を約20秒だけ足して、取りこぼしを起こした（トレース 20261221T071640.371Z-28d4442ad1eb、ステップ 100159、取りこぼしの知らせ 18 件）。足した箇所は外し、5つのコンポーネントは running のまま。このとき ConfigMap の shot-loss-1〜8 を送った。

気づいたこと:

- 下書きの項目の「範囲を調整する」のボタンの文字が、「範囲を」で切れている（`02-goal-draft-list`）。
- 送信のページの「定義」のタブは「定義の場所はまだ調べられません。」と出る（#733、#736 で拡張点と実装は入ったが、画面にはまだつながっていない様子）。
- 取りこぼしの行は、関係する処理だけを出しているときも18件すべてが出る。

スクリプト: `results/shots.mjs`、`shots2.mjs`、`shots3.mjs`、`wq.py`。

## 6. 長いトレースの下書きの数

画面と同じ `draftSubgoals`（`ui/src/pages/goal/subgoalDrafts.ts`）で数えた（`results/6-drafts-offline.tsv`）。

| トレース | ステップ | 関係する処理 | 下書き |
| --- | --- | --- | --- |
| detail-overhead の4件 | 4002〜4584 | 133〜177 | 2 |
| scn-form の2件 | 2469、2493 | 1439、1461 | 1、2 |
| 1538、1588 ステップの2件 | 1538、1588 | 544 | 2 |
| goal-8 のトレース（画面で数えた） | 1258 | 264 | 1 |

どれも1〜2件。2件のときは、最初の1件が「etcd」か「kube-apiserver」の小さなかたまりで、残りの全体が「… → kube-apiserver → kube-controller-manager → kube-scheduler」の1件になる。同じ受け渡しが3つのまとまりのうち（`loopWindow = 3`）にまた出るとまとめる処理が、受け渡しの行き来のたびにつながっていき、トレースのほぼ全体を1件にまとめてしまう。
