import { useState } from "react";
import type { Frame, FrameValues } from "../../gen/common/v1/common_pb";
import { FrameSource } from "../source/FrameSource";
import { shortFunction } from "../trace/stepFlow";
import { ValueList, type LoadValue } from "./ValueTree";

/** フレームの関数と位置の1行（関数は短い名前で、完全な名前は title に出す）。 */
export function FramePosition({ frame }: { frame: Frame | undefined }) {
  const name = shortFunction(frame?.function ?? "") || "（名前の分からない関数）";
  return (
    <>
      <code title={frame?.function}>{name}</code>
      {frame?.file ? ` ${frame.file}:${frame.line}` : null}
    </>
  );
}

/**
 * 止まったところやダンプの中の、1つの goroutine のスタック。frames は止まった関数から呼び出し元へ順に並び、
 * values は同じ順の各フレームの引数とローカル変数。値のあるフレームは、開いて値の木を出す。component を渡すと、
 * 各フレームからそのコンポーネントのソースコードを開ける。
 */
export function StackFrames({
  label,
  frames,
  values,
  load,
  component,
}: {
  label: string;
  frames: readonly Frame[];
  values: readonly FrameValues[];
  load?: LoadValue;
  component?: string;
}) {
  return (
    <ol aria-label={label}>
      {frames.map((frame, i) => (
        <FrameItem key={i} frame={frame} values={values[i]} load={load} component={component} />
      ))}
    </ol>
  );
}

function FrameItem({
  frame,
  values,
  load,
  component,
}: {
  frame: Frame;
  values: FrameValues | undefined;
  load?: LoadValue;
  component?: string;
}) {
  const [open, setOpen] = useState(false);
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  const hasValues = values !== undefined && values.args.length + values.locals.length > 0;
  return (
    <li>
      <FramePosition frame={frame} />
      <FrameSource component={component} name={name} file={frame.file} line={frame.line} />
      {hasValues ? (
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
              <ValueList label="引数" values={values.args} load={load} />
              <ValueList label="ローカル変数" values={values.locals} load={load} />
            </div>
          ) : null}
        </>
      ) : null}
    </li>
  );
}
