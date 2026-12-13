import { Link, useSearchParams } from "react-router";
import type { Trace } from "../gen/ui/v1/ui_pb";
import {
  compareTraces,
  differingGroups,
  statusLabel,
  type CompareGroup,
  type StepPair,
  type TraceComparison,
} from "./trace/compare";
import { compareIds } from "./trace/compareSelection";
import { objectLabel, operationLabel, traceListUrl } from "./trace/traceList";
import { describeStep, formatDateTime, type StepRow } from "./trace/traceView";
import { useTrace } from "./trace/useTrace";

/**
 * 2つのトレースを並べて比べる。URL の a と b（例: ?a=t1&b=t2）のトレースを、要件の「同じ形のトレース」の決まりで
 * 比べ、コンポーネントとステップの種類ごとの数と、違うステップを並べて出す。
 */
export function TraceComparePage() {
  const [params] = useSearchParams();
  const ids = compareIds(params);
  return (
    <section>
      <h1>トレースの比較</h1>
      {ids ? (
        // 比べるトレースが変わったら、状態を新しくする。
        <CompareBody key={`${ids.a}\n${ids.b}`} a={ids.a} b={ids.b} />
      ) : (
        <p>
          比べるトレースを2つ、<Link to={traceListUrl()}>トレースの一覧</Link>で選んでください。
        </p>
      )}
    </section>
  );
}

function CompareBody({ a, b }: { a: string; b: string }) {
  const ta = useTrace(a).trace;
  const tb = useTrace(b).trace;
  if (ta.state === "failed" || tb.state === "failed") {
    return (
      <>
        {ta.state === "failed" ? <p role="alert">トレース A: {ta.message}</p> : null}
        {tb.state === "failed" ? <p role="alert">トレース B: {tb.message}</p> : null}
      </>
    );
  }
  if (ta.state === "loading" || tb.state === "loading") {
    return <p>トレースを取得中</p>;
  }
  return <CompareContent a={ta.trace} b={tb.trace} comparison={compareTraces(ta.trace, tb.trace)} />;
}

function CompareContent({ a, b, comparison }: { a: Trace; b: Trace; comparison: TraceComparison }) {
  const differing = differingGroups(comparison);
  const recording = a.result === undefined || b.result === undefined;
  const { excluded } = comparison;
  return (
    <>
      <Headers a={a} b={b} />
      <p aria-label="比べた結果">
        {comparison.same
          ? "ステップの種類ごとの数がすべて同じです。"
          : `数が違うステップの種類が ${differing.length} 個あります。`}
      </p>
      {recording ? <p>記録中のトレースがあります。ステップが加わると、比べた結果も変わります。</p> : null}
      <p>
        ID、時刻、ステップの順序は比べず、コンポーネントとステップの種類ごとの数を比べます。controller の sync
        の繰り返しと workqueue の中の処理は、1回以上あるかだけを比べます。
        {excluded.a + excluded.b > 0
          ? `関係しない処理、関連付けられなかった処理と、取りこぼしたイベント（A ${excluded.a} 件、B ${excluded.b} 件）は比べません。`
          : null}
      </p>
      <CountTable comparison={comparison} />
      {differing.length > 0 ? (
        <section aria-label="違うステップ">
          <h2>違うステップ</h2>
          {differing.map((g) => (
            <GroupPairs key={`${g.component}\n${g.kind}`} group={g} a={a.id} b={b.id} />
          ))}
        </section>
      ) : null}
      <details>
        <summary>すべてのステップを種類ごとに並べる</summary>
        {comparison.groups.map((g) => (
          <GroupPairs key={`${g.component}\n${g.kind}`} group={g} a={a.id} b={b.id} />
        ))}
      </details>
    </>
  );
}

function Headers({ a, b }: { a: Trace; b: Trace }) {
  const sides = [
    { label: "A", trace: a },
    { label: "B", trace: b },
  ];
  return (
    <table aria-label="比べたトレース">
      <tbody>
        {sides.map(({ label, trace }) => {
          const op = operationLabel(trace.header?.object?.operation);
          return (
            <tr key={label}>
              <th scope="row">{label}</th>
              <td>
                <Link to={`/traces/${encodeURIComponent(trace.id)}`}>{trace.id}</Link>
              </td>
              <td>
                {objectLabel(trace.header?.object)}
                {op ? ` の${op}` : null}
              </td>
              <td>
                <time>{formatDateTime(trace.header?.startedAt)}</time>
              </td>
              <td>{trace.result ? "完了" : "記録中"}</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

/** 違いのある行の背景。 */
const differs = { background: "#fef3c7" };

function CountTable({ comparison }: { comparison: TraceComparison }) {
  if (comparison.groups.length === 0) {
    return <p>比べるステップがありません。</p>;
  }
  return (
    <table aria-label="ステップの種類ごとの数">
      <thead>
        <tr>
          <th scope="col">コンポーネント</th>
          <th scope="col">ステップの種類</th>
          <th scope="col">A</th>
          <th scope="col">B</th>
          <th scope="col">比べた結果</th>
        </tr>
      </thead>
      <tbody>
        {comparison.groups.map((g) => (
          <tr key={`${g.component}\n${g.kind}`} style={g.status === "same" ? undefined : differs}>
            <td>{g.component}</td>
            <td>
              {g.kind || "（種類なし）"}
              {g.atLeastOnce ? "（1回以上あるかだけを比べる）" : null}
            </td>
            <td>{g.a.length}</td>
            <td>{g.b.length}</td>
            <td>{statusLabel(g.status)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** 1つの種類の A と B のステップを、組にして横に並べる。片方にしかない違いのステップの行を目立たせる。 */
function GroupPairs({ group, a, b }: { group: CompareGroup; a: string; b: string }) {
  const title = `${group.component} ${group.kind || "（種類なし）"}`;
  return (
    <table aria-label={title}>
      <caption>
        {title}: A {group.a.length} 件、B {group.b.length} 件（{statusLabel(group.status)}）
      </caption>
      <thead>
        <tr>
          <th scope="col">A</th>
          <th scope="col">B</th>
        </tr>
      </thead>
      <tbody>
        {group.pairs.map((p) => (
          <tr key={pairKey(p)} style={p.differs ? differs : undefined}>
            <StepCell traceId={a} row={p.a} />
            <StepCell traceId={b} row={p.b} />
          </tr>
        ))}
      </tbody>
    </table>
  );
}

const pairKey = (p: StepPair) => `${p.a?.step.id ?? ""}\n${p.b?.step.id ?? ""}`;

function StepCell({ traceId, row }: { traceId: string; row: StepRow | undefined }) {
  if (!row) {
    return <td>—</td>;
  }
  return (
    <td>
      <Link to={`/traces/${encodeURIComponent(traceId)}/steps/${encodeURIComponent(row.step.id)}`}>
        {row.order}. {describeStep(row.step)}
      </Link>
    </td>
  );
}
