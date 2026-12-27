import type { DiskVersion } from "../../gen/ui/v1/ui_pb";
import { formatBytes } from "../../api/bytes";
import { diskVersionName } from "./disk";

/** 消すもの1つ（api/ui/v1 の DiskRemoval）。 */
export interface Removal {
  kind: "build-cache" | "source";
  source: string;
  commit: string;
}

/** 選んだバージョン1つで、消えるもの。removal がなければ、消えるものはない。note は、残すものとその理由。 */
export interface RemovalItem {
  version: DiskVersion;
  removal?: Removal;
  bytes: bigint;
  note?: string;
}

/** 選んだものを消すと、消えるものと、空く大きさの合計。 */
export interface RemovalPlan {
  items: RemovalItem[];
  removals: Removal[];
  bytes: bigint;
}

/** 消すものの種類の表示名。 */
export const removalKindNames: Record<Removal["kind"], string> = {
  source: "取り出したソースとビルドのキャッシュ",
  "build-cache": "ビルドのキャッシュ",
};

/** 消したあとの通知。何を消したかと、空いた大きさ（消す前に数えたもの）を書く。 */
export function describeRemoved(plan: RemovalPlan): string {
  const names = plan.items.flatMap(({ version, removal }) =>
    removal ? [`${version.source} ${diskVersionName(version)} の${removalKindNames[removal.kind]}`] : [],
  );
  return `${names.join("、")}を消しました。約 ${formatBytes(plan.bytes)} 空きました。`;
}

/** 選んだものを見分ける名前。 */
export function versionKey(v: Pick<DiskVersion, "source" | "commit">): string {
  return `${v.source}/${v.commit}`;
}

/** バージョンを選べない理由（DiskVersion.keep ごと）。選べるなら undefined。知らない理由は、選べないことにする。 */
export function whyKept(keep: string): string | undefined {
  switch (keep) {
    case "":
    case "goal-source":
    case "unreadable":
      return undefined;
    case "in-use":
      return "コンポーネントが使っているので、消せません";
    default:
      return "動いているコンポーネントが使っているかもしれないので、消せません。クラスタを止めるか、起動し直すと分かります";
  }
}

/** 取り出したソースを残す理由（DiskVersion.keep ごと）。ソースも消せるなら undefined。 */
export function whySourceKept(keep: string): string | undefined {
  switch (keep) {
    case "goal-source":
      return "ゴールに結んだトレースのソースなので、取り出したソースは残します";
    case "unreadable":
      return "読めないゴールかトレースがあり、ゴールに結んだトレースのソースかを確かめられないので、取り出したソースは残します";
    default:
      return undefined;
  }
}

/**
 * versions のうち selected に入っているものを消すときに、消えるものを決める。withSource なら、取り出したソースも消す。
 * 残すソース（whySourceKept）は残し、ビルドのキャッシュだけを消す。消せなくなったバージョンは、選んでいても入れない。
 */
export function planRemoval(
  versions: readonly DiskVersion[],
  selected: ReadonlySet<string>,
  withSource: boolean,
): RemovalPlan {
  const items = versions
    .filter((v) => selected.has(versionKey(v)) && whyKept(v.keep) === undefined)
    .map((v): RemovalItem => {
      const id = { source: v.source, commit: v.commit };
      const sourceKept = whySourceKept(v.keep);
      if (withSource && sourceKept === undefined) {
        return { version: v, removal: { kind: "source", ...id }, bytes: v.sourceBytes + v.cacheBytes };
      }
      const note = withSource ? sourceKept : undefined;
      return v.cacheBytes > 0n
        ? { version: v, removal: { kind: "build-cache", ...id }, bytes: v.cacheBytes, note }
        : { version: v, bytes: 0n, note: note ?? "ビルドのキャッシュはありません" };
    });
  return {
    items,
    removals: items.flatMap((i) => (i.removal ? [i.removal] : [])),
    bytes: items.reduce((sum, i) => sum + i.bytes, 0n),
  };
}
