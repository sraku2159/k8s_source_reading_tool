import type { Duration } from "@bufbuild/protobuf/wkt";

/** Duration をミリ秒に直す。負の Duration（seconds と nanos がどちらも負）もそのまま負のミリ秒になる。 */
export function durationMs(d: Duration): number {
  return Number(d.seconds) * 1000 + d.nanos / 1e6;
}

/** ミリ秒を、1秒より短ければミリ秒（整数）、それ以上なら秒（小数2桁）の文にする（例: 85 ミリ秒、1.25 秒）。 */
export function formatMs(ms: number): string {
  return Math.abs(ms) < 1000 ? `${Math.round(ms)} ミリ秒` : `${(ms / 1000).toFixed(2)} 秒`;
}

/** Duration の表示（例: 120 ミリ秒、1.25 秒）。値がなければ「不明」。 */
export function formatDuration(d: Duration | undefined): string {
  if (!d) {
    return "不明";
  }
  return formatMs(durationMs(d));
}
