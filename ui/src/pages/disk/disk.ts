import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import type { DiskEntry, DiskEstimate, DiskVersion, GetBuildSpaceResponse } from "../../gen/ui/v1/ui_pb";
import { formatBytes } from "../../api/bytes";
import { shortCommit } from "../source/source";

/** 読めなかったときの文。 */
export function describeDiskError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, {
    [Code.FailedPrecondition]: "このバックエンドの起動のしかたでは使えません",
  });
}

/** 消せなかったときの文。 */
export function describeRemoveError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, {
    [Code.FailedPrecondition]:
      "選んだものの中に、いま使っているか、残すものがあります。何も消していません。一覧を取り直したので、選び直してください",
    [Code.Aborted]: "クラスタの操作の途中です。何も消していません。終わってからもう一度試してください",
  });
}

/** 種類の表示名と、何か、いつまた要るかの説明（domain.DiskKind の値ごと）。 */
interface KindInfo {
  label: string;
  description: string;
}

const kinds: Record<string, KindInfo> = {
  binary: {
    label: "ビルドしたバイナリ",
    description: "コンポーネントごとに、最後に成功したビルドのもの。ビルドし直すと入れ替わります。",
  },
  go: { label: "Go", description: "ソースが求めるバージョンの Go。ビルドのときに入れます。" },
  delve: { label: "Delve", description: "ブレークポイントとスナップショットに使うデバッガ。" },
  modules: {
    label: "外部のライブラリのソース",
    description: "ビルドするときと、ソースを読むときに使います。足りないものは、そのときに取ります。",
  },
  "tool-cache": { label: "ツールを入れるときのキャッシュ", description: "Go と Delve を入れたときの残り。" },
  repository: {
    label: "git の履歴",
    description: "ソースの取得元ごとに1つ。すべてのバージョンと、過去のトレースのソースの表示に使います。",
  },
  navigator: { label: "定義を探すためのキャッシュ", description: "gopls が、定義や呼び出し元を探すのに使います。" },
  edits: { label: "書き換えたソース", description: "読む画面で書き換えて残したソース。" },
  traces: { label: "トレース", description: "記録したトレース。" },
  snapshots: {
    label: "スナップショット",
    description:
      "コンポーネントのコンテナの中にあります。スナップショットのページから消せます。関数の入口で取ったものは、開くために残したバイナリも含みます。",
  },
};

/** 種類 kind の表示名と説明。知らない種類は、そのままの名前で出す。 */
export function diskKindInfo(kind: string): KindInfo {
  return kinds[kind] ?? { label: kind, description: "" };
}

/** 同じ種類のものをまとめた行。items は大きい順。 */
export interface DiskKindRow {
  kind: string;
  bytes: bigint;
  items: DiskEntry[];
}

/** 同じ種類のものをまとめ、合計の大きい順に並べる。 */
export function groupByKind(entries: readonly DiskEntry[]): DiskKindRow[] {
  const rows = new Map<string, DiskKindRow>();
  for (const e of entries) {
    const row = rows.get(e.kind) ?? { kind: e.kind, bytes: 0n, items: [] };
    row.bytes += e.bytes;
    row.items.push(e);
    rows.set(e.kind, row);
  }
  const bySize = (a: { bytes: bigint }, b: { bytes: bigint }) => Number(b.bytes - a.bytes);
  return [...rows.values()].map((r) => ({ ...r, items: r.items.toSorted(bySize) })).sort(bySize);
}

/** バージョンの名前。タグがあればタグ、なければコミットの頭。 */
export function diskVersionName(v: Pick<DiskVersion, "tags" | "commit">): string {
  return v.tags.length > 0 ? v.tags.join("、") : shortCommit(v.commit);
}

/** バージョンを使っているものがあるか。 */
export function inUse(v: Pick<DiskVersion, "components" | "goals">): boolean {
  return v.components.length > 0 || v.goals.length > 0;
}

/** ディスク全体のうち、使っている割合（0〜100）。 */
export function usedPercent(total: bigint, free: bigint): number {
  return total > 0n ? Number(((total - free) * 1000n) / total) / 10 : 0;
}

/** 見込みの内訳（例: kubernetes 4.0 GiB（参考値））。 */
function describeEstimate(e: DiskEstimate): string {
  return `${e.source} ${formatBytes(e.bytes)}（${e.measured ? "前にビルドしたときの大きさ" : "参考値"}）`;
}

/** ビルドの前に出す、空きと見込みの文。shortage は、空きが見込みに足りないときの、足りない大きさの文。 */
export function describeBuildSpace(s: GetBuildSpaceResponse): { text: string; shortage?: string } {
  const free = s.space?.freeBytes ?? 0n;
  const text =
    `ディスクの空きは ${formatBytes(free)} です。まだビルドしていないバージョン1つにつき、約 ${formatBytes(s.neededBytes)} 使う見込みです。` +
    `内訳: ${s.estimates.map(describeEstimate).join("、")}。コンポーネントごとに違うバージョンを選ぶと、その分も増えます。`;
  return s.short ? { text, shortage: `約 ${formatBytes(s.neededBytes - free)} 足りません。` } : { text };
}
