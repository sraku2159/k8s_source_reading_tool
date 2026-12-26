import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import type { LogLine } from "../../gen/ui/v1/ui_pb";
import { matchesQuery } from "./textQuery";
import { seeOriginal, type FailureNotice } from "../../api/failure";

/** ログの種類（api/ui/v1 の WatchLogsRequest.kind）。 */
export type LogKind = "build" | "run";

/** URL の kind の値からログの種類を決める。build のほかは、デフォルトの run にする。 */
export function parseLogKind(value: string | null): LogKind {
  return value === "build" ? "build" : "run";
}

/** ページに残すログの行の数。超えた分は古い行から捨てる（多すぎると表示が重くなるため）。 */
export const maxLogLines = 5000;

/**
 * ログのストリームを読めなかったこと。reason は理由（failureReason。分からなければ undefined）、detail は元のエラーの文、retrying は、
 * つなぎ直すかどうか。
 */
export interface LogStreamError {
  code: Code;
  reason: string | undefined;
  detail: string;
  retrying: boolean;
}

/** ログのストリームで起きたこと。 */
export type LogStreamEvent =
  /** ストリームを開いた。開き直したときは、サーバーがそれまでのログを最初から送り直す。 */
  | { type: "opened" }
  /** 応答が届いた。lines が空なら、つないだままにするための通知。 */
  | { type: "received"; lines: readonly LogLine[] }
  | { type: "failed"; error: LogStreamError };

/** ページに出すログ。dropped は、maxLogLines を超えたために捨てた古い行の数。 */
export interface LogsState {
  /** ストリームを一度でも開いたか（開くまでは「取得中」と出す）。 */
  opened: boolean;
  /**
   * 開き直したあと、まだ何も届いていないか。届いた最初の行で、それまでの行を置き換える。最初の応答のあとに
   * 行のない応答が届いたら、ログは空なので、それまでの行を消す（開き直した直後に表示が消えて、すぐに戻る
   * ことを避けるため、開いた時点では消さない）。
   */
  replacing: boolean;
  lines: readonly LogLine[];
  dropped: number;
  error?: LogStreamError;
}

export const initialLogs: LogsState = { opened: false, replacing: false, lines: [], dropped: 0 };

/** lines の後ろに incoming を足し、新しい max 行だけを残す。dropped は捨てた行の数を足したもの。 */
export function appendCapped(
  lines: readonly LogLine[],
  dropped: number,
  incoming: readonly LogLine[],
  max: number = maxLogLines,
): { lines: readonly LogLine[]; dropped: number } {
  const all = [...lines, ...incoming];
  const over = Math.max(0, all.length - max);
  return { lines: over > 0 ? all.slice(over) : all, dropped: dropped + over };
}

/** ログのストリームで起きたことを、ページに出すログに反映する。 */
export function logsReducer(state: LogsState, event: LogStreamEvent): LogsState {
  switch (event.type) {
    case "opened":
      return { ...state, opened: true, replacing: true, error: undefined };
    case "received": {
      if (event.lines.length === 0) {
        return state.replacing ? { ...state, replacing: false, lines: [], dropped: 0 } : state;
      }
      const base = state.replacing ? { lines: [], dropped: 0 } : state;
      return { ...state, ...appendCapped(base.lines, base.dropped, event.lines), replacing: false };
    }
    case "failed":
      return { ...state, error: event.error };
  }
}

/** lines のうち、since より前に書かれた行を除く。since がなければすべて返し、時刻のない行は残す。 */
export function linesSince(lines: readonly LogLine[], since: Timestamp | undefined): readonly LogLine[] {
  if (since === undefined) {
    return lines;
  }
  const from = timestampNanos(since);
  return lines.filter(({ time }) => time === undefined || timestampNanos(time) >= from);
}

/** 1970年からのナノ秒。 */
function timestampNanos({ seconds, nanos }: Timestamp): bigint {
  return seconds * 1_000_000_000n + BigInt(nanos);
}

/** 絞り込んだログの1行。index は、絞り込む前の行の並びでの位置（表示の key に使う）。 */
export interface ShownLogLine {
  line: LogLine;
  index: number;
}

/** 文に query を含む行だけを、並びを保って返す（大文字と小文字は区別しない）。query が空なら、すべての行を返す。 */
export function filterLogLines(lines: readonly LogLine[], query: string): ShownLogLine[] {
  return lines.map((line, index) => ({ line, index })).filter(({ line }) => matchesQuery(query, [line.text]));
}

/** ログの時刻を、ブラウザの地域の時刻で HH:MM:SS にする。 */
export function formatLogTime(time: Timestamp | undefined): string {
  if (!time) {
    return "";
  }
  const d = timestampDate(time);
  return [d.getHours(), d.getMinutes(), d.getSeconds()].map((n) => String(n).padStart(2, "0")).join(":");
}

/** ログを読めなかったときの通知。 */
export function describeLogError(component: string, error: LogStreamError): FailureNotice {
  if (error.code === Code.NotFound) {
    return { text: `${component} は定義にないコンポーネントです。`, detail: error.detail };
  }
  const text = error.retrying
    ? `ログのストリームが切れました。${error.reason === undefined ? "" : `${error.reason}。`}つなぎ直しています。`
    : `ログを読めませんでした。${error.reason ?? seeOriginal}。`;
  return { text, detail: error.detail };
}
