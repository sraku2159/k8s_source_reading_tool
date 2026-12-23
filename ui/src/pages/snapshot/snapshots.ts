import { Code } from "@connectrpc/connect";
import type { Snapshot } from "../../gen/ui/v1/ui_pb";
import { failureMessage, type FailureReasons } from "../../api/failure";

/** スナップショットのページの URL。id があれば、その行へのアンカー（#）を付ける。 */
export function snapshotsUrl(id?: string): string {
  return id ? `/snapshots#${snapshotAnchor(id)}` : "/snapshots";
}

/** スナップショットの一覧の行の HTML の id。 */
export function snapshotAnchor(id: string): string {
  return `snapshot-${id}`;
}

/** スナップショットのダンプの大きさの合計（見かけの大きさと、ディスクの使用）。 */
export function totalSize(s: Snapshot): { size: bigint; diskUsage: bigint } {
  return s.dumps.reduce((acc, d) => ({ size: acc.size + d.size, diskUsage: acc.diskUsage + d.diskUsage }), {
    size: 0n,
    diskUsage: 0n,
  });
}

/** 目録が残っていないスナップショット（Snapshot.recovered）に添える説明。ダンプがなければ、消してよいことを書く。 */
export function recoveredNote(s: Pick<Snapshot, "dumps">): string {
  return s.dumps.length > 0
    ? "取ったときの目録が残っていないので、コンテナに残っているダンプのファイルから一覧に戻しました。時刻はファイルのもので、止めた時間と PID は分かりません。残っているダンプは開けます。ほかのコンポーネントのダンプが欠けていても、ここでは分かりません。"
    : "ダンプのファイルがありません。取っている途中で終わったものとみられます。開けるものはないので、消しても困りません。";
}

/** 開けないダンプ（SnapshotDump.missing）の説明。 */
export const missingDumpNote = "ダンプのファイルか、そのときのバイナリがコンテナに見つからないので、開けません";

/** スナップショットの操作の誤りの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "コンポーネントごとのコンテナを使って起動していないか、動いているコンポーネントがありません。スナップショットは、コンポーネントごとのコンテナで起動したクラスタでだけ取れます",
  [Code.NotFound]: "スナップショットが見つかりません。すでに消えているかもしれません",
};

/** スナップショットの操作 action（例: スナップショットの取得）に失敗したときの文。 */
export function describeSnapshotError(action: string, err: unknown): string {
  return failureMessage(action, err, codeDescriptions);
}
