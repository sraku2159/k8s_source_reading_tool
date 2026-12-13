import type { Duration } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { codeName } from "../submit/submit";

/** スナップショットのページの URL。id があれば、その行への印（#）を付ける。 */
export function snapshotsUrl(id?: string): string {
  return id ? `/snapshots#${snapshotAnchor(id)}` : "/snapshots";
}

/** スナップショットの一覧の行の HTML の id。 */
export function snapshotAnchor(id: string): string {
  return `snapshot-${id}`;
}

const units = ["バイト", "KiB", "MiB", "GiB", "TiB"] as const;

/** バイト数の表示（例: 1536 は 1.5 KiB）。1024 未満はそのまま、それ以上は小数1桁まで。 */
export function formatBytes(bytes: bigint): string {
  let value = Number(bytes);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${value} ${units[0]}` : `${value.toFixed(1)} ${units[unit]}`;
}

/** 止めた時間の表示。1秒未満はミリ秒、それ以上は秒を小数2桁まで（例: 120 ミリ秒、1.25 秒）。 */
export function formatPaused(d: Duration | undefined): string {
  if (!d) {
    return "不明";
  }
  const ms = Number(d.seconds) * 1000 + d.nanos / 1e6;
  return ms < 1000 ? `${Math.round(ms)} ミリ秒` : `${(ms / 1000).toFixed(2)} 秒`;
}

/** スナップショットのダンプの大きさの合計（見かけの大きさと、ディスクの使用）。 */
export function totalSize(s: Snapshot): { size: bigint; diskUsage: bigint } {
  return s.dumps.reduce((acc, d) => ({ size: acc.size + d.size, diskUsage: acc.diskUsage + d.diskUsage }), {
    size: 0n,
    diskUsage: 0n,
  });
}

/** スナップショットの操作の誤りの種類ごとの説明。 */
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.FailedPrecondition]:
    "コンポーネントの箱を使って起動していないか、動いているコンポーネントがありません。スナップショットは箱で起動したクラスタでだけ取れます",
  [Code.NotFound]: "スナップショットが見つかりません。すでに消えているかもしれません",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** スナップショットの操作 action（例: スナップショットの取得）に失敗したときの文。 */
export function describeSnapshotError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}
