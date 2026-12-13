import { useState } from "react";
import { Link, useParams } from "react-router";
import type { CorrelationKey } from "../gen/trace/v1/trace_pb";
import { callFlow, describeFolded, shortFunction, toggleOpened, type FlowFrame } from "./trace/stepFlow";
import { buildStepView, describeBasis, type StepLinkView, type StepView } from "./trace/stepView";
import type { TraceState } from "./trace/traceState";
import { useTraceOutlet } from "./trace/traceOutlet";
import { describeStep, formatClock } from "./trace/traceView";

/**
 * トレースの1つのステップ。ほかのステップとの関連付けと、その根拠になった値の種類と値、ステップの中で呼ばれた
 * 関数の流れ（主要な関数を出し、標準ライブラリと vendor の関数は折りたたむ）を出す。トレースは親のトレースの
 * ページが読んだものを使う。
 */
export function StepPage() {
  const { stepId = "" } = useParams();
  const outlet = useTraceOutlet();
  return (
    <section aria-label="ステップ">
      <h2>ステップ {stepId}</h2>
      {/* 別のステップに移ったら、折りたたみの状態を新しくする。 */}
      <StepBody key={stepId} stepId={stepId} trace={outlet?.trace} />
    </section>
  );
}

function StepBody({ stepId, trace }: { stepId: string; trace: TraceState | undefined }) {
  // 取得中と取得の失敗は、親のトレースのページが出す。
  if (trace?.state !== "loaded") {
    return null;
  }
  const view = buildStepView(trace.trace, stepId);
  if (!view) {
    return <p>このトレースに、ステップ {stepId} はありません。</p>;
  }
  return (
    <>
      <StepSummary view={view} />
      <LinkSection view={view} />
      <FlowSection view={view} />
    </>
  );
}

function StepSummary({ view }: { view: StepView }) {
  const { step } = view;
  return (
    <>
      <p aria-label="ステップの概要">
        {view.order}. {step.time ? <time>{formatClock(step.time)} </time> : null}
        {step.component} {describeStep(step)}
        {step.goroutine > 0n ? ` ・ goroutine ${step.goroutine}` : null}
      </p>
      {step.keys.length > 0 ? (
        <div>
          このステップのキー
          <BasisList label="このステップのキー" basis={step.keys} />
        </div>
      ) : null}
    </>
  );
}

function LinkSection({ view }: { view: StepView }) {
  return (
    <section aria-label="関連付け">
      <h3>関連付け</h3>
      {view.recording ? (
        <p>関連付けは、記録が完了したときに決まります。</p>
      ) : view.links.length === 0 ? (
        <p>
          {view.uncorrelated
            ? "このステップは、ほかのステップと関連付けられませんでした。"
            : "ほかのステップとの関連付けはありません。"}
        </p>
      ) : (
        <ul>
          {view.links.map((link, i) => (
            <LinkItem key={i} link={link} />
          ))}
        </ul>
      )}
    </section>
  );
}

function LinkItem({ link }: { link: StepLinkView }) {
  const { other } = link;
  const side = link.direction === "from" ? "前のステップ" : "次のステップ";
  const name = `ステップ ${other.order ?? other.id}`;
  return (
    <li aria-label={`${side} ${name}`}>
      {side}: <Link to={`../steps/${encodeURIComponent(other.id)}`}>{name}</Link>
      {other.step ? ` ${other.step.component} ${describeStep(other.step)}` : "（トレースにないステップ）"}
      {link.rule ? `（ルール ${link.rule}）` : null}
      <BasisList label="根拠" basis={link.basis} />
    </li>
  );
}

function BasisList({ label, basis }: { label: string; basis: readonly CorrelationKey[] }) {
  return (
    <ul aria-label={label}>
      {basis.flatMap(describeBasis).map((part, i) => (
        <li key={i}>
          {part.label}: <code>{part.value}</code>
        </li>
      ))}
    </ul>
  );
}

function FlowSection({ view }: { view: StepView }) {
  const [opened, setOpened] = useState<ReadonlySet<number>>(new Set());
  const { step } = view;
  const blocks = callFlow(step.stack);
  return (
    <section aria-label="関数の流れ">
      <h3>関数の流れ</h3>
      {step.lost > 0n ? (
        <p>追跡の方式が捨てたイベントのステップには、スタックがありません。</p>
      ) : blocks.length === 0 ? (
        <p>スタックがありません。</p>
      ) : (
        <ol aria-label="呼び出し元から順の関数" style={{ listStyle: "none", padding: 0 }}>
          {blocks.map((block, i) => {
            if (block.kind === "main") {
              return <FrameItem key={i} flow={block.frame} />;
            }
            const open = opened.has(i);
            return (
              <li key={i}>
                <button type="button" aria-expanded={open} onClick={() => setOpened((o) => toggleOpened(o, i))}>
                  {open ? "▾" : "▸"} 標準ライブラリと vendor の関数 {block.frames.length} 個（
                  {describeFolded(block.frames)}）
                </button>
                {open ? (
                  <ol aria-label="折りたたんだ関数" style={{ listStyle: "none" }}>
                    {block.frames.map((flow) => (
                      <FrameItem key={flow.depth} flow={flow} />
                    ))}
                  </ol>
                ) : null}
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

function FrameItem({ flow }: { flow: FlowFrame }) {
  const { frame } = flow;
  return (
    <li>
      <code title={frame.function}>{shortFunction(frame.function) || "（分からない関数）"}</code>
      {frame.file ? ` ${frame.file}:${frame.line}` : null}
    </li>
  );
}
