import type { Trace } from "../../gen/ui/v1/ui_pb";
import { summaryRows } from "./overhead";

/**
 * トレースに入った追跡の重さのまとめ（#396）。差は「追跡したとき − 追跡しないとき」。2つの範囲は意味が違うので、
 * どちらの範囲かを書いて出す。重さを測ったトレースでなければ何も出さない。
 */
export function OverheadSummaryView({ trace }: { trace: Trace }) {
  if (!trace.overheadSummary) {
    return null;
  }
  return (
    <section aria-label="追跡の重さ">
      <h2>追跡の重さ</h2>
      <dl>
        {summaryRows(trace.overheadSummary, trace.result?.overhead).flatMap((row) => [
          <dt key={`${row.label}-label`}>{row.label}</dt>,
          <dd key={`${row.label}-value`}>{row.value}</dd>,
        ])}
      </dl>
      <p>
        中央値の95%範囲は、本当の差の中央値が95%の確からしさで入る範囲です。差の25%〜75%は、測った差の半分が入る
        範囲で、測るたびのばらつきを表します。
      </p>
    </section>
  );
}
