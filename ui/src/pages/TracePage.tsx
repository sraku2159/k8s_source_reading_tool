import { useEffect, useEffectEvent } from "react";
import { Link, Outlet, useParams, useSearchParams } from "react-router";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { OverheadSummaryView } from "./overhead/OverheadSummaryView";
import { snapshotsUrl } from "./snapshot/snapshots";
import { TakeSnapshot } from "./snapshot/TakeSnapshot";
import { CaptureMarkList } from "./trace/CaptureMarkList";
import { objectLabel, operationLabel } from "./trace/traceList";
import {
  buildTraceView,
  describeStep,
  formatClock,
  formatDateTime,
  formatKey,
  formatOrders,
  describeRestartReason,
  interleaveMarks,
  mergeMarks,
  type RestartMarkRow,
  type SnapshotMarkRow,
  type StepRow,
  type TraceView,
} from "./trace/traceView";
import type { TraceOutlet } from "./trace/traceOutlet";
import { recordingEnded, useRecording } from "./trace/useRecording";
import { useTrace } from "./trace/useTrace";

/**
 * 1つのトレース。コンポーネントをまたいだ処理のステップを記録した順に並べ、workqueue で1回の処理にまとまった
 * ステップと、繰り返したステップの回数を示し、最後に関連付けられなかった処理を出す。記録の途中は、加わった
 * ステップを足していく。子のページ（ステップ）も表示し、読んだトレースを子のページに渡す（TraceOutlet）。
 * 送信したデータに関係しない処理はデフォルトで隠し、URL の unrelated=show で出す（リンクで同じ表示を渡せるように）。
 * 記録の途中は記録の状態を読み、記録が終わったら取り直して、関連付けと関係しない処理の分け方を出す。
 * 記録の途中に取ったスナップショットは、ステップの並びの取った時刻の位置にマークとして出す。記録の途中は、
 * このページからもスナップショットを取れる（取ったら、マークが付いたトレースを取り直す）。記録の途中にコンポーネントを
 * 起動し直したときも、その時刻の位置にマークを出す（その後のステップは新しいプロセスのもの）。記録が終わったら、
 * 詳しく記録する関数の入口で取ったスナップショットを並べ、開けるようにする。
 */
export function TracePage() {
  const { traceId = "" } = useParams();
  return (
    <section>
      <h1>トレース {traceId}</h1>
      {/* 別のトレースに移ったら、状態を新しくする。 */}
      <TraceBody key={traceId} traceId={traceId} />
    </section>
  );
}

function TraceBody({ traceId }: { traceId: string }) {
  const { trace, reload } = useTrace(traceId);
  const recording = trace.state === "loaded" && trace.trace.result === undefined;
  const { status } = useRecording({ active: recording });
  // 終わったと分かったときに1回だけ取り直す（状態を読み直すたびには取り直さない）。
  const ended = recording && recordingEnded(traceId, status);
  const onEnded = useEffectEvent(reload);
  useEffect(() => {
    if (ended) {
      onEnded();
    }
  }, [ended]);
  return (
    <>
      <TraceSummary trace={trace} reload={reload} />
      <Outlet context={{ trace } satisfies TraceOutlet} />
    </>
  );
}

function TraceSummary({ trace, reload }: ReturnType<typeof useTrace>) {
  const [params] = useSearchParams();
  const showUnrelated = params.get(unrelatedParam) === "show";
  switch (trace.state) {
    case "loading":
      return <p>トレースを取得中</p>;
    case "failed":
      return <p role="alert">{trace.message}</p>;
    case "loaded":
      return (
        <>
          {trace.reloadError ? <p role="alert">{trace.reloadError}</p> : null}
          <TraceContent trace={trace.trace} view={buildTraceView(trace.trace, { showUnrelated })} reload={reload} />
        </>
      );
  }
}

function TraceContent({ trace, view, reload }: { trace: Trace; view: TraceView; reload: () => void }) {
  const op = operationLabel(trace.header?.object?.operation);
  return (
    <>
      <p>
        {objectLabel(trace.header?.object)}
        {op ? ` の${op}` : null}
        {" ・ "}
        <time>{formatDateTime(trace.header?.startedAt)}</time>
        {" ・ "}
        {view.recording ? (
          <>
            <span aria-label="記録の状態">記録中</span>{" "}
            <button type="button" onClick={reload}>
              トレースを読み直す
            </button>
          </>
        ) : (
          <span aria-label="記録の状態">完了 {formatDateTime(trace.result?.finishedAt)}</span>
        )}
      </p>
      {view.recording ? <TakeSnapshot onDone={reload} linkToList /> : null}
      <OverheadSummaryView trace={trace} />
      <UnrelatedToggle view={view} />
      {view.rows.length === 0 ? <p>まだステップがありません。</p> : null}
      {view.rows.length > 0 || trace.snapshots.length > 0 || trace.restarts.length > 0 ? (
        <ol aria-label="ステップ" style={{ listStyle: "none", padding: 0 }}>
          {interleaveMarks(view.rows, mergeMarks(trace.snapshots, trace.restarts)).map((line, i) => {
            switch (line.kind) {
              case "step":
                return <StepItem key={line.row.step.id} row={line.row} />;
              case "snapshot":
                return <SnapshotMarkItem key={`snapshot-${line.mark.id}`} mark={line.mark} />;
              case "restart":
                return <RestartMarkItem key={`restart-${i}`} mark={line.mark} />;
            }
          })}
        </ol>
      ) : null}
      <CaptureMarkList trace={trace} view={view} />
      <MergeList view={view} />
      <RepetitionList view={view} />
      <UnmatchedList view={view} />
    </>
  );
}

/** 関係しない処理を出すかの、URL の検索パラメータの名前。値が show なら出す。 */
const unrelatedParam = "unrelated";

function UnrelatedToggle({ view }: { view: TraceView }) {
  const [params, setParams] = useSearchParams();
  if (view.unrelatedCount === 0) {
    return null;
  }
  const shown = params.get(unrelatedParam) === "show";
  const toggle = () =>
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      if (shown) {
        next.delete(unrelatedParam);
      } else {
        next.set(unrelatedParam, "show");
      }
      return next;
    });
  return (
    <p aria-label="関係しない処理">
      {shown
        ? `送信したデータに関係しない処理 ${view.unrelatedCount} 件も、薄い行で出しています。`
        : `送信したデータに関係しない処理 ${view.unrelatedCount} 件を隠しています。`}{" "}
      <button type="button" onClick={toggle}>
        {shown ? "関係しない処理を隠す" : "関係しない処理も出す"}
      </button>
    </p>
  );
}

function StepItem({ row }: { row: StepRow }) {
  const { step, merge, repetition } = row;
  return (
    <li aria-label={`ステップ ${row.order}`} style={row.unrelated ? { opacity: 0.55 } : undefined}>
      {row.order}. {step.time ? <time>{formatClock(step.time)} </time> : null}
      <Link to={`steps/${encodeURIComponent(step.id)}`}>{step.component}</Link> {describeStep(step)}
      {merge ? (
        <span aria-label="まとまり">
          {" "}
          ［まとまり {merge.group}: {merge.size} 件を workqueue が1回で処理］
        </span>
      ) : null}
      {repetition ? (
        <span aria-label="繰り返し">
          {" "}
          ［繰り返し {repetition.nth}/{repetition.count} 回目］
        </span>
      ) : null}
      {row.unrelated ? <span aria-label="関係しない"> ［関係しない］</span> : null}
    </li>
  );
}

/** ステップの並びの中の、スナップショットのマーク。押すとスナップショットの一覧のその行を開く。 */
function SnapshotMarkItem({ mark }: { mark: SnapshotMarkRow }) {
  return (
    <li aria-label={`スナップショット ${mark.id}`}>
      ［スナップショット］ {mark.takenAt ? <time>{formatClock(mark.takenAt)} </time> : null}
      <Link to={snapshotsUrl(mark.id)}>{mark.id}</Link>
    </li>
  );
}

/** ステップの並びの中の、コンポーネントを起動し直したマーク。これより後の、そのコンポーネントのステップは新しいプロセスのもの。 */
function RestartMarkItem({ mark }: { mark: RestartMarkRow }) {
  const reason = describeRestartReason(mark.reason);
  return (
    <li aria-label={`${mark.component} の起動し直し`}>
      ［起動し直し］ {mark.at ? <time>{formatClock(mark.at)} </time> : null}
      {mark.component} を起動し直しました{reason ? `（${reason}）` : ""}。ここから後の {mark.component}{" "}
      のステップは、新しいプロセスのものです
    </li>
  );
}

function MergeList({ view }: { view: TraceView }) {
  if (view.merges.length === 0) {
    return null;
  }
  return (
    <section aria-label="1回の処理にまとまったステップ">
      <h2>1回の処理にまとまったステップ</h2>
      <ul>
        {view.merges.map((m) => (
          <li key={m.group}>
            まとまり {m.group}: ステップ {formatOrders(m.rows)} の {m.rows.length} 件を、workqueue が1回で処理しました
            {m.key ? `（${formatKey(m.key)}）` : ""}
          </li>
        ))}
      </ul>
    </section>
  );
}

function RepetitionList({ view }: { view: TraceView }) {
  if (view.repetitions.length === 0) {
    return null;
  }
  return (
    <section aria-label="繰り返したステップ">
      <h2>繰り返したステップ</h2>
      <ul>
        {view.repetitions.map((r) => (
          <li key={`${r.component}/${r.probe}`}>
            {r.component} の {r.probe}: {r.rows.length} 回（ステップ {formatOrders(r.rows)}）
          </li>
        ))}
      </ul>
    </section>
  );
}

function UnmatchedList({ view }: { view: TraceView }) {
  // 関連付けは完了したときに決まるので、記録の途中は出さない。
  if (view.recording) {
    return null;
  }
  return (
    <section aria-label="関連付けられなかった処理">
      <h2>関連付けられなかった処理</h2>
      {view.unmatched.length === 0 ? (
        <p>ありません。</p>
      ) : (
        <ol style={{ listStyle: "none", padding: 0 }}>
          {view.unmatched.map((row) => (
            <StepItem key={row.step.id} row={row} />
          ))}
        </ol>
      )}
    </section>
  );
}
