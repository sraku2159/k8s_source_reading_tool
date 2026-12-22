import type { Header, MissingValue, Result, UnplacedProbe } from "../../gen/trace/v1/trace_pb";
import { absentGoroutineField } from "../features/features";
import { unplacedReasonFromName, unplacedReasonSentence } from "../probes/probes";

/** トレースのページに出す、1つのコンポーネントの置けなかった定義。 */
export interface UnplacedGroup {
  component: string;
  items: UnplacedItem[];
  /** トレーサーが外した定義があるか。式や位置の誤りなので、定義を直せば次の記録から観測できる。 */
  fixable: boolean;
}

/** 置けなかった1つの定義の、ID・観測するはずだった位置・理由の文。 */
export interface UnplacedItem {
  id: string;
  where: string;
  reason: string;
}

/** トレーサーが定義を外したことを表す理由（domain.UnplacedRejected）。 */
const rejectedReason = "rejected";

/**
 * 観測しなかった定義（#786）を、コンポーネントの名前の順に並べる。記録を始めたときのもの（見出し）に、そのあとに取り付けたか
 * 定義を替えたときのもの（結果）を足す。同じ ID の定義が両方にあれば、あとのものだけを出す。なければ空を返す。
 */
export function unplacedGroups(header: Header | undefined, result?: Result): UnplacedGroup[] {
  const atStart = header?.unplaced ?? {};
  const later = result?.unplaced ?? {};
  return [...new Set([...Object.keys(atStart), ...Object.keys(later)])]
    .sort((a, b) => a.localeCompare(b))
    .map((component) => {
      const after = later[component]?.probes ?? [];
      const before = (atStart[component]?.probes ?? []).filter((p) => !after.some((q) => q.id === p.id));
      const probes = [...before, ...after];
      return { component, items: probes.map(unplacedItem), fixable: probes.some((p) => p.reason === rejectedReason) };
    })
    .filter((group) => group.items.length > 0);
}

function unplacedItem(p: UnplacedProbe): UnplacedItem {
  return {
    id: p.id,
    where: where(p),
    reason:
      p.reason === rejectedReason
        ? `トレーサーがこの定義を観測できないので外しました。理由: ${p.detail}`
        : unplacedReasonSentence(unplacedReasonFromName(p.reason), p.file, p.lines, p.variables),
  };
}

/** 観測するはずだった位置（例: f の入口、f の pkg/a.go の行）。 */
function where(p: UnplacedProbe): string {
  switch (p.point) {
    case "entry":
      return `${p.function} の入口`;
    case "return":
      return `${p.function} の戻り`;
    default:
      return p.file ? `${p.function} の ${p.file} の行` : `${p.function} の行`;
  }
}

/** トレースのページに出す、1つのコンポーネントの取り出さなかった値。 */
export interface MissingValueGroup {
  component: string;
  /** 理由の文と、その理由で取り出さなかった値（例: scheduler-bind の parentGoroutine）。 */
  items: { reason: string; values: string[] }[];
}

/**
 * トレースの見出しの取り出さなかった値を、コンポーネントの名前の順に並べ、同じ理由の値をまとめる。なければ空を返す。
 */
export function missingValueGroups(header: Header | undefined): MissingValueGroup[] {
  return Object.entries(header?.missingValues ?? {})
    .filter(([, group]) => group.values.length > 0)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([component, group]) => ({ component, items: byReason(group.values) }));
}

function byReason(values: readonly MissingValue[]): MissingValueGroup["items"] {
  const groups = new Map<string, string[]>();
  for (const v of values) {
    const reason = absentGoroutineField(v.fact);
    groups.set(reason, [...(groups.get(reason) ?? []), `${v.probeId} の ${v.name}`]);
  }
  return [...groups].map(([reason, names]) => ({ reason, values: names }));
}
