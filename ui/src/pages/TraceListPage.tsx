import { Link, useSearchParams } from "react-router";
import type { TraceSummary } from "../gen/ui/v1/ui_pb";
import { kindParam, objectLabel, operationLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "./trace/traceView";
import { useTraceList } from "./trace/useTraceList";

/**
 * 保存したトレースの一覧。送信した時刻の新しいものから順に並べ、押すとそのトレースを開く。URL の kind
 * （例: ?kind=Deployment）で、送信したオブジェクトの種類を絞る。
 */
export function TraceListPage() {
  const [params] = useSearchParams();
  const kind = params.get(kindParam) ?? "";
  return (
    <section>
      <h1>トレースの一覧</h1>
      {kind ? (
        <p aria-label="絞り込み">
          種類が {kind} のトレースだけを出しています。<Link to={traceListUrl()}>すべて出す</Link>
        </p>
      ) : null}
      {/* 絞る種類を変えたら、一覧を取り直すあいだ前の一覧を出さない。 */}
      <TraceListView key={kind} kind={kind} />
    </section>
  );
}

function TraceListView({ kind }: { kind: string }) {
  const list = useTraceList(kind);
  switch (list.state) {
    case "loading":
      return <p>トレースを取得中</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.traces.length === 0) {
        return <p>保存したトレースはまだありません。データを送信すると、その処理のトレースが記録されます。</p>;
      }
      return (
        <ol aria-label="トレース">
          {list.traces.map((t) => (
            <TraceItem key={t.id} trace={t} />
          ))}
        </ol>
      );
  }
}

function TraceItem({ trace }: { trace: TraceSummary }) {
  const op = operationLabel(trace.object?.operation);
  return (
    <li>
      <Link to={encodeURIComponent(trace.id)}>{objectLabel(trace.object)}</Link>
      {op ? ` の${op}` : null}
      {" ・ "}
      <time>{formatDateTime(trace.startedAt)}</time>
      {" ・ "}
      {trace.stepCount} ステップ
      {" ・ "}
      <span aria-label="記録の状態">{trace.finished ? "完了" : "記録中"}</span>
    </li>
  );
}
