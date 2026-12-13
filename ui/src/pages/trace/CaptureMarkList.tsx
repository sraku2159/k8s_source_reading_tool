import { Link } from "react-router";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { captureUrl } from "../capture/captures";
import { formatPaused } from "../snapshot/snapshots";
import { shortFunction } from "./stepFlow";
import { describeSkipReason, groupSkips } from "./captureMarks";
import { formatClock, type TraceView } from "./traceView";

/**
 * 記録の途中に、詳しく記録する関数の入口で取ったスナップショットと、取らなかった入口。スナップショットは開いて
 * goroutine とスタックと値を見られ、同じ呼び出しを観測したステップがあれば、そのステップへも移れる。
 * どちらも記録が終わったときに決まるので、記録の途中と、どちらもないときは出さない。
 */
export function CaptureMarkList({ trace, view }: { trace: Trace; view: TraceView }) {
  const captures = trace.result?.captures ?? [];
  const skips = groupSkips(trace.result?.captureSkips ?? []);
  if (captures.length === 0 && skips.length === 0) {
    return null;
  }
  const orderOf = (stepId: string) => view.rows.find((r) => r.step.id === stepId)?.order;
  return (
    <section aria-label="関数の入口で取ったスナップショット">
      <h2>関数の入口で取ったスナップショット</h2>
      {captures.length > 0 ? (
        <ol style={{ listStyle: "none", padding: 0 }}>
          {captures.map((c) => {
            const order = c.step ? orderOf(c.step) : undefined;
            return (
              <li key={c.capture} aria-label={`関数の入口のスナップショット ${c.capture}`}>
                {c.at ? <time>{formatClock(c.at)} </time> : null}
                {c.component} の <code title={c.function}>{shortFunction(c.function)}</code>
                {" ・ goroutine "}
                {c.goroutine.toString()}
                {" ・ "}止めた時間 {formatPaused(c.paused)}{" "}
                <Link to={captureUrl(c.capture)} aria-label={`スナップショット ${c.capture} の goroutine を見る`}>
                  goroutine を見る
                </Link>
                {order !== undefined ? (
                  <>
                    {" ・ "}
                    <Link to={`steps/${encodeURIComponent(c.step)}`}>ステップ {order}</Link>
                  </>
                ) : null}
              </li>
            );
          })}
        </ol>
      ) : (
        <p>スナップショットは取っていません。</p>
      )}
      {skips.length > 0 ? (
        <>
          <p>関数が呼ばれたのに、スナップショットを取らなかった回数です。</p>
          <ul aria-label="スナップショットを取らなかった入口">
            {skips.map((s) => (
              <li key={`${s.component}\n${s.function}\n${s.reason}`}>
                {s.component} の <code title={s.function}>{shortFunction(s.function)}</code>: {s.count} 回。
                {describeSkipReason(s.reason)}
              </li>
            ))}
          </ul>
        </>
      ) : null}
    </section>
  );
}
