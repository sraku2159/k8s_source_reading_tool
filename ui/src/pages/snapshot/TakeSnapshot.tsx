import { Link } from "react-router";
import { traceUrl } from "../trace/traceList";
import { formatPaused, snapshotsUrl } from "./snapshots";
import { useTakeSnapshot } from "./useTakeSnapshot";

/**
 * スナップショットを取るボタンと、その結果。取るあいだは、すべてのコンポーネントをまとめて短く止める。
 * 結果には止めた時間と、記録の途中ならマークを足したトレースへのリンクを出す。onDone は取り終えたあとに呼ぶ。
 * linkToList は、結果からスナップショットのページへのリンクを出すか（スナップショットのページの中では出さない）。
 */
export function TakeSnapshot({ onDone, linkToList = false }: { onDone?: () => void; linkToList?: boolean }) {
  const { take, run } = useTakeSnapshot(onDone);
  return (
    <div aria-label="スナップショットを取る">
      <button type="button" onClick={run} disabled={take.state === "taking"}>
        {take.state === "taking" ? "スナップショットを取っています" : "スナップショットを取る"}
      </button>
      <TakeResult take={take} linkToList={linkToList} />
    </div>
  );
}

function TakeResult({ take, linkToList }: { take: ReturnType<typeof useTakeSnapshot>["take"]; linkToList: boolean }) {
  switch (take.state) {
    case "idle":
    case "taking":
      return null;
    case "failed":
      return (
        <p role="alert" aria-label="スナップショットの失敗">
          {take.message}
        </p>
      );
    case "taken":
      return (
        <p aria-label="スナップショットの結果">
          スナップショット {take.snapshot.id} を取りました。止めた時間: {formatPaused(take.snapshot.paused)}。
          {take.traceId ? (
            <>
              {" "}
              記録中のトレース <Link to={traceUrl(take.traceId)}>{take.traceId}</Link>{" "}
              にスナップショットのマークを付けました。
            </>
          ) : null}
          {linkToList ? (
            <>
              {" "}
              <Link to={snapshotsUrl(take.snapshot.id)}>スナップショットの一覧で見る</Link>
            </>
          ) : null}
        </p>
      );
  }
}
