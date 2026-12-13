import { Code } from "@connectrpc/connect";
import { failureMessage, type FailureReasons } from "../../api/failure";

/** 関数の入口で取ったスナップショット id を開くページの URL。 */
export function captureUrl(id: string): string {
  return `/snapshots/captures/${encodeURIComponent(id)}`;
}

/** スナップショットの一覧のページの、関数の入口で取ったスナップショット id の行への URL。 */
export function captureListUrl(id: string): string {
  return `/snapshots#${captureAnchor(id)}`;
}

/** 関数の入口で取ったスナップショットの一覧の行の HTML の id。 */
export function captureAnchor(id: string): string {
  return `capture-${id}`;
}

/** 関数の入口で取ったスナップショットの操作の誤りの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]:
    "スナップショットを開けません。コンポーネントごとのコンテナを使って起動していないか、スナップショットを置いたコンテナが動いていません",
  [Code.NotFound]: "スナップショットが見つかりません。すでに消えているかもしれません",
};

/** 関数の入口で取ったスナップショットの操作 action（例: スタックの取得）に失敗したときの文。 */
export function describeCaptureError(action: string, err: unknown): string {
  return failureMessage(action, err, codeDescriptions);
}
