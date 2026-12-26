import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";

/** スナップショット snapshotId の component のダンプの中を見るページの URL。 */
export function snapshotDumpUrl(snapshotId: string, component: string): string {
  return `/snapshots/${encodeURIComponent(snapshotId)}/${encodeURIComponent(component)}`;
}

/** ダンプの中を見る操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "ダンプを開けません。コンポーネントごとのコンテナを使って起動していないか、ダンプを置いたコンテナが動いていません",
  [Code.NotFound]: "スナップショットかダンプが見つかりません。すでに消えているかもしれません",
};

/** ダンプの中を見る操作 action（例: goroutine の一覧の取得）に失敗したときの文。 */
export function describeDumpError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}
