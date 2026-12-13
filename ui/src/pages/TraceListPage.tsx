import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import type { TraceSummary } from "../gen/ui/v1/ui_pb";
import { compareCount, comparePair, toggleSelection, traceCompareUrl } from "./trace/compareSelection";
import { kindParam, objectLabel, operationLabel, traceListUrl } from "./trace/traceList";
import { formatDateTime } from "./trace/traceView";
import { useTraceList } from "./trace/useTraceList";

/**
 * 保存したトレースの一覧。送信した時刻の新しいものから順に並べ、押すとそのトレースを開く。URL の kind
 * （例: ?kind=Deployment）で、送信したオブジェクトの種類を絞る。2つ選ぶと、並べて比べるページを開ける。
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
  const [selected, setSelected] = useState<string[]>([]);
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
        <>
          <ol aria-label="トレース">
            {list.traces.map((t) => (
              <TraceItem
                key={t.id}
                trace={t}
                selected={selected.includes(t.id)}
                selectable={selected.includes(t.id) || selected.length < compareCount}
                onToggle={() => setSelected((s) => toggleSelection(s, t.id))}
              />
            ))}
          </ol>
          <CompareLink pair={comparePair(selected, list.traces)} count={selected.length} />
        </>
      );
  }
}

/** 選んだ2つを比べるページへのリンク。2つ選ぶまでは、選び方と、いくつ選んだかを出す。 */
function CompareLink({ pair, count }: { pair: { a: string; b: string } | undefined; count: number }) {
  if (!pair) {
    return <p>{`比べるトレースを${compareCount}つ選ぶと、並べて比べられます（選択中: ${count}）。`}</p>;
  }
  return (
    <p>
      <Link to={traceCompareUrl(pair.a, pair.b)}>選んだ2つを比較する</Link>
    </p>
  );
}

interface TraceItemProps {
  trace: TraceSummary;
  selected: boolean;
  /** まだ選べるか（選んだものか、選んだ数が比べる数に満たないとき）。 */
  selectable: boolean;
  onToggle: () => void;
}

function TraceItem({ trace, selected, selectable, onToggle }: TraceItemProps) {
  const op = operationLabel(trace.object?.operation);
  const label = objectLabel(trace.object);
  return (
    <li>
      <input
        type="checkbox"
        aria-label={`比べる: ${label} ${formatDateTime(trace.startedAt)}`}
        checked={selected}
        disabled={!selectable}
        onChange={onToggle}
      />{" "}
      <Link to={encodeURIComponent(trace.id)}>{label}</Link>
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
