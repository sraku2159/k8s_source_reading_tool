import { useState } from "react";
import { Link, useParams } from "react-router";
import type { FrameValues, Value } from "../gen/common/v1/common_pb";
import type { CorrelationKey } from "../gen/trace/v1/trace_pb";
import { callFlow, describeFolded, shortFunction, toggleOpened, type FlowFrame } from "./trace/stepFlow";
import {
  describeValueText,
  describeValueType,
  frameValuesAt,
  hasChildren,
  hasUnreadContent,
  stackIndex,
  type StepValuesState,
} from "./trace/stepValues";
import { buildStepView, describeBasis, type StepLinkView, type StepView } from "./trace/stepView";
import type { TraceState } from "./trace/traceState";
import { useTraceOutlet } from "./trace/traceOutlet";
import { describeStep, formatClock } from "./trace/traceView";
import { useStepValues } from "./trace/useStepValues";

/**
 * トレースの1つのステップ。ほかのステップとの関連付けと、その根拠になった値の種類と値、ステップの中で呼ばれた
 * 関数の流れ（主要な関数を出し、標準ライブラリと vendor の関数は折りたたむ）と、各フレームの引数とローカル変数を出す。
 * トレースは親のトレースのページが読んだものを使い、値はステップごとに GetStepValues で読む。
 */
export function StepPage() {
  const { traceId = "", stepId = "" } = useParams();
  const outlet = useTraceOutlet();
  return (
    <section aria-label="ステップ">
      <h2>ステップ {stepId}</h2>
      {/* 別のステップに移ったら、折りたたみの状態を新しくする。 */}
      <StepBody key={stepId} traceId={traceId} stepId={stepId} trace={outlet?.trace} />
    </section>
  );
}

interface StepBodyProps {
  traceId: string;
  stepId: string;
  trace: TraceState | undefined;
}

function StepBody({ traceId, stepId, trace }: StepBodyProps) {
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
      <FlowSection view={view} traceId={traceId} />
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

function FlowSection({ view, traceId }: { view: StepView; traceId: string }) {
  const [opened, setOpened] = useState<ReadonlySet<number>>(new Set());
  const { step } = view;
  const blocks = callFlow(step.stack);
  const values = useStepValues(traceId, step.id, view.recording);
  // フレームの値。値のないフレームと、まだ読めていないときは undefined。
  const valuesOf = (flow: FlowFrame) =>
    values.state === "loaded" ? frameValuesAt(values.values, stackIndex(flow.depth, step.stack.length)) : undefined;
  return (
    <section aria-label="関数の流れ">
      <h3>関数の流れ</h3>
      {step.lost > 0n || blocks.length === 0 ? null : <ValuesNote values={values} />}
      {step.lost > 0n ? (
        <p>追跡の方式が捨てたイベントのステップには、スタックがありません。</p>
      ) : blocks.length === 0 ? (
        <p>スタックがありません。</p>
      ) : (
        <ol aria-label="呼び出し元から順の関数" style={{ listStyle: "none", padding: 0 }}>
          {blocks.map((block, i) => {
            if (block.kind === "main") {
              return <FrameItem key={i} flow={block.frame} values={valuesOf(block.frame)} />;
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
                      <FrameItem key={flow.depth} flow={flow} values={valuesOf(flow)} />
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

/** 値の読み込みの状態の一言。読めたときは、値のあるフレームに「引数とローカル変数」の切り替えを出すので何も出さない。 */
function ValuesNote({ values }: { values: StepValuesState }) {
  switch (values.state) {
    case "loading":
      return <p>引数とローカル変数を読んでいます。</p>;
    case "recording":
      return <p>引数とローカル変数は、記録が完了してから見られます。</p>;
    case "none":
      return <p>このステップには、引数とローカル変数が記録されていません。</p>;
    case "failed":
      return <p role="alert">{values.message}</p>;
    case "loaded":
      return null;
  }
}

function FrameItem({ flow, values }: { flow: FlowFrame; values: FrameValues | undefined }) {
  const [open, setOpen] = useState(false);
  const { frame } = flow;
  const name = shortFunction(frame.function) || "（分からない関数）";
  return (
    <li>
      <code title={frame.function}>{name}</code>
      {frame.file ? ` ${frame.file}:${frame.line}` : null}
      {values ? (
        <>
          {" "}
          <button
            type="button"
            aria-expanded={open}
            aria-label={`${name} の引数とローカル変数`}
            onClick={() => setOpen((o) => !o)}
          >
            {open ? "▾" : "▸"} 引数とローカル変数
          </button>
          {open ? (
            <div>
              <ValueList label="引数" values={values.args} />
              <ValueList label="ローカル変数" values={values.locals} />
            </div>
          ) : null}
        </>
      ) : null}
    </li>
  );
}

function ValueList({ label, values }: { label: string; values: readonly Value[] }) {
  if (values.length === 0) {
    return null;
  }
  return (
    <div>
      {label}
      <ul aria-label={label} style={{ listStyle: "none" }}>
        {values.map((value, i) => (
          <ValueItem key={i} value={value} />
        ))}
      </ul>
    </div>
  );
}

/** 値の木の1つ。子の値（構造体のフィールド、ポインタの先など）があれば、開いて出す。 */
function ValueItem({ value }: { value: Value }) {
  const [open, setOpen] = useState(false);
  const type = describeValueType(value);
  const text = describeValueText(value);
  const line = (
    <>
      <code>{value.name || "（名前なし）"}</code>
      {type ? (
        <>
          {" "}
          <code>{type}</code>
        </>
      ) : null}
      {text ? (
        <>
          {" "}
          = <code>{text}</code>
        </>
      ) : null}
      {hasUnreadContent(value) ? "（中身はまだ読んでいません）" : null}
    </>
  );
  if (!hasChildren(value)) {
    return <li aria-label={value.name}>{line}</li>;
  }
  return (
    <li aria-label={value.name}>
      <button type="button" aria-expanded={open} aria-label={`${value.name} を開く`} onClick={() => setOpen((o) => !o)}>
        {open ? "▾" : "▸"}
      </button>{" "}
      {line}
      {open ? (
        <ul aria-label={`${value.name} の中身`} style={{ listStyle: "none" }}>
          {value.children.map((child, i) => (
            <ValueItem key={i} value={child} />
          ))}
        </ul>
      ) : null}
    </li>
  );
}
