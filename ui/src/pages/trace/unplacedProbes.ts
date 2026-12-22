import type { Header, MissingValue, UnplacedProbe } from "../../gen/trace/v1/trace_pb";
import { absentGoroutineField } from "../features/features";
import { unplacedReasonFromName, unplacedReasonSentence } from "../probes/probes";

/** トレースのページに出す、1つのコンポーネントの置けなかった定義。 */
export interface UnplacedGroup {
  component: string;
  items: UnplacedItem[];
}

/** 置けなかった1つの定義の、ID・観測するはずだった位置・理由の文。 */
export interface UnplacedItem {
  id: string;
  where: string;
  reason: string;
}

/**
 * トレースの見出しの置けなかった定義（#786）を、コンポーネントの名前の順に並べる。置けなかった定義がなければ空を返す。
 */
export function unplacedGroups(header: Header | undefined): UnplacedGroup[] {
  return Object.entries(header?.unplaced ?? {})
    .filter(([, group]) => group.probes.length > 0)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([component, group]) => ({ component, items: group.probes.map(unplacedItem) }));
}

function unplacedItem(p: UnplacedProbe): UnplacedItem {
  return {
    id: p.id,
    where: where(p),
    reason: unplacedReasonSentence(unplacedReasonFromName(p.reason), p.file, p.lines, p.variables),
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
