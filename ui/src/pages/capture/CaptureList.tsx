import { Link } from "react-router";
import type { Capture } from "../../gen/ui/v1/ui_pb";
import { formatBytes, formatPaused } from "../snapshot/snapshots";
import { RemoveButton } from "../snapshot/RemoveButton";
import { shortFunction } from "../trace/stepFlow";
import { formatDateTime } from "../trace/traceView";
import { captureAnchor, captureUrl } from "./captures";
import { useCaptures } from "./useCaptures";

/**
 * 詳しく記録する関数の入口で取ったスナップショット（docs/decisions/0019-detailed-functions.md の案G）の一覧。
 * スナップショットのページの中に出す。開くと goroutine とスタックと値を見られ、要らなくなったら消せる。
 */
export function CaptureList() {
  const { list, remove, removeError } = useCaptures();
  return (
    <section aria-labelledby="captures-heading">
      <h2 id="captures-heading">関数の入口で取ったスナップショット</h2>
      <p>
        詳しく記録する関数を指定して記録すると、その関数の入口に当たったときに、コンポーネントのスナップショットを取ります。取る回数は関数ごとに決めます。
      </p>
      {removeError ? (
        <p role="alert" aria-label="関数の入口で取ったスナップショットの削除の失敗">
          {removeError}
        </p>
      ) : null}
      <CaptureListView list={list} onRemove={remove} />
    </section>
  );
}

function CaptureListView({
  list,
  onRemove,
}: {
  list: ReturnType<typeof useCaptures>["list"];
  onRemove: (id: string) => void;
}) {
  switch (list.state) {
    case "loading":
      return <p>関数の入口で取ったスナップショットの一覧を取得中</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.captures.length === 0) {
        return <p>関数の入口で取ったスナップショットはまだありません。</p>;
      }
      return (
        <ol aria-label="関数の入口で取ったスナップショット">
          {list.captures.map((c) => (
            <CaptureItem key={c.id} capture={c} onRemove={() => onRemove(c.id)} />
          ))}
        </ol>
      );
  }
}

function CaptureItem({ capture, onRemove }: { capture: Capture; onRemove: () => void }) {
  return (
    <li id={captureAnchor(capture.id)} aria-label={`関数の入口のスナップショット ${capture.id}`}>
      <strong>{capture.id}</strong>
      {" ・ "}
      {capture.component} の <code title={capture.function}>{shortFunction(capture.function)}</code>
      {" ・ goroutine "}
      {capture.goroutine.toString()}
      {" ・ "}
      <time>{formatDateTime(capture.at)}</time>
      {" ・ "}止めた時間 {formatPaused(capture.paused)}
      {" ・ "}ディスクの使用量 {formatBytes(capture.diskUsage)}{" "}
      <Link to={captureUrl(capture.id)} aria-label={`スナップショット ${capture.id} の goroutine を見る`}>
        goroutine を見る
      </Link>{" "}
      <RemoveButton
        confirm={`スナップショット ${capture.id} を ${capture.component} のコンテナから消します（トレースは残ります）。`}
        onRemove={onRemove}
      />
    </li>
  );
}
