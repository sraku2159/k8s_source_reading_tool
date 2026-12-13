import { Code, ConnectError } from "@connectrpc/connect";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import { codeName } from "../submit/submit";

/** スナップショット snapshotId の component のダンプの中を見るページの URL。 */
export function snapshotDumpUrl(snapshotId: string, component: string): string {
  return `/snapshots/${encodeURIComponent(snapshotId)}/${encodeURIComponent(component)}`;
}

/** 一度に並べる goroutine の数の上限。kube-apiserver は数千の goroutine を持つことがあるので、超えた分は絞り込んでもらう。 */
export const goroutineLimit = 200;

/**
 * goroutine を query で絞り込む。query が空なら全部。いまいる関数、そのファイル、goroutine を始めた関数、ID の
 * どれかに query を含むもの（大文字と小文字は区別しない）を、元の順のまま返す。
 */
export function filterGoroutines(goroutines: readonly SnapshotGoroutine[], query: string): SnapshotGoroutine[] {
  const q = query.trim().toLowerCase();
  if (q === "") {
    return [...goroutines];
  }
  return goroutines.filter((g) =>
    [g.current?.function ?? "", g.current?.file ?? "", g.start, g.id.toString()].some((s) =>
      s.toLowerCase().includes(q),
    ),
  );
}

/** ダンプの中を見る操作の誤りの種類ごとの説明。 */
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.FailedPrecondition]:
    "ダンプを開けません。コンポーネントの箱を使って起動していないか、ダンプを置いた箱が動いていません",
  [Code.NotFound]: "スナップショットかダンプが見つかりません。すでに消えているかもしれません",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** ダンプの中を見る操作 action（例: goroutine の一覧の取得）に失敗したときの文。 */
export function describeDumpError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/**
 * 値の中身を読めなかったときの文。not_found は、使われないまま時間がたってダンプを開き直したため、前に受け取った
 * 参照が使えなくなったことを表す。
 */
export function describeLoadValueError(err: unknown): string {
  const e = ConnectError.from(err);
  if (e.code === Code.NotFound) {
    return `中身を読めませんでした。ダンプを開き直したため、この値はもう読めません。スタックを開き直してください（${codeName(e.code)}）`;
  }
  return describeDumpError("中身の読み込み", err);
}
