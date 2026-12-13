import type { Duration } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import { durationMs, formatMs } from "../../api/duration";
import { failureMessage, type FailureReasons } from "../../api/failure";
import {
  OverheadMeasurementState,
  type GetOverheadMeasurementResponse,
  type OverheadSummary,
} from "../../gen/ui/v1/ui_pb";
import type { Overhead } from "../../gen/trace/v1/trace_pb";

/** 追跡するときとしないときに、それぞれ送る回数のデフォルトと上限（MeasureOverheadRequest.runs）。 */
export const defaultRuns = 15;
export const maxRuns = 100;

/**
 * オーバーヘッドの測定の状態。unknown は、まだ読んでいないか、読めなかったこと。
 * 失敗のとき traceId は、記録を始める前に失敗したなら空。
 */
export type MeasurementStatus =
  | { state: "unknown"; message?: string }
  | { state: "idle" }
  | { state: "running"; name: string; runs: number }
  | { state: "succeeded"; name: string; runs: number; traceId: string }
  | { state: "failed"; name: string; runs: number; traceId: string; error: string };

/** GetOverheadMeasurement の応答を、測定の状態に直す。状態を持たない応答（古いバックエンド）は、測っていないとみなす。 */
export function toMeasurementStatus(res: GetOverheadMeasurementResponse): MeasurementStatus {
  const { name, runs, traceId } = res;
  switch (res.state) {
    case OverheadMeasurementState.RUNNING:
      return { state: "running", name, runs };
    case OverheadMeasurementState.SUCCEEDED:
      return { state: "succeeded", name, runs, traceId };
    case OverheadMeasurementState.FAILED:
      return { state: "failed", name, runs, traceId, error: res.error };
    case OverheadMeasurementState.IDLE:
    case OverheadMeasurementState.UNSPECIFIED:
      return { state: "idle" };
  }
}

/** 入力した送る回数を読む。1 から maxRuns の整数でなければ undefined。 */
export function parseRuns(text: string): number | undefined {
  if (!/^\d+$/.test(text.trim())) {
    return undefined;
  }
  const n = Number(text.trim());
  return n >= 1 && n <= maxRuns ? n : undefined;
}

/** MeasureOverhead の誤りの種類ごとの理由（ui.proto の MeasureOverhead）。 */
const startReasons: FailureReasons = {
  [Code.InvalidArgument]: `マニフェストが読めないか、送る回数が 1〜${maxRuns} ではありません`,
  [Code.AlreadyExists]: "オーバーヘッドを測っている途中か、記録の途中です。終わってから試してください",
  [Code.FailedPrecondition]: "オーバーヘッドを測る準備ができていません。クラスタを起動してから試してください",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** オーバーヘッドの測定を始められなかったときの文。 */
export function describeStartFailure(err: unknown): string {
  return failureMessage("オーバーヘッドの測定の開始", err, startReasons);
}

/** 測定の状態を読めなかったときの文。 */
export function describeReadFailure(err: unknown): string {
  return failureMessage("オーバーヘッドの測定の状態の取得", err, {
    [Code.Unavailable]: "バックエンドにつながりません",
  });
}

/** 差（追跡したとき − 追跡しないとき）の表示。増えたときは + を付ける（例: +120 ミリ秒）。 */
export function formatGap(d: Duration | undefined): string {
  if (!d) {
    return "不明";
  }
  const ms = durationMs(d);
  return ms > 0 ? `+${formatMs(ms)}` : formatMs(ms);
}

/** 時間の表示（差でないもの）。 */
export function formatTime(d: Duration | undefined): string {
  return d ? formatMs(durationMs(d)) : "不明";
}

/** トレースのオーバーヘッドのまとめの1行。label が何の値か、value がその表示。 */
export interface SummaryRow {
  label: string;
  value: string;
}

/**
 * オーバーヘッドのまとめの行。2つの範囲は意味が違うので、どちらの範囲かを書いて分ける（ui.proto の OverheadSummary）。
 * 中央値の信頼区間は、送った回数が6回より少ないと出せないので、そう書く。
 */
export function summaryRows(summary: OverheadSummary, overhead: Overhead | undefined): SummaryRow[] {
  const pairs = overhead?.runs.length ?? 0;
  return [
    { label: "送った回数", value: `それぞれ ${pairs} 回` },
    { label: "時間の差の中央値", value: formatGap(summary.median) },
    {
      label: "差の中央値の95%信頼区間",
      value: summary.hasMedianRange
        ? `${formatGap(summary.medianLow)} 〜 ${formatGap(summary.medianHigh)}`
        : "送った回数が6回より少ないので出せません",
    },
    { label: "差の四分位範囲（25%〜75%）", value: `${formatGap(summary.q1)} 〜 ${formatGap(summary.q3)}` },
    { label: "追跡したときの時間の中央値", value: formatTime(overhead?.withTracing) },
    { label: "追跡しないときの時間の中央値", value: formatTime(overhead?.withoutTracing) },
  ];
}
