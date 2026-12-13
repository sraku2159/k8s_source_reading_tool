import { Link, useParams } from "react-router";
import type { Capture } from "../gen/ui/v1/ui_pb";
import { captureListUrl } from "./capture/captures";
import { useCaptureDumpReader, useCaptures } from "./capture/useCaptures";
import { DumpGoroutines } from "./dump/DumpGoroutines";
import { formatPaused } from "./snapshot/snapshots";
import { shortFunction } from "./trace/stepFlow";
import { formatDateTime } from "./trace/traceView";

/**
 * 詳しく記録する関数の入口で取ったスナップショットの中を見るページ。取った瞬間の goroutine を並べ、その関数を呼んだ
 * goroutine は先頭に出して開いておく。スナップショットはコンポーネントのコンテナのエージェントが開く。
 */
export function CaptureDumpPage() {
  const { captureId = "" } = useParams();
  const { list } = useCaptures();
  return (
    <section>
      <h1>関数の入口で取ったスナップショット {captureId}</h1>
      <p>
        スナップショットを取った瞬間の goroutine です。開くと、そのスタックと引数・ローカル変数を出します。
        <Link to={captureListUrl(captureId)}>スナップショットの一覧に戻る</Link>
      </p>
      {list.state === "loading" ? <p>スナップショットの情報を取得中</p> : null}
      {list.state === "failed" ? <p role="alert">{list.message}</p> : null}
      {list.state === "loaded" ? (
        <CaptureView captureId={captureId} capture={list.captures.find((c) => c.id === captureId)} />
      ) : null}
    </section>
  );
}

function CaptureView({ captureId, capture }: { captureId: string; capture: Capture | undefined }) {
  const reader = useCaptureDumpReader(captureId, capture?.component ?? "");
  return (
    <>
      {capture ? (
        <p aria-label="スナップショットを取ったところ">
          goroutine {capture.goroutine.toString()} が <time>{formatDateTime(capture.at)}</time> に {capture.component}{" "}
          の <code title={capture.function}>{shortFunction(capture.function)}</code>{" "}
          を呼んだときに取りました。止めた時間は {formatPaused(capture.paused)}です。
        </p>
      ) : (
        <p role="alert">スナップショット {captureId} は一覧にありません。すでに消えているかもしれません。</p>
      )}
      {capture ? <DumpGoroutines key={reader.key} reader={reader} entry={capture.goroutine} /> : null}
    </>
  );
}
