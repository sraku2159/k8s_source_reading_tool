import { Code } from "@connectrpc/connect";
import { durationFromMs, type Duration } from "@bufbuild/protobuf/wkt";
import { durationMs } from "../../api/duration";
import { failureNotice, type FailureNotice } from "../../api/failure";
import {
  TraceRetentionSource,
  type PreviewTraceRetentionResponse,
  type SetTraceRetentionResponse,
  type TraceRetentionSetting,
} from "../../gen/ui/v1/settings_pb";
import type { Parsed } from "../../ui/useParsedForm";
import { describeKeepingTime } from "../trace/retention";

const dayMs = 24 * 60 * 60 * 1000;

/** 日数を Duration にする。 */
export const daysToDuration = (days: number): Duration => durationFromMs(days * dayMs);

/** 保存できる日数の範囲（両端を含む）。バックエンドが返さなければ、下は1日、上はなし。 */
export function dayRange(setting: TraceRetentionSetting): { min: number; max: number } {
  return {
    min: setting.min ? Math.ceil(durationMs(setting.min) / dayMs) : 1,
    max: setting.max ? Math.floor(durationMs(setting.max) / dayMs) : Number.MAX_SAFE_INTEGER,
  };
}

/** 打った日数を読む。整数で、範囲の中でなければ、エラーの文を返す。 */
export function parseDays(text: string, { min, max }: { min: number; max: number }): Parsed<number> {
  const days = /^\d+$/.test(text.trim()) ? Number(text) : Number.NaN;
  return days >= min && days <= max
    ? { ok: true, value: days }
    : { ok: false, message: `${min} から ${max} までの整数で入れてください` };
}

const keepingTime = (after: Duration | undefined) => (after ? describeKeepingTime(after) : "不明");

/** いま使っている時間と、どこの値か（例: 7日（デフォルト））。 */
export function describeCurrent(setting: TraceRetentionSetting): string {
  const after = keepingTime(setting.after);
  switch (setting.source) {
    case TraceRetentionSource.DEFAULT:
      return `${after}（デフォルト）`;
    case TraceRetentionSource.SAVED:
      return `${after}（この画面で保存した値）`;
    case TraceRetentionSource.OPTION:
      return `${after}（起動オプション -trace-retention の値）`;
    case TraceRetentionSource.UNREADABLE:
      return `${after}（保存した値を読めないので、いちばん長い時間で残しています）`;
    case TraceRetentionSource.UNSPECIFIED:
      return after;
  }
}

/** 変えると何が起きるかの文。消えるトレースの一覧は別に出す。 */
export function describePreview(preview: PreviewTraceRetentionResponse): string[] {
  const after = keepingTime(preview.after);
  if (preview.unreadable.length > 0) {
    return [
      `${after}に変えても、いまは何も消えません。読めないトレースかゴールがあり、どれを残すかを確かめられないためです。`,
      `読めないものがなくなると、使わなくなってから${after}たったトレースが、次に記録を終えたときか、ツールを起動したときに消えます。`,
    ];
  }
  return [
    preview.expired.length === 0
      ? `${after}に変えても、いま消えるトレースはありません。`
      : `${after}に変えると、下の ${preview.expired.length} 件のトレースがすぐに消えます。元に戻せません。残したいものは先にゴールに結んでください。`,
    ...(preview.pendingCount > 0
      ? [`ほかに ${preview.pendingCount} 件は、使わなくなってから${after}たつと消えます。`]
      : []),
    ...(preview.linkedCount > 0 ? [`${preview.linkedCount} 件は、ゴールに結んであるので消えません。`] : []),
  ];
}

/** 変えるボタンの名前。消えるものがあれば、件数を入れる。 */
export function changeLabel(preview: PreviewTraceRetentionResponse): string {
  const after = keepingTime(preview.after);
  const count = preview.expired.length;
  return count === 0 ? `${after}に変える` : `${after}に変えて ${count} 件を消す`;
}

/** 変えたあとの通知。 */
export function describeChanged(after: Duration | undefined, res: SetTraceRetentionResponse): string {
  const deleted = res.deletedTraceIds.length;
  return [
    `トレースを残す日数を ${keepingTime(after)}に変えました。`,
    ...(deleted > 0 ? [`${deleted} 件のトレースを消しました。`] : []),
    ...(res.failed.length > 0
      ? [
          `${res.failed.length} 件は消せずに残っています。次に記録を終えたときか、ツールを起動したときに、もう一度消します。`,
        ]
      : []),
  ].join("");
}

/** 変えられなかったときの通知。 */
export function describeChangeError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, {
    [Code.Aborted]:
      "確かめたあとで、ほかのトレースも消えるようになりました。何も変えていません。もう一度確かめてください",
    [Code.InvalidArgument]: "保存できない日数です。何も変えていません",
    [Code.FailedPrecondition]: "起動オプションで決まっているので、画面からは変えられません",
  });
}
