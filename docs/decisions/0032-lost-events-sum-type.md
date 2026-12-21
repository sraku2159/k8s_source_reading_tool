# 0032 捨てたイベントの知らせを、和型の変種で持つ

- 状態: 決定（2026-12-21、本人が案2 を選んだ）
- 関係する Issue: #721
- 関係する記録: [0030](0030-service-access-events.md)（アクセスと和型、決めたことの4）、[0012](0012-portable-formats.md)（保存の形式）、[0016](0016-trace-filtering.md)（関係する処理だけの表示）

## 決めること

追跡の方式が溜めきれずに捨てたイベントの数（トレースの画面の「取りこぼしたイベント N 件」の行）を、どの型で持つか。0030 の決めたことの4で、別の Issue で相談すると決めていた。

## 前提と制約

- いまは `domain.Event.Lost` と `domain.Step.Lost` が 0 より大きいと、観測ではなく捨てた数を表す。使う側は毎回 `Lost` を確かめる（中心のパッケージで約10か所、外側で約20ファイル）。忘れると、捨てた数のステップが関連付けやまとまりに入る。いまは `Trace.Validate` が実行時に弾くだけで、型では守れない。
- 接続の観測（`port.NetSession`）は、すでに「アクセスか捨てた数のどちらか1つ」の和型 `domain.NetEvent` を流す。ただし記録のユースケースが `Event.Lost` に詰め直すので、トレースでは `Step.Lost` になる。
- 中心のパッケージの interface を変える PR は、人が確かめてからマージする（CLAUDE.md）。

## 案

### 案1: 今のまま

- 内容: 変えない。
- 要件を満たすか: 満たす。
- 実装と保守の手間: 作業はない。新しく使う側が `Lost` の確かめを忘れる恐れが残る。

### 案2: 流れもトレースも和型にする

- 内容: `port.TraceSession.Events` の流れを `NetEvent` と同じ形の和型 `domain.TracerEvent`（観測したイベントか、捨てた数の知らせ `domain.LostEvents` のどちらか1つ）にする。トレースでは、捨てた数を `Step` から出し、別の並びで持つ。アクセス（`TraceAccess`）と同じく、ステップと同じ ID の並びに置くので、記録した位置は残る。画面は、起動し直したマークと同じ仕組みで、時間の順の位置に行を出す。
- 要件を満たすか: 満たす。
- 実装と保守の手間: 中心のパッケージの interface（`port.TraceSession`、`domain.Event`、`domain.Step`、`domain.Trace`、`port.TraceStore`）、トレースの保存の形式の版、`agent.proto`、`trace.proto`、`ui.proto` が変わる。

### 案3: 流れだけ和型にする

- 内容: 案2 のうち、流れだけ。トレースの `Step.Lost` は残す。
- 要件を満たすか: 満たす。
- 実装と保守の手間: 保存の形式と画面は変わらない。トレースの側の確かめは残る。

## 決めたこと

1. 案2 にする。捨てた数を関連付けに入れない決まりを型で守れ、0030 のアクセスと同じ持ち方にそろうため。
2. 古い版のトレースを読み替えたあと、捨てた数の行は「関連付けられなかった処理」には出ず、時間の順の行にだけ出る（本人に伝えて了承を得た）。
3. 2本の PR に分け、毎回動く状態でマージする。中心のパッケージの interface を変える PR は、人が確かめてからマージする。
   1. 流れ: `domain.TracerEvent` と `port.TraceSession.Events`、`agent.proto` の追跡のイベント。`domain.Event.Lost` をなくす。捨てた数の知らせは観測（`domain.Observation`）ではないので、関連付けのルールに型の上で届かない。記録のユースケースは、この PR ではまだ `Step.Lost` のステップにする。追跡の方式（eBPF、Delve、偽の実装）は、捨てた数を数えて送る部品（`internal/adapter/internal/lossy`）を共通に使う。
   2. トレースと画面: 捨てた数を `Step` から出し、`domain.TraceLoss` の並び `Trace.Losses` に持つ（`TraceStore.AppendLoss`）。保存の形式を版 5 にし（`losses.jsonl`）、版 4 まで（版 2 と 3 の `Lost` も）を読むときは、捨てた数のステップを `Trace.Losses` に移し、`Uncorrelated` から外す。`Trace.Validate` は、関連付け、まとまり、`Uncorrelated`、`Unrelated` が捨てた数の知らせを指すことを誤りにする。記録の途中は `trace-loss` のイベントで画面に知らせる。画面は、起動し直したマークと同じく時間の順の位置に行を出す。間で画面から捨てた数の行が消えないよう、画面の変更も同じ PR に入れる。
      - 一覧（`TraceStore.List`）のステップの数は、steps.jsonl の行を数えるので、版 4 までのトレースでは捨てた数のステップも数える。
