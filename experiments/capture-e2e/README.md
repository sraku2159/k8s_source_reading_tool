# capture-e2e（#372 の案G、クラスタでの通しの確認）

詳しく記録する関数の入口でスナップショットを取る仕組み（fork で子プロセスを作り gcore で書き出す forksnap、#470・#472・#476）を、
実際のクラスタで通して確かめた記録。日時は 2026-12-14 02:00〜02:15（日本時間）。

## 構成

- main（#470、#472）に feat-372-snapshot-pause（#476）を足したもの。
- 手順は [experiments/phase1-cluster-e2e](../phase1-cluster-e2e/README.md) と同じ（その README の Dockerfile を使う）。
- コンポーネントのイメージに gcore がなく、この環境からは deb.debian.org に届かなかったので、ホストの gdb をライブラリと
  python3.12 の標準ライブラリごとイメージに入れた（`/opt/gdb` に置き、`gcore` と `gdb` のシンボリックリンクを張った）。
- kube-controller-manager のエージェントの引数に `-captures` と `-use forker=forksnap` が入っていることを確かめた。

## 結果

1. syncDeployment を詳しく記録する関数にして（上限3）、記録を始めて Deployment を作った。スナップショットが3つ
   （`.core.zst` で約19MB ずつ）でき、当たったスレッドが止まっていた時間は 2.1ms、2.8ms、12.7ms。トレースの
   `result.captures` に3つ並び、それぞれステップに結び付いた。子プロセスのゾンビは残らなかった。
2. 記録の途中に TakeSnapshot を呼んだ。成功した（止まっていた時間 2.3 秒、4コンポーネント）。前後で forksnap の
   ヘルパーの PID が変わった（止めてから再開した）。比べるため、ヘルパーが付いたまま手で gcore を呼ぶと
   「failed to create」で失敗した。#476 がなければ ptrace を取り合うことを確かめた。
3. 記録の途中に syncDeployment に SetBreakpoint を置いた。Delve が付き、ヘルパーは外れた。Deployment を更新すると
   止まり、スタックを12フレーム取れた。ClearBreakpoint で Delve が外れ、ヘルパーが戻った。
4. ブレークポイントを置いてから記録を始めた（Delve を付けているので、スナップショットの取り付けは止めた状態で始まる）。
   更新すると Delve で止まり、スナップショットは取らなかった。ブレークポイントを外して更新すると、新しいスナップショットが
   3つでき（2.6ms、4.5ms、9.4ms）、トレースにも3つ並んだ。
5. 最後に Deployment は replicas 1、observedGeneration 4（generation 4 と同じ）。4コンポーネントとも running のまま。

## 確かめていないこと

- 取ったスナップショットを開く操作。この確認のときは画面の API になかった（CaptureService で足した）。
