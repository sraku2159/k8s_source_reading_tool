import type { KeyboardEvent } from "react";
import "../breakpoint/breakpointMarks.css";
import type { BreakpointMark } from "../breakpoint/lineBreakpoints";
import "./gutterLines.css";

/** 上下の矢印キーで移る行の向き。 */
const arrowSteps: Readonly<Record<string, number>> = { ArrowUp: -1, ArrowDown: 1 };

/**
 * 行の並び（SourcePane）の、行 line の行番号の左。押すとブレークポイントを置くか外す。行が多いので、Tab で移れるのは1行だけ
 * （tabbable）にし、上下の矢印キーで前と後ろの行に移る。移った行は onFocusLine で返す。
 */
export function BreakpointGutter({
  line,
  mark,
  tabbable,
  onToggle,
  onFocusLine,
}: {
  line: number;
  mark: BreakpointMark | undefined;
  tabbable: boolean;
  onToggle: (line: number) => void;
  onFocusLine: (line: number) => void;
}) {
  const move = (event: KeyboardEvent<HTMLButtonElement>) => {
    const step = arrowSteps[event.key];
    if (step === undefined) {
      return;
    }
    event.preventDefault();
    event.currentTarget
      .closest("ol")
      ?.querySelector<HTMLButtonElement>(`[data-breakpoint-line="${line + step}"]`)
      ?.focus();
  };
  const working = mark?.kind === "working";
  return (
    <button
      type="button"
      className={`kaidoku-bp-gutter kaidoku-bp kaidoku-bp-${mark?.kind ?? "hint"}`}
      data-breakpoint-line={line}
      tabIndex={tabbable ? 0 : -1}
      aria-pressed={mark !== undefined && !working}
      aria-busy={working}
      aria-label={mark && !working ? `${line} 行目のブレークポイントを外す` : `${line} 行目にブレークポイントを置く`}
      title={mark ? `${mark.text}。${working ? "" : "押すと外します。"}` : "押すと、この行にブレークポイントを置きます"}
      onClick={() => onToggle(line)}
      onKeyDown={move}
      onFocus={() => onFocusLine(line)}
    />
  );
}
