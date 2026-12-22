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
 * 観測しなかった定義（#786）を、コンポーネントの名前の順に並べる。result.unplaced は、記録を始めたあとに変わったコンポーネントの
 * 最後の状態なので、見出しと比べて、途中で直したか外した定義と、途中から外した定義には、そのことを書く。なければ空を返す。
 */
export function unplacedGroups(header: Header | undefined, result?: Result): UnplacedGroup[] {
  const atStart = header?.unplaced ?? {};
  const later = result?.unplaced ?? {};
  return [...new Set([...Object.keys(atStart), ...Object.keys(later)])]
    .sort((a, b) => a.localeCompare(b))
    .map((component) => {
      const before = atStart[component]?.probes ?? [];
      const after = later[component]?.probes ?? before;
      const has = (probes: readonly UnplacedProbe[], id: string) => probes.some((p) => p.id === id);
      return {
        component,
        items: [
          ...before.filter((p) => !has(after, p.id)).map((p) => unplacedItem(p, endedNote)),
          ...after.map((p) => unplacedItem(p, has(before, p.id) ? "" : startedNote)),
        ],
        fixable: after.some((p) => p.reason === rejectedReason),
      };
    })
    .filter((group) => group.items.length > 0);
}

/** 記録を始めたときは外していて、途中で直すか定義をなくしたことの文。 */
const endedNote = "記録の途中で定義を変えたので、そのあとは外していません。";
/** 記録を始めたあとに外したことの文。起動し直しや定義の変更の前は、観測していたことがある。 */
const startedNote = "記録を始めたあとに外したので、その前の処理はトレースに出ていることがあります。";

function unplacedItem(p: UnplacedProbe, note: string): UnplacedItem {
  const reason =
    p.reason === rejectedReason
      ? `トレーサーがこの定義を観測できないので外しました（${p.detail}）。`
      : unplacedReasonSentence(unplacedReasonFromName(p.reason), p.file, p.lines, p.variables);
  return { id: p.id, where: where(p), reason: reason + note };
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
