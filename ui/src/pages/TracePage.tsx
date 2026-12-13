import { Link, Outlet, useParams } from "react-router";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { objectLabel, operationLabel } from "./trace/traceList";
import {
  buildTraceView,
  describeStep,
  formatClock,
  formatDateTime,
  formatKey,
  formatOrders,
  type StepRow,
  type TraceView,
} from "./trace/traceView";
import type { TraceOutlet } from "./trace/traceOutlet";
import { useTrace } from "./trace/useTrace";

/**
 * 1つのトレース。コンポーネントをまたいだ処理のステップを記録した順に並べ、workqueue で1回の処理にまとまった
 * ステップと、繰り返したステップの回数を示し、最後に関連付けられなかった処理を出す。記録の途中は、加わった
 * ステップを足していく。子のページ（ステップ）も表示し、読んだトレースを子のページに渡す（TraceOutlet）。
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
  return (
    <>
      <TraceSummary trace={trace} reload={reload} />
      <Outlet context={{ trace } satisfies TraceOutlet} />
    </>
  );
}

function TraceSummary({ trace, reload }: ReturnType<typeof useTrace>) {
  switch (trace.state) {
    case "loading":
      return <p>トレースを取得中</p>;
    case "failed":
      return <p role="alert">{trace.message}</p>;
    case "loaded":
      return (
        <>
          {trace.reloadError ? <p role="alert">{trace.reloadError}</p> : null}
          <TraceContent trace={trace.trace} view={buildTraceView(trace.trace)} reload={reload} />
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
              取り直す
            </button>
          </>
        ) : (
          <span aria-label="記録の状態">完了 {formatDateTime(trace.result?.finishedAt)}</span>
        )}
      </p>
      {view.rows.length === 0 ? (
        <p>まだステップがありません。</p>
      ) : (
        <ol aria-label="ステップ" style={{ listStyle: "none", padding: 0 }}>
          {view.rows.map((row) => (
            <StepItem key={row.step.id} row={row} />
          ))}
        </ol>
      )}
      <MergeList view={view} />
      <RepetitionList view={view} />
      <UnmatchedList view={view} />
    </>
  );
}

function StepItem({ row }: { row: StepRow }) {
  const { step, merge, repetition } = row;
  return (
    <li aria-label={`ステップ ${row.order}`}>
      {row.order}. {step.time ? <time>{formatClock(step.time)} </time> : null}
      <Link to={`steps/${encodeURIComponent(step.id)}`}>{step.component}</Link> {describeStep(step)}
      {merge ? (
        <span aria-label="まとまり">
          {" "}
          ［まとまり {merge.group}: {merge.size} 件を1回の処理に］
        </span>
      ) : null}
      {repetition ? (
        <span aria-label="繰り返し">
          {" "}
          ［繰り返し {repetition.nth}/{repetition.count} 回目］
        </span>
      ) : null}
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
            まとまり {m.group}: ステップ {formatOrders(m.rows)} の {m.rows.length} 件が、workqueue
            で1回の処理にまとまりました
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
