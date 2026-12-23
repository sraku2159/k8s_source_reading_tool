import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";

const pad = (n: number, width = 2) => String(n).padStart(width, "0");

/** 時刻の表示（手元の時間帯の HH:MM:SS.mmm）。近い時刻の前後が分かるよう、ミリ秒まで出す。 */
export function formatClock(time: Timestamp | undefined): string {
  if (!time) {
    return "";
  }
  const d = timestampDate(time);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

/** 日時の表示（手元の時間帯の YYYY-MM-DD HH:MM:SS）。 */
export function formatDateTime(time: Timestamp | undefined): string {
  if (!time) {
    return "";
  }
  const d = timestampDate(time);
  const date = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `${date} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}
