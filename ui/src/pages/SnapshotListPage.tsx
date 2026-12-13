import { useState } from "react";
import { Link } from "react-router";
import type { Snapshot } from "../gen/ui/v1/ui_pb";
import { formatBytes, formatPaused, snapshotAnchor, totalSize } from "./snapshot/snapshots";
import { snapshotDumpUrl } from "./snapshot/snapshotDump";
import { TakeSnapshot } from "./snapshot/TakeSnapshot";
import { useSnapshots } from "./snapshot/useSnapshots";
import { formatDateTime } from "./trace/traceView";

/**
 * スナップショット（すべてのコンポーネントの同じ瞬間のコアダンプ）を取り、一覧し、消すページ。
 * ダンプはコンポーネントのコンテナに置かれ、ここには目録だけを出す（docs/decisions/0011-snapshot-storage.md）。
 * ダンプにはプロセスのメモリの中身（鍵やトークンを含む）が入るので、要らなくなったら消せるようにする。
 */
export function SnapshotListPage() {
  const { list, reload, remove, removeError } = useSnapshots();
  return (
    <section>
      <h1>スナップショット</h1>
      <p>
        すべてのコンポーネントを短く止めて、同じ瞬間のスナップショットを取ります。記録の途中に取ると、そのトレースにスナップショットのマークが付きます。
      </p>
      <TakeSnapshot onDone={reload} />
      {removeError ? (
        <p role="alert" aria-label="削除の失敗">
          {removeError}
        </p>
      ) : null}
      <SnapshotListView list={list} onRemove={remove} />
    </section>
  );
}

function SnapshotListView({
  list,
  onRemove,
}: {
  list: ReturnType<typeof useSnapshots>["list"];
  onRemove: (id: string) => void;
}) {
  switch (list.state) {
    case "loading":
      return <p>スナップショットの一覧を取得中</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.snapshots.length === 0) {
        return (
          <p>
            スナップショットはまだありません。コンポーネントごとのコンテナを使わずに起動しているときは、スナップショットを取れないので、一覧は空のままです。
          </p>
        );
      }
      return (
        <ol aria-label="スナップショット">
          {list.snapshots.map((s) => (
            <SnapshotItem key={s.id} snapshot={s} onRemove={() => onRemove(s.id)} />
          ))}
        </ol>
      );
  }
}

function SnapshotItem({ snapshot, onRemove }: { snapshot: Snapshot; onRemove: () => void }) {
  const total = totalSize(snapshot);
  return (
    <li id={snapshotAnchor(snapshot.id)} aria-label={`スナップショット ${snapshot.id}`}>
      <strong>{snapshot.id}</strong>
      {" ・ "}
      <time>{formatDateTime(snapshot.takenAt)}</time>
      {" ・ "}止めた時間 {formatPaused(snapshot.paused)}
      {" ・ "}ディスクの使用量 {formatBytes(total.diskUsage)}（ファイルの大きさ {formatBytes(total.size)}）{" "}
      <RemoveButton id={snapshot.id} onRemove={onRemove} />
      {snapshot.dumps.length > 0 ? (
        <ul aria-label="ダンプ">
          {snapshot.dumps.map((d) => (
            <li key={d.component}>
              {d.component}（PID {d.pid.toString()}）: ディスクの使用量 {formatBytes(d.diskUsage)}（ファイルの大きさ{" "}
              {formatBytes(d.size)}）{" "}
              <Link
                to={snapshotDumpUrl(snapshot.id, d.component)}
                aria-label={`${d.component} のダンプの goroutine を見る`}
              >
                goroutine を見る
              </Link>
            </li>
          ))}
        </ul>
      ) : null}
    </li>
  );
}

/** 消すボタン。押し間違えで消さないよう、1度押すと確かめるボタンに変わり、もう1度押すと消す。 */
function RemoveButton({ id, onRemove }: { id: string; onRemove: () => void }) {
  const [confirming, setConfirming] = useState(false);
  if (!confirming) {
    return (
      <button type="button" onClick={() => setConfirming(true)}>
        消す
      </button>
    );
  }
  return (
    <span aria-label="削除の確認">
      スナップショット {id} のダンプを、各コンポーネントのコンテナから消します（トレースは残ります）。{" "}
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          onRemove();
        }}
      >
        消してよい
      </button>{" "}
      <button type="button" onClick={() => setConfirming(false)}>
        やめる
      </button>
    </span>
  );
}
